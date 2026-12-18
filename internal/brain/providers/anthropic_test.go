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

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type outShape struct {
	Answer string   `json:"answer"`
	Items  []string `json:"items"`
}

// anthropicServer emulates POST /v1/messages. It records each request body and
// replies with the next canned response.
type anthropicServer struct {
	*httptest.Server
	bodies  []map[string]any
	headers []http.Header
	replies []reply
}

type reply struct {
	status int
	body   string
}

func newAnthropicServer(t *testing.T, replies ...reply) *anthropicServer {
	t.Helper()
	s := &anthropicServer{replies: replies}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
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

func msgBody(stop string, usage string, blocks ...string) string {
	return `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","stop_reason":"` + stop +
		`","content":[` + strings.Join(blocks, ",") + `],"usage":` + usage + `}`
}

const usage1 = `{"input_tokens":120,"output_tokens":45}`

func newTestAnthropic(t *testing.T, s *anthropicServer) *Anthropic {
	t.Helper()
	a, err := NewAnthropic(AnthropicOptions{APIKey: "sk-test", BaseURL: s.URL, HTTPClient: s.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func baseRequest() Request {
	return Request{
		Job:      contracts.JobRankFindings,
		Model:    "anthropic/claude-sonnet-5-5",
		System:   "system text",
		Messages: []Message{{Role: RoleUser, Content: "user text"}},
		Schema:   SchemaOf(outShape{}),
	}
}

func TestAnthropicStructuredOutputViaToolUse(t *testing.T) {
	s := newAnthropicServer(t, reply{200, msgBody("tool_use", usage1,
		`{"type":"tool_use","id":"tu_1","name":"submit_result","input":{"answer":"yes","items":["a"]}}`)})
	a := newTestAnthropic(t, s)

	resp, err := a.Complete(context.Background(), baseRequest())
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.JSON) != `{"answer":"yes","items":["a"]}` {
		t.Fatalf("JSON = %s", resp.JSON)
	}
	if len(resp.ToolCalls) != 0 {
		t.Fatalf("submit_result must not surface as a tool call: %+v", resp.ToolCalls)
	}
	if want := (Usage{InputTokens: 120, OutputTokens: 45}); resp.Usage != want {
		t.Fatalf("usage = %+v", resp.Usage)
	}

	body := s.bodies[0]
	if body["model"] != "claude-sonnet-5-5" {
		t.Errorf("model = %v, want provider prefix stripped", body["model"])
	}
	if got := s.headers[0].Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("Authorization = %q", got)
	}
	system, _ := body["system"].([]any)
	if len(system) != 1 || system[0].(map[string]any)["text"] != "system text" {
		t.Errorf("system = %v", body["system"])
	}
	tools := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", tools)
	}
	tool := tools[0].(map[string]any)
	if tool["name"] != "submit_result" {
		t.Errorf("tool name = %v", tool["name"])
	}
	schema := tool["input_schema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	if _, ok := props["answer"]; !ok || schema["type"] != "object" {
		t.Errorf("input_schema = %v", schema)
	}
	if schema["additionalProperties"] != false {
		t.Errorf("input_schema must forbid extra properties: %v", schema)
	}
	if tc, ok := body["tool_choice"].(map[string]any); !ok || tc["type"] != "auto" {
		t.Errorf("tool_choice = %v, want auto (forced tool use is rejected by current models)", body["tool_choice"])
	}
	if body["max_tokens"] == nil {
		t.Error("max_tokens missing")
	}
}

func TestAnthropicExtraToolsAndToolCalls(t *testing.T) {
	s := newAnthropicServer(t, reply{200, msgBody("tool_use", usage1,
		`{"type":"text","text":"let me look"}`,
		`{"type":"tool_use","id":"tu_9","name":"read_skill_file","input":{"path":"SEVERITY.md"}}`)})
	a := newTestAnthropic(t, s)
	req := baseRequest()
	req.Tools = []Tool{{Name: "read_skill_file", Description: "reads a file", Schema: SchemaOf(struct {
		Path string `json:"path"`
	}{})}}

	resp, err := a.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolCall{{ID: "tu_9", Name: "read_skill_file", Arguments: json.RawMessage(`{"path":"SEVERITY.md"}`)}}
	if diff := cmp.Diff(want, resp.ToolCalls); diff != "" {
		t.Fatalf("tool calls (-want +got):\n%s", diff)
	}
	if len(resp.JSON) != 0 {
		t.Fatalf("JSON = %s, want empty while tool calls are pending", resp.JSON)
	}
	tools := s.bodies[0]["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("want submit_result plus read_skill_file, got %d tools", len(tools))
	}
	if tools[1].(map[string]any)["description"] != "reads a file" {
		t.Errorf("tool description lost: %v", tools[1])
	}
}

func TestAnthropicTextOnlyAnswerIsReturnedAsJSON(t *testing.T) {
	s := newAnthropicServer(t, reply{200, msgBody("end_turn", usage1, `{"type":"text","text":"{\"answer\":\"x\"}"}`)})
	resp, err := newTestAnthropic(t, s).Complete(context.Background(), baseRequest())
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.JSON) != `{"answer":"x"}` {
		t.Fatalf("JSON = %s", resp.JSON)
	}
}

func TestAnthropicConvertsToolConversation(t *testing.T) {
	s := newAnthropicServer(t, reply{200, msgBody("end_turn", usage1, `{"type":"text","text":"{}"}`)})
	req := baseRequest()
	req.Messages = []Message{
		{Role: RoleUser, Content: "go"},
		{Role: RoleAssistant, Content: "reading", ToolCalls: []ToolCall{{ID: "tu_1", Name: "read_skill_file", Arguments: json.RawMessage(`{"path":"a.md"}`)}}},
		{Role: RoleTool, ToolCallID: "tu_1", Content: "file body"},
		{Role: RoleAssistant, Content: "prior answer"},
		{Role: RoleUser, Content: "fix it"},
	}
	if _, err := newTestAnthropic(t, s).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.bodies[0]["messages"].([]any)
	if len(msgs) != 5 {
		t.Fatalf("messages = %d: %v", len(msgs), msgs)
	}
	asst := msgs[1].(map[string]any)
	blocks := asst["content"].([]any)
	if asst["role"] != "assistant" || len(blocks) != 2 ||
		blocks[0].(map[string]any)["type"] != "text" || blocks[1].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("assistant tool turn = %v", asst)
	}
	if in := blocks[1].(map[string]any)["input"].(map[string]any); in["path"] != "a.md" {
		t.Errorf("tool_use input = %v", in)
	}
	tr := msgs[2].(map[string]any)
	trb := tr["content"].([]any)[0].(map[string]any)
	if tr["role"] != "user" || trb["type"] != "tool_result" || trb["tool_use_id"] != "tu_1" {
		t.Fatalf("tool result turn = %v", tr)
	}
}

func TestAnthropicErrors(t *testing.T) {
	cases := map[string]reply{
		"http 400":      {400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad model"}}`},
		"http 401":      {401, `{"type":"error","error":{"type":"authentication_error","message":"nope"}}`},
		"http 500":      {500, `{"type":"error","error":{"type":"api_error","message":"down"}}`},
		"refusal":       {200, msgBody("refusal", usage1, `{"type":"text","text":"no"}`)},
		"truncated":     {200, msgBody("max_tokens", usage1, `{"type":"text","text":"{\"answ"}`)},
		"empty content": {200, msgBody("end_turn", usage1)},
		"bad tool args": {200, msgBody("tool_use", usage1, `{"type":"tool_use","id":"t","name":"x","input":null}`)},
	}
	for name, rep := range cases {
		t.Run(name, func(t *testing.T) {
			s := newAnthropicServer(t, rep)
			_, err := newTestAnthropic(t, s).Complete(context.Background(), baseRequest())
			if err == nil {
				t.Fatal("want an error")
			}
			if len(s.bodies) != 1 {
				t.Fatalf("request sent %d times; the provider must not retry (the Runner owns retries)", len(s.bodies))
			}
		})
	}
}

func TestAnthropicRefusalMentionsCategory(t *testing.T) {
	body := `{"id":"m","type":"message","role":"assistant","model":"x","stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"no"},"content":[{"type":"text","text":"no"}],"usage":` + usage1 + `}`
	s := newAnthropicServer(t, reply{200, body})
	_, err := newTestAnthropic(t, s).Complete(context.Background(), baseRequest())
	if err == nil || !strings.Contains(err.Error(), "refus") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropicOptions(t *testing.T) {
	if _, err := NewAnthropic(AnthropicOptions{}); err == nil {
		t.Error("missing API key accepted")
	}
	a, err := NewAnthropic(AnthropicOptions{APIKey: "k"})
	if err != nil || !a.SupportsTools("anthropic/x") {
		t.Fatalf("default client: %v", err)
	}
}

func TestAnthropicRejectsNonAnthropicModel(t *testing.T) {
	s := newAnthropicServer(t, reply{200, "{}"})
	req := baseRequest()
	req.Model = "ollama/qwen3"
	if _, err := newTestAnthropic(t, s).Complete(context.Background(), req); err == nil {
		t.Fatal("model of another provider accepted")
	}
	if len(s.bodies) != 0 {
		t.Fatal("request sent for foreign model")
	}
}

func TestSchemaOfInlinesAndForbidsExtras(t *testing.T) {
	type nested struct {
		Inner outShape `json:"inner"`
	}
	raw, err := json.Marshal(SchemaOf(nested{}))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["type"] != "object" || m["properties"] == nil || m["$ref"] != nil || m["$defs"] != nil {
		t.Fatalf("schema not inlined: %s", raw)
	}
	inner := m["properties"].(map[string]any)["inner"].(map[string]any)
	if inner["additionalProperties"] != false {
		t.Fatalf("nested object allows extra properties: %s", raw)
	}
}
