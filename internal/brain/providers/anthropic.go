package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	// anthropicPrefix is the config model prefix handled by this provider.
	anthropicPrefix = "anthropic"
	// submitTool is the tool through which Anthropic models return the
	// structured result (the model fills the tool's input schema).
	submitTool = "submit_result"
	// maxOutputTokens bounds one response. 16000 is the non-streaming default
	// that stays within SDK HTTP timeouts and leaves room for a full StoryBatch.
	maxOutputTokens = 16000
)

// AnthropicOptions configures NewAnthropic.
type AnthropicOptions struct {
	APIKey     string       // required; read it from ANTHROPIC_API_KEY, never from config files
	BaseURL    string       // empty = api.anthropic.com
	HTTPClient *http.Client // injectable for tests; nil = SDK default
}

// Anthropic calls the Claude Messages API using tool use for structured output.
type Anthropic struct {
	client anthropic.Client
}

// NewAnthropic builds the provider.
func NewAnthropic(o AnthropicOptions) (*Anthropic, error) {
	if o.APIKey == "" {
		return nil, errors.New("anthropic: API key is empty (set ANTHROPIC_API_KEY)")
	}
	// The Runner owns retries (validate -> fix -> repeat), so the SDK must not
	// silently re-send and double-bill requests.
	opts := []option.RequestOption{option.WithAPIKey(o.APIKey), option.WithMaxRetries(0)}
	if o.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(o.BaseURL))
	}
	if o.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(o.HTTPClient))
	}
	return &Anthropic{client: anthropic.NewClient(opts...)}, nil
}

// SupportsTools is true: Claude models support tool use.
func (*Anthropic) SupportsTools(string) bool { return true }

// Complete implements Provider.
func (a *Anthropic) Complete(ctx context.Context, req Request) (Response, error) {
	model, ok := strings.CutPrefix(req.Model, anthropicPrefix+"/")
	if !ok {
		return Response{}, fmt.Errorf("anthropic: model %q does not start with %q", req.Model, anthropicPrefix+"/")
	}
	tools, err := anthropicTools(req)
	if err != nil {
		return Response{}, err
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: maxOutputTokens,
		Messages:  anthropicMessages(req.Messages),
		Tools:     tools,
		// Current models reject forced tool_choice; auto plus the skill's
		// instructions and a text fallback in the response parser suffice.
		ToolChoice: anthropic.ToolChoiceUnionParam{OfAuto: &anthropic.ToolChoiceAutoParam{}},
	}
	if req.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.System}}
	}
	msg, err := a.client.Messages.New(ctx, params)
	if err != nil {
		return Response{}, fmt.Errorf("anthropic: %w", err)
	}
	return anthropicResponse(msg)
}

func anthropicTools(req Request) ([]anthropic.ToolUnionParam, error) {
	var tools []anthropic.ToolUnionParam
	add := func(name, desc string, schema map[string]any) {
		in := anthropic.ToolInputSchemaParam{Properties: schema["properties"], ExtraFields: map[string]any{}}
		for k, v := range schema {
			if k == "required" {
				in.Required = toStrings(v)
			} else if k != "properties" && k != "type" {
				in.ExtraFields[k] = v
			}
		}
		t := anthropic.ToolParam{Name: name, InputSchema: in}
		if desc != "" {
			t.Description = anthropic.String(desc)
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &t})
	}
	if req.Schema != nil {
		m, err := schemaMap(req.Schema)
		if err != nil {
			return nil, fmt.Errorf("anthropic: encoding output schema: %w", err)
		}
		add(submitTool, "", m)
	}
	for _, t := range req.Tools {
		m, err := schemaMap(t.Schema)
		if err != nil {
			return nil, fmt.Errorf("anthropic: encoding schema of tool %s: %w", t.Name, err)
		}
		add(t.Name, t.Description, m)
	}
	return tools, nil
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

func anthropicMessages(msgs []Message) []anthropic.MessageParam {
	var out []anthropic.MessageParam
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role == RoleTool {
			// Tool results answering one assistant turn share one user message.
			var blocks []anthropic.ContentBlockParamUnion
			for ; i < len(msgs) && msgs[i].Role == RoleTool; i++ {
				blocks = append(blocks, anthropic.NewToolResultBlock(msgs[i].ToolCallID, msgs[i].Content, false))
			}
			i--
			out = append(out, anthropic.NewUserMessage(blocks...))
			continue
		}
		var blocks []anthropic.ContentBlockParamUnion
		if m.Content != "" {
			blocks = append(blocks, anthropic.NewTextBlock(m.Content))
		}
		for _, c := range m.ToolCalls {
			blocks = append(blocks, anthropic.NewToolUseBlock(c.ID, c.Arguments, c.Name))
		}
		if m.Role == RoleAssistant {
			out = append(out, anthropic.NewAssistantMessage(blocks...))
		} else {
			out = append(out, anthropic.NewUserMessage(blocks...))
		}
	}
	return out
}

func anthropicResponse(msg *anthropic.Message) (Response, error) {
	if msg.StopReason == anthropic.StopReasonRefusal {
		return Response{}, fmt.Errorf("anthropic: model refused the request (category %q)", msg.StopDetails.Category)
	}
	if msg.StopReason == anthropic.StopReasonMaxTokens {
		return Response{}, errors.New("anthropic: response truncated at max_tokens")
	}
	resp := Response{Usage: Usage{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens}}
	var text strings.Builder
	var result json.RawMessage
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
		if b.Type != "tool_use" {
			continue
		}
		if len(b.Input) == 0 || string(b.Input) == "null" {
			return Response{}, fmt.Errorf("anthropic: tool call %s has no input", b.Name)
		}
		if b.Name == submitTool {
			result = b.Input
		} else {
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, Arguments: b.Input})
		}
	}
	if result != nil {
		resp.JSON = result
		return resp, nil
	}
	if len(resp.ToolCalls) > 0 {
		return resp, nil
	}
	if strings.TrimSpace(text.String()) == "" {
		return Response{}, errors.New("anthropic: response has no content")
	}
	resp.JSON = json.RawMessage(strings.TrimSpace(text.String()))
	return resp, nil
}
