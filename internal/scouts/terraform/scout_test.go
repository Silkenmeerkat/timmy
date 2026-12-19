package terraform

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

var fixedNow = time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)

func env() scout.Env { return scout.Env{Clock: contracts.FixedClock(fixedNow)} }

func cfgWith(files ...string) config.Config {
	var c config.Config
	c.Scouts.Terraform.Enabled = true
	c.Scouts.Terraform.StateFiles = files
	return c
}

func collect(t *testing.T, s scout.Scout) ([]contracts.Fact, error) {
	t.Helper()
	var mu sync.Mutex
	var facts []contracts.Fact
	err := s.Collect(context.Background(), func(f contracts.Fact) {
		mu.Lock()
		defer mu.Unlock()
		facts = append(facts, f)
	})
	return facts, err
}

func TestRegisteredAsTerraform(t *testing.T) {
	f, ok := scout.Lookup("terraform")
	if !ok {
		t.Fatal("terraform scout is not registered")
	}
	s, err := f(cfgWith(fixtureDir+"/state_good.json"), env())
	if err != nil {
		t.Fatal(err)
	}
	if s.Name() != "terraform" {
		t.Errorf("name = %q", s.Name())
	}
}

func TestNewRejectsMissingConfiguration(t *testing.T) {
	if _, err := New(cfgWith(), env()); err == nil || !strings.Contains(err.Error(), "state_files") {
		t.Errorf("no files: err = %v", err)
	}
	if _, err := New(cfgWith("x.json"), scout.Env{}); err == nil || !strings.Contains(err.Error(), "clock") {
		t.Errorf("no clock: err = %v", err)
	}
}

func TestCollectEmitsValidStampedFacts(t *testing.T) {
	s, err := New(cfgWith(fixtureDir+"/plan_bad.json", fixtureDir+"/state_good.json"), env())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := collect(t, s)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, f := range facts {
		if f.ID != contracts.FactID(f.Resource, f.Key) || f.Resource.Provider != contracts.ProviderTerraform {
			t.Errorf("fact %s %s has id %s and provider %s", f.Resource.ID, f.Key, f.ID, f.Resource.Provider)
		}
		if !f.CollectedAt.Equal(fixedNow) {
			t.Errorf("collected_at = %v", f.CollectedAt)
		}
		if ids[f.ID] {
			t.Errorf("duplicate fact id for %s %s", f.Resource.ID, f.Key)
		}
		ids[f.ID] = true
	}
	ix := contracts.NewFactIndex(facts...)
	retention, ok := ix.Value(refByID(t, ix, "aws_db_instance.main"), "backup.retention_days")
	if !ok {
		t.Fatal("no retention fact for aws_db_instance.main")
	}
	if got, _ := retention.Int(); got != 0 {
		t.Errorf("retention = %d, want 0", got)
	}
	if retention.Source != "terraform:plan:aws_db_instance" {
		t.Errorf("source = %q", retention.Source)
	}
	if diff := cmp.Diff([]string{"aws_nat_gateway.egress", `module.web.module.deep.aws_nat_gateway.spare[0]`},
		resourceIDs(ix.ByKind(kindNATGateway))); diff != "" {
		t.Errorf("nat gateways (-want +got):\n%s", diff)
	}
	src, ok := ix.Value(refByID(t, ix, "module.data.aws_s3_bucket.archive"), "tf.source")
	if !ok || src.Source != "terraform:state:aws_s3_bucket" {
		t.Errorf("state tf.source = %+v", src)
	}
	m, _ := src.Value.(map[string]any)
	if m["file"] != fixtureDir+"/state_good.json" || m["document"] != "state" {
		t.Errorf("tf.source value = %v", src.Value)
	}
}

func resourceIDs(refs []contracts.ResourceRef) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.ID)
	}
	return out
}

func TestCollectKeepsGoodFilesWhenOneFails(t *testing.T) {
	read := func(path string) ([]byte, error) {
		if path == "missing.json" {
			return nil, errors.New("no such file")
		}
		if path == "junk.json" {
			return []byte("{"), nil
		}
		return fixture(t, "state_good.json"), nil
	}
	s := newScout([]string{"missing.json", "junk.json", "ok.json"}, env(), read)
	facts, err := collect(t, s)
	if err == nil {
		t.Fatal("want an error for the unreadable and invalid files")
	}
	for _, want := range []string{"missing.json", "no such file", "junk.json"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if len(facts) == 0 {
		t.Error("facts from the good file were dropped")
	}
}

func TestCollectReportsFactErrors(t *testing.T) {
	s := newScout([]string{"x.json"}, scout.Env{Clock: contracts.FixedClock{}}, func(string) ([]byte, error) {
		return fixture(t, "state_good.json"), nil
	})
	if _, err := collect(t, s); err == nil || !strings.Contains(err.Error(), "collected_at") {
		t.Errorf("err = %v, want collected_at validation error", err)
	}
}

func TestCollectStopsWhenCancelled(t *testing.T) {
	s := newScout([]string{"x.json"}, env(), func(string) ([]byte, error) { return fixture(t, "state_good.json"), nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := 0
	err := s.Collect(ctx, func(contracts.Fact) { n++ })
	if !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("err = %v, emitted %d facts", err, n)
	}
}

// refByID returns the resource with Terraform address id from ix.
func refByID(t *testing.T, ix *contracts.FactIndex, id string) contracts.ResourceRef {
	t.Helper()
	for _, f := range ix.All() {
		if f.Resource.ID == id {
			return f.Resource
		}
	}
	t.Fatalf("no resource %s", id)
	return contracts.ResourceRef{}
}
