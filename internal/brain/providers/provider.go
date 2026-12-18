// Package providers is Timmy's LLM layer: a small Provider interface with
// Anthropic, OpenAI-compatible and fake implementations, plus the pieces that
// make calls safe and cheap (untrusted-data wrapping, caching, budgets) and
// the Runner that turns a skill into a validated, typed result.
//
// The LLM only ever proposes: everything a provider returns is decoded into a
// typed contract and validated before use (docs/PLAN.md §2 rules 1, 3, 5, 10).
package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"regexp"
	"sync"

	"github.com/invopop/jsonschema"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Role is a message author.
type Role string

// Message roles.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool" // result of a ToolCall, matched by ToolCallID
)

// ToolCall is a model's request to run one of the Request's Tools.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// Message is one conversation turn.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall // RoleAssistant only
	ToolCallID string     // RoleTool only
}

// Tool describes a function the model may call.
type Tool struct {
	Name        string
	Description string
	Schema      *jsonschema.Schema
}

// Request is one model call. Model is "provider/name" as in config.LLM.Models.
type Request struct {
	Job      contracts.JobType
	Model    string
	System   string
	Messages []Message
	Schema   *jsonschema.Schema // shape of the structured output
	Tools    []Tool
}

// Usage is what a call consumed.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	CostUSD      float64
}

// Response is a model's answer: structured JSON, or ToolCalls to execute first.
type Response struct {
	JSON      json.RawMessage
	Usage     Usage
	ToolCalls []ToolCall
}

// Provider is one way to reach a model.
type Provider interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// ToolCapable is implemented by providers that can tell whether a model
// supports tool calls. The Runner inlines skill references for models that
// do not.
type ToolCapable interface {
	SupportsTools(model string) bool
}

// ErrBudgetExceeded means the scan's LLM budget is spent; callers fall back to
// deterministic output.
var ErrBudgetExceeded = errors.New("llm budget for this scan is exhausted")

// hashSep separates hashed fields so that field boundaries cannot be shifted.
const hashSep = "\x00"

// PromptHash identifies the prompt text of req (system, messages, tool calls),
// independent of model and job.
func PromptHash(req Request) string {
	h := sha256.New()
	h.Write([]byte(req.System))
	h.Write([]byte(hashSep))
	hashMessages(h, req.Messages)
	return hex.EncodeToString(h.Sum(nil))
}

// InputHash identifies only the messages of req, so recorded fixtures survive
// edits to the skill text.
func InputHash(req Request) string {
	h := sha256.New()
	hashMessages(h, req.Messages)
	return hex.EncodeToString(h.Sum(nil))
}

func hashMessages(h hash.Hash, msgs []Message) {
	field := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte(hashSep))
	}
	for _, m := range msgs {
		field(string(m.Role))
		field(m.Content)
		field(m.ToolCallID)
		for _, c := range m.ToolCalls {
			field(c.ID)
			field(c.Name)
			field(string(c.Arguments))
		}
	}
}

// CacheKey is sha256(job + model + prompt), per docs/PLAN.md WP-G.
func CacheKey(job contracts.JobType, model, prompt string) string {
	h := sha256.New()
	for _, s := range []string{string(job), model, prompt} {
		h.Write([]byte(s))
		h.Write([]byte(hashSep))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Cache stores validated model output by CacheKey. WP-N provides a durable one.
type Cache interface {
	Get(key string) (json.RawMessage, bool)
	Put(key string, value json.RawMessage)
}

// MemoryCache is an in-process Cache.
type MemoryCache struct {
	mu sync.Mutex
	m  map[string]json.RawMessage
}

// NewMemoryCache returns an empty MemoryCache.
func NewMemoryCache() *MemoryCache { return &MemoryCache{m: map[string]json.RawMessage{}} }

// Get returns a copy of the cached value.
func (c *MemoryCache) Get(key string) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return bytes.Clone(v), ok
}

// Put stores a copy of value.
func (c *MemoryCache) Put(key string, value json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key] = bytes.Clone(value)
}

var labelRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Data wraps untrusted content for a prompt: JSON inside a <data> block.
// encoding/json escapes <, > and & as \u003c, \u003e and \u0026, so the
// content can never contain a closing </data> tag (docs/PLAN.md §2 rule 5).
func Data(label string, v any) (string, error) {
	if !labelRE.MatchString(label) {
		return "", fmt.Errorf("data label %q must be lowercase letters, digits and underscores", label)
	}
	body, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encoding data block %q: %w", label, err)
	}
	return wrapData(label, body), nil
}

// wrapData renders an already-escaped JSON body as a data block.
func wrapData(label string, body []byte) string {
	return fmt.Sprintf("<data label=%q>\n%s\n</data>", label, body)
}

// Budget tracks LLM spend across one scan. A limit of 0 means unlimited.
type Budget struct {
	mu    sync.Mutex
	limit float64
	spent float64
}

// NewBudget returns a Budget of limit USD.
func NewBudget(limit float64) *Budget { return &Budget{limit: limit} }

// Add records spend.
func (b *Budget) Add(usd float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.spent += usd
}

// Spent is the total recorded so far.
func (b *Budget) Spent() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.spent
}

// Limit is the configured limit.
func (b *Budget) Limit() float64 { return b.limit }

// Exceeded reports whether the limit is used up.
func (b *Budget) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limit > 0 && b.spent >= b.limit
}

// Metered wraps a Provider: it refuses calls once the Budget is exceeded and
// prices each response from config pricing (models without a price are free,
// e.g. local ones).
type Metered struct {
	inner   Provider
	pricing map[string]config.Price
	budget  *Budget
}

// NewMetered wraps inner.
func NewMetered(inner Provider, pricing map[string]config.Price, budget *Budget) *Metered {
	return &Metered{inner: inner, pricing: pricing, budget: budget}
}

// Complete implements Provider.
func (m *Metered) Complete(ctx context.Context, req Request) (Response, error) {
	if m.budget.Exceeded() {
		return Response{}, ErrBudgetExceeded
	}
	resp, err := m.inner.Complete(ctx, req)
	if err != nil {
		return Response{}, err
	}
	p := m.pricing[req.Model]
	const perMTok = 1e6
	resp.Usage.CostUSD = float64(resp.Usage.InputTokens)*p.InputPerMTok/perMTok + float64(resp.Usage.OutputTokens)*p.OutputPerMTok/perMTok
	m.budget.Add(resp.Usage.CostUSD)
	return resp, nil
}

// SupportsTools forwards to the wrapped provider when it can tell.
func (m *Metered) SupportsTools(model string) bool {
	tc, ok := m.inner.(ToolCapable)
	return ok && tc.SupportsTools(model)
}
