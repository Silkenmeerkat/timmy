package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func meta(id, title string, sev contracts.Severity) contracts.CheckMeta {
	return contracts.CheckMeta{ID: id, Title: title, Provider: "aws", ResourceKinds: []string{"k"}, DefaultSeverity: sev, Docs: "d"}
}

func ref(id string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "k", ID: id}
}

// firing returns a check that raises one valid finding per resource id.
func firing(m contracts.CheckMeta, resources ...string) check.Check {
	return check.Func(m, func(*contracts.FactIndex) ([]contracts.Finding, error) {
		var out []contracts.Finding
		for _, r := range resources {
			f, err := check.FindingFor(m, ref(r), []string{"fact-" + r}, "detail", "blast", "fix", "")
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	})
}

func ids(fs []contracts.Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.CheckID+"@"+f.Resource.ID)
	}
	return out
}

func run(t *testing.T, cfg config.Config, cs ...check.Check) ([]contracts.Finding, []CheckError) {
	t.Helper()
	return Run(context.Background(), contracts.NewFactIndex(), cfg, cs)
}

func TestRunCollectsFindings(t *testing.T) {
	fs, errs := run(t, config.Default(), firing(meta("a.one", "One", contracts.SeverityLow), "r1", "r2"))
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	if diff := cmp.Diff([]string{"a.one@r1", "a.one@r2"}, ids(fs)); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
}

func TestRunPassesFactsToChecks(t *testing.T) {
	want := contracts.NewFactIndex()
	var got *contracts.FactIndex
	c := check.Func(meta("a.one", "One", contracts.SeverityLow), func(ix *contracts.FactIndex) ([]contracts.Finding, error) {
		got = ix
		return nil, nil
	})
	Run(context.Background(), want, config.Default(), []check.Check{c})
	if got != want {
		t.Fatal("check did not receive the scan's fact index")
	}
}

func TestRunSkipsDisabledChecks(t *testing.T) {
	cfg := config.Default()
	cfg.Checks.Disabled = []string{"a.off"}
	ran := false
	off := check.Func(meta("a.off", "Off", contracts.SeverityLow), func(*contracts.FactIndex) ([]contracts.Finding, error) {
		ran = true
		return nil, nil
	})
	fs, errs := run(t, cfg, off, firing(meta("a.on", "On", contracts.SeverityLow), "r"))
	if ran {
		t.Fatal("disabled check must not run")
	}
	if len(errs) != 0 || len(fs) != 1 || fs[0].CheckID != "a.on" {
		t.Fatalf("fs=%v errs=%v", ids(fs), errs)
	}
}

func TestRunAppliesSeverityOverrides(t *testing.T) {
	cfg := config.Default()
	cfg.Checks.SeverityOverrides = map[string]contracts.Severity{"a.one": contracts.SeverityCritical}
	fs, _ := run(t, cfg,
		firing(meta("a.one", "One", contracts.SeverityLow), "r"),
		firing(meta("a.two", "Two", contracts.SeverityLow), "r"))
	got := map[string]contracts.Severity{}
	for _, f := range fs {
		got[f.CheckID] = f.Severity
	}
	want := map[string]contracts.Severity{"a.one": contracts.SeverityCritical, "a.two": contracts.SeverityLow}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("(-want +got):\n%s", diff)
	}
}

func TestRunIsolatesErrors(t *testing.T) {
	boom := errors.New("boom")
	bad := check.Func(meta("a.bad", "Bad", contracts.SeverityLow), func(*contracts.FactIndex) ([]contracts.Finding, error) {
		f, _ := check.FindingFor(meta("a.bad", "Bad", contracts.SeverityLow), ref("r"), []string{"f"}, "d", "b", "r", "")
		return []contracts.Finding{f}, boom
	})
	fs, errs := run(t, config.Default(), bad, firing(meta("a.good", "Good", contracts.SeverityLow), "r"))
	if len(errs) != 1 || errs[0].CheckID != "a.bad" || !errors.Is(errs[0], boom) {
		t.Fatalf("errs = %v", errs)
	}
	if !strings.Contains(errs[0].Error(), "a.bad") || !strings.Contains(errs[0].Error(), "boom") {
		t.Fatalf("Error() = %q", errs[0].Error())
	}
	if diff := cmp.Diff([]string{"a.good@r"}, ids(fs)); diff != "" {
		t.Fatalf("findings from a failing check must be discarded (-want +got):\n%s", diff)
	}
}

func TestRunIsolatesPanics(t *testing.T) {
	boom := check.Func(meta("a.panic", "Panic", contracts.SeverityLow), func(*contracts.FactIndex) ([]contracts.Finding, error) {
		panic("kaboom")
	})
	fs, errs := run(t, config.Default(), boom, firing(meta("a.good", "Good", contracts.SeverityLow), "r"))
	if len(errs) != 1 || errs[0].CheckID != "a.panic" || !strings.Contains(errs[0].Error(), "panic: kaboom") {
		t.Fatalf("errs = %v", errs)
	}
	if len(fs) != 1 {
		t.Fatalf("scan must continue after a panic, got %v", ids(fs))
	}
}

func TestRunRejectsInvalidFindings(t *testing.T) {
	m := meta("a.invalid", "Invalid", contracts.SeverityLow)
	noEvidence := check.Func(m, func(*contracts.FactIndex) ([]contracts.Finding, error) {
		f, _ := check.FindingFor(m, ref("r"), []string{"f"}, "d", "b", "r", "")
		f.Evidence = nil
		return []contracts.Finding{f}, nil
	})
	fs, errs := run(t, config.Default(), noEvidence)
	if len(fs) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "evidence") {
		t.Fatalf("fs=%v errs=%v", ids(fs), errs)
	}
}

func TestRunRejectsFindingsForAnotherCheck(t *testing.T) {
	other := meta("a.other", "Other", contracts.SeverityLow)
	m := meta("a.liar", "Liar", contracts.SeverityLow)
	liar := check.Func(m, func(*contracts.FactIndex) ([]contracts.Finding, error) {
		f, _ := check.FindingFor(other, ref("r"), []string{"f"}, "d", "b", "r", "")
		return []contracts.Finding{f}, nil
	})
	fs, errs := run(t, config.Default(), liar)
	if len(fs) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "a.other") {
		t.Fatalf("fs=%v errs=%v", ids(fs), errs)
	}
}

func TestRunOneInvalidFindingDiscardsThatChecksFindings(t *testing.T) {
	m := meta("a.mixed", "Mixed", contracts.SeverityLow)
	mixed := check.Func(m, func(*contracts.FactIndex) ([]contracts.Finding, error) {
		good, _ := check.FindingFor(m, ref("r1"), []string{"f"}, "d", "b", "r", "")
		bad, _ := check.FindingFor(m, ref("r2"), []string{"f"}, "d", "b", "r", "")
		bad.Detail = ""
		return []contracts.Finding{good, bad}, nil
	})
	fs, errs := run(t, config.Default(), mixed)
	if len(fs) != 0 || len(errs) != 1 {
		t.Fatalf("fs=%v errs=%v", ids(fs), errs)
	}
}

func TestRunDedupesByFindingID(t *testing.T) {
	a := firing(meta("a.one", "One", contracts.SeverityLow), "r", "r")
	fs, errs := run(t, config.Default(), a, a)
	if len(errs) != 0 || len(fs) != 1 {
		t.Fatalf("fs=%v errs=%v", ids(fs), errs)
	}
}

func TestRunSortsBySeverityThenTitleThenID(t *testing.T) {
	fs, _ := run(t, config.Default(),
		firing(meta("z.low", "Alpha", contracts.SeverityLow), "r"),
		firing(meta("b.high", "Beta", contracts.SeverityHigh), "r"),
		firing(meta("a.high", "Alpha", contracts.SeverityHigh), "r"),
		firing(meta("c.crit", "Zed", contracts.SeverityCritical), "r"),
		firing(meta("d.high", "Beta", contracts.SeverityHigh), "r"),
	)
	got := ids(fs)
	// d.high and b.high tie on severity and title; order falls back to finding id.
	if got[0] != "c.crit@r" || got[1] != "a.high@r" || got[4] != "z.low@r" {
		t.Fatalf("order = %v", got)
	}
	if fs[2].Title != "Beta" || fs[3].Title != "Beta" || fs[2].ID >= fs[3].ID {
		t.Fatalf("tie must break on ascending finding id, got %v", got)
	}
}

func TestRunHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	first := check.Func(meta("a.first", "First", contracts.SeverityLow), func(*contracts.FactIndex) ([]contracts.Finding, error) {
		cancel()
		return nil, nil
	})
	ran := false
	second := check.Func(meta("a.second", "Second", contracts.SeverityLow), func(*contracts.FactIndex) ([]contracts.Finding, error) {
		ran = true
		return nil, nil
	})
	_, errs := Run(ctx, contracts.NewFactIndex(), config.Default(), []check.Check{first, second})
	if ran {
		t.Fatal("checks must not start after cancellation")
	}
	if len(errs) != 1 || errs[0].CheckID != "a.second" || !errors.Is(errs[0], context.Canceled) {
		t.Fatalf("errs = %v", errs)
	}
}

func TestRunDisabledCheckIsNotReportedWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := config.Default()
	cfg.Checks.Disabled = []string{"a.off"}
	_, errs := Run(ctx, contracts.NewFactIndex(), cfg, []check.Check{firing(meta("a.off", "Off", contracts.SeverityLow), "r")})
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
}
