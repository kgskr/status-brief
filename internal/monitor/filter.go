package monitor

// Config identifies the source channel and the bot's own identities so its
// posts are never re-processed (loop prevention, design D8).
type Config struct {
	SourceChannel string
	SelfUserID    string // bot user ID from auth.test (message "user" field)
	SelfBotID     string // bot ID from auth.test (message "bot_id" field)
}

// shouldProcess implements the subtype allowlist filter (design D8):
// process new top-level messages with no subtype (users and Slack apps such
// as Statuspage / Amazon Q Developer) or subtype bot_message (RSS apps,
// incoming webhooks). Everything else - other channels, own messages,
// thread replies, edit/delete/system subtypes - is ignored.
// It returns ok=true to process, otherwise a human-readable skip reason.
func shouldProcess(msg Message, cfg Config) (reason string, ok bool) {
	if msg.Type != "message" {
		return "not a message event", false
	}
	if msg.Channel != cfg.SourceChannel {
		return "not the source channel", false
	}
	switch msg.SubType {
	case "", "bot_message":
		// allowed
	default:
		return "subtype " + msg.SubType + " is not processed", false
	}
	if msg.Timestamp == "" {
		return "message has no timestamp", false
	}
	if msg.ThreadTimestamp != "" && msg.ThreadTimestamp != msg.Timestamp {
		return "thread reply", false
	}
	if cfg.SelfUserID != "" && msg.User == cfg.SelfUserID {
		return "own message (user id)", false
	}
	if cfg.SelfBotID != "" && msg.BotID == cfg.SelfBotID {
		return "own message (bot id)", false
	}
	return "", true
}
