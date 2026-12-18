package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func fakeFS() fstest.MapFS {
	return fstest.MapFS{"a.json": {Data: []byte(`{"job":"rank_findings","prompt_hash":"*","response":{"fake":true}}`)}}
}

func TestNewUsesFakeWhenAsked(t *testing.T) {
	cases := map[string]struct {
		cfg config.LLM
		env map[string]string
	}{
		"env flag":  {config.LLM{Models: []string{"anthropic/claude-sonnet-5-5"}}, map[string]string{"TIMMY_FAKE_LLM": "1"}},
		"no models": {config.LLM{}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, _, err := New(Options{LLM: c.cfg, Getenv: env(c.env), Fixtures: fakeFS()})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.Complete(context.Background(), Request{Job: contracts.JobRankFindings, Model: "anthropic/claude-sonnet-5-5"})
			if err != nil || string(resp.JSON) != `{"fake":true}` {
				t.Fatalf("got %s, %v; want the fixture", resp.JSON, err)
			}
		})
	}
}

func TestNewFakeNeedsFixtures(t *testing.T) {
	if _, _, err := New(Options{Getenv: env(nil)}); err == nil {
		t.Fatal("fake mode without a fixtures filesystem accepted")
	}
	bad := fstest.MapFS{"x.json": {Data: []byte("{")}}
	if _, _, err := New(Options{Getenv: env(nil), Fixtures: bad}); err == nil {
		t.Fatal("broken fixtures accepted")
	}
}

func TestNewRoutesByPrefix(t *testing.T) {
	var anthropicHits, ollamaHits int
	anth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthropicHits++
		if got := r.Header.Get("Authorization"); got != "Bearer sk-from-env" {
			t.Errorf("anthropic auth = %q: key must come from ANTHROPIC_API_KEY", got)
		}
		writeJSON(w, msgBody("end_turn", usage1, `{"type":"text","text":"{\"from\":\"anthropic\"}"}`))
	}))
	defer anth.Close()
	oll := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaHits++
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, chatBody("stop", `"content":"{\"from\":\"ollama\"}"`))
	}))
	defer oll.Close()

	cfg := config.LLM{
		Models:    []string{"anthropic/claude-sonnet-5-5", "ollama/qwen3:32b"},
		Endpoints: map[string]string{"anthropic": anth.URL, "ollama": oll.URL + "/v1"},
		Pricing:   map[string]config.Price{"anthropic/claude-sonnet-5-5": {InputPerMTok: 1_000_000, OutputPerMTok: 0}},
	}
	cfg.BudgetUSDPerScan = 1000
	p, budget, err := New(Options{LLM: cfg, Getenv: env(map[string]string{"ANTHROPIC_API_KEY": "sk-from-env"})})
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Complete(context.Background(), Request{Model: "anthropic/claude-sonnet-5-5", Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err != nil || string(a.JSON) != `{"from":"anthropic"}` {
		t.Fatalf("anthropic: %s %v", a.JSON, err)
	}
	o, err := p.Complete(context.Background(), Request{Model: "ollama/qwen3:32b", Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err != nil || string(o.JSON) != `{"from":"ollama"}` {
		t.Fatalf("ollama: %s %v", o.JSON, err)
	}
	if anthropicHits != 1 || ollamaHits != 1 {
		t.Fatalf("hits anthropic=%d ollama=%d", anthropicHits, ollamaHits)
	}
	if budget.Spent() != 120 { // 120 input tokens at $1M per MTok
		t.Fatalf("budget spent = %v, want 120 (pricing applied through the factory)", budget.Spent())
	}
	if budget.Limit() != 1000 {
		t.Fatalf("budget limit = %v", budget.Limit())
	}
	ts, ok := p.(ToolCapable)
	if !ok || !ts.SupportsTools("anthropic/claude-sonnet-5-5") || ts.SupportsTools("ollama/qwen3:32b") {
		t.Fatal("tool capability must follow the provider (anthropic yes, ollama no)")
	}
}

func TestMuxRejectsUnknownPrefix(t *testing.T) {
	p, _, err := New(Options{LLM: config.LLM{Models: []string{"anthropic/x"}}, Getenv: env(map[string]string{"ANTHROPIC_API_KEY": "k"})})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Complete(context.Background(), Request{Model: "mystery/x"})
	if err == nil || !strings.Contains(err.Error(), "mystery") {
		t.Fatalf("err = %v", err)
	}
	if p.(ToolCapable).SupportsTools("mystery/x") {
		t.Fatal("unknown prefix reported tool-capable")
	}
	if p.(ToolCapable).SupportsTools("no-slash") {
		t.Fatal("model without prefix reported tool-capable")
	}
	if _, err := p.Complete(context.Background(), Request{Model: "no-slash"}); err == nil {
		t.Fatal("model without prefix accepted")
	}
}

func TestNewConfigurationErrors(t *testing.T) {
	cases := map[string]struct {
		llm config.LLM
		env map[string]string
		msg string
	}{
		"anthropic key missing":  {config.LLM{Models: []string{"anthropic/x"}}, nil, "ANTHROPIC_API_KEY"},
		"openai key missing":     {config.LLM{Models: []string{"openai/gpt"}}, nil, "OPENAI_API_KEY"},
		"endpoint missing":       {config.LLM{Models: []string{"ollama/q"}}, nil, "ollama"},
		"malformed model":        {config.LLM{Models: []string{"noslash"}}, nil, "noslash"},
		"openrouter key missing": {config.LLM{Models: []string{"openrouter/m"}, Endpoints: map[string]string{"openrouter": "http://x"}}, nil, "OPENROUTER_API_KEY"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := New(Options{LLM: c.llm, Getenv: env(c.env)})
			if err == nil || !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("err = %v, want mention of %q", err, c.msg)
			}
		})
	}
}

func TestNewOpenAIDefaultsAndBaseURLOverride(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		writeJSON(w, chatBody("stop", `"content":"{}"`))
	}))
	defer srv.Close()
	// openai needs no endpoint entry; TIMMY_LLM_BASE_URL redirects every provider that has none.
	p, _, err := New(Options{
		LLM:    config.LLM{Models: []string{"openai/gpt-x"}},
		Getenv: env(map[string]string{"OPENAI_API_KEY": "k", "TIMMY_LLM_BASE_URL": srv.URL + "/v1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Complete(context.Background(), Request{Model: "openai/gpt-x", Messages: []Message{{Role: RoleUser, Content: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if path != "/v1/chat/completions" {
		t.Fatalf("path = %q", path)
	}
	if !p.(ToolCapable).SupportsTools("openai/gpt-x") {
		t.Fatal("openai models support tools")
	}
}

func TestNewBudgetAcrossProviders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, chatBody("stop", `"content":"{}"`))
	}))
	defer srv.Close()
	cfg := config.LLM{
		Models:           []string{"ollama/q"},
		Endpoints:        map[string]string{"ollama": srv.URL + "/v1"},
		Pricing:          map[string]config.Price{"ollama/q": {InputPerMTok: 1_000_000}},
		BudgetUSDPerScan: 50,
	}
	p, _, err := New(Options{LLM: cfg, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Model: "ollama/q", Messages: []Message{{Role: RoleUser, Content: "x"}}}
	if _, err := p.Complete(context.Background(), req); err != nil { // costs 77 > 50
		t.Fatal(err)
	}
	if _, err := p.Complete(context.Background(), req); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("err = %v, want ErrBudgetExceeded", err)
	}
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}
