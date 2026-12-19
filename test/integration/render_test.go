//go:build integration

package integration

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/internal/render/formats"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

var updateRenderGoldens = flag.Bool("update-render", false, "rewrite report renderer goldens")

var renderCheckOnce sync.Once

// registerRenderChecks registers the checks the report's findings come from,
// as the engine would, so the renderers can read their tags and serious flag.
func registerRenderChecks(t *testing.T) map[string]contracts.CheckMeta {
	t.Helper()
	metas := map[string]contracts.CheckMeta{
		"tf.rds.backup":    {ID: "tf.rds.backup", Title: "RDS has no backups", Provider: "terraform", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityCritical, Tags: []string{"backup"}, Serious: true, Docs: "Automated backups let you restore after data loss."},
		"tf.rds.multi_az":  {ID: "tf.rds.multi_az", Title: "RDS is single-AZ", Provider: "terraform", ResourceKinds: []string{"rds.db_instance"}, DefaultSeverity: contracts.SeverityHigh, Tags: []string{"availability"}, Docs: "Multi-AZ survives the loss of one zone."},
		"tf.s3.versioning": {ID: "tf.s3.versioning", Title: "Bucket versioning is not enabled", Provider: "terraform", ResourceKinds: []string{"s3.bucket"}, DefaultSeverity: contracts.SeverityMedium, Tags: []string{"data"}, Docs: "Versioning protects against overwrites and deletes."},
	}
	renderCheckOnce.Do(func() {
		for _, m := range metas {
			check.Register(check.Func(m, func(*contracts.FactIndex) ([]contracts.Finding, error) { return nil, nil }))
		}
	})
	return metas
}

// scanBadPlan runs the real terraform scout over the bad plan fixture, with
// the path relative to this directory so tf.source (and the goldens) do not
// depend on the checkout location.
func scanBadPlan(t *testing.T) *contracts.FactIndex {
	t.Helper()
	cfg, err := config.Parse([]byte("scouts:\n  terraform:\n    enabled: true\n    state_files: [\"../fixtures/terraform/plan_bad.json\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	factory, ok := scout.Lookup("terraform")
	if !ok {
		t.Fatal("terraform scout not registered")
	}
	s, err := factory(cfg, scout.Env{Clock: contracts.FixedClock(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))})
	if err != nil {
		t.Fatal(err)
	}
	ix := contracts.NewFactIndex()
	if err := s.Collect(context.Background(), func(f contracts.Fact) { ix.Add(f) }); err != nil {
		t.Fatal(err)
	}
	return ix
}

func renderFinding(t *testing.T, ix *contracts.FactIndex, meta contracts.CheckMeta, addr, factKey, detail string) contracts.Finding {
	t.Helper()
	ev, ok := factByIDKey(ix, addr, factKey)
	if !ok {
		t.Fatalf("scout produced no %s fact for %s", factKey, addr)
	}
	f, err := contracts.NewFinding(meta, ev.Resource, contracts.FindingInput{
		Detail: detail, Evidence: []string{ev.ID},
		BlastRadius: "orders cannot be recovered or served", Remediation: "set it in the Terraform resource and re-apply",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestRenderAllFormatsToOutDir renders a realistic report (real scout facts,
// real findings shape) to every format in an out_dir and compares each file
// with its golden. timmy report/scan will call the same WriteAll in M2.
func TestRenderAllFormatsToOutDir(t *testing.T) {
	metas := registerRenderChecks(t)
	ix := scanBadPlan(t)
	backup := renderFinding(t, ix, metas["tf.rds.backup"], "aws_db_instance.main", "backup.retention_days", "backup retention is 0 days")
	multiAZ := renderFinding(t, ix, metas["tf.rds.multi_az"], "aws_db_instance.main", "multi_az", "multi_az is false")
	bucket := renderFinding(t, ix, metas["tf.s3.versioning"], "aws_s3_bucket.logs", "versioning.status", "versioning status is Suspended")
	report := render.Report{
		ScanID:      "scan-integration",
		GeneratedAt: time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC),
		Attitude:    2,
		FactCount:   len(ix.All()),
		Facts:       ix.All(),
		Findings:    []contracts.Finding{bucket, multiAZ, backup},
		Stories: []contracts.Story{
			{FindingIDs: []string{backup.ID}, Rank: 1, Headline: "The main database has no backups", Narrative: "Backup retention is zero, so nothing can be restored.", Voice: "Not joking: the main database keeps no backups.", CitedFactIDs: backup.Evidence},
			{FindingIDs: []string{multiAZ.ID}, Rank: 2, Headline: "One zone away from an outage", Narrative: "The main database runs in a single availability zone.", CitedFactIDs: multiAZ.Evidence},
		},
		Grudges: []render.Grudge{{Finding: bucket, TimesSeen: 4, FirstSeen: time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)}},
	}

	rs, err := formats.Select([]string{"md", "html", "json"})
	if err != nil {
		t.Fatal(err)
	}
	// SARIF gets the scan's fact index so findings carry tf.source locations.
	rs = append(rs, formats.SARIF())
	out := filepath.Join(t.TempDir(), "out_dir")
	paths, err := formats.WriteAll(out, report, rs)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 4 {
		t.Fatalf("wrote %v", paths)
	}
	for _, p := range paths {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		golden := filepath.Join("testdata", "render", filepath.Base(p))
		if *updateRenderGoldens {
			if err := os.WriteFile(golden, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%v (run with -update-render)", err)
		}
		if diff := cmp.Diff(string(want), string(got)); diff != "" {
			t.Errorf("%s differs from golden (-want +got):\n%s", filepath.Base(p), diff)
		}
	}
}
