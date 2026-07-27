// Package monitor subscribes to the source Slack channel over Socket Mode,
// filters incoming messages, and extracts alert bodies (channel-monitoring
// spec).
package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/slack-go/slack/socketmode"
)

// Alert is one status notification ready for summarization.
type Alert struct {
	Channel   string
	Timestamp string
	Body      string   // extracted text of the notification
	Links     []string // candidate source links, most relevant first
}

// Monitor consumes Socket Mode events and emits Alerts on out.
type Monitor struct {
	sm     *socketmode.Client
	cfg    Config
	out    chan<- Alert
	logger *slog.Logger
	seen   *dedup
}

const dedupCapacity = 512

func New(sm *socketmode.Client, cfg Config, out chan<- Alert, logger *slog.Logger) *Monitor {
	return &Monitor{
		sm:     sm,
		cfg:    cfg,
		out:    out,
		logger: logger,
		seen:   newDedup(dedupCapacity),
	}
}

// Run connects to Slack and processes events until ctx is cancelled. The
// socketmode client reconnects automatically on disconnects; reconnect
// progress is logged from the event stream.
//
// Run only returns once consumeEvents has fully stopped, so callers may
// safely close(alerts) (the channel backing m.out) immediately after Run
// returns without racing an in-flight send (design fix: send-on-closed-
// channel could otherwise panic during shutdown).
func (m *Monitor) Run(ctx context.Context) error {
	// runCtx is cancelled both when ctx is (normal shutdown) and explicitly
	// below, so consumeEvents also stops when sm.RunContext returns an error
	// while ctx is still live (e.g. token_revoked/invalid_auth) - otherwise
	// it would keep draining the buffered sm.Events channel and could send
	// on m.out after the caller has closed it.
	runCtx, cancel := context.WithCancel(ctx)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.consumeEvents(runCtx, m.sm.Events)
	}()

	err := m.sm.RunContext(ctx)

	cancel()
	wg.Wait() // guarantee consumeEvents cannot send on m.out after Run returns

	if ctx.Err() != nil {
		return nil // normal shutdown
	}
	return fmt.Errorf("socket mode connection ended: %w", err)
}

func (m *Monitor) consumeEvents(ctx context.Context, events <-chan socketmode.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-events:
			if !ok {
				return
			}
			m.handleEvent(ctx, evt)
		}
	}
}

func (m *Monitor) handleEvent(ctx context.Context, evt socketmode.Event) {
	switch evt.Type {
	case socketmode.EventTypeConnecting:
		m.logger.Info("connecting to Slack (Socket Mode)")
	case socketmode.EventTypeConnected:
		m.logger.Info("connected to Slack (Socket Mode)")
	case socketmode.EventTypeConnectionError:
		m.logger.Warn("socket mode connection error; the client will reconnect", "detail", fmt.Sprint(evt.Data))
	case socketmode.EventTypeIncomingError:
		m.logger.Warn("socket mode incoming error", "detail", fmt.Sprint(evt.Data))
	case socketmode.EventTypeEventsAPI:
		if evt.Request == nil {
			return
		}
		// Ack immediately: processing (LLM + post) far exceeds Slack's ack
		// window, and our dedup handles any redelivery anyway.
		//
		// AckCtx (not the blocking Ack, which sends via context.TODO()) is
		// used deliberately: Ack's send onto the client's socketModeResponses
		// channel (buffered to 20) only drains while a connection's response
		// sender goroutine is alive. During reconnect backoff that channel
		// can fill up, and an uncancellable Ack would then block forever,
		// wedging consumeEvents (and Run's cancel()->wg.Wait() join) even
		// after ctx is cancelled. Passing ctx here lets cancellation unblock
		// the send instead of hanging until SIGKILL.
		if err := m.sm.AckCtx(ctx, evt.Request.EnvelopeID, nil); err != nil {
			// A cancelled ctx aborts the ack on purpose while shutdown drains
			// buffered events; that expected teardown path is not worth one
			// warning per event.
			if ctx.Err() == nil {
				m.logger.Warn("failed to ack event", "error", err)
			}
		}
		m.handleEventsAPI(ctx, evt)
	}
}

func (m *Monitor) handleEventsAPI(ctx context.Context, evt socketmode.Event) {
	msg, err := parseMessageEvent(evt.Request.Payload)
	if err != nil {
		m.logger.Debug("ignoring unparseable event", "error", err)
		return
	}

	if reason, ok := shouldProcess(msg, m.cfg); !ok {
		m.logger.Debug("skipping message", "reason", reason, "channel", msg.Channel, "ts", msg.Timestamp)
		return
	}

	key := msg.Channel + "|" + msg.Timestamp
	if m.seen.Seen(key) {
		m.logger.Debug("duplicate delivery ignored", "key", key)
		return
	}

	body, links := ExtractBody(msg)
	if body == "" {
		m.logger.Warn("message has no extractable text; skipping",
			"channel", msg.Channel, "ts", msg.Timestamp, "subtype", msg.SubType)
		return
	}

	m.logger.Info("alert received", "channel", msg.Channel, "ts", msg.Timestamp, "chars", len(body))
	select {
	case m.out <- Alert{Channel: msg.Channel, Timestamp: msg.Timestamp, Body: body, Links: links}:
	case <-ctx.Done():
		// Shutting down before the worker could pick this alert up. Never
		// drop silently - this project's design forbids it.
		m.logger.Warn("alert dropped during shutdown", "channel", msg.Channel, "ts", msg.Timestamp)
	}
}
