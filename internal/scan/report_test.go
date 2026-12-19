package scan

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// stepClock advances one hour per reading, so scans in one test happen at
// different times.
type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { c.now = c.now.Add(time.Hour); return c.now }

func openStore(t *testing.T) *memory.Store {
	t.Helper()
	s, err := memory.Open(context.Background(), "sqlite://"+filepath.Join(t.TempDir(), "timmy.db"), &stepClock{now: t0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// findingOn builds a finding of check on resource id, citing a fresh fact.
func findingOn(t *testing.T, p contracts.Provider, check, id string, sev contracts.Severity) (contracts.Finding, contracts.Fact) {
	t.Helper()
	fact := factOf(t, p, "thing", id, "k", 1)
	meta := contracts.CheckMeta{ID: check, Title: "title of " + check, Provider: string(p), ResourceKinds: []string{"thing"}, DefaultSeverity: sev, Docs: "d"}
	f, err := contracts.NewFinding(meta, fact.Resource, contracts.FindingInput{Detail: "detail", BlastRadius: "blast", Remediation: "fix", Evidence: []string{fact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	return f, fact
}

func record(t *testing.T, s *memory.Store, facts []contracts.Fact, findings []contracts.Finding) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.StartScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFacts(ctx, id, facts); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordFindings(ctx, id, findings); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLoadReportRebuildsTheLatestScanFromMemory(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	f1, fact1 := findingOn(t, contracts.ProviderAWS, "aws.a", "r1", contracts.SeverityHigh)
	f2, fact2 := findingOn(t, contracts.ProviderAWS, "aws.b", "r2", contracts.SeverityLow)
	record(t, s, []contracts.Fact{fact1, fact2}, []contracts.Finding{f1, f2})
	id := record(t, s, []contracts.Fact{fact1}, []contracts.Finding{f1})
	story := contracts.Story{FindingIDs: []string{f1.ID}, Rank: 1, Headline: "h", Narrative: "n", CitedFactIDs: []string{fact1.ID}}
	if err := s.RecordStories(ctx, id, []contracts.Story{story}); err != nil {
		t.Fatal(err)
	}
	if err := saveCheckErrors(ctx, s, id, []string{"check x: boom"}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Level = contracts.LevelDare
	r, err := loadReport(ctx, s, cfg, 2)
	if err != nil {
		t.Fatal(err)
	}

	if r.ScanID != "2" || r.Level != contracts.LevelDare || r.Attitude != 2 || r.FactCount != 1 {
		t.Errorf("header = %+v", r)
	}
	if want := t0.Add(4 * time.Hour); !r.GeneratedAt.Equal(want) { // the scan's own start time, not "now"
		t.Errorf("GeneratedAt = %v, want the scan's start %v", r.GeneratedAt, want)
	}
	if len(r.Findings) != 1 || r.Findings[0].ID != f1.ID {
		t.Errorf("findings = %v, want only the latest scan's", r.Findings)
	}
	if len(r.Facts) != 1 || r.Facts[0].ID != fact1.ID {
		t.Errorf("facts = %v", r.Facts)
	}
	if diff := cmp.Diff([]contracts.Story{story}, r.Stories); diff != "" {
		t.Errorf("stories (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"check x: boom"}, r.CheckErrors); diff != "" {
		t.Errorf("check errors (-want +got):\n%s", diff)
	}
	// f1 was seen in both scans: a grudge. f2 was not seen again, so it is neither.
	if len(r.Grudges) != 1 || r.Grudges[0].Finding.ID != f1.ID || r.Grudges[0].TimesSeen != 2 {
		t.Errorf("grudges = %+v", r.Grudges)
	}
}

func TestLoadReportHidesDismissedFindingsAndGrudgesOfOtherScans(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	kept, k1 := findingOn(t, contracts.ProviderAWS, "aws.a", "r1", contracts.SeverityHigh)
	dismissed, k2 := findingOn(t, contracts.ProviderAWS, "aws.b", "r2", contracts.SeverityHigh)
	elsewhere, k3 := findingOn(t, contracts.ProviderK8s, "k8s.c", "r3", contracts.SeverityHigh)
	record(t, s, []contracts.Fact{k1, k2, k3}, []contracts.Finding{kept, dismissed, elsewhere})
	if err := s.Dismiss(ctx, dismissed.ID); err != nil {
		t.Fatal(err)
	}
	// A later scan of AWS only: the k8s finding stays open but is not in this scan.
	id, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, id, []contracts.Finding{kept, dismissed}, contracts.ProviderAWS); err != nil {
		t.Fatal(err)
	}
	r, err := loadReport(ctx, s, config.Default(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 1 || r.Findings[0].ID != kept.ID {
		t.Errorf("findings = %v, want only the open one", r.Findings)
	}
	if len(r.Grudges) != 1 || r.Grudges[0].Finding.ID != kept.ID {
		t.Errorf("grudges = %+v, want only findings of this scan", r.Grudges)
	}
}

func TestLoadReportWithoutScansExplainsWhatToDo(t *testing.T) {
	_, err := loadReport(context.Background(), openStore(t), config.Default(), 1)
	if err == nil || !strings.Contains(err.Error(), "run `timmy scan`") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadReportWithoutRecordedCheckErrors(t *testing.T) {
	s := openStore(t)
	f, fact := findingOn(t, contracts.ProviderAWS, "aws.a", "r1", contracts.SeverityHigh)
	record(t, s, []contracts.Fact{fact}, []contracts.Finding{f})
	r, err := loadReport(context.Background(), s, config.Default(), 0)
	if err != nil || r.CheckErrors != nil {
		t.Fatalf("check errors = %v, err = %v", r.CheckErrors, err)
	}
}

func TestLoadReportSurfacesStorageFailures(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	f, fact := findingOn(t, contracts.ProviderAWS, "aws.a", "r1", contracts.SeverityHigh)
	id := record(t, s, []contracts.Fact{fact}, []contracts.Finding{f})
	if err := s.CachePut(ctx, checkErrorsKey(id), "not json"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReport(ctx, s, config.Default(), 0); err == nil || !strings.Contains(err.Error(), "check errors") {
		t.Fatalf("corrupt check errors: err = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReport(ctx, s, config.Default(), 0); err == nil || errors.Is(err, memory.ErrNoScans) {
		t.Fatalf("closed store: err = %v", err)
	}
	if err := saveCheckErrors(ctx, s, id, []string{"x"}); err == nil {
		t.Fatal("saving check errors on a closed store must fail")
	}
}

func TestLoadReportOfACleanScanHasEmptyListsNotNull(t *testing.T) {
	s := openStore(t)
	record(t, s, nil, nil)
	r, err := loadReport(context.Background(), s, config.Default(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Findings == nil || r.Stories == nil || r.Drafts == nil || r.Grudges == nil {
		t.Fatalf("lists must be empty, not nil, so JSON consumers can iterate them: %+v", r)
	}
}

// failingGrudges is a store whose grudge query fails.
type failingGrudges struct{ reportSource }

func (failingGrudges) Grudges(context.Context, int) ([]memory.TrackedFinding, error) {
	return nil, errors.New("grudge table unreadable")
}

func TestLoadReportSurfacesGrudgeFailures(t *testing.T) {
	s := openStore(t)
	record(t, s, nil, nil)
	if _, err := loadReport(context.Background(), failingGrudges{s}, config.Default(), 0); err == nil || !strings.Contains(err.Error(), "grudge table") {
		t.Fatalf("err = %v", err)
	}
}
