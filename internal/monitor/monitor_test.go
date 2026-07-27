package monitor

import (
	"fmt"
	"strings"
	"testing"
)

var testCfg = Config{SourceChannel: "C0SRC", SelfUserID: "U0BOT", SelfBotID: "B0SELF"}

// ── filtering ───────────────────────────────────────────────────────────────

func TestShouldProcess(t *testing.T) {
	cases := []struct {
		name string
		msg  Message
		want bool
	}{
		{"rss bot_message", Message{Type: "message", SubType: "bot_message", Channel: "C0SRC", BotID: "B0RSS", Timestamp: "1.1"}, true},
		{"app message without subtype (Statuspage/Amazon Q)", Message{Type: "message", Channel: "C0SRC", User: "U0APP", BotID: "B0APP", Timestamp: "1.2"}, true},
		{"plain user message", Message{Type: "message", Channel: "C0SRC", User: "U0HUMAN", Timestamp: "1.3"}, true},
		{"thread parent (thread_ts == ts)", Message{Type: "message", Channel: "C0SRC", User: "U1", Timestamp: "1.4", ThreadTimestamp: "1.4"}, true},

		{"other channel", Message{Type: "message", Channel: "C0OTHER", User: "U1", Timestamp: "2.1"}, false},
		{"own message by user id", Message{Type: "message", Channel: "C0SRC", User: "U0BOT", Timestamp: "2.2"}, false},
		{"own message by bot id", Message{Type: "message", SubType: "bot_message", Channel: "C0SRC", BotID: "B0SELF", Timestamp: "2.3"}, false},
		{"thread reply", Message{Type: "message", Channel: "C0SRC", User: "U1", Timestamp: "2.4", ThreadTimestamp: "1.0"}, false},
		{"message_changed", Message{Type: "message", SubType: "message_changed", Channel: "C0SRC", Timestamp: "2.5"}, false},
		{"message_deleted", Message{Type: "message", SubType: "message_deleted", Channel: "C0SRC", Timestamp: "2.6"}, false},
		{"channel_join system message", Message{Type: "message", SubType: "channel_join", Channel: "C0SRC", User: "U1", Timestamp: "2.7"}, false},
		{"not a message event", Message{Type: "reaction_added", Channel: "C0SRC", Timestamp: "2.8"}, false},
		{"missing timestamp", Message{Type: "message", Channel: "C0SRC", User: "U1"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := shouldProcess(tc.msg, testCfg)
			if ok != tc.want {
				t.Errorf("shouldProcess = %v (reason %q), want %v", ok, reason, tc.want)
			}
		})
	}
}

// ── extraction: fixtures shaped like real notification apps ────────────────

const rssEnvelope = `{
  "event": {
    "type": "message",
    "subtype": "bot_message",
    "channel": "C0SRC",
    "bot_id": "B0RSS",
    "ts": "1700000000.000100",
    "text": "",
    "attachments": [{
      "title": "Elevated API error rates",
      "title_link": "https://www.githubstatus.com/incidents/abc123",
      "text": "We are investigating elevated error rates for the GitHub API.",
      "fallback": "Elevated API error rates"
    }]
  }
}`

func TestParseAndExtractRSSAttachment(t *testing.T) {
	msg, err := parseMessageEvent([]byte(rssEnvelope))
	if err != nil {
		t.Fatalf("parseMessageEvent: %v", err)
	}
	if reason, ok := shouldProcess(msg, testCfg); !ok {
		t.Fatalf("RSS message should be processed, got skip reason %q", reason)
	}

	body, links := ExtractBody(msg)
	for _, want := range []string{"Elevated API error rates", "investigating elevated error rates"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if len(links) == 0 || links[0] != "https://www.githubstatus.com/incidents/abc123" {
		t.Errorf("links = %v, want title_link first", links)
	}
}

const statuspageEnvelope = `{
  "event": {
    "type": "message",
    "channel": "C0SRC",
    "user": "U0SPAGE",
    "bot_id": "B0SPAGE",
    "ts": "1700000001.000200",
    "text": "Datadog status update",
    "attachments": [{
      "pretext": "Investigating - We are investigating increased error rates.",
      "fields": [
        {"title": "Status", "value": "Investigating", "short": true},
        {"title": "Affected components", "value": "API, Dashboards", "short": true}
      ]
    }]
  }
}`

func TestParseAndExtractStatuspageFields(t *testing.T) {
	msg, err := parseMessageEvent([]byte(statuspageEnvelope))
	if err != nil {
		t.Fatalf("parseMessageEvent: %v", err)
	}
	if reason, ok := shouldProcess(msg, testCfg); !ok {
		t.Fatalf("Statuspage app message should be processed, got skip reason %q", reason)
	}

	body, _ := ExtractBody(msg)
	for _, want := range []string{"Status: Investigating", "Affected components: API, Dashboards", "Investigating - We are investigating"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
}

const amazonQEnvelope = `{
  "event": {
    "type": "message",
    "channel": "C0SRC",
    "user": "U0AWSQ",
    "bot_id": "B0AWSQ",
    "ts": "1700000002.000300",
    "text": "",
    "blocks": [
      {"type": "header", "text": {"type": "plain_text", "text": "AWS Health Event"}},
      {"type": "section", "text": {"type": "mrkdwn", "text": "Increased API error rates and latencies for Amazon EC2. See <https://health.aws.amazon.com/health/status|AWS Health Dashboard>."}},
      {"type": "section", "fields": [
        {"type": "mrkdwn", "text": "*Service:* EC2"},
        {"type": "mrkdwn", "text": "*Region:* us-east-1"},
        {"type": "mrkdwn", "text": "*Status:* open"}
      ]},
      {"type": "context", "elements": [{"type": "mrkdwn", "text": "Event time: 2026-07-26 01:00 UTC"}]}
    ]
  }
}`

func TestParseAndExtractAmazonQBlocks(t *testing.T) {
	msg, err := parseMessageEvent([]byte(amazonQEnvelope))
	if err != nil {
		t.Fatalf("parseMessageEvent: %v", err)
	}
	if reason, ok := shouldProcess(msg, testCfg); !ok {
		t.Fatalf("Amazon Q message should be processed, got skip reason %q", reason)
	}

	body, links := ExtractBody(msg)
	for _, want := range []string{"AWS Health Event", "*Service:* EC2", "*Region:* us-east-1", "*Status:* open", "Event time"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	found := false
	for _, l := range links {
		if l == "https://health.aws.amazon.com/health/status" {
			found = true
		}
	}
	if !found {
		t.Errorf("links = %v, want mrkdwn link harvested", links)
	}
}

const userRichTextEnvelope = `{
  "event": {
    "type": "message",
    "channel": "C0SRC",
    "user": "U0HUMAN",
    "ts": "1700000003.000400",
    "text": "Cloudflare incident: https://www.cloudflarestatus.com/",
    "blocks": [
      {"type": "rich_text", "elements": [
        {"type": "rich_text_section", "elements": [
          {"type": "text", "text": "Cloudflare incident: "},
          {"type": "link", "url": "https://www.cloudflarestatus.com/"}
        ]}
      ]}
    ]
  }
}`

func TestParseAndExtractUserRichText(t *testing.T) {
	msg, err := parseMessageEvent([]byte(userRichTextEnvelope))
	if err != nil {
		t.Fatalf("parseMessageEvent: %v", err)
	}
	body, links := ExtractBody(msg)
	if !strings.Contains(body, "Cloudflare incident") {
		t.Errorf("body missing rich text content:\n%s", body)
	}
	found := false
	for _, l := range links {
		if l == "https://www.cloudflarestatus.com/" {
			found = true
		}
	}
	if !found {
		t.Errorf("links = %v, want rich text link", links)
	}
}

func TestExtractBodyEmpty(t *testing.T) {
	msg := Message{Type: "message", Channel: "C0SRC", Timestamp: "1.1"}
	if body, _ := ExtractBody(msg); body != "" {
		t.Errorf("body = %q, want empty", body)
	}
}

func TestExtractBodyAttachmentFallbackOnly(t *testing.T) {
	msg, err := parseMessage([]byte(`{
		"type": "message", "subtype": "bot_message", "channel": "C0SRC", "ts": "1.1",
		"attachments": [{"fallback": "only fallback text"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := ExtractBody(msg)
	if body != "only fallback text" {
		t.Errorf("body = %q, want attachment fallback", body)
	}
}

// ── dedup ───────────────────────────────────────────────────────────────────

func TestDedupSeen(t *testing.T) {
	d := newDedup(4)
	if d.Seen("C1|1.0") {
		t.Error("first sighting should not be seen")
	}
	if !d.Seen("C1|1.0") {
		t.Error("second sighting should be seen")
	}
	if d.Seen("C1|2.0") {
		t.Error("different key should not be seen")
	}
}

func TestDedupEviction(t *testing.T) {
	d := newDedup(3)
	for i := 0; i < 4; i++ { // fills capacity and evicts the first key
		d.Seen(fmt.Sprintf("k%d", i))
	}
	if d.Seen("k0") {
		t.Error("k0 should have been evicted and count as new")
	}
	if !d.Seen("k3") {
		t.Error("k3 should still be tracked")
	}
	if len(d.seen) > 3 {
		t.Errorf("seen set grew beyond capacity: %d", len(d.seen))
	}
}
