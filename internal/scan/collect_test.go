package scan

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

var t0 = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC) // a Monday, within business hours

// fakeScout emits its facts (concurrently, as real scouts may) and then fails with err.
type fakeScout struct {
	name  string
	facts []contracts.Fact
	err   error
	run   func(ctx context.Context) // optional hook before emitting
}

func (f fakeScout) Name() string { return f.name }

func (f fakeScout) Collect(ctx context.Context, emit func(contracts.Fact)) error {
	if f.run != nil {
		f.run(ctx)
	}
	var wg sync.WaitGroup
	for _, fact := range f.facts {
		wg.Add(1)
		go func() { defer wg.Done(); emit(fact) }()
	}
	wg.Wait()
	return f.err
}

func factOf(t *testing.T, p contracts.Provider, kind, id, key string, v any) contracts.Fact {
	t.Helper()
	f, err := contracts.NewFact(contracts.ResourceRef{Provider: p, Kind: kind, ID: id}, key, v, "test", t0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// lookupOf serves the given scouts by name.
func lookupOf(scouts ...fakeScout) func(string) (scout.Factory, bool) {
	return func(name string) (scout.Factory, bool) {
		for _, s := range scouts {
			if s.name == name {
				return func(config.Config, scout.Env) (scout.Scout, error) { return s, nil }, true
			}
		}
		return nil, false
	}
}

func ids(facts []contracts.Fact) []string {
	var out []string
	for _, f := range facts {
		out = append(out, f.ID)
	}
	return out
}

func TestCollectMergesFactsAndReportsWhichProvidersRan(t *testing.T) {
	a := factOf(t, contracts.ProviderAWS, "rds.db_instance", "db1", "k", 1)
	b := factOf(t, contracts.ProviderAWS, "rds.db_instance", "db2", "k", 2)
	k := factOf(t, contracts.ProviderK8s, "apps/v1/Deployment", "ns/web", "k", 3)
	got, err := collect(context.Background(), config.Default(), []string{"aws", "k8s"},
		lookupOf(fakeScout{name: "aws", facts: []contracts.Fact{a, b}}, fakeScout{name: "k8s", facts: []contracts.Fact{k}}), scout.Env{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{a.ID, b.ID, k.ID}
	if diff := cmp.Diff(sortedCopy(want), sortedCopy(ids(got.facts))); diff != "" {
		t.Errorf("facts (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]contracts.Provider{contracts.ProviderAWS, contracts.ProviderK8s}, got.ran); diff != "" {
		t.Errorf("ran (-want +got):\n%s", diff)
	}
	if len(got.warnings) != 0 {
		t.Errorf("warnings = %v", got.warnings)
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestCollectRunsScoutsInParallel(t *testing.T) {
	// Each scout waits for the other to start: a sequential run would deadlock.
	started := map[string]chan struct{}{"aws": make(chan struct{}), "k8s": make(chan struct{})}
	meet := func(self, other string) func(context.Context) {
		return func(ctx context.Context) {
			close(started[self])
			select {
			case <-started[other]:
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	a := factOf(t, contracts.ProviderAWS, "rds.db_instance", "db1", "k", 1)
	k := factOf(t, contracts.ProviderK8s, "apps/v1/Deployment", "ns/web", "k", 3)
	begin := time.Now()
	got, err := collect(context.Background(), config.Default(), []string{"aws", "k8s"},
		lookupOf(fakeScout{name: "aws", facts: []contracts.Fact{a}, run: meet("aws", "k8s")}, fakeScout{name: "k8s", facts: []contracts.Fact{k}, run: meet("k8s", "aws")}), scout.Env{})
	if err != nil || len(got.facts) != 2 {
		t.Fatalf("facts = %d, err = %v", len(got.facts), err)
	}
	if time.Since(begin) > 4*time.Second {
		t.Fatal("scouts ran one after the other")
	}
}

func TestCollectKeepsFactsOfAFailedScoutButDoesNotCountItAsRun(t *testing.T) {
	a := factOf(t, contracts.ProviderAWS, "rds.db_instance", "db1", "k", 1)
	tf := factOf(t, contracts.ProviderTerraform, "rds.db_instance", "aws_db_instance.x", "k", 1)
	got, err := collect(context.Background(), config.Default(), []string{"aws", "terraform"},
		lookupOf(fakeScout{name: "aws", facts: []contracts.Fact{a}, err: errors.New("AccessDenied: rds:DescribeDBInstances")}, fakeScout{name: "terraform", facts: []contracts.Fact{tf}}), scout.Env{})
	if err != nil {
		t.Fatalf("one failing scout must not fail the scan: %v", err)
	}
	if len(got.facts) != 2 {
		t.Errorf("facts = %d, want the partial AWS facts kept", len(got.facts))
	}
	if diff := cmp.Diff([]contracts.Provider{contracts.ProviderTerraform}, got.ran); diff != "" {
		t.Errorf("ran (-want +got):\n%s", diff)
	}
	if len(got.warnings) != 1 || !strings.Contains(got.warnings[0], "aws") || !strings.Contains(got.warnings[0], "AccessDenied") {
		t.Errorf("warnings = %v", got.warnings)
	}
}

func TestCollectFailsWhenNoScoutCompletes(t *testing.T) {
	_, err := collect(context.Background(), config.Default(), []string{"aws", "k8s"},
		lookupOf(fakeScout{name: "aws", err: errors.New("no credentials")}, fakeScout{name: "k8s", err: errors.New("no cluster")}), scout.Env{})
	if err == nil || !strings.Contains(err.Error(), "no credentials") || !strings.Contains(err.Error(), "no cluster") {
		t.Fatalf("err = %v, want both scout errors", err)
	}
}

func TestCollectReportsScoutsThatCannotBeBuilt(t *testing.T) {
	_, err := collect(context.Background(), config.Default(), []string{"aws"}, lookupOf(), scout.Env{})
	if err == nil || !strings.Contains(err.Error(), `scout "aws" is not registered`) {
		t.Fatalf("err = %v", err)
	}
	broken := func(string) (scout.Factory, bool) {
		return func(config.Config, scout.Env) (scout.Scout, error) {
			return nil, errors.New("regions must list at least one region")
		}, true
	}
	_, err = collect(context.Background(), config.Default(), []string{"aws"}, broken, scout.Env{})
	if err == nil || !strings.Contains(err.Error(), "aws scout: regions must list at least one region") {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	seen := make(chan error, 1)
	s := fakeScout{name: "aws", run: func(ctx context.Context) { seen <- ctx.Err() }}
	_, err := collect(ctx, config.Default(), []string{"aws"}, lookupOf(s), scout.Env{})
	if err == nil {
		t.Fatal("a cancelled scan must fail")
	}
	if got := <-seen; !errors.Is(got, context.Canceled) {
		t.Errorf("the scout was not given the scan's context: %v", got)
	}
}

func TestResolveEnvironmentsForTerraformResources(t *testing.T) {
	mk := func(p contracts.Provider, id string, tags map[string]string, env string) contracts.Fact {
		f, err := contracts.NewFact(contracts.ResourceRef{Provider: p, Kind: "rds.db_instance", ID: id, Tags: tags, Environment: env}, "k", 1, "t", t0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	facts := []contracts.Fact{
		mk(contracts.ProviderTerraform, "tagged", map[string]string{"env": "prod"}, ""),
		mk(contracts.ProviderTerraform, "long-tag", map[string]string{"environment": "qa"}, ""),
		mk(contracts.ProviderTerraform, "both", map[string]string{"env": "prod", "environment": "qa"}, ""),
		mk(contracts.ProviderTerraform, "untagged", nil, ""),
		mk(contracts.ProviderTerraform, "already", map[string]string{"env": "prod"}, "dev"),
		mk(contracts.ProviderAWS, "aws-untagged", nil, ""),
	}
	got := map[string]string{}
	for _, f := range resolveEnvironments(facts, "staging") {
		got[f.Resource.ID] = f.Resource.Environment
	}
	want := map[string]string{"tagged": "prod", "long-tag": "qa", "both": "prod", "untagged": "staging", "already": "dev", "aws-untagged": ""}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("environments (-want +got):\n%s", diff)
	}
	if facts[0].Resource.Environment != "" {
		t.Error("resolveEnvironments modified its input")
	}
	// Without a fallback an untagged resource stays unresolved, which the Referee refuses.
	if got := resolveEnvironments(facts[3:4], "")[0].Resource.Environment; got != "" {
		t.Errorf("untagged resource with no default = %q", got)
	}
	// Identity does not depend on the environment, so fact ids stay stable.
	if resolveEnvironments(facts[3:4], "staging")[0].ID != facts[3].ID {
		t.Error("resolving an environment changed the fact id")
	}
}
