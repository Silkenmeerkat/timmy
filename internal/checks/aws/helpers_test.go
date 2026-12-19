package aws

import (
	"slices"
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// scanTime is the instant the hand-built facts were "collected"; checks that
// need a notion of now read it from the facts, never from the wall clock.
var scanTime = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

const testAccount = "123456789012"

func ref(kind, id string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: kind, ID: id, Region: "us-east-1", Account: testAccount}
}

func fact(t *testing.T, r contracts.ResourceRef, key string, value any) contracts.Fact {
	t.Helper()
	f, err := contracts.NewFact(r, key, value, "test", scanTime)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// facts builds one fact per map entry on r.
func facts(t *testing.T, r contracts.ResourceRef, kv map[string]any) []contracts.Fact {
	t.Helper()
	var out []contracts.Fact
	for _, k := range sortedKeys(kv) {
		out = append(out, fact(t, r, k, kv[k]))
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func lookup(t *testing.T, id string) check.Check {
	t.Helper()
	c, ok := check.Lookup(id)
	if !ok {
		t.Fatalf("check %s is not registered", id)
	}
	return c
}

func run(t *testing.T, id string, fs ...contracts.Fact) []contracts.Finding {
	t.Helper()
	got, err := lookup(t, id).Run(contracts.NewFactIndex(fs...))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// row is one table case for a single-resource check: the facts on the resource
// (and optionally its tags/environment) and the fact keys the finding must
// cite as evidence, in order. nil want means no finding.
type row struct {
	name  string
	facts map[string]any
	tags  map[string]string
	env   string
	want  []string
}

// runRows drives checkID over rows against a resource of kind. It asserts the
// finding count, severity, hint, serious flag, evidence and non-empty prose.
func runRows(t *testing.T, checkID, kind string, sev contracts.Severity, hint string, rows []row) {
	t.Helper()
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			res := ref(kind, "arn:test:"+kind+"/one")
			res.Tags, res.Environment = r.tags, r.env
			got := run(t, checkID, facts(t, res, r.facts)...)
			if r.want == nil {
				if len(got) != 0 {
					t.Fatalf("want no finding, got %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("want 1 finding, got %d: %+v", len(got), got)
			}
			f := got[0]
			if f.CheckID != checkID || f.Severity != sev || f.ExperimentHint != hint || f.Resource.ID != res.ID {
				t.Errorf("finding = %+v", f)
			}
			var wantEv []string
			for _, k := range r.want {
				wantEv = append(wantEv, contracts.FactID(res.ID, k))
			}
			if !slices.Equal(f.Evidence, wantEv) {
				t.Errorf("evidence = %v, want %v", f.Evidence, wantEv)
			}
			if f.Detail == "" || f.BlastRadius == "" || f.Remediation == "" {
				t.Errorf("prose fields must be filled: %+v", f)
			}
		})
	}
}

// ids returns the resource ids of findings, sorted.
func resourceIDs(fs []contracts.Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Resource.ID)
	}
	slices.Sort(out)
	return out
}
