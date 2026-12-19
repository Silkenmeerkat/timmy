package k8s

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var testNow = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// missingFact removes a key from a fact map built by healthy.
type missingFact struct{}

var missing = missingFact{}

// healthy is a three-replica Deployment with one fully configured container,
// spread over three nodes and zones, with a PDB and an HPA. Every check must
// stay silent about it.
func healthy() map[string]any {
	return map[string]any{
		"workload.replicas":              3,
		"workload.containers":            []string{"app"},
		"containers.app.image_tag":       "1.2.3",
		"containers.app.liveness_probe":  true,
		"containers.app.readiness_probe": true,
		"containers.app.requests_cpu":    "100m",
		"containers.app.requests_memory": "128Mi",
		"containers.app.limits_cpu":      "500m",
		"containers.app.limits_memory":   "256Mi",
		"placement.pods":                 3,
		"placement.distinct_nodes":       3,
		"placement.distinct_zones":       3,
		"pdb.covered":                    true,
		"hpa.covered":                    true,
	}
}

// with returns healthy facts with overrides applied; missing deletes a key.
func with(over map[string]any) map[string]any {
	m := healthy()
	for k, v := range over {
		if v == missing {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	return m
}

func resource(kind, id string, tags map[string]string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: kind, ID: id, Tags: tags}
}

// factsFor builds facts for one resource in sorted key order.
func factsFor(t *testing.T, r contracts.ResourceRef, vals map[string]any) []contracts.Fact {
	t.Helper()
	var out []contracts.Fact
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		f, err := contracts.NewFact(r, k, vals[k], "test", testNow)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// node returns the facts for a cluster node; zone "" emits a null zone.
func node(t *testing.T, name, zone string) []contracts.Fact {
	t.Helper()
	var z any
	if zone != "" {
		z = zone
	}
	return factsFor(t, resource("v1/Node", name, nil), map[string]any{"node.zone": z, "node.ready": true})
}

func index(facts ...[]contracts.Fact) *contracts.FactIndex {
	ix := contracts.NewFactIndex()
	for _, fs := range facts {
		for _, f := range fs {
			ix.Add(f)
		}
	}
	return ix
}

func runCheck(t *testing.T, c check.Check, ix *contracts.FactIndex) []contracts.Finding {
	t.Helper()
	out, err := c.Run(ix)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, f := range out {
		if err := f.Validate(); err != nil {
			t.Fatalf("invalid finding: %v", err)
		}
	}
	return out
}

func factIDs(r contracts.ResourceRef, keys ...string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = contracts.FactID(r, k)
	}
	return out
}

// row is one table case for a workload check.
type row struct {
	name string
	kind string // default apps/v1/Deployment
	tags map[string]string
	over map[string]any
	// extra facts, e.g. cluster nodes
	extra [][]contracts.Fact
	want  bool
}

func (r row) kindOrDefault() string {
	if r.kind == "" {
		return "apps/v1/Deployment"
	}
	return r.kind
}

// runRows runs c against every row (resource "ns/app") and checks whether a
// finding is produced. On positive rows it also checks the finding's shape.
func runRows(t *testing.T, c check.Check, rows []row, wantSev contracts.Severity, wantHint string, wantEvidence []string) {
	t.Helper()
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			res := resource(r.kindOrDefault(), "ns/app", r.tags)
			facts := [][]contracts.Fact{factsFor(t, res, with(r.over))}
			facts = append(facts, r.extra...)
			got := runCheck(t, c, index(facts...))
			if !r.want {
				if len(got) != 0 {
					t.Fatalf("want no finding, got %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("want 1 finding, got %d: %+v", len(got), got)
			}
			f := got[0]
			if f.CheckID != c.Meta().ID || f.Resource.ID != "ns/app" || f.Severity != wantSev || f.ExperimentHint != wantHint {
				t.Errorf("finding header = %s %s %s %q", f.CheckID, f.Resource.ID, f.Severity, f.ExperimentHint)
			}
			if diff := cmp.Diff(forResource(wantEvidence, res, with(r.over)), f.Evidence); diff != "" && wantEvidence != nil {
				t.Errorf("evidence (-want +got):\n%s", diff)
			}
			if f.Detail == "" || f.BlastRadius == "" || f.Remediation == "" {
				t.Errorf("detail/blast/remediation must be set: %+v", f)
			}
		})
	}
}

// app returns the fact ids of keys on the test workload.
func app(keys ...string) []string {
	return factIDs(resource("apps/v1/Deployment", "ns/app", nil), keys...)
}

func mustCheck(t *testing.T, id string) check.Check {
	t.Helper()
	c, ok := check.Lookup(id)
	if !ok {
		t.Fatalf("check %s is not registered", id)
	}
	return c
}

func equal(a, b []string) bool { return slices.Equal(a, b) }

// forResource rewrites fact ids that were computed for the default Deployment
// ns/app onto res, so one expected-evidence list serves rows of other kinds
// (a StatefulSet named ns/app is a different resource with different fact ids).
func forResource(ids []string, res contracts.ResourceRef, keys map[string]any) []string {
	dep := resource("apps/v1/Deployment", "ns/app", nil)
	out := slices.Clone(ids)
	for i, id := range out {
		for k := range keys {
			if contracts.FactID(dep, k) == id {
				out[i] = contracts.FactID(res, k)
			}
		}
	}
	return out
}
