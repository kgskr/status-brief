package monitor

import (
	"strings"
	"testing"
)

// TestExtractBodyCapsOversizedBody verifies the maxBodyChars cap: a body far
// beyond the limit is truncated and carries the truncation marker.
func TestExtractBodyCapsOversizedBody(t *testing.T) {
	// One rune per repeat, well beyond maxBodyChars.
	huge := strings.Repeat("a", maxBodyChars+5000)
	msg := Message{Type: "message", Channel: "C0SRC", Timestamp: "1.1", Text: huge}

	body, _ := ExtractBody(msg)

	if !strings.HasSuffix(body, truncationMarker) {
		t.Fatalf("expected body to end with truncation marker, got suffix: %q", body[max(0, len(body)-40):])
	}
	wantLen := maxBodyChars + len([]rune(truncationMarker))
	if got := len([]rune(body)); got != wantLen {
		t.Errorf("body rune length = %d, want %d", got, wantLen)
	}
}

// TestExtractBodyKeepsLinksFromTruncatedTail verifies that link harvesting
// runs on the full, untruncated content: a mrkdwn link placed only near the
// very end of an oversized message must still be extracted even though the
// returned body text is capped and no longer contains it.
func TestExtractBodyKeepsLinksFromTruncatedTail(t *testing.T) {
	padding := strings.Repeat("x", maxBodyChars+5000)
	tailLink := "https://status.example.com/incidents/999"
	text := padding + " <" + tailLink + "|Incident 999>"
	msg := Message{Type: "message", Channel: "C0SRC", Timestamp: "1.1", Text: text}

	body, links := ExtractBody(msg)

	if !strings.HasSuffix(body, truncationMarker) {
		t.Fatalf("expected truncated body, got suffix: %q", body[max(0, len(body)-40):])
	}
	if strings.Contains(body, tailLink) {
		t.Errorf("returned body unexpectedly still contains the tail link text (should be truncated away)")
	}
	found := false
	for _, l := range links {
		if l == tailLink {
			found = true
		}
	}
	if !found {
		t.Errorf("links = %v, want tail link %q harvested from full content", links, tailLink)
	}
}

// TestExtractBodySmallInputUntouched verifies inputs under the cap are
// returned unchanged, with no truncation marker appended.
func TestExtractBodySmallInputUntouched(t *testing.T) {
	msg := Message{Type: "message", Channel: "C0SRC", Timestamp: "1.1", Text: "short alert body"}

	body, _ := ExtractBody(msg)

	if body != "short alert body" {
		t.Errorf("body = %q, want unchanged short input", body)
	}
	if strings.Contains(body, truncationMarker) {
		t.Errorf("small input should not be truncated, got: %q", body)
	}
}
