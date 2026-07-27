package deliver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/slack-go/slack"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func rule(pattern string, users ...string) Rule {
	return Rule{Pattern: regexp.MustCompile(pattern), Users: users}
}

// ── mentions ────────────────────────────────────────────────────────────────

func TestMentionsForMatch(t *testing.T) {
	rules := []Rule{rule("(?i)aws", "U1"), rule("(?i)github", "U2")}
	got := mentionsFor(rules, "AWS us-east-1 outage in progress")
	if len(got) != 1 || got[0] != "U1" {
		t.Errorf("mentions = %v, want [U1]", got)
	}
}

func TestMentionsForNoMatch(t *testing.T) {
	rules := []Rule{rule("(?i)aws", "U1")}
	if got := mentionsFor(rules, "Cloudflare incident resolved"); len(got) != 0 {
		t.Errorf("mentions = %v, want none", got)
	}
}

func TestMentionsForMultipleRulesDeduped(t *testing.T) {
	rules := []Rule{
		rule("(?i)aws", "U1", "U2"),
		rule("(?i)ec2", "U2", "U3"),
	}
	got := mentionsFor(rules, "AWS EC2 elevated error rates")
	want := []string{"U1", "U2", "U3"}
	if len(got) != len(want) {
		t.Fatalf("mentions = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("mentions = %v, want %v", got, want)
			break
		}
	}
}

// ── formatting ──────────────────────────────────────────────────────────────

func TestBuildTextFull(t *testing.T) {
	text := BuildText(Request{Summary: "EC2 장애 발생", Severity: "critical"},
		[]string{"U1", "U2"}, "https://status.aws.amazon.com/incident")

	if !strings.HasPrefix(text, "<@U1> <@U2>\n") {
		t.Errorf("mentions should lead the message:\n%s", text)
	}
	if !strings.Contains(text, "🔴 EC2 장애 발생") {
		t.Errorf("missing severity emoji + summary:\n%s", text)
	}
	if !strings.Contains(text, "<https://status.aws.amazon.com/incident|Source>") {
		t.Errorf("missing source link:\n%s", text)
	}
}

func TestBuildTextNoMentionsNoLink(t *testing.T) {
	text := BuildText(Request{Summary: "정상 복구", Severity: "resolved"}, nil, "")
	if strings.Contains(text, "<@") || strings.Contains(text, "|Source>") {
		t.Errorf("unexpected mention/link:\n%s", text)
	}
	if !strings.HasPrefix(text, "🟢 ") {
		t.Errorf("resolved should use 🟢:\n%s", text)
	}
}

func TestBuildTextUnknownSeverityFallsBackToInfo(t *testing.T) {
	text := BuildText(Request{Summary: "s", Severity: "weird"}, nil, "")
	if !strings.HasPrefix(text, "🔵 ") {
		t.Errorf("unknown severity should render as info:\n%s", text)
	}
}

func TestBuildTextFallback(t *testing.T) {
	text := BuildText(Request{Summary: "line1\nline2", Severity: "warning", Fallback: true}, nil, "")
	if !strings.Contains(text, "Summary failed") {
		t.Errorf("fallback notice missing:\n%s", text)
	}
	if !strings.Contains(text, "> line1\n> line2") {
		t.Errorf("original text should be quoted:\n%s", text)
	}
}

// ── escaping (untrusted content must not fire Slack control sequences) ─────

func TestBuildTextFallbackBodyIsEscaped(t *testing.T) {
	text := BuildText(Request{
		Summary:  "everyone see this <!channel> outage now",
		Severity: "critical",
		Fallback: true,
	}, nil, "")

	if strings.Contains(text, "<!channel>") {
		t.Errorf("raw <!channel> from the original alert body must not reach Slack:\n%s", text)
	}
	if !strings.Contains(text, "&lt;!channel&gt;") {
		t.Errorf("fallback body should be escaped:\n%s", text)
	}
	if !strings.Contains(text, "> everyone see this &lt;!channel&gt; outage now") {
		t.Errorf("quote prefix should wrap the escaped line:\n%s", text)
	}
}

func TestBuildTextSummaryMentionIsEscaped(t *testing.T) {
	text := BuildText(Request{
		Summary:  "reported by <@U123> in the source channel",
		Severity: "info",
	}, []string{"U9"}, "https://example.com/incident")

	if strings.Contains(text, "<@U123>") {
		t.Errorf("raw mention embedded in the LLM summary must not reach Slack:\n%s", text)
	}
	if !strings.Contains(text, "&lt;@U123&gt;") {
		t.Errorf("summary mention should be escaped:\n%s", text)
	}
	// Our own constructed mention and source link must stay raw so Slack
	// still renders/notifies them.
	if !strings.HasPrefix(text, "<@U9>\n") {
		t.Errorf("our own mention must stay raw:\n%s", text)
	}
	if !strings.Contains(text, "<https://example.com/incident|Source>") {
		t.Errorf("source link must stay raw:\n%s", text)
	}
}

func TestBuildTextEscapesAmpersandBeforeAngleBrackets(t *testing.T) {
	text := BuildText(Request{Summary: "A & B < C > D", Severity: "info"}, nil, "")
	if !strings.Contains(text, "A &amp; B &lt; C &gt; D") {
		t.Errorf("escaping order wrong (& must be escaped first), got:\n%s", text)
	}
}

// ── source link validation (control-sequence injection) ────────────────────

func TestIsValidSourceLink(t *testing.T) {
	cases := []struct {
		name string
		link string
		want bool
	}{
		{"valid https", "https://status.aws.amazon.com/incident", true},
		{"valid http", "http://status.example.com/incident", true},
		{"repro: pipe closes tag and injects mention", "https://x.example.com/a|Source> <!channel", false},
		{"contains angle bracket", "https://example.com/<script>", false},
		{"contains pipe only", "https://example.com/a|b", false},
		{"contains whitespace", "https://example.com/a b", false},
		{"contains newline", "https://example.com/a\nb", false},
		{"contains control byte", "https://example.com/a\x00b", false},
		{"non-http scheme", "javascript:alert(1)", false},
		{"missing scheme", "example.com/incident", false},
		{"ftp scheme", "ftp://example.com/incident", false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidSourceLink(tc.link); got != tc.want {
				t.Errorf("isValidSourceLink(%q) = %v, want %v", tc.link, got, tc.want)
			}
		})
	}
}

func TestSourceLinkFallsBackToPermalinkWhenExtractedLinkInvalid(t *testing.T) {
	api := &fakeSlack{permalink: "https://ws.slack.com/archives/C0SRC/p123"}
	d, _ := newTestDeliverer(api, nil)

	req := Request{
		Links:         []string{"https://x.example.com/a|Source> <!channel"},
		SourceChannel: "C0SRC",
		SourceTS:      "123.456",
	}
	if link := d.sourceLink(context.Background(), req); link != api.permalink {
		t.Errorf("sourceLink = %q, want permalink fallback since the extracted link is invalid", link)
	}
}

// TestSendRejectsInjectedExtractedLink reproduces the reported exploit end
// to end through Send: an attacker-controlled extracted link containing
// "|Source> <!channel" must never reach the posted message text, and the
// permalink fallback must be used instead.
func TestSendRejectsInjectedExtractedLink(t *testing.T) {
	api := &fakeSlack{permalink: "https://ws.slack.com/archives/C0SRC/p123"}
	d, _ := newTestDeliverer(api, nil)

	req := Request{
		Summary:       "s",
		Severity:      "info",
		Links:         []string{"https://x.example.com/a|Source> <!channel"},
		SourceChannel: "C0SRC",
		SourceTS:      "123.456",
	}
	if err := d.Send(context.Background(), req); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if strings.Contains(api.text, "<!channel") {
		t.Errorf("injected control sequence reached the posted message:\n%s", api.text)
	}
	if !strings.Contains(api.text, "<"+api.permalink+"|Source>") {
		t.Errorf("permalink fallback did not kick in, got:\n%s", api.text)
	}
}

// ── message-size cap ────────────────────────────────────────────────────────

func TestBuildTextTruncatesOversizedBody(t *testing.T) {
	longSummary := strings.Repeat("x", 50000)
	text := BuildText(Request{Summary: longSummary, Severity: "critical"},
		[]string{"U1"}, "https://example.com/incident")

	if got := len([]rune(text)); got > maxMessageLen {
		t.Errorf("text length = %d runes, want <= %d", got, maxMessageLen)
	}
	if !strings.HasPrefix(text, "<@U1>\n🔴 ") {
		t.Errorf("header/mentions must survive truncation, got prefix %.50q", text)
	}
	if !strings.HasSuffix(text, "<https://example.com/incident|Source>") {
		t.Errorf("source link must survive truncation, got suffix %.50q", text[len(text)-50:])
	}
	if !strings.Contains(text, truncationMarker) {
		t.Errorf("truncation marker missing")
	}
}

// ── posting / retry ─────────────────────────────────────────────────────────

type fakeSlack struct {
	errs      []error // error per attempt; nil = success
	calls     int
	channel   string
	text      string // composed message text from the most recent PostMessageContext call
	permalink string
}

func (f *fakeSlack) PostMessageContext(_ context.Context, channelID string, opts ...slack.MsgOption) (string, string, error) {
	f.channel = channelID
	if _, values, err := slack.UnsafeApplyMsgOptions("", channelID, "", opts...); err == nil {
		f.text = values.Get("text")
	}
	i := f.calls
	f.calls++
	if i < len(f.errs) {
		return "", "", f.errs[i]
	}
	return channelID, "123.456", nil
}

func (f *fakeSlack) GetPermalinkContext(context.Context, *slack.PermalinkParameters) (string, error) {
	if f.permalink == "" {
		return "", errors.New("no permalink")
	}
	return f.permalink, nil
}

func newTestDeliverer(api SlackAPI, rules []Rule) (*Deliverer, *[]time.Duration) {
	return newTestDelivererOpts(api, Options{Rules: rules}, discardLogger())
}

func newTestDelivererOpts(api SlackAPI, opts Options, logger *slog.Logger) (*Deliverer, *[]time.Duration) {
	d := New(api, "C0DST", opts, logger)
	waits := &[]time.Duration{}
	d.sleep = func(_ context.Context, w time.Duration) error {
		*waits = append(*waits, w)
		return nil
	}
	return d, waits
}

func TestSendSuccess(t *testing.T) {
	api := &fakeSlack{}
	d, _ := newTestDeliverer(api, nil)
	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if api.calls != 1 || api.channel != "C0DST" {
		t.Errorf("calls=%d channel=%s", api.calls, api.channel)
	}
}

func TestSendRateLimitHonorsRetryAfter(t *testing.T) {
	api := &fakeSlack{errs: []error{&slack.RateLimitedError{RetryAfter: 7 * time.Second}, nil}}
	d, waits := newTestDeliverer(api, nil)

	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if api.calls != 2 {
		t.Errorf("calls = %d, want 2", api.calls)
	}
	if len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Errorf("waits = %v, want [7s] from Retry-After", *waits)
	}
}

func TestSendTransientErrorBackoff(t *testing.T) {
	api := &fakeSlack{errs: []error{errors.New("boom"), errors.New("boom"), nil}}
	d, waits := newTestDeliverer(api, nil)

	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if api.calls != 3 {
		t.Errorf("calls = %d, want 3", api.calls)
	}
	if len(*waits) != 2 || (*waits)[0] != time.Second || (*waits)[1] != 2*time.Second {
		t.Errorf("waits = %v, want exponential [1s 2s]", *waits)
	}
}

func TestSendFinalFailureReturnsError(t *testing.T) {
	boom := errors.New("permanent")
	api := &fakeSlack{errs: []error{boom, boom, boom}}
	d, _ := newTestDeliverer(api, nil)

	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); !errors.Is(err, boom) {
		t.Fatalf("Send error = %v, want the underlying error", err)
	}
	if api.calls != 3 {
		t.Errorf("calls = %d, want 3 (max attempts)", api.calls)
	}
}

func TestSendMsgTooLongFailsFast(t *testing.T) {
	api := &fakeSlack{errs: []error{slack.SlackErrorResponse{Err: "msg_too_long"}}}
	d, waits := newTestDeliverer(api, nil)

	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err == nil {
		t.Fatal("Send: want error, got nil")
	}
	if api.calls != 1 {
		t.Errorf("calls = %d, want 1 (deterministic error must not be retried)", api.calls)
	}
	if len(*waits) != 0 {
		t.Errorf("waits = %v, want none", *waits)
	}
}

func TestSendOtherDeterministicSlackErrorsFailFast(t *testing.T) {
	codes := []string{
		"invalid_auth", "account_inactive", "token_revoked",
		"channel_not_found", "not_in_channel", "is_archived", "restricted_action",
	}
	for _, code := range codes {
		t.Run(code, func(t *testing.T) {
			api := &fakeSlack{errs: []error{slack.SlackErrorResponse{Err: code}}}
			d, _ := newTestDeliverer(api, nil)
			if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err == nil {
				t.Fatal("Send: want error, got nil")
			}
			if api.calls != 1 {
				t.Errorf("calls = %d, want 1", api.calls)
			}
		})
	}
}

func TestSendUnknownSlackAPIErrorStillRetries(t *testing.T) {
	api := &fakeSlack{errs: []error{
		slack.SlackErrorResponse{Err: "internal_error"},
		slack.SlackErrorResponse{Err: "internal_error"},
		nil,
	}}
	d, waits := newTestDeliverer(api, nil)

	if err := d.Send(context.Background(), Request{Summary: "s", Severity: "info"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if api.calls != 3 {
		t.Errorf("calls = %d, want 3 (non-deterministic Slack error should retry)", api.calls)
	}
	if len(*waits) != 2 {
		t.Errorf("waits = %v, want 2 backoff waits", *waits)
	}
}

// ── llm mention groups ──────────────────────────────────────────────────────

func testGroupMap() map[string][]string {
	return map[string][]string{
		"infra":   {"U0INFRA1"},
		"backend": {"U0DEV1", "U0DEV2"},
	}
}

// sendWithGroups posts one request through a Deliverer configured with the
// standard test groups and returns the posted text plus the captured log.
func sendWithGroups(t *testing.T, mode Mode, rules []Rule, req Request) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	api := &fakeSlack{}
	d, _ := newTestDelivererOpts(api,
		Options{Rules: rules, MentionGroups: testGroupMap(), MentionGroupsMode: mode},
		slog.New(slog.NewTextHandler(&buf, nil)))
	if err := d.Send(context.Background(), req); err != nil {
		t.Fatalf("Send: %v", err)
	}
	return api.text, buf.String()
}

func TestGroupMentionsAppliedInLiveMode(t *testing.T) {
	text, logs := sendWithGroups(t, ModeLive, nil, Request{
		Summary:       "GCP 네트워크 장애",
		Severity:      "critical",
		MatchText:     "GCP networking incident",
		MentionGroups: []string{"infra"},
		MentionReason: "GCP 네트워크는 infra 소관",
	})

	if !strings.HasPrefix(text, "<@U0INFRA1>\n") {
		t.Errorf("group mention should lead the message:\n%s", text)
	}
	for _, want := range []string{"llm mention groups applied", "infra", "U0INFRA1", "GCP 네트워크는 infra 소관"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %q:\n%s", want, logs)
		}
	}
}

// The rule match is the guaranteed floor: the group selection may only add
// users after it, and never duplicates one it already mentioned.
func TestGroupMentionsUnionKeepsRuleUsersFirst(t *testing.T) {
	text, _ := sendWithGroups(t, ModeLive, []Rule{rule("(?i)api", "U0DEV1")}, Request{
		Summary:       "API 오류율 상승",
		Severity:      "warning",
		MatchText:     "API error rates elevated",
		MentionGroups: []string{"backend", "infra"},
	})

	head, _, _ := strings.Cut(text, "\n")
	want := "<@U0DEV1> <@U0DEV2> <@U0INFRA1>"
	if head != want {
		t.Errorf("mention line = %q, want %q (rule users first, group users appended, deduped)", head, want)
	}
	if strings.Count(text, "<@U0DEV1>") != 1 {
		t.Errorf("U0DEV1 must be mentioned exactly once:\n%s", text)
	}
}

func TestGroupMentionsSeverityGate(t *testing.T) {
	cases := []struct {
		severity string
		want     bool
	}{
		{"critical", true},
		{"warning", true},
		{"info", false},
		{"resolved", false},
	}
	for _, tc := range cases {
		t.Run(tc.severity, func(t *testing.T) {
			text, logs := sendWithGroups(t, ModeLive, nil, Request{
				Summary:       "s",
				Severity:      tc.severity,
				MentionGroups: []string{"infra"},
				MentionReason: "reason",
			})

			mentioned := strings.Contains(text, "<@U0INFRA1>")
			if mentioned != tc.want {
				t.Errorf("severity %s: mentioned = %v, want %v\n%s", tc.severity, mentioned, tc.want, text)
			}
			if tc.want {
				return
			}
			if !strings.Contains(logs, "not applied") || !strings.Contains(logs, "severity gate") {
				t.Errorf("a blocked selection must say so in the log:\n%s", logs)
			}
		})
	}
}

// Rule mentions are unaffected by the severity gate; only the LLM's addition
// is gated.
func TestSeverityGateDoesNotAffectRuleMentions(t *testing.T) {
	text, _ := sendWithGroups(t, ModeLive, []Rule{rule("(?i)aws", "U0RULE1")}, Request{
		Summary:       "정기 점검 공지",
		Severity:      "info",
		MatchText:     "AWS scheduled maintenance",
		MentionGroups: []string{"infra"},
	})

	if !strings.HasPrefix(text, "<@U0RULE1>\n") {
		t.Errorf("rule mention must survive the group severity gate:\n%s", text)
	}
	if strings.Contains(text, "<@U0INFRA1>") {
		t.Errorf("group mention must be gated out at info severity:\n%s", text)
	}
}

func TestLogOnlyModeRecordsButNeverMentions(t *testing.T) {
	text, logs := sendWithGroups(t, ModeLogOnly, nil, Request{
		Summary:       "GCP 네트워크 장애",
		Severity:      "critical",
		MentionGroups: []string{"infra"},
		MentionReason: "GCP 네트워크는 infra 소관",
	})

	if strings.Contains(text, "<@") {
		t.Errorf("log-only mode must not mention anyone:\n%s", text)
	}
	for _, want := range []string{"log-only", "infra", "U0INFRA1", "GCP 네트워크는 infra 소관", "would_be_blocked=false"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log-only log missing %q:\n%s", want, logs)
		}
	}
}

// During tuning, whether the gate would have stopped a selection is itself
// evaluation data, so log-only records gated selections too - flagged.
func TestLogOnlyModeFlagsSelectionsTheGateWouldBlock(t *testing.T) {
	_, logs := sendWithGroups(t, ModeLogOnly, nil, Request{
		Summary:       "정기 점검 공지",
		Severity:      "info",
		MentionGroups: []string{"infra"},
	})

	if !strings.Contains(logs, "would_be_blocked=true") || !strings.Contains(logs, "severity gate") {
		t.Errorf("log-only should record that the gate would have blocked this selection:\n%s", logs)
	}
}

func TestLogOnlyIsTheDefaultMode(t *testing.T) {
	api := &fakeSlack{}
	// Options without a mode: the safe default must apply.
	d, _ := newTestDelivererOpts(api, Options{MentionGroups: testGroupMap()}, discardLogger())
	if err := d.Send(context.Background(), Request{
		Summary: "s", Severity: "critical", MentionGroups: []string{"infra"},
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if strings.Contains(api.text, "<@") {
		t.Errorf("an unset mode must behave as log-only:\n%s", api.text)
	}
}

// Fallback delivery is a bot-composed forward of the original text, not an
// LLM judgement: it must never carry group mentions even if a selection
// somehow reaches it. Rule mentions still apply.
func TestFallbackBlocksGroupMentions(t *testing.T) {
	text, logs := sendWithGroups(t, ModeLive, []Rule{rule("(?i)aws", "U0RULE1")}, Request{
		Summary:       "raw alert text",
		Severity:      "critical",
		Fallback:      true,
		MatchText:     "AWS outage",
		MentionGroups: []string{"infra"},
	})

	if strings.Contains(text, "<@U0INFRA1>") {
		t.Errorf("fallback results must not carry group mentions:\n%s", text)
	}
	if !strings.HasPrefix(text, "<@U0RULE1>\n") {
		t.Errorf("rule mentions still apply on fallback:\n%s", text)
	}
	if !strings.Contains(logs, "fallback result") {
		t.Errorf("the block reason should be logged:\n%s", logs)
	}
}

// MentionReason is untrusted LLM prose. It is log material only and must
// never be handed to BuildText.
func TestMentionReasonNeverReachesThePostedMessage(t *testing.T) {
	reason := "MENTION-REASON-CANARY <!channel>"
	text, logs := sendWithGroups(t, ModeLive, nil, Request{
		Summary:       "GCP 네트워크 장애",
		Severity:      "critical",
		MentionGroups: []string{"infra"},
		MentionReason: reason,
	})

	if strings.Contains(text, "MENTION-REASON-CANARY") {
		t.Errorf("mention_reason leaked into the posted message:\n%s", text)
	}
	if !strings.Contains(logs, "MENTION-REASON-CANARY") {
		t.Errorf("mention_reason should still be logged:\n%s", logs)
	}
}

func TestBuildTextIgnoresMentionReason(t *testing.T) {
	text := BuildText(Request{
		Summary:       "요약",
		Severity:      "critical",
		MentionGroups: []string{"infra"},
		MentionReason: "MENTION-REASON-CANARY",
	}, []string{"U1"}, "")

	if strings.Contains(text, "MENTION-REASON-CANARY") || strings.Contains(text, "infra") {
		t.Errorf("BuildText must render neither the reason nor the group keys:\n%s", text)
	}
}

// Belt and suspenders: the summarizer already filters unknown keys, so one
// reaching delivery means the layers disagree - drop it, don't guess.
func TestUnknownGroupKeyIsIgnored(t *testing.T) {
	text, logs := sendWithGroups(t, ModeLive, nil, Request{
		Summary:       "s",
		Severity:      "critical",
		MentionGroups: []string{"sre", "infra"},
	})

	if !strings.HasPrefix(text, "<@U0INFRA1>\n") {
		t.Errorf("known group should still resolve:\n%s", text)
	}
	if !strings.Contains(logs, "unknown mention group") {
		t.Errorf("an unknown group key should be logged:\n%s", logs)
	}
}

func TestNoGroupsConfiguredIgnoresSelection(t *testing.T) {
	var buf bytes.Buffer
	api := &fakeSlack{}
	d, _ := newTestDelivererOpts(api, Options{Rules: []Rule{rule("(?i)aws", "U0RULE1")}},
		slog.New(slog.NewTextHandler(&buf, nil)))

	if err := d.Send(context.Background(), Request{
		Summary:       "s",
		Severity:      "critical",
		MatchText:     "AWS outage",
		MentionGroups: []string{"infra"},
		MentionReason: "should be ignored entirely",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if !strings.HasPrefix(api.text, "<@U0RULE1>\n") || strings.Contains(api.text, "U0INFRA1") {
		t.Errorf("without configured groups only rule mentions apply:\n%s", api.text)
	}
	if strings.Contains(buf.String(), "mention group") {
		t.Errorf("no group logging expected when the feature is off:\n%s", buf.String())
	}
}

// Regression pin for the opt-out path: with no groups configured, a request
// that carries a group selection must produce exactly the same bytes as one
// that never heard of the feature.
func TestDeliveryWithoutGroupsIsByteIdentical(t *testing.T) {
	rules := []Rule{rule("(?i)aws", "U0RULE1")}
	base := Request{
		Summary:   "AWS EC2 장애 발생",
		Severity:  "critical",
		MatchText: "AWS EC2 outage",
		Links:     []string{"https://status.aws.amazon.com/incident"},
	}
	withSelection := base
	withSelection.MentionGroups = []string{"infra", "backend"}
	withSelection.MentionReason = "인프라와 백엔드 모두 영향"

	send := func(req Request) string {
		api := &fakeSlack{}
		d, _ := newTestDeliverer(api, rules)
		if err := d.Send(context.Background(), req); err != nil {
			t.Fatalf("Send: %v", err)
		}
		return api.text
	}

	got, want := send(withSelection), send(base)
	if got != want {
		t.Errorf("a group selection changed the message on the unconfigured path:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.HasPrefix(want, "<@U0RULE1>\n") || strings.Contains(want, "U0INFRA1") {
		t.Errorf("only rule users may be mentioned without configured groups:\n%s", want)
	}
}

func TestSendUsesPermalinkWhenNoLinks(t *testing.T) {
	api := &fakeSlack{permalink: "https://ws.slack.com/archives/C0SRC/p123"}
	d, _ := newTestDeliverer(api, nil)

	req := Request{Summary: "s", Severity: "info", SourceChannel: "C0SRC", SourceTS: "123.456"}
	link := d.sourceLink(context.Background(), req)
	if link != api.permalink {
		t.Errorf("sourceLink = %q, want permalink", link)
	}

	req.Links = []string{"https://example.com/incident"}
	if link := d.sourceLink(context.Background(), req); link != "https://example.com/incident" {
		t.Errorf("sourceLink = %q, want extracted link to win", link)
	}
}
