package summarizer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/shared"

	"github.com/kgskr/status-brief/internal/config"
)

// openAIClient calls the OpenAI API with a strict json_schema response format
// so the response matches the same contract as the Anthropic path (design D2).
type openAIClient struct {
	client openai.Client
	model  string
	// groupKeys is the mention-group vocabulary the json_schema is built
	// from; empty means the mention fields are absent entirely (design D2).
	groupKeys []string
}

func newOpenAIClient(cfg *config.Config) *openAIClient {
	// The SDK's own retries are disabled: they would multiply with this
	// package's retry loop in summarizer.go (up to 3x), and combined with
	// uncapped Retry-After sleeps could exhaust the per-alert time budget.
	// summarizer.go's loop is the single retry policy.
	opts := []option.RequestOption{option.WithAPIKey(cfg.LLMAPIKey), option.WithMaxRetries(0)}
	if cfg.LLMBaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.LLMBaseURL))
	}
	return &openAIClient{
		client:    openai.NewClient(opts...),
		model:     cfg.LLMModel,
		groupKeys: cfg.MentionGroupKeys(),
	}
}

func (c *openAIClient) Complete(ctx context.Context, systemPrompt, userContent string) (Result, error) {
	resp, err := c.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model: shared.ChatModel(c.model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(systemPrompt),
			openai.UserMessage(userContent),
		},
		ResponseFormat: openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
				JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:        toolName,
					Strict:      openai.Bool(true),
					Description: openai.String("Structured summary of a service status notification."),
					Schema:      jsonSchema(c.groupKeys),
				},
			},
		},
	})
	if err != nil {
		return Result{}, fmt.Errorf("openai chat.completions.new: %w", err)
	}
	if len(resp.Choices) == 0 {
		return Result{}, errors.New("openai: response has no choices")
	}
	choice := resp.Choices[0]
	// A strict-mode refusal arrives with an empty Content and Refusal set
	// instead; read it first so this doesn't surface as a misleading
	// "unexpected end of JSON input" after wasting retries. The model will
	// refuse again on retry, so this is permanent: the caller's retry loop
	// should stop immediately and go straight to the fallback path.
	if choice.Message.Refusal != "" {
		return Result{}, &permanentError{err: fmt.Errorf("openai: model refused the request: %s", choice.Message.Refusal)}
	}
	if choice.FinishReason == "length" {
		return Result{}, fmt.Errorf("openai: response truncated (max tokens)")
	}
	content := choice.Message.Content
	var res Result
	if err := json.Unmarshal([]byte(content), &res); err != nil {
		return Result{}, fmt.Errorf("openai: parse structured response: %w", err)
	}
	return res, nil
}
