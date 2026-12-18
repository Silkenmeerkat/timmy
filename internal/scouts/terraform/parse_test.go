package terraform

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func addresses(d *document) []string {
	var out []string
	for _, r := range d.resources {
		out = append(out, r.Address)
	}
	return out
}

func TestParsePlanRecursesModulesAndSkipsDataAndDeletes(t *testing.T) {
	d, err := parse(fixture(t, "plan_bad.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.kind != kindPlan {
		t.Errorf("kind = %q, want plan", d.kind)
	}
	want := []string{
		"aws_db_instance.main", "aws_db_instance.reader", "aws_s3_bucket.logs", "aws_s3_bucket.assets",
		"aws_s3_bucket_versioning.logs", "aws_s3_bucket_public_access_block.logs",
		"aws_s3_bucket_lifecycle_configuration.logs", "aws_nat_gateway.egress", "aws_instance.ignored",
		"module.web.aws_autoscaling_group.web", "module.web.aws_elasticache_replication_group.sessions",
		"module.web.module.deep.aws_nat_gateway.spare[0]",
	}
	if diff := cmp.Diff(want, addresses(d)); diff != "" {
		t.Errorf("addresses (-want +got):\n%s", diff)
	}
}

func TestParsePlanCarriesChangesAndModule(t *testing.T) {
	d, err := parse(fixture(t, "plan_bad.json"))
	if err != nil {
		t.Fatal(err)
	}
	byAddr := map[string]resource{}
	for _, r := range d.resources {
		byAddr[r.Address] = r
	}
	main := byAddr["aws_db_instance.main"]
	if diff := cmp.Diff([]string{"create"}, main.Actions); diff != "" {
		t.Errorf("actions (-want +got):\n%s", diff)
	}
	if main.Type != "aws_db_instance" || main.Name != "main" || main.Module != "" {
		t.Errorf("main = %+v", main)
	}
	if got := byAddr["aws_db_instance.reader"].Unknown["backup_retention_period"]; got != true {
		t.Errorf("reader unknown = %v, want true", got)
	}
	if got := byAddr["aws_s3_bucket.assets"].Actions; got != nil {
		t.Errorf("resource without change has actions %v", got)
	}
	deep := byAddr["module.web.module.deep.aws_nat_gateway.spare[0]"]
	if deep.Module != "module.web.module.deep" {
		t.Errorf("module = %q", deep.Module)
	}
}

func TestParsePlanConfigurationReferences(t *testing.T) {
	d, err := parse(fixture(t, "plan_bad.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := d.refs["aws_s3_bucket_versioning.logs"]
	want := []string{"aws_s3_bucket.logs.id", "aws_s3_bucket.logs"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("refs (-want +got):\n%s", diff)
	}
	if got := d.refs["module.web.aws_autoscaling_group.web"]; len(got) != 0 {
		t.Errorf("unexpected refs %v", got)
	}
}

func TestParseModuleCallReferencesArePrefixed(t *testing.T) {
	doc := `{"format_version":"1.2","planned_values":{"root_module":{}},"configuration":{"root_module":{"module_calls":{"m":{"module":{
	  "resources":[{"address":"aws_s3_bucket_versioning.v","mode":"managed","type":"aws_s3_bucket_versioning","name":"v",
	    "expressions":{"bucket":{"references":["aws_s3_bucket.b.id","var.x"]}}}],
	  "module_calls":{"n":{"module":{"resources":[{"address":"aws_s3_bucket_versioning.w","mode":"managed","type":"aws_s3_bucket_versioning","name":"w",
	    "expressions":{"bucket":{"references":["aws_s3_bucket.c"]}}}]}}}}}}}}}`
	d, err := parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"module.m.aws_s3_bucket_versioning.v":          {"module.m.aws_s3_bucket.b.id", "module.m.var.x"},
		"module.m.module.n.aws_s3_bucket_versioning.w": {"module.m.module.n.aws_s3_bucket.c"},
	}
	if diff := cmp.Diff(want, d.refs); diff != "" {
		t.Errorf("refs (-want +got):\n%s", diff)
	}
}

func TestParseState(t *testing.T) {
	d, err := parse(fixture(t, "state_good.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.kind != kindState {
		t.Errorf("kind = %q, want state", d.kind)
	}
	want := []string{
		"module.data.aws_s3_bucket.archive", "module.data.aws_s3_bucket_versioning.archive",
		"module.data.aws_s3_bucket_public_access_block.archive",
	}
	if diff := cmp.Diff(want, addresses(d)); diff != "" {
		t.Errorf("addresses (-want +got):\n%s", diff)
	}
	if d.resources[0].Module != "module.data" || d.resources[0].Unknown != nil {
		t.Errorf("state resource = %+v", d.resources[0])
	}
}

func TestParseEmptyState(t *testing.T) {
	d, err := parse([]byte(`{"format_version":"1.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.kind != kindState || len(d.resources) != 0 {
		t.Errorf("doc = %+v", d)
	}
}

func TestParseIndexedResourceKeepsAddress(t *testing.T) {
	d, err := parse([]byte(`{"format_version":"1.0","values":{"root_module":{"resources":[
	  {"address":"aws_nat_gateway.n[\"a\"]","mode":"managed","type":"aws_nat_gateway","name":"n","index":"a","values":{}}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{`aws_nat_gateway.n["a"]`}, addresses(d)); diff != "" {
		t.Errorf("addresses (-want +got):\n%s", diff)
	}
}

func TestParseRejectsBadDocuments(t *testing.T) {
	tests := []struct {
		name, in, wantErr string
	}{
		{"not json", `nope`, "invalid"},
		{"not terraform output", `{"hello":"world"}`, "format version"},
		{"unsupported major version", `{"format_version":"9.0","values":{}}`, "format version"},
		{"plan with bad change", `{"format_version":"1.2","planned_values":{},"resource_changes":"x"}`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parse([]byte(tt.in))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
