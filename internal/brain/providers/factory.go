package providers

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

const (
	// envFakeLLM selects the FakeProvider when set to "1".
	envFakeLLM = "TIMMY_FAKE_LLM"
	// envBaseURL redirects every provider without a configured endpoint, so
	// integration tests can point the binary at an httptest server.
	envBaseURL = "TIMMY_LLM_BASE_URL"
	// openAIPrefix is the prefix of OpenAI itself, which needs no endpoint entry.
	openAIPrefix = "openai"
)

// Options configures New.
type Options struct {
	LLM        config.LLM
	Getenv     func(string) string // os.Getenv in production; API keys come only from here
	Fixtures   fs.FS               // test/fixtures/llm, for the FakeProvider
	HTTPClient *http.Client        // injectable; nil = SDK default
}

// New builds the Provider for cfg: the FakeProvider when TIMMY_FAKE_LLM=1 or
// no models are configured, otherwise a prefix-routing Mux of real providers
// wrapped in cost metering against the scan budget (llm.budget_usd_per_scan).
func New(o Options) (Provider, *Budget, error) {
	budget := NewBudget(o.LLM.BudgetUSDPerScan)
	if o.Getenv(envFakeLLM) == "1" || len(o.LLM.Models) == 0 {
		if o.Fixtures == nil {
			return nil, nil, errors.New("fake LLM requested but no fixtures filesystem was provided")
		}
		f, err := NewFake(o.Fixtures)
		if err != nil {
			return nil, nil, err
		}
		return f, budget, nil
	}
	mux := Mux{}
	for _, m := range o.LLM.Models {
		prefix, _, ok := strings.Cut(m, "/")
		if !ok {
			return nil, nil, fmt.Errorf("model %q must look like provider/model", m)
		}
		if _, done := mux[prefix]; done {
			continue
		}
		p, err := newForPrefix(prefix, o)
		if err != nil {
			return nil, nil, err
		}
		mux[prefix] = p
	}
	return NewMetered(mux, o.LLM.Pricing, budget), budget, nil
}

func newForPrefix(prefix string, o Options) (Provider, error) {
	base := o.LLM.Endpoints[prefix]
	if base == "" {
		base = o.Getenv(envBaseURL)
	}
	keyVar := strings.ToUpper(prefix) + "_API_KEY"
	key := o.Getenv(keyVar)
	if prefix == anthropicPrefix {
		if key == "" {
			return nil, fmt.Errorf("model prefix %q needs the %s environment variable", prefix, keyVar)
		}
		return NewAnthropic(AnthropicOptions{APIKey: key, BaseURL: base, HTTPClient: o.HTTPClient})
	}
	if prefix == openAIPrefix && key == "" {
		return nil, fmt.Errorf("model prefix %q needs the %s environment variable", prefix, keyVar)
	}
	if prefix != openAIPrefix && base == "" {
		return nil, fmt.Errorf("model prefix %q needs an entry in llm.endpoints (an OpenAI-compatible base URL)", prefix)
	}
	if prefix == "openrouter" && key == "" {
		return nil, fmt.Errorf("model prefix %q needs the %s environment variable", prefix, keyVar)
	}
	return NewOpenAI(OpenAIOptions{
		Prefix: prefix, BaseURL: base, APIKey: key, HTTPClient: o.HTTPClient,
		Tools: prefix == openAIPrefix || prefix == "openrouter",
	})
}

// Mux routes a request to the provider named by its model prefix.
type Mux map[string]Provider

func (m Mux) route(model string) (Provider, error) {
	prefix, _, _ := strings.Cut(model, "/")
	p, ok := m[prefix]
	if !ok {
		return nil, fmt.Errorf("no provider configured for model %q (prefix %q)", model, prefix)
	}
	return p, nil
}

// Complete implements Provider.
func (m Mux) Complete(ctx context.Context, req Request) (Response, error) {
	p, err := m.route(req.Model)
	if err != nil {
		return Response{}, err
	}
	return p.Complete(ctx, req)
}

// SupportsTools implements ToolCapable.
func (m Mux) SupportsTools(model string) bool {
	p, err := m.route(model)
	if err != nil {
		return false
	}
	tc, ok := p.(ToolCapable)
	return ok && tc.SupportsTools(model)
}
