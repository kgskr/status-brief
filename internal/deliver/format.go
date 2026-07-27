package deliver

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

var severityEmoji = map[string]string{
	"critical": "🔴",
	"warning":  "🟠",
	"info":     "🔵",
	"resolved": "🟢",
}

// maxMessageLen caps the final composed text. Slack rejects chat.postMessage
// payloads over 40,000 characters with msg_too_long; upstream also caps
// extraction at 16k runes, but this is the delivery-side guarantee.
const maxMessageLen = 39000

// truncationMarker is appended when the body had to be cut to fit maxMessageLen.
const truncationMarker = "… [truncated]"

// mentionsFor evaluates every rule against the original alert text and
// returns the union of matched users, de-duplicated, in rule order.
func mentionsFor(rules []Rule, text string) []string {
	seen := make(map[string]bool)
	var users []string
	for _, r := range rules {
		if !r.Pattern.MatchString(text) {
			continue
		}
		for _, u := range r.Users {
			if !seen[u] {
				seen[u] = true
				users = append(users, u)
			}
		}
	}
	return users
}

// escapeMrkdwn escapes Slack mrkdwn control characters in untrusted text so
// it cannot smuggle in a live <!channel>/<!here>/<@U...> mention or a
// <fake-url|label> link. Messages are posted with escaping disabled (so our
// own <@UID> mentions and <url|Source> link render), so any untrusted
// content embedded in that text - the LLM summary, or the verbatim original
// alert body on fallback - must be escaped first. & is escaped first so the
// &lt;/&gt; produced below are not themselves re-escaped.
func escapeMrkdwn(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// isValidSourceLink reports whether link is safe to interpolate raw into
// Slack's <url|label> mrkdwn link syntax (see the footer built in BuildText
// below). Link candidates come from monitor.ExtractBody, which harvests them
// from attacker-controlled attachment fields (TitleLink/FromURL) and rich-
// text URLs in the source alert - they are never trusted. Without this
// check, a value like "https://x.example.com/a|Source> <!channel" would
// close the <...|Source> tag early and smuggle in a live @channel mention.
//
// A link must parse as an absolute http(s) URL and must contain none of
// Slack's mrkdwn control characters (<, >, |) or whitespace/control bytes
// that could be used to break out of the intended tag.
func isValidSourceLink(link string) bool {
	if link == "" {
		return false
	}
	for _, r := range link {
		if r == '<' || r == '>' || r == '|' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

// BuildText renders the Slack message: mentions on top, severity emoji plus
// summary, then a source link. Mentions use <@UID> so users are notified.
//
// The summary (or, on fallback, the verbatim original alert body) is
// untrusted content and is escaped via escapeMrkdwn before being embedded.
// Mentions, severity emoji, headers, and the source link are our own
// constructed content and are left raw so they still render.
func BuildText(req Request, mentionUsers []string, sourceLink string) string {
	var head strings.Builder

	if len(mentionUsers) > 0 {
		for i, u := range mentionUsers {
			if i > 0 {
				head.WriteString(" ")
			}
			fmt.Fprintf(&head, "<@%s>", u)
		}
		head.WriteString("\n")
	}

	emoji, ok := severityEmoji[req.Severity]
	if !ok {
		emoji = severityEmoji["info"]
	}

	var body string
	if req.Fallback {
		head.WriteString(emoji + " ⚠️ *Summary failed — forwarding original message:*\n")
		escaped := escapeMrkdwn(strings.TrimSpace(req.Summary))
		var q strings.Builder
		for _, line := range strings.Split(escaped, "\n") {
			// The "> " quote prefix is our own formatting, added after
			// escaping, so it must never itself be escaped.
			q.WriteString("> " + line + "\n")
		}
		body = strings.TrimRight(q.String(), "\n")
	} else {
		head.WriteString(emoji + " ")
		body = escapeMrkdwn(strings.TrimSpace(req.Summary))
	}

	var footer string
	if sourceLink != "" {
		footer = fmt.Sprintf("\n\n🔗 <%s|Source>", sourceLink)
	}

	prefix := head.String()
	full := prefix + body + footer
	if runeLen(full) > maxMessageLen {
		full = truncateText(prefix, body, footer)
	}
	return strings.TrimRight(full, "\n")
}

// truncateText cuts body to fit maxMessageLen once prefix, footer, and the
// truncation marker are accounted for, keeping the header line, mentions,
// and trailing source link intact.
func truncateText(prefix, body, footer string) string {
	budget := maxMessageLen - runeLen(prefix) - runeLen(footer) - runeLen(truncationMarker)
	if budget < 0 {
		budget = 0
	}
	runes := []rune(body)
	if len(runes) > budget {
		runes = runes[:budget]
	}
	return prefix + string(runes) + truncationMarker + footer
}

func runeLen(s string) int {
	return len([]rune(s))
}
