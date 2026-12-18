package contracts

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// Fact is one observed key/value about a resource. Facts are the only
// evidence Findings and Stories may cite.
type Fact struct {
	ID          string      `json:"id"`
	Resource    ResourceRef `json:"resource"`
	Key         string      `json:"key"`   // dotted, e.g. "backup.retention_days"
	Value       any         `json:"value"` // JSON value: nil, bool, float64, string, []any, map[string]any
	Source      string      `json:"source"`
	CollectedAt time.Time   `json:"collected_at"`
}

// FactID is the stable id of the fact for key on the given resource id.
func FactID(resourceID, key string) string { return stableID(resourceID, key) }

// NewFact validates its inputs, normalises value to its JSON form and
// computes the fact id.
func NewFact(r ResourceRef, key string, value any, source string, at time.Time) (Fact, error) {
	const typ = "fact"
	if err := r.Validate(); err != nil {
		return Fact{}, err
	}
	if blank(key) {
		return Fact{}, invalid(typ, "key", "must not be empty")
	}
	if blank(source) {
		return Fact{}, invalid(typ, "source", "must not be empty")
	}
	if at.IsZero() {
		return Fact{}, invalid(typ, "collected_at", "must be set")
	}
	v, err := normalise(value)
	if err != nil {
		return Fact{}, invalid(typ, "value", "not representable as JSON: %v", err)
	}
	return Fact{ID: FactID(r.ID, key), Resource: r, Key: key, Value: v, Source: source, CollectedAt: at.UTC()}, nil
}

// normalise round-trips v through encoding/json.
func normalise(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	// Unmarshal of bytes json.Marshal just produced cannot fail.
	_ = json.Unmarshal(b, &out)
	return out, nil
}

// Bool returns the value as a bool.
func (f Fact) Bool() (bool, bool) { v, ok := f.Value.(bool); return v, ok }

// Float returns the value as a float64.
func (f Fact) Float() (float64, bool) { v, ok := f.Value.(float64); return v, ok }

// Str returns the value as a string (named Str so Fact is not mistaken for a fmt.Stringer).
func (f Fact) Str() (string, bool) { v, ok := f.Value.(string); return v, ok }

// IsNull reports whether the value is JSON null.
func (f Fact) IsNull() bool { return f.Value == nil }

// Int returns the value as an int64 when it is an integral number in range.
func (f Fact) Int() (int64, bool) {
	v, ok := f.Value.(float64)
	if !ok || v != math.Trunc(v) || v < math.MinInt64 || v >= math.MaxInt64 {
		return 0, false
	}
	return int64(v), true
}

// Strings returns the value as a []string when it is a list of strings.
func (f Fact) Strings() ([]string, bool) {
	list, ok := f.Value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// FactIndex is a concurrency-safe in-memory index of Facts.
type FactIndex struct {
	mu         sync.RWMutex
	facts      map[string]Fact
	byResource map[string]map[string]struct{} // resource id -> fact ids
	resources  map[string]ResourceRef         // resource id -> latest ref
}

// NewFactIndex returns an index holding facts.
func NewFactIndex(facts ...Fact) *FactIndex {
	ix := &FactIndex{
		facts:      map[string]Fact{},
		byResource: map[string]map[string]struct{}{},
		resources:  map[string]ResourceRef{},
	}
	for _, f := range facts {
		ix.Add(f)
	}
	return ix
}

// Add inserts f; a fact with the same id replaces the earlier one.
func (ix *FactIndex) Add(f Fact) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.facts[f.ID] = f
	ids, ok := ix.byResource[f.Resource.ID]
	if !ok {
		ids = map[string]struct{}{}
		ix.byResource[f.Resource.ID] = ids
	}
	ids[f.ID] = struct{}{}
	ix.resources[f.Resource.ID] = f.Resource
}

// Get returns the fact with id.
func (ix *FactIndex) Get(id string) (Fact, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	f, ok := ix.facts[id]
	return f, ok
}

// Value returns the fact for key on the resource with resourceID.
func (ix *FactIndex) Value(resourceID, key string) (Fact, bool) {
	return ix.Get(FactID(resourceID, key))
}

// ByResource returns all facts for a resource, sorted by key.
func (ix *FactIndex) ByResource(resourceID string) []Fact {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]Fact, 0, len(ix.byResource[resourceID]))
	for id := range ix.byResource[resourceID] {
		out = append(out, ix.facts[id])
	}
	slices.SortFunc(out, func(a, b Fact) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// ByKind returns the distinct resources of a kind, sorted by id.
func (ix *FactIndex) ByKind(kind string) []ResourceRef {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var out []ResourceRef
	for _, r := range ix.resources {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b ResourceRef) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// All returns every fact, sorted by id.
func (ix *FactIndex) All() []Fact {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]Fact, 0, len(ix.facts))
	for _, f := range ix.facts {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b Fact) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Len returns the number of facts.
func (ix *FactIndex) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.facts)
}
