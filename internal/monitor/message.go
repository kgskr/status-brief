package monitor

import (
	"encoding/json"
	"fmt"

	"github.com/slack-go/slack"
)

// Message is the subset of a Slack message event the bot cares about.
type Message struct {
	Type            string
	SubType         string
	Channel         string
	User            string
	BotID           string
	Text            string
	Timestamp       string
	ThreadTimestamp string
	Attachments     []slack.Attachment
	Blocks          slack.Blocks
}

type messageHead struct {
	Type            string             `json:"type"`
	SubType         string             `json:"subtype"`
	Channel         string             `json:"channel"`
	User            string             `json:"user"`
	BotID           string             `json:"bot_id"`
	Text            string             `json:"text"`
	Timestamp       string             `json:"ts"`
	ThreadTimestamp string             `json:"thread_ts"`
	Attachments     []slack.Attachment `json:"attachments"`
}

type messageBlocks struct {
	Blocks slack.Blocks `json:"blocks"`
}

type eventEnvelope struct {
	Event json.RawMessage `json:"event"`
}

// parseMessageEvent extracts the inner "event" object from an Events API
// envelope payload. Blocks are parsed in a second pass so an exotic block
// type never causes the whole message to be dropped.
func parseMessageEvent(payload json.RawMessage) (Message, error) {
	var env eventEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return Message{}, fmt.Errorf("parse envelope: %w", err)
	}
	if len(env.Event) == 0 {
		return Message{}, fmt.Errorf("envelope has no event")
	}
	return parseMessage(env.Event)
}

func parseMessage(eventJSON []byte) (Message, error) {
	var head messageHead
	if err := json.Unmarshal(eventJSON, &head); err != nil {
		return Message{}, fmt.Errorf("parse message event: %w", err)
	}
	msg := Message{
		Type:            head.Type,
		SubType:         head.SubType,
		Channel:         head.Channel,
		User:            head.User,
		BotID:           head.BotID,
		Text:            head.Text,
		Timestamp:       head.Timestamp,
		ThreadTimestamp: head.ThreadTimestamp,
		Attachments:     head.Attachments,
	}
	var mb messageBlocks
	if err := json.Unmarshal(eventJSON, &mb); err == nil {
		msg.Blocks = mb.Blocks
	}
	return msg, nil
}
