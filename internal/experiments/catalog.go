// Package experiments holds the embedded action catalog (docs/PLAN.md safety
// rule 4). Experiments may only use catalog actions; the loader rejects
// destructive actions and anything that deletes data, snapshots, backups or
// volumes.
package experiments

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

//go:embed catalog.yaml
var embedded []byte

// Parameter types a catalog param may declare.
const (
	ParamBool   = "bool"
	ParamInt    = "int"
	ParamString = "string"
)

// Words that mark an action as deleting data or touching snapshots, backups
// or volumes. Matched against the id and resource kinds, split on . _ / -.
var (
	deletingWords = []string{"delete", "destroy", "purge", "wipe", "erase", "truncate", "drop", "remove"}
	dataNouns     = []string{"snapshot", "snapshots", "backup", "backups", "volume", "volumes"}
)

// Param declares one tunable of an action. Renderers read defaults from it;
// ExperimentRequest carries no free-form params by design.
type Param struct {
	Type        string `yaml:"type"`
	Default     any    `yaml:"default"`
	Description string `yaml:"description"`
}

// Action is one catalog entry.
type Action struct {
	ID            string             `yaml:"id"`
	Engine        contracts.Engine   `yaml:"engine"`
	AltEngines    []contracts.Engine `yaml:"alt_engines"`
	Description   string             `yaml:"description"`
	ResourceKinds []string           `yaml:"resource_kinds"`
	Params        map[string]Param   `yaml:"params"`
	MaxDurationS  int                `yaml:"max_duration_s"`
	Destructive   bool               `yaml:"destructive"`
	Hypothesis    string             `yaml:"hypothesis"` // template: {resource}, {duration}
}

// SupportsEngine reports whether the action can run on e.
func (a Action) SupportsEngine(e contracts.Engine) bool {
	return e == a.Engine || slices.Contains(a.AltEngines, e)
}

// IntParam returns an int param's default, or 0 when absent.
func (a Action) IntParam(name string) int { v, _ := a.Params[name].Default.(int); return v }

// StrParam returns a string param's default, or "" when absent.
func (a Action) StrParam(name string) string { v, _ := a.Params[name].Default.(string); return v }

// BoolParam returns a bool param's default, or false when absent.
func (a Action) BoolParam(name string) bool { v, _ := a.Params[name].Default.(bool); return v }

// Catalog is an immutable set of actions.
type Catalog struct {
	actions []Action // sorted by id
}

type document struct {
	Actions []Action `yaml:"actions"`
}

// Load parses and validates a catalog document.
func Load(data []byte) (*Catalog, error) {
	var doc document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if len(doc.Actions) == 0 {
		return nil, errors.New("catalog: no actions defined")
	}
	seen := map[string]bool{}
	var errs []error
	for _, a := range doc.Actions {
		if seen[a.ID] {
			errs = append(errs, fmt.Errorf("catalog: duplicate action id '%s'", a.ID))
		}
		seen[a.ID] = true
		errs = append(errs, checkAction(a)...)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	slices.SortFunc(doc.Actions, func(a, b Action) int { return strings.Compare(a.ID, b.ID) })
	return &Catalog{actions: doc.Actions}, nil
}

func checkAction(a Action) []error {
	var errs []error
	bad := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("catalog: action '%s': "+format, append([]any{a.ID}, args...)...))
	}
	if strings.TrimSpace(a.ID) == "" {
		return []error{errors.New("catalog: action id must not be empty")}
	}
	if a.Destructive {
		bad("destructive actions are not allowed")
	}
	if !a.Engine.Valid() {
		bad("unknown engine '%s'", a.Engine)
	}
	for _, e := range a.AltEngines {
		if !e.Valid() {
			bad("unknown alt engine '%s'", e)
		}
	}
	if hasWord(words(a.ID), deletingWords) {
		bad("deletes data (id names a deleting operation)")
	}
	if hasWord(words(a.ID), dataNouns) || hasWord(words(strings.Join(a.ResourceKinds, " ")), dataNouns) {
		bad("touches snapshots, backups or volumes")
	}
	if len(a.ResourceKinds) == 0 {
		bad("requires at least one resource kind")
	}
	if a.MaxDurationS < 1 || a.MaxDurationS > contracts.MaxExperimentDurationS {
		bad("max_duration_s must be 1-%d, got %d", contracts.MaxExperimentDurationS, a.MaxDurationS)
	}
	if strings.TrimSpace(a.Description) == "" {
		bad("description must not be empty")
	}
	if strings.TrimSpace(a.Hypothesis) == "" {
		bad("hypothesis must not be empty")
	}
	for name, p := range a.Params {
		if err := checkParam(p); err != nil {
			bad("param '%s': %v", name, err)
		}
	}
	return errs
}

func checkParam(p Param) error {
	var ok bool
	if p.Type == ParamBool {
		_, ok = p.Default.(bool)
	} else if p.Type == ParamInt {
		_, ok = p.Default.(int)
	} else if p.Type == ParamString {
		_, ok = p.Default.(string)
	} else {
		return fmt.Errorf("unknown type '%s'", p.Type)
	}
	if !ok {
		return fmt.Errorf("default %v (%T) does not match type %s", p.Default, p.Default, p.Type)
	}
	return nil
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == '.' || r == '_' || r == '/' || r == '-' || r == ' '
	})
}

func hasWord(ws, set []string) bool {
	return slices.ContainsFunc(ws, func(w string) bool { return slices.Contains(set, w) })
}

func mustLoad(data []byte) *Catalog {
	c, err := Load(data)
	if err != nil {
		panic(err)
	}
	return c
}

var defaultCatalog = mustLoad(embedded)

// Default returns the embedded catalog.
func Default() *Catalog { return defaultCatalog }

// Actions returns every action sorted by id.
func (c *Catalog) Actions() []Action { return slices.Clone(c.actions) }

// IDs returns every action id, sorted.
func (c *Catalog) IDs() []string {
	ids := make([]string, len(c.actions))
	for i, a := range c.actions {
		ids[i] = a.ID
	}
	return ids
}

// Get returns the action with id.
func (c *Catalog) Get(id string) (Action, bool) {
	for _, a := range c.actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// ForKind returns the actions that support resource kind, sorted by id.
func (c *Catalog) ForKind(kind string) []Action {
	var out []Action
	for _, a := range c.actions {
		if slices.Contains(a.ResourceKinds, kind) {
			out = append(out, a)
		}
	}
	return out
}

// Validate checks req against the catalog and returns specific, fixable
// messages (empty = valid). Policy limits are the Referee's job; this checks
// catalog membership, engine, target kinds and the action's duration ceiling.
func (c *Catalog) Validate(req contracts.ExperimentRequest) []string {
	var msgs []string
	if err := req.Validate(); err != nil {
		msgs = append(msgs, err.Error())
	}
	a, ok := c.Get(req.Action)
	if !ok {
		kind := ""
		if len(req.Targets) > 0 {
			kind = req.Targets[0].Kind
		}
		return append(msgs, c.NotInCatalog(req.Action, kind))
	}
	if !a.SupportsEngine(req.Engine) {
		msgs = append(msgs, fmt.Sprintf("Action '%s' runs on engine %s, not %s.", a.ID, a.Engine, req.Engine))
	}
	for _, t := range req.Targets {
		if !slices.Contains(a.ResourceKinds, t.Kind) {
			msgs = append(msgs, fmt.Sprintf("Action '%s' does not support target kind %s (target %s). Supported kinds: %s.",
				a.ID, t.Kind, t.ID, strings.Join(a.ResourceKinds, ", ")))
		}
	}
	if req.DurationS > a.MaxDurationS {
		msgs = append(msgs, fmt.Sprintf("duration_s %d exceeds max_duration_s %d for action '%s'.", req.DurationS, a.MaxDurationS, a.ID))
	}
	return msgs
}

// NotInCatalog is the message for an action id that is not in the catalog,
// listing what the target kind (when known) can use instead.
func (c *Catalog) NotInCatalog(action, kind string) string {
	if kind == "" {
		return fmt.Sprintf("Action '%s' not in catalog. Available actions: %s.", action, strings.Join(c.IDs(), ", "))
	}
	same := c.ForKind(kind)
	if len(same) == 0 {
		return fmt.Sprintf("Action '%s' not in catalog. No catalog action supports resource kind %s. Available actions: %s.",
			action, kind, strings.Join(c.IDs(), ", "))
	}
	ids := make([]string, len(same))
	for i, a := range same {
		ids[i] = a.ID
	}
	return fmt.Sprintf("Action '%s' not in catalog. Available actions for %s: %s.", action, kind, strings.Join(ids, ", "))
}

// MaxHypothesisChars bounds a hypothesis: long enough for two sentences,
// short enough to fit a FIS description and a chat line.
const MaxHypothesisChars = 400

// CheckHypothesis returns "" when h is an acceptable one-line hypothesis,
// otherwise a message saying what to fix.
func CheckHypothesis(h string) string {
	if strings.TrimSpace(h) == "" {
		return "hypothesis must not be blank"
	}
	if strings.ContainsFunc(h, unicode.IsControl) {
		return "hypothesis must be a single line of plain text"
	}
	if n := len([]rune(h)); n > MaxHypothesisChars {
		return fmt.Sprintf("hypothesis must be at most %d characters, got %d", MaxHypothesisChars, n)
	}
	return ""
}
