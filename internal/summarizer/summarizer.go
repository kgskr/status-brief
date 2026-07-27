// Package summarizer turns raw status notifications into structured,
// translated summaries via an LLM (alert-summarization spec).
package summarizer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/kgskr/status-brief/internal/config"
)

// Severity classifies an alert for display purposes.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityWarning  Severity = "warning"
	SeverityInfo     Severity = "info"
	SeverityResolved Severity = "resolved"
)

// Result is the structured contract every LLM provider must return.
type Result struct {
	Skip bool `json:"skip"`
	// SkipReason states which operator instruction triggered the skip when
	// Skip is true, and is "" when Skip is false.
	SkipReason string   `json:"skip_reason"`
	Summary    string   `json:"summary"`
	Severity   Severity `json:"severity"`
	// MentionGroups holds the operator-defined group keys the model considers
	// responsible for this alert. The fields below only exist in the schema
	// when MENTION_GROUPS is configured; without groups the Summarizer forces
	// both back to their zero value whatever the model returns.
	MentionGroups []string `json:"mention_groups"`
	// MentionReason is the model's rationale for the selection. It is
	// untrusted LLM text and is for logs only - it must never be posted.
	MentionReason string `json:"mention_reason"`
	// Fallback is set by Summarizer when the LLM failed after all retries and
	// Summary carries the original alert text instead of a real summary.
	Fallback bool `json:"-"`
}

func (r Result) validate() error {
	switch r.Severity {
	case SeverityCritical, SeverityWarning, SeverityInfo, SeverityResolved:
	default:
		return fmt.Errorf("invalid severity %q", r.Severity)
	}
	if !r.Skip && strings.TrimSpace(r.Summary) == "" {
		return errors.New("summary is empty for a non-skipped alert")
	}
	return nil
}

// toolName is the structured-output schema name used by both providers.
const toolName = "report_summary"

// maxMentionGroups caps how many groups one alert may select. OpenAI's strict
// json_schema mode rejects minItems/maxItems/uniqueItems, so this ceiling
// (and every other array constraint) has to live in code, never in the shared
// schema below (design D1).
const maxMentionGroups = 3

// schemaProperties builds the structured-output properties shared by both
// providers. groupKeys is the operator's mention-group vocabulary: when it is
// empty the mention fields are left out of the schema entirely, so a
// deployment without MENTION_GROUPS sends exactly the schema it always did
// (design D2).
func schemaProperties(groupKeys []string) map[string]any {
	props := baseSchemaProperties()
	if len(groupKeys) == 0 {
		return props
	}
	// The enum is the actual defense against hallucinated or injected group
	// names: the model cannot emit a value outside the operator's vocabulary
	// (design D1). Slack user IDs never appear here.
	props["mention_groups"] = map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "string", "enum": groupKeys},
		"description": fmt.Sprintf("Keys of the operator-defined groups responsible for this notification, at most %d. Use [] (empty array) whenever no group clearly owns it.", maxMentionGroups),
	}
	props["mention_reason"] = map[string]any{
		"type":        "string",
		"description": "One short sentence on why those groups were selected, or why none was.",
	}
	return props
}

func baseSchemaProperties() map[string]any {
	return map[string]any{
		"skip": map[string]any{
			"type":        "boolean",
			"description": "true ONLY when the operator instructions say this notification must be ignored. When uncertain, use false.",
		},
		"skip_reason": map[string]any{
			"type":        "string",
			"description": "When skip is true, state which operator instruction triggered the skip. When skip is false, set this to \"\" (empty string).",
		},
		"summary": map[string]any{
			"type":        "string",
			"description": "Concise summary of the notification, written in the target language given in the system prompt.",
		},
		"severity": map[string]any{
			"type": "string",
			"enum": []string{"critical", "warning", "info", "resolved"},
		},
	}
}

// requiredFields lists the properties every provider's structured-output
// schema must mark as required. OpenAI's strict json_schema mode requires
// every property to be listed here (a field can still hold "" or false;
// "required" only means it must be present in the response), so this must
// stay in lockstep with schemaProperties for the same groupKeys.
func requiredFields(groupKeys []string) []string {
	fields := []string{"skip", "skip_reason", "summary", "severity"}
	if len(groupKeys) > 0 {
		fields = append(fields, "mention_groups", "mention_reason")
	}
	return fields
}

func jsonSchema(groupKeys []string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           schemaProperties(groupKeys),
		"required":             requiredFields(groupKeys),
		"additionalProperties": false,
	}
}

// Client performs a single structured LLM call. Implementations exist for
// Anthropic and OpenAI; tests substitute fakes.
type Client interface {
	Complete(ctx context.Context, systemPrompt, userContent string) (Result, error)
}

// permanentError marks a Client error as non-retryable: further attempts
// cannot succeed (e.g. a strict-mode content refusal will refuse again).
// When Summarize's retry loop detects one via errors.As, it stops retrying
// immediately and goes straight to the fallback path.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// NewClient builds the provider implementation selected by LLM_PROVIDER.
// The mention-group vocabulary travels with the client because the schema is
// assembled inside each provider implementation; the Client interface itself
// stays unchanged (design D2).
func NewClient(cfg *config.Config) (Client, error) {
	switch cfg.LLMProvider {
	case config.ProviderAnthropic:
		return newAnthropicClient(cfg), nil
	case config.ProviderOpenAI:
		return newOpenAIClient(cfg), nil
	default:
		return nil, fmt.Errorf("unsupported LLM provider %q", cfg.LLMProvider)
	}
}

// Summarizer wraps a Client with prompt building, validation, retry with
// exponential backoff, and an original-text fallback so alerts are never lost.
type Summarizer struct {
	client       Client
	systemPrompt string
	// hasOperatorInstructions records whether the operator configured extra
	// instructions; skip decisions are only ever grounded in those
	// instructions (design/spec), so a skip=true from the model is forced
	// back to false when there is nothing for it to be grounded in. This
	// also blocks prompt-injection from alert content suppressing alerts on
	// its own authority.
	hasOperatorInstructions bool
	// knownGroupKeys is the operator's mention-group vocabulary. Empty means
	// the feature is off and every group field the model returns is forced
	// back to zero; non-empty means unknown keys are filtered out and the
	// selection is capped (design D2, same "trust the model only where the
	// configuration grounds it" idea as hasOperatorInstructions).
	knownGroupKeys map[string]bool
	logger         *slog.Logger
	maxAttempts    int
	sleep          func(context.Context, time.Duration) error
}

// New builds a Summarizer for the given target language, operator
// instructions (extraPrompt may be empty), and mention groups (groups may be
// empty, which disables the feature).
func New(client Client, language, extraPrompt string, groups map[string]config.MentionGroup, logger *slog.Logger) *Summarizer {
	known := make(map[string]bool, len(groups))
	for key := range groups {
		known[key] = true
	}
	return &Summarizer{
		client:                  client,
		systemPrompt:            BuildSystemPrompt(language, extraPrompt, groups),
		hasOperatorInstructions: strings.TrimSpace(extraPrompt) != "",
		knownGroupKeys:          known,
		logger:                  logger,
		maxAttempts:             3,
		sleep:                   sleepCtx,
	}
}

// sortedGroupKeys returns the group keys in a stable order; anything reaching
// the model (schema enum, prompt listing) must not depend on map iteration.
func sortedGroupKeys(groups map[string]config.MentionGroup) []string {
	return slices.Sorted(maps.Keys(groups))
}

// Summarize never returns an error: after maxAttempts failures (or on the
// first permanent error) it returns a fallback Result carrying the original
// text (Fallback=true) so the caller can still deliver the alert.
func (s *Summarizer) Summarize(ctx context.Context, alertText string) Result {
	backoff := time.Second
	for attempt := 1; attempt <= s.maxAttempts; attempt++ {
		res, completeErr := s.client.Complete(ctx, s.systemPrompt, alertText)
		err := completeErr
		if err == nil {
			// Apply the skip policy before validating: forcing Skip back to
			// false can turn an (until now valid) empty summary into an
			// invalid result, and that must be caught by validate() below
			// rather than returned as-is.
			res = s.enforceSkipPolicy(res)
			res = s.enforceMentionGroupPolicy(res)
			if err = res.validate(); err == nil {
				s.logMentionGroupSelection(res)
				return res
			}
		}
		s.logger.Warn("LLM summarization attempt failed",
			"attempt", attempt, "max_attempts", s.maxAttempts, "error", err)

		var permErr *permanentError
		if errors.As(completeErr, &permErr) {
			s.logger.Error("LLM summarization failed with a permanent error; not retrying", "error", completeErr)
			break
		}
		if attempt == s.maxAttempts {
			break
		}
		if s.sleep(ctx, backoff) != nil {
			break // context cancelled while backing off
		}
		backoff *= 2
	}
	s.logger.Error("LLM summarization failed; delivering original text as fallback")
	return Result{
		Skip:     false,
		Summary:  alertText,
		Severity: SeverityWarning,
		Fallback: true,
	}
}

// enforceSkipPolicy forces Skip back to false when no operator instructions
// were configured, since skip decisions must be grounded in operator
// instructions only. See Summarizer.hasOperatorInstructions.
func (s *Summarizer) enforceSkipPolicy(res Result) Result {
	if res.Skip && !s.hasOperatorInstructions {
		s.logger.Warn("model requested skip with no operator instructions configured; forcing skip=false",
			"skip_reason", res.SkipReason)
		res.Skip = false
		res.SkipReason = ""
	}
	return res
}

// enforceMentionGroupPolicy keeps the model's group selection inside what the
// operator actually configured. With no groups configured the selection and
// its reason are cleared together (there is no vocabulary for either to be
// grounded in); otherwise unknown keys are dropped - the schema enum should
// already make them impossible, this is the belt-and-suspenders half - and
// the selection is capped at maxMentionGroups, which OpenAI's strict mode
// forbids expressing in the schema. Runs before validate(), like
// enforceSkipPolicy.
func (s *Summarizer) enforceMentionGroupPolicy(res Result) Result {
	if len(s.knownGroupKeys) == 0 {
		if len(res.MentionGroups) > 0 || res.MentionReason != "" {
			s.logger.Warn("model returned mention groups with none configured; clearing",
				"mention_groups", res.MentionGroups, "mention_reason", res.MentionReason)
		}
		res.MentionGroups = nil
		res.MentionReason = ""
		return res
	}

	kept := make([]string, 0, len(res.MentionGroups))
	for _, key := range res.MentionGroups {
		if !s.knownGroupKeys[key] {
			s.logger.Warn("model selected an unknown mention group; ignoring it", "mention_group", key)
			continue
		}
		kept = append(kept, key)
	}
	if len(kept) > maxMentionGroups {
		s.logger.Warn("model selected more mention groups than allowed; keeping the first ones",
			"selected", kept, "max", maxMentionGroups)
		kept = kept[:maxMentionGroups]
	}
	if len(kept) == 0 {
		kept = nil
	}
	res.MentionGroups = kept
	return res
}

// logMentionGroupSelection records what the model picked for every result
// while groups are configured - including skipped alerts, and independently
// of whether delivery later succeeds. Logging this only in the delivery layer
// would punch holes in exactly the data the log-only tuning period exists to
// collect (design D3).
func (s *Summarizer) logMentionGroupSelection(res Result) {
	if len(s.knownGroupKeys) == 0 {
		return
	}
	s.logger.Info("llm mention group selection",
		"mention_groups", res.MentionGroups,
		"mention_reason", res.MentionReason,
		"severity", string(res.Severity),
		"skip", res.Skip)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
