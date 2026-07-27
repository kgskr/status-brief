package monitor

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/slack-go/slack"
)

var mrkdwnLinkRe = regexp.MustCompile(`<(https?://[^|>]+)(?:\|[^>]*)?>`)

// maxBodyChars bounds the extracted body handed to the summarizer/LLM.
// Some notification apps (long incident timelines, verbose stack traces)
// can produce unbounded text; without a cap this risks excessive token
// usage/cost and oversized downstream Slack posts.
const maxBodyChars = 16000

const truncationMarker = "… [truncated]"

// ExtractBody flattens everything notification apps put into a message -
// text, attachments (RSS apps, Statuspage) and blocks (Amazon Q Developer,
// user posts) - into one text body plus candidate source links.
func ExtractBody(msg Message) (string, []string) {
	var lines []string
	var links []string
	seenLine := make(map[string]bool)
	seenLink := make(map[string]bool)

	addLine := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seenLine[s] {
			seenLine[s] = true
			lines = append(lines, s)
		}
	}
	addLink := func(u string) {
		u = strings.TrimSpace(u)
		if u != "" && !seenLink[u] {
			seenLink[u] = true
			links = append(links, u)
		}
	}

	addLine(msg.Text)

	for _, att := range msg.Attachments {
		before := len(lines)
		addLine(att.Pretext)
		addLine(att.Title)
		addLink(att.TitleLink)
		addLine(att.Text)
		for _, f := range att.Fields {
			addLine(joinField(f.Title, f.Value))
		}
		addLink(att.FromURL)
		if len(lines) == before {
			// Attachment carried no structured text; keep its fallback.
			addLine(att.Fallback)
		}
	}

	for _, block := range msg.Blocks.BlockSet {
		switch b := block.(type) {
		case *slack.HeaderBlock:
			if b.Text != nil {
				addLine(b.Text.Text)
			}
		case *slack.SectionBlock:
			if b.Text != nil {
				addLine(b.Text.Text)
			}
			for _, f := range b.Fields {
				if f != nil {
					addLine(f.Text)
				}
			}
		case *slack.ContextBlock:
			for _, el := range b.ContextElements.Elements {
				if t, ok := el.(*slack.TextBlockObject); ok {
					addLine(t.Text)
				}
			}
		case *slack.RichTextBlock:
			text, rtLinks := flattenRichText(b.Elements)
			addLine(text)
			for _, u := range rtLinks {
				addLink(u)
			}
		}
	}

	body := strings.Join(lines, "\n")

	// Harvest mrkdwn-style <url|label> links embedded in any collected text.
	// This must run on the full, untruncated body so links near the end of
	// long messages are never lost to the cap applied below.
	for _, m := range mrkdwnLinkRe.FindAllStringSubmatch(body, -1) {
		addLink(m[1])
	}

	return truncateBody(body), links
}

// truncateBody caps body at maxBodyChars runes, appending truncationMarker
// when it had to cut content. Link harvesting must already be complete by
// the time this runs (see ExtractBody) - only the returned text is capped.
func truncateBody(body string) string {
	if utf8.RuneCountInString(body) <= maxBodyChars {
		return body
	}
	runes := []rune(body)
	return string(runes[:maxBodyChars]) + truncationMarker
}

func joinField(title, value string) string {
	title = strings.TrimSpace(title)
	value = strings.TrimSpace(value)
	switch {
	case title == "":
		return value
	case value == "":
		return title
	default:
		return title + ": " + value
	}
}

// flattenRichText walks rich_text elements (sections, lists, quotes) and
// concatenates their text content.
func flattenRichText(elements []slack.RichTextElement) (string, []string) {
	var sb strings.Builder
	var links []string
	var walk func(els []slack.RichTextElement)
	walk = func(els []slack.RichTextElement) {
		for _, el := range els {
			switch e := el.(type) {
			case *slack.RichTextSection:
				for _, se := range e.Elements {
					switch t := se.(type) {
					case *slack.RichTextSectionTextElement:
						sb.WriteString(t.Text)
					case *slack.RichTextSectionLinkElement:
						if t.Text != "" {
							sb.WriteString(t.Text)
						} else {
							sb.WriteString(t.URL)
						}
						links = append(links, t.URL)
					}
				}
				sb.WriteString("\n")
			case *slack.RichTextList:
				walk(e.Elements)
			case *slack.RichTextQuote:
				for _, se := range e.Elements {
					if t, ok := se.(*slack.RichTextSectionTextElement); ok {
						sb.WriteString(t.Text)
					}
				}
				sb.WriteString("\n")
			}
		}
	}
	walk(elements)
	return strings.TrimSpace(sb.String()), links
}
