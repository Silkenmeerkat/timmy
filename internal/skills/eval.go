package skills

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Request is one model call made while evaluating a skill. ScenarioID and
// Skill are metadata: real providers ignore them, replay and fake providers
// key on them. The LLM provider layer (WP-G) adapts its Provider to this
// interface with a few lines that map Request onto its own request type.
type Request struct {
	Skill      string
	ScenarioID string
	Model      string
	System     string // the skill body plus always-inline references; empty for baselines
	User       string // the scenario input
}

// Provider answers one request with the model's text output.
type Provider interface {
	Complete(ctx context.Context, r Request) (string, error)
}

// Mode says whether the skill is loaded.
type Mode string

// Modes.
const (
	ModeSkill    Mode = "skill"
	ModeBaseline Mode = "baseline"
)

// ScenarioResult is how one model did on one scenario.
type ScenarioResult struct {
	ID       string
	Passed   bool
	Failures []string
}

// ModelResult is how one model did on a skill's whole eval set.
type ModelResult struct {
	Model     string
	Passed    int
	Total     int
	Scenarios []ScenarioResult
}

// PassRate is Passed/Total.
func (m ModelResult) PassRate() float64 { return float64(m.Passed) / float64(m.Total) }

// Harness runs a skill's evals through a Provider.
type Harness struct {
	Loader   *FSLoader
	Provider Provider
}

// Run evaluates the skill with each model.
func (h Harness) Run(ctx context.Context, skill string, models []string, mode Mode) ([]ModelResult, error) {
	if len(models) == 0 {
		return nil, errors.New("give at least one model with --models")
	}
	loaded, err := h.Loader.Load(skill)
	if err != nil {
		return nil, err
	}
	scenarios, err := h.Loader.Scenarios(skill)
	if err != nil {
		return nil, err
	}
	system := ""
	if mode == ModeSkill {
		system, err = h.systemPrompt(skill, loaded)
		if err != nil {
			return nil, err
		}
	}
	results := make([]ModelResult, 0, len(models))
	for _, model := range models {
		mr := ModelResult{Model: model, Total: len(scenarios)}
		for _, sc := range scenarios {
			sr := h.runScenario(ctx, skill, model, system, sc)
			if sr.Passed {
				mr.Passed++
			}
			mr.Scenarios = append(mr.Scenarios, sr)
		}
		results = append(results, mr)
	}
	return results, nil
}

func (h Harness) systemPrompt(skill string, loaded LoadedSkill) (string, error) {
	parts := []string{loaded.Body}
	for _, rel := range loaded.AlwaysInline {
		text, err := h.Loader.ReadFile(skill, rel)
		if err != nil {
			return "", fmt.Errorf("inlining %s: %w", rel, err)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n"), nil
}

func (h Harness) runScenario(ctx context.Context, skill, model, system string, sc Scenario) ScenarioResult {
	out, err := h.Provider.Complete(ctx, Request{Skill: skill, ScenarioID: sc.ID, Model: model, System: system, User: userText(sc)})
	if err != nil {
		return ScenarioResult{ID: sc.ID, Failures: []string{"provider error: " + err.Error()}}
	}
	var failures []string
	for _, c := range sc.Checks {
		failures = append(failures, h.runCheck(skill, c, out)...)
	}
	return ScenarioResult{ID: sc.ID, Passed: len(failures) == 0, Failures: failures}
}

func (h Harness) runCheck(skill string, c Check, out string) []string {
	if c.Type == CheckContains && !strings.Contains(out, c.Value) {
		return []string{fmt.Sprintf("contains %q: the output does not contain it", c.Value)}
	}
	if c.Type == CheckNotContains && strings.Contains(out, c.Value) {
		return []string{fmt.Sprintf("not_contains %q: the output contains it", c.Value)}
	}
	if c.Type == CheckMatches && !regexp.MustCompile(c.Value).MatchString(out) {
		return []string{fmt.Sprintf("matches %q: the output does not match", c.Value)}
	}
	var decoded any
	jsonErr := json.Unmarshal([]byte(stripFence(out)), &decoded)
	if c.Type == CheckJSON && jsonErr != nil {
		return []string{"json: the output is not valid JSON: " + jsonErr.Error()}
	}
	if c.Type == CheckValidator {
		if jsonErr != nil {
			decoded = out // text outputs (such as persona lines) are validated as text
		}
		msgs := h.Loader.Validate(skill, decoded)
		for i, m := range msgs {
			msgs[i] = "validator: " + m
		}
		return msgs
	}
	return nil
}

// stripFence removes one enclosing Markdown code fence, which models often
// add around JSON.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	_, rest, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "```"))
}

// userText is the user message: the optional query, then the input.
func userText(sc Scenario) string {
	if sc.Query == "" {
		return inputText(sc.Input)
	}
	return sc.Query + "\n\n" + inputText(sc.Input)
}

// inputText is the scenario input as the user message: strings verbatim,
// anything else as compact JSON.
func inputText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var buf bytes.Buffer
	_ = json.Compact(&buf, raw) // raw was decoded from JSON, so it is valid
	return buf.String()
}

// Scenarios reads every scenario in the skill's evals/*.jsonl.
func (l *FSLoader) Scenarios(skill string) ([]Scenario, error) {
	item, ok := l.index()[skill]
	if !ok {
		return nil, fmt.Errorf("skill %q not found", skill)
	}
	entries, _ := fs.ReadDir(item.src.FS, skill+"/evals")
	var all []Scenario
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		file := "evals/" + e.Name()
		text, err := l.ReadFile(skill, file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		scenarios, errs := parseScenarios([]byte(text))
		if len(errs) > 0 {
			return nil, fmt.Errorf("%s:%d: %s", file, errs[0].Line, errs[0].Msg)
		}
		all = append(all, scenarios...)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("skill %q has no eval scenarios in evals/*.jsonl", skill)
	}
	return all, nil
}

// QualRecord is one line of the qualification JSONL that the model router
// reads (internal/brain/router EvalResult): how one model did on the evals of
// the skill serving one job. Skills that serve several jobs produce one
// record per job.
type QualRecord struct {
	Skill  string            `json:"skill"`
	Job    contracts.JobType `json:"job"`
	Model  string            `json:"model"`
	Passed int               `json:"passed"`
	Total  int               `json:"total"`
}

// QualRecords converts results into router records. Skills that serve no job
// produce none.
func QualRecords(skill string, results []ModelResult) []QualRecord {
	var out []QualRecord
	for _, r := range results {
		for _, job := range JobsOf(skill) {
			out = append(out, QualRecord{Skill: skill, Job: job, Model: r.Model, Passed: r.Passed, Total: r.Total})
		}
	}
	return out
}

// AppendRecords appends records to the JSONL file at path, creating it.
func AppendRecords(path string, recs []QualRecord) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, r := range recs {
		_ = enc.Encode(r) // a struct of strings and ints always encodes
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(buf.Bytes())
	return errors.Join(werr, f.Close())
}

// ReadRecords returns the latest record per model for skill. A missing file
// means no results yet.
func ReadRecords(path, skill string) (map[string]QualRecord, error) {
	out := map[string]QualRecord{}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var r QualRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", path, n, err)
		}
		if r.Skill == skill {
			out[r.Model] = r
		}
	}
	return out, sc.Err()
}

// RenderResults builds the EVAL_RESULTS.md text from the latest records.
func RenderResults(skill string, withSkill, baseline map[string]QualRecord) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Eval results: %s\n\n", skill)
	b.WriteString("Generated by `timmy skills eval` and `timmy skills baseline`. Do not edit by hand.\n\n")
	models := make([]string, 0, len(withSkill)+len(baseline))
	for m := range withSkill {
		models = append(models, m)
	}
	for m := range baseline {
		if _, dup := withSkill[m]; !dup {
			models = append(models, m)
		}
	}
	if len(models) == 0 {
		b.WriteString("No results yet.\n")
		return b.String()
	}
	slices.Sort(models)
	b.WriteString("| Model | With skill | Without skill |\n|---|---|---|\n")
	for _, m := range models {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", m, cell(withSkill, m), cell(baseline, m))
	}
	return b.String()
}

func cell(recs map[string]QualRecord, model string) string {
	r, ok := recs[model]
	if !ok {
		return "not run"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", r.Passed, r.Total, 100*float64(r.Passed)/float64(r.Total))
}

// WriteResults writes EVAL_RESULTS.md into the skill's on-disk directory.
func (l *FSLoader) WriteResults(skill, content string) error {
	item, ok := l.index()[skill]
	if !ok {
		return fmt.Errorf("skill %q not found", skill)
	}
	if item.src.Root == nil {
		return fmt.Errorf("skill %q is built-in only; add the directory that holds it (for example skills/) to skills.paths so EVAL_RESULTS.md can be written", skill)
	}
	return item.src.Root.WriteFile(skill+"/EVAL_RESULTS.md", []byte(content), 0o644) //nolint:gosec // a repository file, readable by everyone
}

// ReplayProvider answers each scenario from a fixed map of scenario id to
// output, whatever the model. It makes `timmy skills eval` usable offline.
type ReplayProvider map[string]string

// Complete returns the recorded answer for the request's scenario.
func (p ReplayProvider) Complete(_ context.Context, r Request) (string, error) {
	out, ok := p[r.ScenarioID]
	if !ok {
		return "", fmt.Errorf("replay file has no answer for scenario %q", r.ScenarioID)
	}
	return out, nil
}

// ParseReplay decodes a JSON object of scenario id to output text.
func ParseReplay(data []byte) (ReplayProvider, error) {
	var p ReplayProvider
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("replay file must be a JSON object of scenario id to output text: %w", err)
	}
	return p, nil
}
