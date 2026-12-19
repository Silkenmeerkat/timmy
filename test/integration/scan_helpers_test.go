//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/memory"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

// scanNow is the clock every scan e2e test runs on (SOURCE_DATE_EPOCH): a
// Monday morning, so the Referee's business-hours policy is satisfied.
var scanNow = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

// project is a working directory with a timmy.yaml, scanned by the real binary.
type project struct {
	t   *testing.T
	dir string
	env []string
}

func newProject(t *testing.T) *project {
	t.Helper()
	return &project{t: t, dir: t.TempDir(), env: []string{"SOURCE_DATE_EPOCH=" + strconv.FormatInt(scanNow.Unix(), 10)}}
}

// config writes timmy.yaml: the common settings plus extra YAML.
func (p *project) config(level int, extra string) {
	p.t.Helper()
	yaml := fmt.Sprintf(`level: %d
environments:
  staging: {}
  prod: {protected: true}
policy:
  business_hours_only: false
outputs:
  formats: [md, json]
  out_dir: %s
`, level, filepath.Join(p.dir, "out")) + extra
	if err := os.WriteFile(filepath.Join(p.dir, "timmy.yaml"), []byte(yaml), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) run(args ...string) harness.Result {
	p.t.Helper()
	return harness.Run(p.t, p.dir, p.env, args...)
}

func (p *project) out(name string) string { return filepath.Join(p.dir, "out", name) }

func (p *project) read(name string) []byte {
	p.t.Helper()
	b, err := os.ReadFile(p.out(name))
	if err != nil {
		p.t.Fatal(err)
	}
	return b
}

// jsonReport is the part of report.json the tests look at.
type jsonReport struct {
	ScanID   string `json:"scan_id"`
	Findings []struct {
		ID       string `json:"id"`
		CheckID  string `json:"check_id"`
		Resource struct {
			ID string `json:"id"`
		} `json:"resource"`
	} `json:"findings"`
	Grudges []struct {
		Finding   struct{ ID string }
		TimesSeen int `json:"times_seen"`
	} `json:"grudges"`
	Drafts []json.RawMessage `json:"drafts"`
}

func (p *project) report() jsonReport {
	p.t.Helper()
	var r jsonReport
	if err := json.Unmarshal(p.read("report.json"), &r); err != nil {
		p.t.Fatal(err)
	}
	return r
}

// memory opens the database the scans wrote, for assertions.
func (p *project) memory() *memory.Store {
	p.t.Helper()
	s, err := memory.Open(context.Background(), "sqlite://"+filepath.Join(p.dir, ".timmy", "timmy.db"), contracts.FixedClock(scanNow))
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { _ = s.Close() })
	return s
}

func (p *project) auditKinds() map[string]int {
	p.t.Helper()
	events, err := p.memory().AuditLog().Events(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	return kinds
}

func (p *project) openFindingResources() []string {
	p.t.Helper()
	open, err := p.memory().Findings(context.Background(), memory.StatusOpen)
	if err != nil {
		p.t.Fatal(err)
	}
	var ids []string
	for _, f := range open {
		ids = append(ids, f.Finding.Resource.ID)
	}
	return ids
}

// writePlan writes plan.json, a minimal Terraform plan holding RDS instances: name -> multi_az.
func (p *project) writePlan(dbs map[string]bool) string {
	p.t.Helper()
	return p.writePlanFile("plan.json", planOf(dbs, "staging"))
}

func (p *project) writePlanFile(name string, plan map[string]any) string {
	p.t.Helper()
	b, err := json.Marshal(plan)
	if err != nil {
		p.t.Fatal(err)
	}
	path := filepath.Join(p.dir, name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		p.t.Fatal(err)
	}
	return path
}

// planOf is a Terraform plan whose only problem is single-AZ databases.
func planOf(dbs map[string]bool, env string) map[string]any {
	var resources []map[string]any
	for name, multiAZ := range dbs {
		resources = append(resources, map[string]any{
			"address": "aws_db_instance." + name, "mode": "managed", "type": "aws_db_instance", "name": name,
			"provider_name": "registry.terraform.io/hashicorp/aws",
			"values": map[string]any{
				"identifier": name, "engine": "postgres", "multi_az": multiAZ, "backup_retention_period": 7,
				"deletion_protection": true, "storage_encrypted": true, "tags": map[string]string{"env": env}, "tags_all": map[string]string{"env": env},
			},
		})
	}
	return map[string]any{
		"format_version": "1.2", "terraform_version": "1.9.5",
		"planned_values": map[string]any{"root_module": map[string]any{"resources": resources}},
	}
}

func resourcesOf(r jsonReport) []string {
	var ids []string
	for _, f := range r.Findings {
		ids = append(ids, f.Resource.ID)
	}
	return ids
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if strings.HasSuffix(x, s) {
			return true
		}
	}
	return false
}
