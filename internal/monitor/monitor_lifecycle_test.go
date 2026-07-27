package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/socketmode"
)

// lifecycleAlertEnvelope is a minimal message event that passes
// shouldProcess against testCfg and yields a non-empty extracted body, so it
// reaches the final `m.out <- Alert{...}` select in handleEventsAPI.
const lifecycleAlertEnvelope = `{
  "event": {
    "type": "message",
    "channel": "C0SRC",
    "user": "U0HUMAN",
    "text": "Investigating elevated error rates.",
    "ts": "1700000099.000100"
  }
}`

func eventsAPIEvent(payload string) socketmode.Event {
	return socketmode.Event{
		Type:    socketmode.EventTypeEventsAPI,
		Request: &socketmode.Request{Payload: json.RawMessage(payload)},
	}
}

// newTestMonitor builds a Monitor backed by a real (but never connected)
// socketmode.Client, so handleEvent's m.sm.Ack call is safe to exercise
// without a live Socket Mode connection.
func newTestMonitor(out chan<- Alert, logger *slog.Logger) *Monitor {
	sm := socketmode.New(slack.New("xoxb-test-token"))
	return New(sm, testCfg, out, logger)
}

// TestConsumeEventsJoinPreventsSendAfterClose replicates the shutdown join
// pattern Run performs (start consumeEvents, cancel, wg.Wait) and then does
// what main() does immediately afterward: close the channel backing m.out.
// Events that arrive on the (fake) Socket Mode events channel after that
// point must never be dispatched - if consumeEvents were still running (the
// pre-fix bug), the final select in handleEventsAPI could send on the
// now-closed out channel and panic.
func TestConsumeEventsJoinPreventsSendAfterClose(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	out := make(chan Alert, 1)
	m := newTestMonitor(out, logger)

	events := make(chan socketmode.Event, 10)
	runCtx, cancel := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.consumeEvents(runCtx, events)
	}()

	// Sanity check: the pipeline works before shutdown, so the later
	// assertion (nothing dispatched after shutdown) is meaningful rather
	// than vacuously true.
	events <- eventsAPIEvent(lifecycleAlertEnvelope)
	select {
	case a := <-out:
		if a.Channel != testCfg.SourceChannel {
			t.Fatalf("unexpected alert before shutdown: %+v", a)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for alert before shutdown")
	}

	// Replicate Run's shutdown sequence exactly: cancel, then join, and only
	// afterward may the caller close the channel backing m.out. This
	// ordering is what fixes the send-on-closed-channel panic.
	cancel()
	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("consumeEvents did not exit after cancel — join is broken")
	}

	close(out)

	// More events queued after shutdown (Socket Mode's buffered Events
	// channel can legitimately hold events that arrive concurrently with
	// shutdown, per the reported bug's path B). consumeEvents has already
	// exited, so nothing must read or dispatch them.
	events <- eventsAPIEvent(lifecycleAlertEnvelope)
	events <- eventsAPIEvent(lifecycleAlertEnvelope)

	// Give any (incorrectly) still-running goroutine a chance to misbehave;
	// if the join were broken this would panic on the closed out channel.
	time.Sleep(50 * time.Millisecond)
}

// TestHandleEventsAPIDropsAlertOnShutdownLogsWarn asserts that an in-flight
// alert that loses the race against ctx cancellation (the ctx.Done()
// branch of handleEventsAPI's final select) is never dropped silently: it
// must produce a structured Warn log identifying the channel and ts.
func TestHandleEventsAPIDropsAlertOnShutdownLogsWarn(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	out := make(chan Alert) // unbuffered and never read: only ctx.Done() can fire
	m := newTestMonitor(out, logger)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled up front so the send case can never be selected

	m.handleEventsAPI(ctx, eventsAPIEvent(lifecycleAlertEnvelope))

	logs := logBuf.String()
	for _, want := range []string{
		"level=WARN",
		"alert dropped during shutdown",
		"channel=C0SRC",
		"ts=1700000099.000100",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("log output missing %q:\n%s", want, logs)
		}
	}
}

// TestHandleEventUnblocksOnCancelWhenAckChannelFull is the regression test
// for the shutdown hang fixed by switching handleEvent from the blocking
// Ack (which sends via context.TODO() and can never be cancelled) to
// AckCtx(ctx, ...). It reproduces the underlying condition without a live
// Socket Mode connection: the client's socketModeResponses channel (buffered
// to 20) is only drained by a connection's response-sender goroutine, so on
// a never-connected client it fills up permanently after 20 sends. The 21st
// Ack attempt then blocks forever unless it observes ctx cancellation.
func TestHandleEventUnblocksOnCancelWhenAckChannelFull(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	sm := socketmode.New(slack.New("xoxb-test-token"))
	out := make(chan Alert) // unbuffered and never read, like the shutdown-drop test above
	m := New(sm, testCfg, out, logger)

	// Fill the client's response buffer (capacity 20) so any further Ack
	// attempt has no room and must block. Nothing drains this channel since
	// no connection was ever established.
	for i := 0; i < 20; i++ {
		if err := sm.SendCtx(context.Background(), socketmode.Response{EnvelopeID: "filler"}); err != nil {
			t.Fatalf("filling response buffer: %v", err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		defer close(done)
		// The 21st ack has no room on the buffered channel, so this call
		// must be blocked on the ack send right now. Before the fix, it
		// used context.TODO() internally and could never return.
		m.handleEvent(ctx, eventsAPIEvent(lifecycleAlertEnvelope))
	}()

	select {
	case <-done:
		t.Fatal("handleEvent returned before cancellation; the ack send should have been blocked on a full channel")
	case <-time.After(100 * time.Millisecond):
	}

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleEvent did not return after ctx cancellation — AckCtx is not observing ctx (regression of the shutdown-hang fix)")
	}
}
