//go:build integration

package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/config"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/terraform"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// scanTerraform builds the registered terraform scout from YAML config, as
// timmy scan will, runs it over real fixture files and indexes the facts.
func scanTerraform(t *testing.T, files ...string) (*contracts.FactIndex, error) {
	t.Helper()
	var paths []string
	for _, f := range files {
		abs, err := filepath.Abs(filepath.Join("..", "fixtures", "terraform", f))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, fmt.Sprintf("%q", abs))
	}
	cfg, err := config.Parse([]byte("scouts:\n  terraform:\n    enabled: true\n    state_files: [" + strings.Join(paths, ", ") + "]\n"))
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
	var mu sync.Mutex
	ix := contracts.NewFactIndex()
	err = s.Collect(context.Background(), func(f contracts.Fact) {
		mu.Lock()
		defer mu.Unlock()
		ix.Add(f)
	})
	return ix, err
}

func mustFact(t *testing.T, ix *contracts.FactIndex, id, key string) contracts.Fact {
	t.Helper()
	f, ok := factByIDKey(ix, id, key)
	if !ok {
		t.Fatalf("no fact %s %s", id, key)
	}
	return f
}

func TestTerraformScoutBadPlanEndToEnd(t *testing.T) {
	ix, err := scanTerraform(t, "plan_bad.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustFact(t, ix, "aws_db_instance.main", "multi_az"); got.Value != false {
		t.Errorf("multi_az = %v", got.Value)
	}
	if got, _ := mustFact(t, ix, "aws_db_instance.main", "backup.retention_days").Int(); got != 0 {
		t.Errorf("retention = %d", got)
	}
	if got, _ := mustFact(t, ix, "aws_db_instance.main", "read_replicas.count").Int(); got != 1 {
		t.Errorf("replicas = %d", got)
	}
	// Bucket joined to its versioning resource purely through plan configuration references.
	if got, _ := mustFact(t, ix, "aws_s3_bucket.logs", "versioning.status").Str(); got != "Suspended" {
		t.Errorf("versioning = %q", got)
	}
	if got, _ := mustFact(t, ix, "module.web.aws_autoscaling_group.web", "azs").Strings(); !cmp.Equal(got, []string{"eu-west-1a"}) {
		t.Errorf("azs = %v", got)
	}
	if got, _ := mustFact(t, ix, "module.web.aws_elasticache_replication_group.sessions", "automatic_failover").Bool(); got {
		t.Error("automatic_failover should be false")
	}
	src := mustFact(t, ix, "aws_db_instance.main", "tf.source")
	m, _ := src.Value.(map[string]any)
	if m["address"] != "aws_db_instance.main" || m["document"] != "plan" || !strings.HasSuffix(fmt.Sprint(m["file"]), "plan_bad.json") {
		t.Errorf("tf.source = %v", src.Value)
	}
	if got := ix.ByKind("ec2.nat_gateway"); len(got) != 2 {
		t.Errorf("nat gateways = %v", got)
	}
}

func TestTerraformScoutGoodPlanAndStateTogether(t *testing.T) {
	ix, err := scanTerraform(t, "plan_good.json", "state_good.json", "state_bad.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := mustFact(t, ix, "aws_db_instance.main", "backup.retention_days").Int(); got != 14 {
		t.Errorf("retention = %d", got)
	}
	if got, _ := mustFact(t, ix, "aws_rds_cluster.ledger", "multi_az").Bool(); !got {
		t.Error("cluster should be multi-AZ")
	}
	if got, _ := mustFact(t, ix, "module.data.aws_s3_bucket.archive", "public_access_block.restrict_public_buckets").Bool(); !got {
		t.Error("archive bucket should restrict public buckets")
	}
	if got, _ := mustFact(t, ix, "aws_db_instance.legacy", "backup.pitr_enabled").Bool(); got {
		t.Error("legacy instance must not claim PITR")
	}
	ref := mustFact(t, ix, "aws_db_instance.legacy", "engine").Resource
	if ref.Provider != contracts.ProviderTerraform || ref.Kind != "rds.db_instance" || ref.Tags["timmy"] != "never" {
		t.Errorf("ref = %+v", ref)
	}
}

func TestTerraformScoutReportsBrokenFilesButKeepsGoodOnes(t *testing.T) {
	ix, err := scanTerraform(t, "no_such_file.json", "state_good.json")
	if err == nil || !strings.Contains(err.Error(), "no_such_file.json") {
		t.Fatalf("err = %v, want it to name the missing file", err)
	}
	if ix.Len() == 0 {
		t.Error("facts from the readable file were lost")
	}
}

func TestTerraformScoutResolvesEnvironmentFromEnvTag(t *testing.T) {
	ix, err := scanTerraform(t, "plan_bad.json", "state_bad.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustFact(t, ix, "aws_db_instance.main", "engine").Resource.Environment; got != "prod" {
		t.Errorf("env of tagged instance = %q, want prod", got)
	}
	if got := mustFact(t, ix, "aws_db_instance.legacy", "engine").Resource.Environment; got != "" {
		t.Errorf("env of untagged instance = %q, want empty", got)
	}
}
