// internal/ask/ask.go

// Package ask gets structured answers from Claude.
package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

var (
	// ErrNoAccess means there is no valid sign-in or API key.
	ErrNoAccess = errors.New("no access to Claude")
	// ErrRefused means Claude did not want to answer.
	ErrRefused = errors.New("Claude refused the request") //nolint:staticcheck // Claude is a name
	// ErrTooLong means the answer did not fit, so the question must be smaller.
	ErrTooLong = errors.New("the answer of Claude is too long")
)

const maxTokens = 16000

// Request is one question. Schema describes the JSON answer.
type Request struct {
	System, Prompt string
	Schema         map[string]any
}

// Asker answers a request by filling out.
type Asker interface {
	Ask(ctx context.Context, r Request, out any) error
}

// Client asks the Claude API. It holds two services instead of the whole SDK client,
// which would add 15 MB of unused services to the program.
type Client struct {
	messages anthropic.MessageService
	models   anthropic.ModelService
	model    string
	key      []option.RequestOption
}

// New returns a client. Without a key, the SDK looks for a sign-in or its environment variables.
func New(apiKey, model string) *Client {
	options := anthropic.DefaultClientOptions()
	c := &Client{messages: anthropic.NewMessageService(options...), models: anthropic.NewModelService(options...), model: model}
	if apiKey != "" {
		// Only an option of the request itself replaces what the environment has.
		c.key = []option.RequestOption{option.WithAPIKey(apiKey)}
	}
	return c
}

// Ask sends one question. The SDK repeats a request that failed for a short time.
func (c *Client) Ask(ctx context.Context, r Request, out any) error {
	answer, err := c.messages.New(ctx, anthropic.MessageNewParams{
		Model: c.model, MaxTokens: maxTokens,
		System: []anthropic.TextBlockParam{{Text: r.System}},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow,
			Format: anthropic.JSONOutputFormatParam{Schema: r.Schema},
		},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(r.Prompt))},
	}, c.key...)
	if err != nil {
		return explain(ctx, err)
	}
	switch answer.StopReason {
	case anthropic.StopReasonEndTurn:
	case anthropic.StopReasonRefusal:
		return ErrRefused
	case anthropic.StopReasonMaxTokens, anthropic.StopReasonModelContextWindowExceeded:
		return ErrTooLong
	default:
		return fmt.Errorf("ask Claude: stopped with %q", answer.StopReason)
	}
	var text strings.Builder
	for _, block := range answer.Content {
		if part, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(part.Text)
		}
	}
	if err := json.Unmarshal([]byte(text.String()), out); err != nil {
		return fmt.Errorf("read the answer of Claude: %w", err)
	}
	return nil
}

// Check asks for the configured model, which costs nothing.
func (c *Client) Check(ctx context.Context) error {
	if _, err := c.models.Get(ctx, c.model, anthropic.ModelGetParams{}, c.key...); err != nil {
		return explain(ctx, err)
	}
	return nil
}

func explain(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var failed *anthropic.Error
	var denied bool
	if errors.As(err, &failed) {
		denied = failed.StatusCode == http.StatusUnauthorized || failed.StatusCode == http.StatusForbidden
	} else {
		// The SDK has no public type for a missing or expired sign-in, but its text
		// names the credentials or the command that renews them.
		denied = strings.Contains(err.Error(), "credentials") || strings.Contains(err.Error(), "ant auth login")
	}
	if denied {
		return fmt.Errorf("%w: %w", ErrNoAccess, err)
	}
	return fmt.Errorf("ask Claude: %w", err)
}

// Object is the schema of an object that always has all its fields.
func Object(fields map[string]any) map[string]any {
	return map[string]any{
		"type": "object", "properties": fields,
		"required": slices.Sorted(maps.Keys(fields)), "additionalProperties": false,
	}
}

// List is the schema of a list.
func List(item map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": item}
}

// Type is the schema of a plain value, such as "string" or "integer".
func Type(name string) map[string]any { return map[string]any{"type": name} }

// About adds an explanation to a schema, which Claude reads with the question.
func About(text string, schema map[string]any) map[string]any {
	schema["description"] = text
	return schema
}
