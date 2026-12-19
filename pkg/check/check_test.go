package check

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type fake struct{ meta contracts.CheckMeta }

func (f fake) Meta() contracts.CheckMeta                           { return f.meta }
func (fake) Run(*contracts.FactIndex) ([]contracts.Finding, error) { return nil, nil }

func meta(id string) contracts.CheckMeta {
	return contracts.CheckMeta{ID: id, Title: "t", Provider: "aws", ResourceKinds: []string{"k"}, DefaultSeverity: contracts.SeverityLow, Docs: "d"}
}

func TestRegisterLookupAll(t *testing.T) {
	Register(fake{meta("test.z")})
	Register(fake{meta("test.a")})
	if c, ok := Lookup("test.a"); !ok || c.Meta().ID != "test.a" {
		t.Fatal("lookup failed")
	}
	if _, ok := Lookup("test.missing"); ok {
		t.Fatal("unknown check must not be found")
	}
	var ids []string
	for _, c := range All() {
		if strings.HasPrefix(c.Meta().ID, "test.") {
			ids = append(ids, c.Meta().ID)
		}
	}
	if len(ids) != 2 || ids[0] != "test.a" || ids[1] != "test.z" {
		t.Fatalf("All() must be sorted by id, got %v", ids)
	}
}

func TestRegisterRejectsInvalidMeta(t *testing.T) {
	bad := meta("test.bad")
	bad.Docs = ""
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), "docs") || !strings.Contains(r.(string), "test.bad") {
			t.Fatalf("panic = %v, want message naming the check and field", r)
		}
	}()
	Register(fake{bad})
}

func res() contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "k", ID: "r1"}
}

func TestFuncAdaptsPlainFunction(t *testing.T) {
	m := meta("test.func")
	want := []contracts.Finding{{ID: "x"}}
	called := false
	c := Func(m, func(ix *contracts.FactIndex) ([]contracts.Finding, error) {
		called = ix != nil
		return want, nil
	})
	if c.Meta().ID != "test.func" {
		t.Fatalf("meta = %+v", c.Meta())
	}
	got, err := c.Run(contracts.NewFactIndex())
	if err != nil || !called || len(got) != 1 || got[0].ID != "x" {
		t.Fatalf("got %v, %v (called=%v)", got, err, called)
	}
}

func TestFuncPropagatesError(t *testing.T) {
	boom := errors.New("boom")
	c := Func(meta("test.err"), func(*contracts.FactIndex) ([]contracts.Finding, error) { return nil, boom })
	if _, err := c.Run(nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestFindingForBuildsFinding(t *testing.T) {
	m := meta("test.ff")
	f, err := FindingFor(m, res(), []string{"fact1"}, "detail", "blast", "fix", "hint.id")
	if err != nil {
		t.Fatal(err)
	}
	want := contracts.Finding{
		ID: contracts.FindingID("test.ff", res()), CheckID: "test.ff", Resource: res(),
		Severity: contracts.SeverityLow, Title: "t", Detail: "detail", Evidence: []string{"fact1"},
		BlastRadius: "blast", Remediation: "fix", ExperimentHint: "hint.id",
	}
	if diff := cmp.Diff(want, f); diff != "" {
		t.Fatalf("finding mismatch (-want +got):\n%s", diff)
	}
}

func TestFindingForRejectsMissingEvidence(t *testing.T) {
	if _, err := FindingFor(meta("test.ff"), res(), nil, "d", "b", "r", ""); err == nil {
		t.Fatal("a finding without evidence must be rejected")
	}
}

// clocked remembers the clock it was bound to.
type clocked struct {
	fake
	clock contracts.Clock
}

func (c clocked) WithClock(clock contracts.Clock) Check { return clocked{fake: c.fake, clock: clock} }

func TestBindClockBindsOnlyClockAwareChecksAndKeepsOrder(t *testing.T) {
	plain := fake{meta("test.plain")}
	aware := clocked{fake: fake{meta("test.aware")}}
	at := contracts.FixedClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))

	in := []Check{aware, plain}
	got := BindClock(in, at)

	if len(got) != 2 || got[0].Meta().ID != "test.aware" || got[1].Meta().ID != "test.plain" {
		t.Fatalf("order or length changed: %v", got)
	}
	if bound, ok := got[0].(clocked); !ok || bound.clock != at {
		t.Errorf("clock-aware check was not bound: %#v", got[0])
	}
	if _, ok := got[1].(fake); !ok {
		t.Errorf("a check without a clock must pass through unchanged: %#v", got[1])
	}
	if in[0].(clocked).clock != nil {
		t.Error("BindClock modified its input")
	}
}
