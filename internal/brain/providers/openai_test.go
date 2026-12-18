package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

type openAIServer struct {
	*httptest.Server
	bodies  []map[string]any
	headers []http.Header
	replies []reply
}

func newOpenAIServer(t *testing.T, replies ...reply) *openAIServer {
	t.Helper()
	s := &openAIServer{replies: replies}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("request is not JSON: %v", err)
		}
		s.bodies = append(s.bodies, body)
		s.headers = append(s.headers, r.Header.Clone())
		rep := s.replies[0]
		if len(s.replies) > 1 {
			s.replies = s.replies[1:]
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rep.status)
		_, _ = io.WriteString(w, rep.body)
	}))
	t.Cleanup(s.Close)
	return s
}

func chatBody(finish, message string) string {
	return `{"id":"c1","object":"chat.completion","created":1,"model":"qwen3","choices":[{"index":0,"finish_reason":"` + finish +
		`","message":{"role":"assistant",` + message + `}}],"usage":{"prompt_tokens":77,"completion_tokens":33,"total_tokens":110}}`
}

func newTestOpenAI(t *testing.T, s *openAIServer, tools bool) *OpenAI {
	t.Helper()
	o, err := NewOpenAI(OpenAIOptions{Prefix: "ollama", BaseURL: s.URL + "/v1", APIKey: "k-test", HTTPClient: s.Client(), Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func ollamaRequest() Request {
	r := baseRequest()
	r.Model = "ollama/qwen3:32b"
	return r
}

func TestOpenAIStructuredOutputViaJSONSchema(t *testing.T) {
	s := newOpenAIServer(t, reply{200, chatBody("stop", `"content":"{\"answer\":\"yes\",\"items\":[]}"`)})
	resp, err := newTestOpenAI(t, s, false).Complete(context.Background(), ollamaRequest())
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.JSON) != `{"answer":"yes","items":[]}` {
		t.Fatalf("JSON = %s", resp.JSON)
	}
	if want := (Usage{InputTokens: 77, OutputTokens: 33}); resp.Usage != want {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	body := s.bodies[0]
	if body["model"] != "qwen3:32b" {
		t.Errorf("model = %v, want provider prefix stripped", body["model"])
	}
	if got := s.headers[0].Get("Authorization"); got != "Bearer k-test" {
		t.Errorf("Authorization = %q", got)
	}
	rf := body["response_format"].(map[string]any)
	js := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["name"] != "result" || js["strict"] != true {
		t.Errorf("response_format = %v", rf)
	}
	if props := js["schema"].(map[string]any)["properties"].(map[string]any); props["answer"] == nil {
		t.Errorf("schema = %v", js["schema"])
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "system text" ||
		msgs[1].(map[string]any)["role"] != "user" {
		t.Errorf("messages = %v", msgs)
	}
	if body["tools"] != nil {
		t.Errorf("tools sent without any: %v", body["tools"])
	}
}

func TestOpenAINoSystemMessageWhenEmpty(t *testing.T) {
	s := newOpenAIServer(t, reply{200, chatBody("stop", `"content":"{}"`)})
	req := ollamaRequest()
	req.System, req.Schema = "", nil
	if _, err := newTestOpenAI(t, s, false).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if msgs := s.bodies[0]["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("messages = %v", msgs)
	}
	if s.bodies[0]["response_format"] != nil {
		t.Fatalf("response_format sent without a schema: %v", s.bodies[0]["response_format"])
	}
}

func TestOpenAIToolCalls(t *testing.T) {
	s := newOpenAIServer(t, reply{200, chatBody("tool_calls", `"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_skill_file","arguments":"{\"path\":\"SEVERITY.md\"}"}}]`)})
	req := ollamaRequest()
	req.Tools = []Tool{{Name: "read_skill_file", Description: "reads a file", Schema: SchemaOf(struct {
		Path string `json:"path"`
	}{})}}
	resp, err := newTestOpenAI(t, s, true).Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolCall{{ID: "call_1", Name: "read_skill_file", Arguments: json.RawMessage(`{"path":"SEVERITY.md"}`)}}
	if diff := cmp.Diff(want, resp.ToolCalls); diff != "" {
		t.Fatalf("tool calls (-want +got):\n%s", diff)
	}
	if len(resp.JSON) != 0 {
		t.Fatalf("JSON = %s while tool calls pending", resp.JSON)
	}
	tools := s.bodies[0]["tools"].([]any)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if len(tools) != 1 || fn["name"] != "read_skill_file" || fn["description"] != "reads a file" {
		t.Fatalf("tools = %v", tools)
	}
}

func TestOpenAIConvertsToolConversation(t *testing.T) {
	s := newOpenAIServer(t, reply{200, chatBody("stop", `"content":"{}"`)})
	req := ollamaRequest()
	req.Messages = []Message{
		{Role: RoleUser, Content: "go"},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_1", Name: "read_skill_file", Arguments: json.RawMessage(`{"path":"a.md"}`)}}},
		{Role: RoleTool, ToolCallID: "call_1", Content: "file body"},
		{Role: RoleAssistant, Content: "prior answer"},
	}
	if _, err := newTestOpenAI(t, s, true).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.bodies[0]["messages"].([]any)
	asst := msgs[2].(map[string]any)
	calls := asst["tool_calls"].([]any)
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if asst["role"] != "assistant" || calls[0].(map[string]any)["id"] != "call_1" || fn["name"] != "read_skill_file" || fn["arguments"] != `{"path":"a.md"}` {
		t.Fatalf("assistant tool turn = %v", asst)
	}
	tool := msgs[3].(map[string]any)
	if tool["role"] != "tool" || tool["tool_call_id"] != "call_1" || tool["content"] != "file body" {
		t.Fatalf("tool turn = %v", tool)
	}
	if last := msgs[4].(map[string]any); last["role"] != "assistant" || last["content"] != "prior answer" {
		t.Fatalf("assistant text turn = %v", last)
	}
}

func TestOpenAIErrors(t *testing.T) {
	cases := map[string]reply{
		"http 400":       {400, `{"error":{"message":"bad","type":"invalid_request_error"}}`},
		"http 401":       {401, `{"error":{"message":"nope"}}`},
		"http 403":       {403, `forbidden`},
		"http 500":       {500, `{"error":{"message":"down"}}`},
		"length":         {200, chatBody("length", `"content":"{\"ans"`)},
		"content filter": {200, chatBody("content_filter", `"content":null`)},
		"empty content":  {200, chatBody("stop", `"content":""`)},
		"no choices":     {200, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`},
		"refusal":        {200, chatBody("stop", `"content":null,"refusal":"I cannot"`)},
	}
	for name, rep := range cases {
		t.Run(name, func(t *testing.T) {
			s := newOpenAIServer(t, rep)
			if _, err := newTestOpenAI(t, s, false).Complete(context.Background(), ollamaRequest()); err == nil {
				t.Fatal("want an error")
			}
			if len(s.bodies) != 1 {
				t.Fatalf("request sent %d times; the provider must not retry", len(s.bodies))
			}
		})
	}
}

func TestOpenAIOptionsAndModelPrefix(t *testing.T) {
	if _, err := NewOpenAI(OpenAIOptions{}); err == nil {
		t.Error("missing prefix accepted")
	}
	if _, err := NewOpenAI(OpenAIOptions{Prefix: "ollama"}); err != nil {
		t.Errorf("a local server needs no API key or base URL override: %v", err)
	}
	s := newOpenAIServer(t, reply{200, "{}"})
	req := ollamaRequest()
	req.Model = "vllm/other"
	if _, err := newTestOpenAI(t, s, false).Complete(context.Background(), req); err == nil || len(s.bodies) != 0 {
		t.Fatalf("model of another provider accepted: %v", err)
	}
	if !newTestOpenAI(t, s, true).SupportsTools("ollama/x") || newTestOpenAI(t, s, false).SupportsTools("ollama/x") {
		t.Error("SupportsTools must follow the Tools option")
	}
}

func TestOpenAIKeylessServerGetsPlaceholderKey(t *testing.T) {
	s := newOpenAIServer(t, reply{200, chatBody("stop", `"content":"{}"`)})
	o, err := NewOpenAI(OpenAIOptions{Prefix: "ollama", BaseURL: s.URL + "/v1", HTTPClient: s.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Complete(context.Background(), ollamaRequest()); err != nil {
		t.Fatal(err)
	}
	if got := s.headers[0].Get("Authorization"); !strings.HasPrefix(got, "Bearer ") || len(got) <= len("Bearer ") {
		t.Errorf("Authorization = %q", got)
	}
}
