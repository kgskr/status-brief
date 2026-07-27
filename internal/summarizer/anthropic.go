package summarizer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/kgskr/status-brief/internal/config"
)

// anthropicClient calls the Claude API and forces the report_summary tool so
// the response is schema-shaped (design D2).
type anthropicClient struct {
	client anthropic.Client
	model  string
	// groupKeys is the mention-group vocabulary the tool schema is built
	// from; empty means the mention fields are absent entirely (design D2).
	groupKeys []string
}

func newAnthropicClient(cfg *config.Config) *anthropicClient {
	// The SDK's own retries are disabled: they would multiply with this
	// package's retry loop in summarizer.go (up to 3x), and combined with
	// uncapped Retry-After sleeps could exhaust the per-alert time budget.
	// summarizer.go's loop is the single retry policy.
	opts := []option.RequestOption{option.WithAPIKey(cfg.LLMAPIKey), option.WithMaxRetries(0)}
	if cfg.LLMBaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.LLMBaseURL))
	}
	return &anthropicClient{
		client:    anthropic.NewClient(opts...),
		model:     cfg.LLMModel,
		groupKeys: cfg.MentionGroupKeys(),
	}
}

func (c *anthropicClient) Complete(ctx context.Context, systemPrompt, userContent string) (Result, error) {
	msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: 1024,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(userContent)),
		},
		Tools: []anthropic.ToolUnionParam{{
			OfTool: &anthropic.ToolParam{
				Name:        toolName,
				Description: anthropic.String("Report the structured summary of a service status notification."),
				InputSchema: anthropic.ToolInputSchemaParam{
					Properties: schemaProperties(c.groupKeys),
					Required:   requiredFields(c.groupKeys),
				},
			},
		}},
		ToolChoice: anthropic.ToolChoiceParamOfTool(toolName),
	})
	if err != nil {
		return Result{}, fmt.Errorf("anthropic messages.new: %w", err)
	}
	if msg.StopReason == anthropic.StopReasonMaxTokens {
		// A truncated tool-input JSON would otherwise surface as a confusing
		// "unexpected end of JSON input" parse error below.
		return Result{}, fmt.Errorf("anthropic: response truncated (max tokens)")
	}
	// A refusal yields no tool_use block, so without this check it would
	// otherwise fall through to the generic "no report_summary tool_use
	// block" error below and burn all of the caller's retries. The model
	// will refuse again on retry, so this mirrors openai.go's Refusal
	// handling: wrap it as permanent so the retry loop stops immediately and
	// goes straight to the fallback path.
	if msg.StopReason == anthropic.StopReasonRefusal {
		detail := msg.StopDetails.Explanation
		if detail == "" {
			detail = string(msg.StopDetails.Category)
		}
		return Result{}, &permanentError{err: fmt.Errorf("anthropic: model refused the request: %s", detail)}
	}
	for _, block := range msg.Content {
		if block.Type == "tool_use" && block.Name == toolName {
			var res Result
			if err := json.Unmarshal(block.Input, &res); err != nil {
				return Result{}, fmt.Errorf("anthropic: parse %s tool input: %w", toolName, err)
			}
			return res, nil
		}
	}
	return Result{}, fmt.Errorf("anthropic: response contains no %s tool_use block", toolName)
}
