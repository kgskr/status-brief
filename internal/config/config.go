// Package config loads and validates all runtime configuration from
// environment variables (bot-configuration spec).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

// LLMProvider selects which SDK is used for summarization calls.
type LLMProvider string

const (
	ProviderAnthropic LLMProvider = "anthropic"
	ProviderOpenAI    LLMProvider = "openai"
)

// Defaults for optional settings.
const (
	DefaultSummaryLanguage = "Korean"
	DefaultAnthropicModel  = "claude-sonnet-5"
	DefaultOpenAIModel     = "gpt-5-mini"
)

// mentionUserIDPattern matches the shape of a Slack user or workspace-user
// ID (e.g. "U0INFRA1", "W012ABC"). It catches mistakes like an accidental
// leading "@" in MENTION_RULES, which would otherwise pass startup and
// later render as dead text (e.g. "<@@U0INFRA1>") instead of a mention.
var mentionUserIDPattern = regexp.MustCompile(`^[UW][A-Z0-9]{2,}$`)

// mentionGroupKeyPattern keeps group keys to a simple shape. Keys are handed
// to the LLM verbatim - they become the schema enum of selectable groups and
// are listed in the system prompt - so anything exotic (whitespace, quotes,
// mixed case) would only make the model's vocabulary harder to hit exactly.
var mentionGroupKeyPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// MentionRule tags users when Pattern matches the original alert text.
type MentionRule struct {
	Pattern *regexp.Regexp
	Users   []string
	Raw     string // original pattern string, for logging
}

type mentionRuleWire struct {
	Pattern string   `json:"pattern"`
	Users   []string `json:"users"`
}

// MentionGroup is an operator-defined ownership group that the LLM may select
// for an alert. The model only ever sees the group key and Description; the
// key -> Users resolution is always done by the bot, so a hallucinated or
// injected user ID can never reach a mention.
type MentionGroup struct {
	Users       []string
	Description string
}

type mentionGroupWire struct {
	Users       []string `json:"users"`
	Description string   `json:"description"`
}

// MentionGroupsMode decides what happens with the groups the LLM selects.
type MentionGroupsMode string

const (
	// MentionGroupsModeLogOnly records every selection but mentions nobody.
	// It is the default: rolling out group mentions means tuning the group
	// descriptions against real traffic first, and a wrong ping cannot be
	// taken back (design D5).
	MentionGroupsModeLogOnly MentionGroupsMode = "log-only"
	// MentionGroupsModeLive turns selected groups into real mentions.
	MentionGroupsModeLive MentionGroupsMode = "live"
)

// Config holds every runtime setting. All values come from environment
// variables; see .env.example for the full list.
type Config struct {
	SlackBotToken string
	SlackAppToken string
	SourceChannel string
	TargetChannel string

	LLMProvider LLMProvider
	LLMAPIKey   string
	LLMModel    string
	LLMBaseURL  string

	SummaryLanguage   string
	ExtraSystemPrompt string
	MentionRules      []MentionRule

	// MentionGroups is the single source for every consumer of the group
	// feature: the schema enum, the system prompt, the summarizer's policy
	// filter, and the delivery-side key -> users resolution (design D2).
	// It is nil when MENTION_GROUPS is unset, which disables the feature end
	// to end.
	MentionGroups     map[string]MentionGroup
	MentionGroupsMode MentionGroupsMode
	// mentionGroupsModeExplicit records whether MENTION_GROUPS_MODE was set
	// by the operator. LogStartup warns about a mode configured without any
	// groups, and that warning must not fire for the (very common) case of
	// touching neither variable, where the mode is merely the default.
	mentionGroupsModeExplicit bool
}

// Load reads configuration via rawGetenv (usually os.Getenv). Every value is
// trimmed of leading/trailing whitespace before use: a trailing newline in a
// Kubernetes-secret-mounted env var (a classic `echo VALUE | base64`
// mistake) would otherwise pass the "not empty" check below but fail every
// downstream exact-string comparison (e.g. against Slack channel IDs),
// silently dropping all traffic. Load returns an error naming every
// missing/invalid variable so the process can fail fast.
func Load(rawGetenv func(string) string) (*Config, error) {
	getenv := func(key string) string {
		return strings.TrimSpace(rawGetenv(key))
	}

	cfg := &Config{
		SlackBotToken: getenv("SLACK_BOT_TOKEN"),
		SlackAppToken: getenv("SLACK_APP_TOKEN"),
		SourceChannel: getenv("SOURCE_CHANNEL_ID"),
		TargetChannel: getenv("TARGET_CHANNEL_ID"),
	}

	var missing []string
	for _, v := range []struct{ name, value string }{
		{"SLACK_BOT_TOKEN", cfg.SlackBotToken},
		{"SLACK_APP_TOKEN", cfg.SlackAppToken},
		{"SOURCE_CHANNEL_ID", cfg.SourceChannel},
		{"TARGET_CHANNEL_ID", cfg.TargetChannel},
	} {
		if v.value == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	if err := loadLLM(cfg, getenv); err != nil {
		return nil, err
	}

	cfg.SummaryLanguage = getenv("SUMMARY_LANGUAGE")
	if cfg.SummaryLanguage == "" {
		cfg.SummaryLanguage = DefaultSummaryLanguage
	}

	prompt, err := loadSystemPrompt(getenv)
	if err != nil {
		return nil, err
	}
	cfg.ExtraSystemPrompt = prompt

	rules, err := parseMentionRules(getenv("MENTION_RULES"))
	if err != nil {
		return nil, err
	}
	cfg.MentionRules = rules

	groups, err := parseMentionGroups(getenv("MENTION_GROUPS"))
	if err != nil {
		return nil, err
	}
	cfg.MentionGroups = groups

	mode, modeSet, err := parseMentionGroupsMode(getenv("MENTION_GROUPS_MODE"))
	if err != nil {
		return nil, err
	}
	cfg.MentionGroupsMode = mode
	cfg.mentionGroupsModeExplicit = modeSet

	return cfg, nil
}

func loadLLM(cfg *Config, getenv func(string) string) error {
	provider := strings.ToLower(getenv("LLM_PROVIDER"))
	if provider == "" {
		provider = string(ProviderAnthropic)
	}
	switch LLMProvider(provider) {
	case ProviderAnthropic, ProviderOpenAI:
		cfg.LLMProvider = LLMProvider(provider)
	default:
		return fmt.Errorf("invalid LLM_PROVIDER %q: allowed values are %q, %q", provider, ProviderAnthropic, ProviderOpenAI)
	}

	conventional := "ANTHROPIC_API_KEY"
	if cfg.LLMProvider == ProviderOpenAI {
		conventional = "OPENAI_API_KEY"
	}
	cfg.LLMAPIKey = getenv("LLM_API_KEY")
	if cfg.LLMAPIKey == "" {
		cfg.LLMAPIKey = getenv(conventional)
	}
	if cfg.LLMAPIKey == "" {
		return fmt.Errorf("missing LLM API key: set LLM_API_KEY or %s", conventional)
	}

	cfg.LLMModel = getenv("LLM_MODEL")
	if cfg.LLMModel == "" {
		if cfg.LLMProvider == ProviderOpenAI {
			cfg.LLMModel = DefaultOpenAIModel
		} else {
			cfg.LLMModel = DefaultAnthropicModel
		}
	}

	cfg.LLMBaseURL = getenv("LLM_BASE_URL")
	return nil
}

func loadSystemPrompt(getenv func(string) string) (string, error) {
	if path := getenv("SYSTEM_PROMPT_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("cannot read SYSTEM_PROMPT_FILE %q: %w", path, err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	return getenv("SYSTEM_PROMPT"), nil
}

func parseMentionRules(raw string) ([]MentionRule, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var wire []mentionRuleWire
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, fmt.Errorf("MENTION_RULES is not valid JSON (expected [{\"pattern\":..,\"users\":[..]}]): %w", err)
	}
	var errs []error
	rules := make([]MentionRule, 0, len(wire))
	for i, w := range wire {
		if strings.TrimSpace(w.Pattern) == "" {
			errs = append(errs, fmt.Errorf("MENTION_RULES[%d]: pattern is empty", i))
			continue
		}
		re, err := regexp.Compile(w.Pattern)
		if err != nil {
			errs = append(errs, fmt.Errorf("MENTION_RULES[%d]: invalid regexp %q: %w", i, w.Pattern, err))
			continue
		}
		if len(w.Users) == 0 {
			errs = append(errs, fmt.Errorf("MENTION_RULES[%d] (pattern %q): users is empty", i, w.Pattern))
			continue
		}
		invalidUser := false
		for _, u := range w.Users {
			if !mentionUserIDPattern.MatchString(u) {
				errs = append(errs, fmt.Errorf("MENTION_RULES[%d] (pattern %q): invalid user id %q: must match %s", i, w.Pattern, u, mentionUserIDPattern))
				invalidUser = true
			}
		}
		if invalidUser {
			continue
		}
		rules = append(rules, MentionRule{Pattern: re, Users: w.Users, Raw: w.Pattern})
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return rules, nil
}

// parseMentionGroups reads the MENTION_GROUPS JSON object
// ({"key": {"users": [...], "description": "..."}}). Like parseMentionRules
// it collects every problem before failing so one restart surfaces all of
// them, naming the offending group key and value.
func parseMentionGroups(raw string) (map[string]MentionGroup, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var wire map[string]mentionGroupWire
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, fmt.Errorf("MENTION_GROUPS is not valid JSON (expected {\"key\":{\"users\":[..],\"description\":\"..\"}}): %w", err)
	}
	var errs []error
	groups := make(map[string]MentionGroup, len(wire))
	// Sorted iteration only so the aggregated error message is stable across
	// runs; map order would otherwise shuffle the reported problems.
	for _, key := range slices.Sorted(maps.Keys(wire)) {
		w := wire[key]
		ok := true
		if !mentionGroupKeyPattern.MatchString(key) {
			errs = append(errs, fmt.Errorf("MENTION_GROUPS[%q]: invalid group key: must match %s", key, mentionGroupKeyPattern))
			ok = false
		}
		if strings.TrimSpace(w.Description) == "" {
			errs = append(errs, fmt.Errorf("MENTION_GROUPS[%q]: description is empty: it is the only basis the LLM has for selecting this group", key))
			ok = false
		}
		if len(w.Users) == 0 {
			errs = append(errs, fmt.Errorf("MENTION_GROUPS[%q]: users is empty", key))
			ok = false
		}
		for _, u := range w.Users {
			if !mentionUserIDPattern.MatchString(u) {
				errs = append(errs, fmt.Errorf("MENTION_GROUPS[%q]: invalid user id %q: must match %s", key, u, mentionUserIDPattern))
				ok = false
			}
		}
		if !ok {
			continue
		}
		groups[key] = MentionGroup{Users: w.Users, Description: strings.TrimSpace(w.Description)}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if len(groups) == 0 {
		// An empty object ("{}") means the same thing as an unset variable:
		// no group vocabulary, feature off.
		return nil, nil
	}
	return groups, nil
}

// parseMentionGroupsMode reads MENTION_GROUPS_MODE, defaulting to log-only
// (design D5). The second return value reports whether the operator set the
// variable at all; see Config.mentionGroupsModeExplicit.
func parseMentionGroupsMode(raw string) (MentionGroupsMode, bool, error) {
	if raw == "" {
		return MentionGroupsModeLogOnly, false, nil
	}
	mode := MentionGroupsMode(strings.ToLower(raw))
	switch mode {
	case MentionGroupsModeLogOnly, MentionGroupsModeLive:
		return mode, true, nil
	default:
		return "", false, fmt.Errorf("invalid MENTION_GROUPS_MODE %q: allowed values are %q, %q",
			raw, MentionGroupsModeLogOnly, MentionGroupsModeLive)
	}
}

// MentionGroupKeys returns the configured group keys in a stable order. The
// order reaches the LLM (schema enum, prompt listing) and the startup log, so
// it must never depend on map iteration order.
func (c *Config) MentionGroupKeys() []string {
	return slices.Sorted(maps.Keys(c.MentionGroups))
}

// LogStartup writes a redacted summary of the loaded configuration.
// Secret values (tokens, API keys) are never included.
func (c *Config) LogStartup(logger *slog.Logger) {
	patterns := make([]string, 0, len(c.MentionRules))
	for _, r := range c.MentionRules {
		patterns = append(patterns, r.Raw)
	}
	logger.Info("configuration loaded",
		"source_channel", c.SourceChannel,
		"target_channel", c.TargetChannel,
		"llm_provider", string(c.LLMProvider),
		"llm_model", c.LLMModel,
		"llm_base_url", valueOrDefault(c.LLMBaseURL, "(sdk default)"),
		"summary_language", c.SummaryLanguage,
		"slack_bot_token", maskSecret(c.SlackBotToken),
		"slack_app_token", maskSecret(c.SlackAppToken),
		"llm_api_key", maskSecret(c.LLMAPIKey),
		"extra_system_prompt_chars", len(c.ExtraSystemPrompt),
		"mention_rules", strings.Join(patterns, " | "),
		// Group keys and the mode are operator vocabulary, not secrets.
		"mention_groups", strings.Join(c.MentionGroupKeys(), " | "),
		"mention_groups_mode", string(c.MentionGroupsMode),
	)
	if c.SourceChannel == c.TargetChannel {
		logger.Warn("SOURCE_CHANNEL_ID and TARGET_CHANNEL_ID are the same channel; the bot ignores its own messages, but this setup is not recommended")
	}
	if len(c.MentionGroups) == 0 && c.mentionGroupsModeExplicit {
		logger.Warn("MENTION_GROUPS_MODE is set but MENTION_GROUPS is empty; the mode has no effect until groups are configured",
			"mention_groups_mode", string(c.MentionGroupsMode))
	}
}

func maskSecret(s string) string {
	if s == "" {
		return "(unset)"
	}
	return "(set)"
}

func valueOrDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
