package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/slack-go/slack"

	"github.com/kgskr/status-brief/internal/config"
	"github.com/kgskr/status-brief/internal/deliver"
	"github.com/kgskr/status-brief/internal/monitor"
	"github.com/kgskr/status-brief/internal/summarizer"
)

// panickingClient simulates an unexpected panic deep inside an LLM SDK call.
type panickingClient struct{}

func (panickingClient) Complete(context.Context, string, string) (summarizer.Result, error) {
	panic("boom: simulated SDK panic")
}

type stubSlack struct{}

func (stubSlack) PostMessageContext(context.Context, string, ...slack.MsgOption) (string, string, error) {
	return "", "", nil
}

func (stubSlack) GetPermalinkContext(context.Context, *slack.PermalinkParameters) (string, error) {
	return "", nil
}

// A panic while processing one alert must be recovered inside processAlert:
// the worker goroutine (and with it the whole process) must survive, and the
// alert's content must be preserved in the log rather than lost silently.
func TestProcessAlertRecoversFromPanic(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	summ := summarizer.New(panickingClient{}, "Korean", "", nil, logger)
	del := deliver.New(stubSlack{}, "C0TARGET", deliver.Options{}, logger)

	alert := monitor.Alert{Channel: "C0SRC", Timestamp: "111.222", Body: "AWS outage details"}
	processAlert(summ, del, alert, logger) // must not panic the test binary

	out := buf.String()
	if !strings.Contains(out, "panic while processing alert") {
		t.Fatalf("expected panic recovery log line, got:\n%s", out)
	}
	if !strings.Contains(out, "AWS outage details") {
		t.Fatalf("expected alert body preserved in the recovery log, got:\n%s", out)
	}
	if !strings.Contains(out, "simulated SDK panic") {
		t.Fatalf("expected panic value in the recovery log, got:\n%s", out)
	}
}

// The delivery layer keeps its own Mode vocabulary (it does not import
// config), and run() bridges the two with a plain conversion - so the two
// sets of constants must keep spelling the modes the same way.
func TestMentionGroupsModeVocabulariesMatch(t *testing.T) {
	if deliver.Mode(config.MentionGroupsModeLogOnly) != deliver.ModeLogOnly {
		t.Errorf("config log-only mode %q does not match deliver's %q",
			config.MentionGroupsModeLogOnly, deliver.ModeLogOnly)
	}
	if deliver.Mode(config.MentionGroupsModeLive) != deliver.ModeLive {
		t.Errorf("config live mode %q does not match deliver's %q",
			config.MentionGroupsModeLive, deliver.ModeLive)
	}
}

// groupSelectingClient returns a result that selects a mention group.
type groupSelectingClient struct{}

func (groupSelectingClient) Complete(context.Context, string, string) (summarizer.Result, error) {
	return summarizer.Result{
		Summary:       "GCP 네트워크 장애",
		Severity:      summarizer.SeverityCritical,
		MentionGroups: []string{"infra"},
		MentionReason: "GCP 네트워크는 infra 소관",
	}, nil
}

type recordingSlack struct{ text string }

func (r *recordingSlack) PostMessageContext(_ context.Context, channelID string, opts ...slack.MsgOption) (string, string, error) {
	if _, values, err := slack.UnsafeApplyMsgOptions("", channelID, "", opts...); err == nil {
		r.text = values.Get("text")
	}
	return channelID, "1.2", nil
}

func (r *recordingSlack) GetPermalinkContext(context.Context, *slack.PermalinkParameters) (string, error) {
	return "", nil
}

// processAlert must carry the model's group selection from the summarizer
// into the delivery request; nothing else covers that hand-off.
func TestProcessAlertForwardsMentionGroups(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	groups := map[string]config.MentionGroup{
		"infra": {Users: []string{"U0INFRA1"}, Description: "인프라 장애"},
	}
	summ := summarizer.New(groupSelectingClient{}, "Korean", "", groups, logger)
	api := &recordingSlack{}
	del := deliver.New(api, "C0TARGET", deliver.Options{
		MentionGroups:     map[string][]string{"infra": {"U0INFRA1"}},
		MentionGroupsMode: deliver.ModeLive,
	}, logger)

	processAlert(summ, del, monitor.Alert{Channel: "C0SRC", Timestamp: "1.2", Body: "GCP networking incident"}, logger)

	if !strings.HasPrefix(api.text, "<@U0INFRA1>\n") {
		t.Errorf("the selected group should have been mentioned:\n%s", api.text)
	}
	if strings.Contains(api.text, "infra 소관") {
		t.Errorf("mention_reason must never reach the posted message:\n%s", api.text)
	}
}
