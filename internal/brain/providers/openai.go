package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"
)

const (
	// resultFormatName names the json_schema response format.
	resultFormatName = "result"
	// placeholderKey is sent to servers that need no key (Ollama, vLLM); the
	// SDK always sends an Authorization header.
	placeholderKey = "not-needed"
)

// OpenAIOptions configures NewOpenAI.
type OpenAIOptions struct {
	Prefix     string       // config model prefix this instance serves, e.g. "ollama"
	BaseURL    string       // OpenAI-compatible base URL (config llm.endpoints[prefix]); empty = api.openai.com
	APIKey     string       // from an env var; empty for local servers
	HTTPClient *http.Client // injectable for tests; nil = SDK default
	Tools      bool         // whether this endpoint's models support tool calls
}

// OpenAI speaks the OpenAI chat completions API with json_schema structured
// output. It covers OpenAI itself plus Ollama, vLLM, OpenRouter and LiteLLM
// proxies, which expose the same API at a different base URL.
type OpenAI struct {
	prefix string
	tools  bool
	client openai.Client
}

// NewOpenAI builds the provider.
func NewOpenAI(o OpenAIOptions) (*OpenAI, error) {
	if o.Prefix == "" {
		return nil, errors.New("openai-compatible provider needs a model prefix")
	}
	key := o.APIKey
	if key == "" {
		key = placeholderKey
	}
	// The Runner owns retries; the SDK must not silently re-send requests.
	opts := []option.RequestOption{option.WithAPIKey(key), option.WithMaxRetries(0)}
	if o.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(o.BaseURL))
	}
	if o.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(o.HTTPClient))
	}
	return &OpenAI{prefix: o.Prefix, tools: o.Tools, client: openai.NewClient(opts...)}, nil
}

// SupportsTools reports the Tools option.
func (o *OpenAI) SupportsTools(string) bool { return o.tools }

// Complete implements Provider.
func (o *OpenAI) Complete(ctx context.Context, req Request) (Response, error) {
	model, ok := strings.CutPrefix(req.Model, o.prefix+"/")
	if !ok {
		return Response{}, fmt.Errorf("%s: model %q does not start with %q", o.prefix, req.Model, o.prefix+"/")
	}
	params := openai.ChatCompletionNewParams{Model: model, Messages: openAIMessages(req)}
	if req.Schema != nil {
		m, err := schemaMap(req.Schema)
		if err != nil {
			return Response{}, fmt.Errorf("%s: encoding output schema: %w", o.prefix, err)
		}
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
			JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{Name: resultFormatName, Strict: openai.Bool(true), Schema: m},
		}}
	}
	for _, t := range req.Tools {
		m, err := schemaMap(t.Schema)
		if err != nil {
			return Response{}, fmt.Errorf("%s: encoding schema of tool %s: %w", o.prefix, t.Name, err)
		}
		fn := shared.FunctionDefinitionParam{Name: t.Name, Parameters: m}
		if t.Description != "" {
			fn.Description = openai.String(t.Description)
		}
		params.Tools = append(params.Tools, openai.ChatCompletionFunctionTool(fn))
	}
	comp, err := o.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return Response{}, fmt.Errorf("%s: %w", o.prefix, err)
	}
	return openAIResponse(o.prefix, comp)
}

func openAIMessages(req Request) []openai.ChatCompletionMessageParamUnion {
	var out []openai.ChatCompletionMessageParamUnion
	if req.System != "" {
		out = append(out, openai.SystemMessage(req.System))
	}
	for _, m := range req.Messages {
		if m.Role == RoleTool {
			out = append(out, openai.ToolMessage(m.Content, m.ToolCallID))
			continue
		}
		if m.Role == RoleUser {
			out = append(out, openai.UserMessage(m.Content))
			continue
		}
		asst := openai.ChatCompletionAssistantMessageParam{}
		if m.Content != "" {
			asst.Content.OfString = openai.String(m.Content)
		}
		for _, c := range m.ToolCalls {
			asst.ToolCalls = append(asst.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
				ID:       c.ID,
				Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{Name: c.Name, Arguments: string(c.Arguments)},
			}})
		}
		out = append(out, openai.ChatCompletionMessageParamUnion{OfAssistant: &asst})
	}
	return out
}

func openAIResponse(prefix string, comp *openai.ChatCompletion) (Response, error) {
	if len(comp.Choices) == 0 {
		return Response{}, fmt.Errorf("%s: response has no choices", prefix)
	}
	choice := comp.Choices[0]
	if choice.FinishReason == "length" {
		return Response{}, fmt.Errorf("%s: response truncated at the token limit", prefix)
	}
	if choice.FinishReason == "content_filter" || choice.Message.Refusal != "" {
		return Response{}, fmt.Errorf("%s: model refused the request: %s", prefix, choice.Message.Refusal)
	}
	resp := Response{Usage: Usage{InputTokens: comp.Usage.PromptTokens, OutputTokens: comp.Usage.CompletionTokens}}
	for _, c := range choice.Message.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: json.RawMessage(c.Function.Arguments)})
	}
	if len(resp.ToolCalls) > 0 {
		return resp, nil
	}
	content := strings.TrimSpace(choice.Message.Content)
	if content == "" {
		return Response{}, fmt.Errorf("%s: response has no content", prefix)
	}
	resp.JSON = json.RawMessage(content)
	return resp, nil
}
