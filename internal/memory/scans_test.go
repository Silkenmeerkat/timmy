package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var ctx = context.Background()

func TestStartScanAssignsIncreasingIDsAndTimes(t *testing.T) {
	s, clk := newTestStore(t)
	a, err := s.StartScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(time.Hour)
	b, err := s.StartScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a != 1 || b != 2 {
		t.Fatalf("ids = %d, %d; want 1, 2", a, b)
	}
	latest, err := s.LatestScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest.ID != 2 || !latest.StartedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("latest = %+v", latest)
	}
}

func TestLatestScanWithoutScans(t *testing.T) {
	s, _ := newTestStore(t)
	if _, err := s.LatestScan(ctx); !errors.Is(err, ErrNoScans) {
		t.Fatalf("err = %v, want ErrNoScans", err)
	}
}

func TestRecordFactsKeepsASnapshotPerScan(t *testing.T) {
	s, _ := newTestStore(t)
	scan1, _ := s.StartScan(ctx)
	scan2, _ := s.StartScan(ctx)
	f1 := mustFact(t, "db-1", "backup.retention_days", 0)
	f2 := mustFact(t, "db-1", "multi_az", false)
	f3 := mustFact(t, "db-1", "backup.retention_days", 7)
	if err := s.RecordFacts(ctx, scan1, []contracts.Fact{f1, f2}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFacts(ctx, scan2, []contracts.Fact{f3}); err != nil {
		t.Fatal(err)
	}
	latest, err := s.LatestScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]contracts.Fact{f3}, latest.Facts); diff != "" {
		t.Fatalf("latest facts (-want +got):\n%s", diff)
	}
	old, err := s.ScanByID(ctx, scan1)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Facts) != 2 {
		t.Fatalf("scan 1 facts = %d, want 2 (snapshot must not be overwritten)", len(old.Facts))
	}
}

func TestRecordFactsErrors(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	f := mustFact(t, "db-1", "k", 1)
	if err := s.RecordFacts(ctx, 99, []contracts.Fact{f}); err == nil {
		t.Error("unknown scan accepted")
	}
	if err := s.RecordFacts(ctx, scan, []contracts.Fact{{}}); err == nil {
		t.Error("invalid fact accepted")
	}
	if err := s.RecordFacts(ctx, scan, []contracts.Fact{f, f}); err != nil {
		t.Errorf("duplicate fact within a scan should replace, got %v", err)
	}
	latest, _ := s.LatestScan(ctx)
	if len(latest.Facts) != 1 {
		t.Errorf("facts = %d, want 1 after duplicate", len(latest.Facts))
	}
}

func TestRecordFindingsFirstSeenLastSeenTimesSeen(t *testing.T) {
	s, clk := newTestStore(t)
	fact := mustFact(t, "db-1", "backup.retention_days", 0)
	finding := mustFinding(t, "aws.rds.backup", "db-1", fact)

	scan1, _ := s.StartScan(ctx)
	d1, err := s.RecordFindings(ctx, scan1, []contracts.Finding{finding})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Delta{New: []string{finding.ID}}, d1); diff != "" {
		t.Fatalf("delta 1 (-want +got):\n%s", diff)
	}

	clk.advance(24 * time.Hour)
	scan2, _ := s.StartScan(ctx)
	d2, err := s.RecordFindings(ctx, scan2, []contracts.Finding{finding})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Delta{Recurring: []string{finding.ID}}, d2); diff != "" {
		t.Fatalf("delta 2 (-want +got):\n%s", diff)
	}

	got, err := s.Findings(ctx, StatusOpen)
	if err != nil {
		t.Fatal(err)
	}
	want := []TrackedFinding{{Finding: finding, Status: StatusOpen, FirstSeen: t0, LastSeen: t0.Add(24 * time.Hour), TimesSeen: 2}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("findings (-want +got):\n%s", diff)
	}
}

func TestRecordFindingsTwiceInOneScanCountsOnce(t *testing.T) {
	s, _ := newTestStore(t)
	finding := mustFinding(t, "c", "r", mustFact(t, "r", "k", 1))
	scan, _ := s.StartScan(ctx)
	for range 2 {
		if _, err := s.RecordFindings(ctx, scan, []contracts.Finding{finding, finding}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Findings(ctx, "")
	if len(got) != 1 || got[0].TimesSeen != 1 {
		t.Fatalf("got %+v, want one finding seen once", got)
	}
}

func TestFindingsNotSeenAgainAreMarkedFixed(t *testing.T) {
	s, clk := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	b := mustFinding(t, "check.b", "r2", mustFact(t, "r2", "k", 1))

	scan1, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, scan1, []contracts.Finding{a, b}); err != nil {
		t.Fatal(err)
	}
	clk.advance(time.Hour)
	scan2, _ := s.StartScan(ctx)
	d, err := s.RecordFindings(ctx, scan2, []contracts.Finding{a})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Delta{Recurring: []string{a.ID}, Fixed: []string{b.ID}}, d); diff != "" {
		t.Fatalf("delta (-want +got):\n%s", diff)
	}
	fixed, _ := s.Findings(ctx, StatusFixed)
	if len(fixed) != 1 || fixed[0].Finding.ID != b.ID || fixed[0].TimesSeen != 1 || !fixed[0].LastSeen.Equal(t0) {
		t.Fatalf("fixed = %+v", fixed)
	}
	// Fixed findings are not re-reported as fixed by later scans.
	scan3, _ := s.StartScan(ctx)
	d3, _ := s.RecordFindings(ctx, scan3, []contracts.Finding{a})
	if len(d3.Fixed) != 0 {
		t.Fatalf("fixed again: %v", d3.Fixed)
	}
}

func TestFixedFindingThatReturnsReopens(t *testing.T) {
	s, _ := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	for _, in := range [][]contracts.Finding{{a}, {}, {a}} {
		scan, _ := s.StartScan(ctx)
		if _, err := s.RecordFindings(ctx, scan, in); err != nil {
			t.Fatal(err)
		}
	}
	open, _ := s.Findings(ctx, StatusOpen)
	if len(open) != 1 || open[0].TimesSeen != 2 {
		t.Fatalf("open = %+v, want the finding reopened with times_seen 2", open)
	}
}

func TestDismissedFindingsStayDismissed(t *testing.T) {
	s, _ := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	scan1, _ := s.StartScan(ctx)
	_, _ = s.RecordFindings(ctx, scan1, []contracts.Finding{a})
	if err := s.Dismiss(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	scan2, _ := s.StartScan(ctx)
	d, err := s.RecordFindings(ctx, scan2, []contracts.Finding{a})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.New) != 0 || len(d.Fixed) != 0 {
		t.Fatalf("delta = %+v", d)
	}
	got, _ := s.Findings(ctx, StatusDismissed)
	if len(got) != 1 || got[0].TimesSeen != 2 {
		t.Fatalf("dismissed = %+v", got)
	}
	// A dismissed finding that disappears is not "fixed".
	scan3, _ := s.StartScan(ctx)
	d3, _ := s.RecordFindings(ctx, scan3, nil)
	if len(d3.Fixed) != 0 {
		t.Fatalf("dismissed finding reported fixed: %v", d3.Fixed)
	}
}

func TestDismissUnknownFinding(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.Dismiss(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestRecordFindingsErrors(t *testing.T) {
	s, _ := newTestStore(t)
	f := mustFinding(t, "c", "r", mustFact(t, "r", "k", 1))
	if _, err := s.RecordFindings(ctx, 99, []contracts.Finding{f}); err == nil {
		t.Error("unknown scan accepted")
	}
	scan, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, scan, []contracts.Finding{{}}); err == nil {
		t.Error("invalid finding accepted")
	}
	got, _ := s.Findings(ctx, "")
	if len(got) != 0 {
		t.Errorf("failed call left findings behind: %v", got)
	}
}

func TestGrudges(t *testing.T) {
	s, _ := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	b := mustFinding(t, "check.b", "r2", mustFact(t, "r2", "k", 1))
	c := mustFinding(t, "check.c", "r3", mustFact(t, "r3", "k", 1))
	scans := [][]contracts.Finding{{a, b, c}, {a, b}, {a}}
	for _, in := range scans {
		scan, _ := s.StartScan(ctx)
		if _, err := s.RecordFindings(ctx, scan, in); err != nil {
			t.Fatal(err)
		}
	}
	// After scan 3: a seen 3x (open), b seen 2x but fixed, c seen once but fixed.
	ids := func(g []TrackedFinding) []string {
		var out []string
		for _, x := range g {
			out = append(out, x.Finding.ID)
		}
		return out
	}
	def, err := s.Grudges(ctx, 0) // 0 means the default threshold of 2
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{a.ID}, ids(def)); diff != "" {
		t.Fatalf("default grudges (-want +got):\n%s", diff)
	}
	if def[0].TimesSeen != 3 {
		t.Errorf("times_seen = %d", def[0].TimesSeen)
	}
	three, _ := s.Grudges(ctx, 3)
	if len(three) != 1 {
		t.Errorf("min 3: %v", ids(three))
	}
	four, _ := s.Grudges(ctx, 4)
	if len(four) != 0 {
		t.Errorf("min 4: %v", ids(four))
	}
	one, _ := s.Grudges(ctx, 1)
	if len(one) != 1 {
		t.Errorf("only open findings are grudges, got %v", ids(one))
	}
}

func TestGrudgesAreOrderedByTimesSeenThenID(t *testing.T) {
	s, _ := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	b := mustFinding(t, "check.b", "r2", mustFact(t, "r2", "k", 1))
	c := mustFinding(t, "check.c", "r3", mustFact(t, "r3", "k", 1))
	for _, in := range [][]contracts.Finding{{a, b, c}, {a, b, c}, {c}, {c}} {
		scan, _ := s.StartScan(ctx)
		_, _ = s.RecordFindings(ctx, scan, in)
	}
	// a and b were fixed in scan 3; reopen them so all three are open.
	scan, _ := s.StartScan(ctx)
	_, _ = s.RecordFindings(ctx, scan, []contracts.Finding{a, b, c})
	got, _ := s.Grudges(ctx, 2)
	if len(got) != 3 || got[0].Finding.ID != c.ID {
		t.Fatalf("most-seen finding should come first: %+v", got)
	}
	lo, hi := got[1].Finding.ID, got[2].Finding.ID
	if lo > hi {
		t.Errorf("ties must be ordered by id: %s then %s", lo, hi)
	}
}

func TestStoriesAndDraftsRoundTripInLatestScan(t *testing.T) {
	s, _ := newTestStore(t)
	fact := mustFact(t, "db-1", "k", 1)
	finding := mustFinding(t, "c", "db-1", fact)
	scan, _ := s.StartScan(ctx)
	_, _ = s.RecordFindings(ctx, scan, []contracts.Finding{finding})
	stories := []contracts.Story{
		{FindingIDs: []string{finding.ID}, Rank: 1, Headline: "first", Narrative: "n", Voice: "v", CitedFactIDs: []string{fact.ID}},
		{FindingIDs: []string{finding.ID}, Rank: 2, Headline: "second", Narrative: "n", CitedFactIDs: []string{fact.ID}},
	}
	drafts := []contracts.ExperimentDraft{mustDraft(t)}
	if err := s.RecordStories(ctx, scan, stories); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordDrafts(ctx, scan, drafts); err != nil {
		t.Fatal(err)
	}
	got, err := s.LatestScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(stories, got.Stories); diff != "" {
		t.Errorf("stories (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(drafts, got.Drafts); diff != "" {
		t.Errorf("drafts (-want +got):\n%s", diff)
	}
	if len(got.Findings) != 1 || got.Findings[0].Finding.ID != finding.ID {
		t.Errorf("findings = %+v", got.Findings)
	}
	// Recording again replaces rather than duplicates.
	if err := s.RecordStories(ctx, scan, stories[:1]); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LatestScan(ctx)
	if len(got.Stories) != 1 {
		t.Errorf("stories after re-record = %d, want 1", len(got.Stories))
	}
}

func TestLatestScanOmitsFindingsFromOtherScans(t *testing.T) {
	s, _ := newTestStore(t)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	scan1, _ := s.StartScan(ctx)
	_, _ = s.RecordFindings(ctx, scan1, []contracts.Finding{a})
	scan2, _ := s.StartScan(ctx)
	_, _ = s.RecordFindings(ctx, scan2, nil)
	got, _ := s.LatestScan(ctx)
	if len(got.Findings) != 0 {
		t.Fatalf("latest scan lists findings it did not see: %+v", got.Findings)
	}
}

func TestStoriesAndDraftsErrors(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.RecordStories(ctx, 99, []contracts.Story{validStory(t)}); err == nil {
		t.Error("unknown scan accepted for stories")
	}
	scan, _ := s.StartScan(ctx)
	if err := s.RecordStories(ctx, scan, []contracts.Story{{}}); err == nil {
		t.Error("invalid story accepted")
	}
	if err := s.RecordDrafts(ctx, 99, []contracts.ExperimentDraft{mustDraft(t)}); err == nil {
		t.Error("unknown scan accepted for drafts")
	}
	if err := s.RecordDrafts(ctx, scan, []contracts.ExperimentDraft{{}}); err == nil {
		t.Error("invalid draft accepted")
	}
}

func TestCorruptRowsAreReported(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	for _, q := range []string{
		`INSERT INTO facts (scan_id, fact_id, data) VALUES (1, 'f', 'bad')`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.LatestScan(ctx); err == nil {
		t.Error("corrupt fact accepted")
	}
	_, _ = s.db.Exec(`DELETE FROM facts`)
	for _, table := range []string{"stories", "drafts"} {
		if _, err := s.db.Exec(`INSERT INTO `+table+` (scan_id, idx, data) VALUES (?, 0, 'bad')`, scan); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LatestScan(ctx); err == nil {
			t.Errorf("corrupt %s accepted", table)
		}
		_, _ = s.db.Exec(`DELETE FROM ` + table)
	}
	if _, err := s.db.Exec(`INSERT INTO findings (id, check_id, resource_id, severity, status, first_seen, last_seen, times_seen, last_scan_id, data) VALUES ('x','c','r','high','open',1,1,1,?, 'bad')`, scan); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Findings(ctx, ""); err == nil {
		t.Error("corrupt finding accepted")
	}
	if _, err := s.Grudges(ctx, 1); err == nil {
		t.Error("corrupt grudge accepted")
	}
	if _, err := s.LatestScan(ctx); err == nil {
		t.Error("corrupt finding accepted by LatestScan")
	}
}

func TestScanByIDUnknown(t *testing.T) {
	s, _ := newTestStore(t)
	if _, err := s.ScanByID(ctx, 5); !errors.Is(err, ErrNoScans) {
		t.Fatalf("err = %v", err)
	}
}

func TestScanFailuresSurface(t *testing.T) {
	fact := mustFact(t, "r", "k", 1)
	finding := mustFinding(t, "c", "r", fact)
	story := contracts.Story{FindingIDs: []string{finding.ID}, Rank: 1, Headline: "h", Narrative: "n", CitedFactIDs: []string{fact.ID}}
	prepare := func(s *Store) {
		scan, _ := s.StartScan(ctx)
		_, _ = s.RecordFindings(ctx, scan, []contracts.Finding{finding})
	}
	prepareFull := func(s *Store) {
		prepare(s)
		_ = s.RecordFacts(ctx, 1, []contracts.Fact{fact})
		_ = s.RecordStories(ctx, 1, []contracts.Story{story})
		_ = s.RecordDrafts(ctx, 1, []contracts.ExperimentDraft{mustDraft(t)})
	}
	ops := map[string]struct {
		setup func(*Store)
		op    func(*Store) error
	}{
		"StartScan":   {nil, func(s *Store) error { _, err := s.StartScan(ctx); return err }},
		"RecordFacts": {func(s *Store) { _, _ = s.StartScan(ctx) }, func(s *Store) error { return s.RecordFacts(ctx, 1, []contracts.Fact{fact}) }},
		"RecordFindings": {func(s *Store) {
			scan, _ := s.StartScan(ctx)
			_, _ = s.RecordFindings(ctx, scan, []contracts.Finding{mustFinding(t, "old", "r9", fact)})
			_, _ = s.StartScan(ctx)
		}, func(s *Store) error {
			_, err := s.RecordFindings(ctx, 2, []contracts.Finding{finding, finding})
			return err
		}},
		"RecordFindingsRecurring": {func(s *Store) { prepare(s); _, _ = s.StartScan(ctx) }, func(s *Store) error {
			_, err := s.RecordFindings(ctx, 2, []contracts.Finding{finding})
			return err
		}},
		"RecordStories": {func(s *Store) { _, _ = s.StartScan(ctx) }, func(s *Store) error { return s.RecordStories(ctx, 1, []contracts.Story{story}) }},
		"RecordDrafts": {func(s *Store) { _, _ = s.StartScan(ctx) }, func(s *Store) error {
			return s.RecordDrafts(ctx, 1, []contracts.ExperimentDraft{mustDraft(t)})
		}},
		"Dismiss":    {prepare, func(s *Store) error { return s.Dismiss(ctx, finding.ID) }},
		"Findings":   {prepare, func(s *Store) error { _, err := s.Findings(ctx, ""); return err }},
		"Grudges":    {prepare, func(s *Store) error { _, err := s.Grudges(ctx, 1); return err }},
		"LatestScan": {prepareFull, func(s *Store) error { _, err := s.LatestScan(ctx); return err }},
		"ScanByID":   {prepareFull, func(s *Store) error { _, err := s.ScanByID(ctx, 1); return err }},
	}
	for name, tc := range ops {
		t.Run(name, func(t *testing.T) {
			if steps := sweepFailures(t, tc.setup, tc.op); steps == 0 {
				t.Fatal("operation performed no database steps")
			}
		})
	}
}

func TestEncodingFailuresAreReported(t *testing.T) {
	fact := mustFact(t, "r", "k", 1)
	finding := mustFinding(t, "c", "r", fact)
	orig := jsonMarshal
	defer func() { jsonMarshal = orig }()
	jsonMarshal = func(any) ([]byte, error) { return nil, errors.New("boom") }
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	if err := s.RecordFacts(ctx, scan, []contracts.Fact{fact}); err == nil {
		t.Error("RecordFacts ignored an encoding failure")
	}
	if _, err := s.RecordFindings(ctx, scan, []contracts.Finding{finding}); err == nil {
		t.Error("RecordFindings ignored an encoding failure")
	}
	if err := s.RecordStories(ctx, scan, []contracts.Story{validStory(t)}); err == nil {
		t.Error("RecordStories ignored an encoding failure")
	}
	if err := s.Audit(mustEvent(t, t0, "k", nil)); err == nil {
		t.Error("Audit ignored an encoding failure")
	}
}

func TestRecordFactsRejectsIncompleteFacts(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	good := mustFact(t, "r", "k", 1)
	noKey, noID := good, good
	noKey.Key = ""
	noID.ID = ""
	for name, f := range map[string]contracts.Fact{"no key": noKey, "no id": noID} {
		if err := s.RecordFacts(ctx, scan, []contracts.Fact{f}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestUndecodableRowsAreReported(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	// Relax NOT NULL / types so rows the app would never write can exist.
	for _, q := range []string{
		`DROP TABLE facts`,
		`CREATE TABLE facts (scan_id BIGINT, fact_id TEXT, data TEXT)`,
		`INSERT INTO facts VALUES (1, 'f', NULL)`,
		`INSERT INTO audit_events (id, at, kind, actor, payload) VALUES (1, 'not-a-number', 'k', 'a', '{}')`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := s.LatestScan(ctx); err == nil {
		t.Error("NULL fact data accepted")
	}
	if _, err := s.AuditLog().Events(ctx); err == nil {
		t.Error("non-numeric audit time accepted")
	}
	if _, err := s.db.Exec(`INSERT INTO findings (id, check_id, resource_id, severity, status, first_seen, last_seen, times_seen, last_scan_id, data) VALUES ('x','c','r','high','open',1,1,'many',?, '{}')`, scan); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Findings(ctx, ""); err == nil {
		t.Error("non-numeric times_seen accepted")
	}
}

func TestRecordFactsRejectsFactWithoutResource(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	f := mustFact(t, "r", "k", 1)
	f.Resource = contracts.ResourceRef{}
	if err := s.RecordFacts(ctx, scan, []contracts.Fact{f}); err == nil {
		t.Fatal("fact without a valid resource accepted")
	}
}

// terraformFinding is a finding on a Terraform resource.
func terraformFinding(t *testing.T, checkID, address string) contracts.Finding {
	t.Helper()
	r := contracts.ResourceRef{Provider: contracts.ProviderTerraform, Kind: "aws_db_instance", ID: address}
	fact, err := contracts.NewFact(r, "k", 1, "tf", t0)
	if err != nil {
		t.Fatal(err)
	}
	meta := contracts.CheckMeta{ID: checkID, Title: "t", Provider: "aws", ResourceKinds: []string{r.Kind}, DefaultSeverity: contracts.SeverityHigh, Docs: "d"}
	f, err := contracts.NewFinding(meta, r, contracts.FindingInput{Detail: "d", Evidence: []string{fact.ID}, BlastRadius: "b", Remediation: "r"})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestScopedScanOnlyFixesFindingsOfTheProvidersItRan(t *testing.T) {
	s, _ := newTestStore(t)
	aws := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	tf := terraformFinding(t, "check.t", "aws_db_instance.main")

	scan1, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, scan1, []contracts.Finding{aws, tf}); err != nil {
		t.Fatal(err)
	}
	// A Terraform-only scan that no longer sees its finding.
	scan2, _ := s.StartScan(ctx)
	d, err := s.RecordFindings(ctx, scan2, nil, contracts.ProviderTerraform)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{tf.ID}, d.Fixed); diff != "" {
		t.Fatalf("fixed (-want +got):\n%s", diff)
	}
	open, _ := s.Findings(ctx, StatusOpen)
	if len(open) != 1 || open[0].Finding.ID != aws.ID {
		t.Fatalf("the AWS finding must stay open after a Terraform-only scan, open = %+v", open)
	}
	// An AWS+K8s scan leaves Terraform findings alone.
	scan3, _ := s.StartScan(ctx)
	d3, err := s.RecordFindings(ctx, scan3, nil, contracts.ProviderAWS, contracts.ProviderK8s)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{aws.ID}, d3.Fixed); diff != "" {
		t.Fatalf("fixed (-want +got):\n%s", diff)
	}
}

func TestScopedScanRejectsAnUnknownProvider(t *testing.T) {
	s, _ := newTestStore(t)
	scan, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, scan, nil, contracts.Provider("gcp")); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestScopedScanReportsUndecodableOpenFindings(t *testing.T) {
	s, _ := newTestStore(t)
	scan1, _ := s.StartScan(ctx)
	a := mustFinding(t, "check.a", "r1", mustFact(t, "r1", "k", 1))
	_, _ = s.RecordFindings(ctx, scan1, []contracts.Finding{a})
	if _, err := s.db.ExecContext(ctx, `UPDATE findings SET data = 'not json'`); err != nil {
		t.Fatal(err)
	}
	scan2, _ := s.StartScan(ctx)
	if _, err := s.RecordFindings(ctx, scan2, nil, contracts.ProviderAWS); err == nil {
		t.Fatal("undecodable finding not reported")
	}
}
