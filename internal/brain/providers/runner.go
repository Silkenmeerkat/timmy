package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	// MaxRepairs is how many times invalid output goes back to the model with
	// the validator's messages before the caller falls back to deterministic
	// output (docs/PLAN.md §6 WP-G).
	MaxRepairs = 2
	// MaxToolRounds bounds read_skill_file round trips within one attempt, so
	// a model cannot loop on tool calls.
	MaxToolRounds = 4

	// ReadSkillFile is the only tool the Runner offers or executes.
	ReadSkillFile = "read_skill_file"
	// readSkillFileDescription is the tool's API description; it states the
	// mechanics only. What to read and when is the skill's business.
	readSkillFileDescription = "Read a reference file of the active skill, by path relative to the skill directory."

	auditActor = "timmy"
	// errorsLabel labels the data block carrying validator messages back to the model.
	errorsLabel = "validation_errors"
)

// ErrInvalidOutput means the model never produced output that passed
// decoding and validation within MaxRepairs retries.
var ErrInvalidOutput = errors.New("model output failed validation")

// NamedData is one untrusted input, rendered as a <data> block.
type NamedData struct {
	Label string
	Value any
}

// Job is one skill-driven LLM task.
type Job struct {
	Type  contracts.JobType
	Model string
	Data  []NamedData
}

// Runner executes jobs: skill prompt, untrusted data, tool plumbing,
// validate -> fix -> repeat, caching and auditing.
type Runner struct {
	Provider Provider
	Skills   skills.Loader
	Cache    Cache // optional
	Audit    audit.Sink
	Clock    contracts.Clock
}

type readArgs struct {
	Path string `json:"path"`
}

// Run executes job and returns its validated result. check adds caller-side
// validation (for example citation checks) on top of the skill's validator;
// its messages go back to the model like the skill validator's. Any error,
// including ErrInvalidOutput and ErrBudgetExceeded, means the caller should
// use its deterministic fallback.
func Run[T any](ctx context.Context, r *Runner, job Job, check func(T) []string) (T, error) {
	var zero T
	skill, err := r.Skills.ForJob(job.Type)
	if err != nil {
		return zero, err
	}
	system, err := r.systemPrompt(skill, toolCapable(r.Provider, job.Model))
	if err != nil {
		return zero, err
	}
	var blocks []string
	for _, d := range job.Data {
		b, err := Data(d.Label, d.Value)
		if err != nil {
			return zero, err
		}
		blocks = append(blocks, b)
	}
	req := Request{
		Job: job.Type, Model: job.Model, System: system,
		Messages: []Message{{Role: RoleUser, Content: strings.Join(blocks, "\n\n")}},
		Schema:   SchemaOf(zero),
	}
	if toolCapable(r.Provider, job.Model) {
		req.Tools = []Tool{{Name: ReadSkillFile, Description: readSkillFileDescription, Schema: SchemaOf(readArgs{})}}
	}
	validate := func(out T) []string {
		msgs := r.Skills.Validate(skill.Meta.Name, out)
		if check != nil {
			msgs = append(msgs, check(out)...)
		}
		return msgs
	}

	key := CacheKey(job.Type, job.Model, PromptHash(req))
	if r.Cache != nil {
		if cached, ok := r.Cache.Get(key); ok {
			if out, err := decodeStrict[T](cached); err == nil && len(validate(out)) == 0 {
				return out, r.emit("llm.cache_hit", map[string]any{"job": string(job.Type), "model": job.Model, "skill": skill.Meta.Name, "key": key})
			}
		}
	}

	for attempt := 0; ; attempt++ {
		resp, err := r.complete(ctx, &req, skill.Meta.Name)
		if err != nil {
			return zero, err
		}
		cleaned := trimFence(resp.JSON)
		out, msgs := decodeAndValidate(cleaned, validate)
		if len(msgs) == 0 {
			if r.Cache != nil {
				r.Cache.Put(key, cleaned)
			}
			return out, nil
		}
		if err := r.emit("llm.invalid_output", map[string]any{"job": string(job.Type), "model": job.Model, "skill": skill.Meta.Name, "attempt": attempt, "errors": msgs}); err != nil {
			return zero, err
		}
		if attempt == MaxRepairs {
			return zero, fmt.Errorf("%w after %d repairs: %s", ErrInvalidOutput, MaxRepairs, strings.Join(msgs, "; "))
		}
		body, _ := json.Marshal(msgs) // a []string always marshals, and encoding/json escapes < > &
		feedback := wrapData(errorsLabel, body)
		req.Messages = append(req.Messages,
			Message{Role: RoleAssistant, Content: string(resp.JSON)},
			Message{Role: RoleUser, Content: feedback})
	}
}

func toolCapable(p Provider, model string) bool {
	tc, ok := p.(ToolCapable)
	return ok && tc.SupportsTools(model)
}

// systemPrompt is the skill body, plus the always-needed references inlined
// for models that cannot call read_skill_file.
func (r *Runner) systemPrompt(s skills.LoadedSkill, tools bool) (string, error) {
	if tools {
		return s.Body, nil
	}
	var b strings.Builder
	b.WriteString(s.Body)
	for _, p := range s.AlwaysInline {
		body, err := r.Skills.ReadFile(s.Meta.Name, p)
		if err != nil {
			return "", fmt.Errorf("inlining skill reference %s: %w", p, err)
		}
		fmt.Fprintf(&b, "\n\n## Reference: %s\n\n%s", p, body)
	}
	return b.String(), nil
}

// complete calls the provider, serving read_skill_file tool calls until the
// model answers.
func (r *Runner) complete(ctx context.Context, req *Request, skill string) (Response, error) {
	for rounds := 0; ; rounds++ {
		resp, err := r.Provider.Complete(ctx, *req)
		if err != nil {
			return Response{}, err
		}
		if err := r.emit("llm.call", map[string]any{
			"job": string(req.Job), "model": req.Model, "skill": skill, "prompt_hash": PromptHash(*req),
			"input_tokens": resp.Usage.InputTokens, "output_tokens": resp.Usage.OutputTokens, "cost_usd": resp.Usage.CostUSD,
		}); err != nil {
			return Response{}, err
		}
		if len(resp.ToolCalls) == 0 {
			return resp, nil
		}
		if rounds == MaxToolRounds {
			return Response{}, fmt.Errorf("model kept requesting tools after %d rounds", MaxToolRounds)
		}
		req.Messages = append(req.Messages, Message{Role: RoleAssistant, Content: string(resp.JSON), ToolCalls: resp.ToolCalls})
		for _, c := range resp.ToolCalls {
			content, err := r.execTool(skill, c)
			if err != nil {
				return Response{}, err
			}
			req.Messages = append(req.Messages, Message{Role: RoleTool, ToolCallID: c.ID, Content: content})
		}
	}
}

// execTool serves one tool call. Only read_skill_file exists; every other
// request is refused in the result text. The model never executes anything.
func (r *Runner) execTool(skill string, c ToolCall) (string, error) {
	if c.Name != ReadSkillFile {
		return fmt.Sprintf("unknown tool %q: only %s is available", c.Name, ReadSkillFile), nil
	}
	var args readArgs
	dec := json.NewDecoder(bytes.NewReader(c.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return fmt.Sprintf("invalid arguments for %s: %v", ReadSkillFile, err), nil
	}
	body, err := r.Skills.ReadFile(skill, args.Path)
	if err != nil {
		return fmt.Sprintf("cannot read %q: %v", args.Path, err), nil
	}
	return body, r.emit("skill.file_read", map[string]any{"skill": skill, "path": args.Path})
}

func (r *Runner) emit(kind string, payload map[string]any) error {
	ev, err := contracts.NewAuditEvent(r.Clock.Now(), kind, auditActor, payload)
	if err != nil {
		return err
	}
	return r.Audit.Audit(ev)
}

// trimFence removes a surrounding markdown code fence, which local models
// often add around JSON.
func trimFence(raw []byte) []byte {
	s := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(s, []byte("```")) {
		return s
	}
	if nl := bytes.IndexByte(s, '\n'); nl >= 0 {
		s = s[nl+1:]
	}
	s = bytes.TrimSuffix(bytes.TrimSpace(s), []byte("```"))
	return bytes.TrimSpace(s)
}

func decodeAndValidate[T any](raw []byte, validate func(T) []string) (T, []string) {
	out, err := decodeStrict[T](raw)
	if err != nil {
		return out, []string{fmt.Sprintf("output is not valid JSON for the required schema: %v", err)}
	}
	return out, validate(out)
}

// decodeStrict decodes exactly one JSON value, rejecting unknown fields and
// trailing data.
func decodeStrict[T any](raw []byte) (T, error) {
	var out T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return out, errors.New("unexpected data after the JSON value")
	}
	return out, nil
}
