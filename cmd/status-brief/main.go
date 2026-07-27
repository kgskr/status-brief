// status-brief watches a Slack channel where service status notifications
// are posted, summarizes them with an LLM into the configured language, and
// re-posts them to a target channel with rule-based user mentions.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/socketmode"

	"github.com/kgskr/status-brief/internal/config"
	"github.com/kgskr/status-brief/internal/deliver"
	"github.com/kgskr/status-brief/internal/monitor"
	"github.com/kgskr/status-brief/internal/summarizer"
)

// summarizeTimeout bounds the LLM call for one alert so a hung request can
// never stall the pipeline forever.
const summarizeTimeout = 2 * time.Minute

// deliverTimeout bounds the Slack post for one alert. It is deliberately
// independent from summarizeTimeout: summarization may consume its entire
// budget (LLM hang, or a 429 with a long Retry-After) before returning the
// original-text fallback, and if delivery reused that same context it would
// already be expired, making every fallback delivery attempt fail instantly.
//
// 90s rather than 60s: a Slack 429 can return a Retry-After of up to 60s on
// its own, which would exhaust a 60s budget after a single attempt and never
// leave room for the retried send itself. 90s leaves room for one long
// Retry-After plus the send.
const deliverTimeout = 90 * time.Second

// drainTimeout bounds how long shutdown waits for the queued alert backlog to
// drain once the source connection stops. Without a bound, a full 64-alert
// queue could take up to ~2 hours to drain, during which a supervisor
// (systemd, k8s) would SIGKILL the process mid-drain with no record.
const drainTimeout = 5 * time.Minute

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	cfg.LogStartup(logger)

	// ctx governs the connection and shutdown; in-flight alert processing
	// uses its own context so queued alerts drain cleanly on SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Registered up front - before mon.Run, not just inside waitForDrain - so
	// an impatient second Ctrl-C/SIGTERM sent anytime after the first
	// (including while mon.Run is still shutting down, which is exactly the
	// unbounded window a hung shutdown would otherwise leave deaf) is
	// observed instead of silently swallowed until waitForDrain starts
	// listening. Buffered to 2: the very first signal is delivered here too
	// (since this registration is independent of signal.NotifyContext's own
	// internal channel above), and that one is drained below once mon.Run
	// returns so it isn't mistaken for a second, escalation signal.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	api := slack.New(cfg.SlackBotToken, slack.OptionAppLevelToken(cfg.SlackAppToken))
	auth, err := api.AuthTestContext(ctx)
	if err != nil {
		return fmt.Errorf("slack auth.test failed (check SLACK_BOT_TOKEN): %w", err)
	}
	logger.Info("authenticated to Slack", "bot_user", auth.User, "user_id", auth.UserID, "bot_id", auth.BotID)

	llmClient, err := summarizer.NewClient(cfg)
	if err != nil {
		return err
	}
	summ := summarizer.New(llmClient, cfg.SummaryLanguage, cfg.ExtraSystemPrompt, cfg.MentionGroups, logger)

	rules := make([]deliver.Rule, 0, len(cfg.MentionRules))
	for _, r := range cfg.MentionRules {
		rules = append(rules, deliver.Rule{Pattern: r.Pattern, Users: r.Users})
	}
	// Only the key -> users mapping crosses into deliver; the descriptions are
	// prompt material and stop at the summarizer.
	groups := make(map[string][]string, len(cfg.MentionGroups))
	for key, g := range cfg.MentionGroups {
		groups[key] = g.Users
	}
	del := deliver.New(api, cfg.TargetChannel, deliver.Options{
		Rules:             rules,
		MentionGroups:     groups,
		MentionGroupsMode: deliver.Mode(cfg.MentionGroupsMode),
	}, logger)

	alerts := make(chan monitor.Alert, 64)
	mon := monitor.New(
		socketmode.New(api),
		monitor.Config{SourceChannel: cfg.SourceChannel, SelfUserID: auth.UserID, SelfBotID: auth.BotID},
		alerts,
		logger,
	)

	// Single worker: sequential processing preserves posting order and keeps
	// rate limiting trivial (design D6).
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for alert := range alerts {
			processAlert(summ, del, alert, logger)
		}
	}()

	logger.Info("status-brief started",
		"source_channel", cfg.SourceChannel, "target_channel", cfg.TargetChannel)
	runErr := mon.Run(ctx) // blocks until shutdown or connection failure

	// Discard one pending signal, but only on a signal-initiated shutdown
	// (ctx cancelled): it is the same signal that, via signal.NotifyContext's
	// independent internal channel, cancelled ctx — not a second, impatient
	// one. Without this, waitForDrain's select below would see it immediately
	// and abort the drain on every run, even absent an actual second signal.
	// When mon.Run returns with ctx still live (e.g. a connection error), any
	// queued signal IS a genuine operator interrupt and must reach
	// waitForDrain, so nothing is discarded on that path.
	if ctx.Err() != nil {
		select {
		case <-sigCh:
		default:
		}
	}

	close(alerts) // drain: worker finishes queued alerts, then exits
	waitForDrain(logger, &wg, sigCh)
	return runErr
}

// waitForDrain waits for the worker to finish draining the alerts channel,
// but bounds that wait so shutdown can never hang forever: a second
// interrupt/terminate signal received on sigCh, or drainTimeout elapsing,
// both abort the wait (and are logged), so a supervisor's hard kill is never
// silent.
func waitForDrain(logger *slog.Logger, wg *sync.WaitGroup, sigCh <-chan os.Signal) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Info("shutdown complete")
	case <-sigCh:
		logger.Warn("second signal received, aborting drain")
	case <-time.After(drainTimeout):
		logger.Warn("drain timeout exceeded, exiting", "drain_timeout", drainTimeout.String())
	}
}

func processAlert(summ *summarizer.Summarizer, del *deliver.Deliverer, alert monitor.Alert, logger *slog.Logger) {
	// A panic anywhere below (SDK edge case, unexpected nil) must never kill
	// the process: the queued backlog is already acked with Slack and would
	// be lost with it. Recover, keep the alert's content in the log so it is
	// never silently lost, and let the worker continue with the next alert.
	defer func() {
		if r := recover(); r != nil {
			logger.Error("panic while processing alert; continuing with next alert",
				"panic", r, "channel", alert.Channel, "ts", alert.Timestamp,
				"body", alert.Body, "stack", string(debug.Stack()))
		}
	}()

	// Independent of the signal context so in-flight work survives shutdown.
	summCtx, cancel := context.WithTimeout(context.Background(), summarizeTimeout)
	defer cancel()

	res := summ.Summarize(summCtx, alert.Body)
	if res.Skip {
		logger.Warn("alert skipped by operator instructions",
			"channel", alert.Channel, "ts", alert.Timestamp, "body", alert.Body, "reason", res.SkipReason)
		return
	}
	if res.Fallback {
		logger.Warn("delivering original text because summarization failed",
			"channel", alert.Channel, "ts", alert.Timestamp)
	}

	req := deliver.Request{
		Summary:       res.Summary,
		Severity:      string(res.Severity),
		Fallback:      res.Fallback,
		MatchText:     alert.Body,
		Links:         alert.Links,
		SourceChannel: alert.Channel,
		SourceTS:      alert.Timestamp,
		MentionGroups: res.MentionGroups,
		MentionReason: res.MentionReason,
	}

	// Delivery gets its own fresh budget rather than reusing summCtx - see
	// deliverTimeout's doc comment for why that matters.
	deliverCtx, deliverCancel := context.WithTimeout(context.Background(), deliverTimeout)
	defer deliverCancel()
	if err := del.Send(deliverCtx, req); err != nil {
		// Already logged with full content inside Send; keep processing.
		return
	}
	logger.Info("alert delivered", "source_ts", alert.Timestamp, "severity", res.Severity)
}
