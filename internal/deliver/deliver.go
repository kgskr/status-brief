// Package deliver posts summarized alerts to the target Slack channel with
// mention tagging and retry (alert-delivery spec).
package deliver

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"time"

	"github.com/slack-go/slack"
)

// Rule tags Users when Pattern matches the original alert text.
type Rule struct {
	Pattern *regexp.Regexp
	Users   []string
}

// Mode decides what happens with the mention groups the LLM selected. The
// zero value is ModeLogOnly, so a Deliverer that was never told about a mode
// pings nobody on the model's say-so.
type Mode string

const (
	// ModeLogOnly records the selection but mentions nobody (default).
	ModeLogOnly Mode = "log-only"
	// ModeLive turns selected groups into real mentions.
	ModeLive Mode = "live"
)

// groupMentionSeverities are the severities at which an LLM-selected group
// may actually be pinged. This is a noise limiter, not an injection defense
// (severity is itself LLM output): what blocks injection is the schema's
// group enum plus the fact that rule mentions are never touched.
var groupMentionSeverities = map[string]bool{"critical": true, "warning": true}

// Request is everything needed to deliver one alert.
type Request struct {
	Summary  string // summary text (original text when Fallback is true)
	Severity string // critical | warning | info | resolved
	Fallback bool   // LLM failed; Summary carries the original alert text

	MatchText     string   // original alert body; mention rules match this
	Links         []string // candidate source links, first one is used
	SourceChannel string   // for permalink fallback
	SourceTS      string

	// MentionGroups are the group keys the LLM selected. They are resolved to
	// users through the Deliverer's own configuration - never from anything
	// the model produced.
	MentionGroups []string
	// MentionReason is the model's rationale for that selection. It is
	// untrusted LLM text and exists for logging only: it must never be handed
	// to BuildText or reach the posted message.
	MentionReason string
}

// SlackAPI is the subset of slack.Client used by the Deliverer.
type SlackAPI interface {
	PostMessageContext(ctx context.Context, channelID string, options ...slack.MsgOption) (string, string, error)
	GetPermalinkContext(ctx context.Context, params *slack.PermalinkParameters) (string, error)
}

// Options carries the mention configuration of a Deliverer. All fields are
// optional: the zero value is a Deliverer that mentions nobody.
type Options struct {
	// Rules are the deterministic mention rules. They are the guaranteed
	// floor: nothing below can remove a user a rule matched.
	Rules []Rule
	// MentionGroups maps an operator-defined group key to its users. Empty
	// disables group mentions entirely.
	MentionGroups map[string][]string
	// MentionGroupsMode is log-only (default) or live.
	MentionGroupsMode Mode
}

// Deliverer posts alert messages to one target channel.
type Deliverer struct {
	api         SlackAPI
	channel     string
	rules       []Rule
	groups      map[string][]string
	mode        Mode
	logger      *slog.Logger
	maxAttempts int
	sleep       func(context.Context, time.Duration) error
}

// nonRetryableSlackErrors are deterministic chat.postMessage API errors:
// retrying with the same request can never succeed, so retrying just wastes
// time and delays the caller from moving on to the next alert.
var nonRetryableSlackErrors = map[string]bool{
	"msg_too_long":      true,
	"invalid_auth":      true,
	"account_inactive":  true,
	"token_revoked":     true,
	"channel_not_found": true,
	"not_in_channel":    true,
	"is_archived":       true,
	"restricted_action": true,
}

// isNonRetryableSlackError reports whether err is a deterministic Slack API
// error (as opposed to a rate limit or a transient network/5xx failure).
func isNonRetryableSlackError(err error) bool {
	var serr slack.SlackErrorResponse
	if errors.As(err, &serr) {
		return nonRetryableSlackErrors[serr.Err]
	}
	return false
}

func New(api SlackAPI, targetChannel string, opts Options, logger *slog.Logger) *Deliverer {
	mode := opts.MentionGroupsMode
	if mode == "" {
		mode = ModeLogOnly
	}
	return &Deliverer{
		api:         api,
		channel:     targetChannel,
		rules:       opts.Rules,
		groups:      opts.MentionGroups,
		mode:        mode,
		logger:      logger,
		maxAttempts: 3,
		sleep:       sleepCtx,
	}
}

// Send formats and posts one alert. Transient Slack errors are retried with
// exponential backoff; 429 responses honor Retry-After. On final failure the
// full message text is logged and the error returned - the caller keeps
// processing subsequent alerts.
func (d *Deliverer) Send(ctx context.Context, req Request) error {
	// Mentions are resolved once, outside the retry loop, so a retried post
	// does not re-log the same decision.
	text := BuildText(req, d.mentionUsers(req), d.sourceLink(ctx, req))

	var lastErr error
	backoff := time.Second
	for attempt := 1; attempt <= d.maxAttempts; attempt++ {
		_, _, err := d.api.PostMessageContext(ctx, d.channel,
			slack.MsgOptionText(text, false),
			slack.MsgOptionDisableLinkUnfurl(),
		)
		if err == nil {
			return nil
		}
		lastErr = err

		if isNonRetryableSlackError(err) {
			d.logger.Error("slack rejected message with a non-retryable error; not retrying",
				"error", err, "channel", d.channel, "message", text)
			return err
		}

		wait := backoff
		var rle *slack.RateLimitedError
		if errors.As(err, &rle) && rle.RetryAfter > 0 {
			wait = rle.RetryAfter
		} else {
			backoff *= 2
		}
		if attempt == d.maxAttempts {
			break
		}
		d.logger.Warn("slack post failed, retrying",
			"attempt", attempt, "wait", wait.String(), "error", err)
		if d.sleep(ctx, wait) != nil {
			break // context cancelled while backing off
		}
	}
	d.logger.Error("failed to deliver alert after all retries",
		"error", lastErr, "channel", d.channel, "message", text)
	return lastErr
}

// mentionUsers builds the final mention list: the users matched by the
// deterministic rules first, then whatever the LLM's group selection adds on
// top, de-duplicated. The LLM can only ever add - a rule match can never be
// dropped here (alert-delivery spec).
func (d *Deliverer) mentionUsers(req Request) []string {
	users := mentionsFor(d.rules, req.MatchText)
	groupUsers := d.groupMentionUsers(req)
	if len(groupUsers) == 0 {
		return users
	}
	seen := make(map[string]bool, len(users)+len(groupUsers))
	for _, u := range users {
		seen[u] = true
	}
	for _, u := range groupUsers {
		if seen[u] {
			continue
		}
		seen[u] = true
		users = append(users, u)
	}
	return users
}

// groupMentionUsers applies the call policy to the LLM's group selection and
// logs what it decided: the severity gate, the fallback block, and the
// log-only/live split all live here, because "who actually gets pinged" is
// the delivery layer's single responsibility (design D3). It returns the
// users to add, or nil when nothing may be added.
func (d *Deliverer) groupMentionUsers(req Request) []string {
	if len(d.groups) == 0 || len(req.MentionGroups) == 0 {
		return nil
	}
	users := d.resolveGroups(req.MentionGroups)

	// Why the selection could not be applied, "" when nothing blocks it. The
	// fallback check is deliberately explicit rather than relying on fallback
	// results happening to carry no selection today (design D3).
	blocked := ""
	switch {
	case req.Fallback:
		blocked = "fallback result"
	case !groupMentionSeverities[req.Severity]:
		blocked = "severity gate"
	}

	if d.mode != ModeLive {
		// Tuning data: log every selection, including the ones the gate would
		// have stopped - whether an alert was even eligible is part of what
		// the operator is evaluating.
		d.logger.Info("llm mention groups selected (log-only mode: no mentions applied)",
			"mention_groups", req.MentionGroups,
			"mention_users", users,
			"mention_reason", req.MentionReason,
			"severity", req.Severity,
			"would_be_blocked", blocked != "",
			"block_reason", blocked)
		return nil
	}
	if blocked != "" {
		d.logger.Info("llm mention groups not applied",
			"mention_groups", req.MentionGroups,
			"mention_reason", req.MentionReason,
			"severity", req.Severity,
			"block_reason", blocked)
		return nil
	}
	d.logger.Info("llm mention groups applied",
		"mention_groups", req.MentionGroups,
		"mention_users", users,
		"mention_reason", req.MentionReason,
		"severity", req.Severity)
	return users
}

// resolveGroups maps group keys to users using the operator's configuration
// only. Unknown keys are dropped: the summarizer already filters them, so one
// arriving here means the two layers disagree about the configuration and
// that is worth seeing in the log.
func (d *Deliverer) resolveGroups(keys []string) []string {
	seen := make(map[string]bool)
	var users []string
	for _, key := range keys {
		groupUsers, ok := d.groups[key]
		if !ok {
			d.logger.Warn("unknown mention group in delivery request; ignoring it", "mention_group", key)
			continue
		}
		for _, u := range groupUsers {
			if seen[u] {
				continue
			}
			seen[u] = true
			users = append(users, u)
		}
	}
	return users
}

// sourceLink picks the first extracted link, falling back to the source
// message permalink (best effort - a missing link never blocks delivery).
// An extracted link that fails isValidSourceLink is treated as absent
// (not silently posted) so the permalink fallback below still applies
// instead of smuggling Slack control sequences into the footer.
func (d *Deliverer) sourceLink(ctx context.Context, req Request) string {
	if len(req.Links) > 0 {
		if isValidSourceLink(req.Links[0]) {
			return req.Links[0]
		}
		d.logger.Warn("extracted source link failed validation; using permalink fallback",
			"link", req.Links[0])
	}
	if req.SourceChannel == "" || req.SourceTS == "" {
		return ""
	}
	link, err := d.api.GetPermalinkContext(ctx, &slack.PermalinkParameters{
		Channel: req.SourceChannel,
		Ts:      req.SourceTS,
	})
	if err != nil {
		d.logger.Debug("could not resolve source permalink", "error", err)
		return ""
	}
	return link
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
