package terraform

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// observed parses a fixture and returns, per resource address, its kind and
// facts as plain JSON-normalised values.
func observed(t *testing.T, name string) map[string]observation {
	t.Helper()
	d, err := parse(fixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]observation{}
	for _, o := range d.observations("tf/" + name) {
		out[o.ref.ID] = o
	}
	return out
}

func factMap(t *testing.T, o observation) map[string]any {
	t.Helper()
	m := map[string]any{}
	for _, kv := range o.facts {
		m[kv.key] = kv.value
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var norm map[string]any
	if err := json.Unmarshal(b, &norm); err != nil {
		t.Fatal(err)
	}
	return norm
}

// wantFacts compares got's facts (without tf.source) with a JSON object.
func wantFacts(t *testing.T, os map[string]observation, address, kind, wantJSON string) {
	t.Helper()
	o, ok := os[address]
	if !ok {
		t.Fatalf("no observation for %s", address)
	}
	if o.ref.Kind != kind || o.ref.Provider != contracts.ProviderTerraform {
		t.Errorf("%s ref = %+v, want terraform/%s", address, o.ref, kind)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	got := factMap(t, o)
	delete(got, "tf.source")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("%s facts (-want +got):\n%s", address, diff)
	}
}

func TestBadPlanObservations(t *testing.T) {
	o := observed(t, "plan_bad.json")
	if len(o) != 8 {
		t.Errorf("observed %d resources, want 8 (joined and unsupported types are not resources)", len(o))
	}
	wantFacts(t, o, "aws_db_instance.main", "rds.db_instance", `{
	  "engine":"postgres","multi_az":false,"backup.retention_days":0,"backup.pitr_enabled":false,
	  "deletion_protection":false,"read_replicas.count":1,"storage_encrypted":false}`)
	// backup_retention_period is unknown until apply, so no retention or PITR claim is made.
	wantFacts(t, o, "aws_db_instance.reader", "rds.db_instance", `{
	  "engine":"postgres","multi_az":false,"deletion_protection":false,"read_replicas.count":0,"storage_encrypted":false}`)
	wantFacts(t, o, "aws_s3_bucket.logs", "s3.bucket", `{
	  "versioning.status":"Suspended","public_access_block.block_public_acls":true,
	  "public_access_block.block_public_policy":false,"public_access_block.ignore_public_acls":true,
	  "public_access_block.restrict_public_buckets":false,"lifecycle.rules_count":2,"object_lock.enabled":false}`)
	wantFacts(t, o, "aws_s3_bucket.assets", "s3.bucket", `{
	  "versioning.status":"Disabled","public_access_block.block_public_acls":false,
	  "public_access_block.block_public_policy":false,"public_access_block.ignore_public_acls":false,
	  "public_access_block.restrict_public_buckets":false,"lifecycle.rules_count":0,"object_lock.enabled":false}`)
	wantFacts(t, o, "module.web.aws_autoscaling_group.web", "ec2.autoscaling_group", `{
	  "min_size":1,"max_size":1,"desired":1,"azs":["eu-west-1a"],"health_check_type":"EC2","load_balancer.attached":true}`)
	wantFacts(t, o, "module.web.aws_elasticache_replication_group.sessions", "elasticache.replication_group", `{
	  "num_nodes":1,"automatic_failover":false,"multi_az":false}`)
	wantFacts(t, o, "aws_nat_gateway.egress", "ec2.nat_gateway", `{"subnet_id":"subnet-0a1b2c","connectivity_type":"public"}`)
	wantFacts(t, o, `module.web.module.deep.aws_nat_gateway.spare[0]`, "ec2.nat_gateway", `{"subnet_id":"subnet-0d4e5f","connectivity_type":"private"}`)
}

func TestGoodPlanObservations(t *testing.T) {
	o := observed(t, "plan_good.json")
	wantFacts(t, o, "aws_db_instance.main", "rds.db_instance", `{
	  "engine":"postgres","multi_az":true,"backup.retention_days":14,"backup.pitr_enabled":true,
	  "deletion_protection":true,"read_replicas.count":0,"storage_encrypted":true}`)
	wantFacts(t, o, "aws_rds_cluster.ledger", "rds.db_cluster", `{
	  "engine":"aurora-postgresql","multi_az":true,"backup.retention_days":7,"backup.pitr_enabled":true,
	  "deletion_protection":true,"storage_encrypted":true}`)
	wantFacts(t, o, "aws_s3_bucket.data", "s3.bucket", `{
	  "versioning.status":"Enabled","public_access_block.block_public_acls":true,
	  "public_access_block.block_public_policy":true,"public_access_block.ignore_public_acls":true,
	  "public_access_block.restrict_public_buckets":true,"lifecycle.rules_count":1,"object_lock.enabled":true}`)
	wantFacts(t, o, "module.web.aws_autoscaling_group.web", "ec2.autoscaling_group", `{
	  "min_size":3,"max_size":9,"desired":3,"azs":["eu-west-1a","eu-west-1b","eu-west-1c"],"health_check_type":"ELB","load_balancer.attached":true}`)
	wantFacts(t, o, "module.web.aws_elasticache_replication_group.sessions", "elasticache.replication_group", `{
	  "num_nodes":6,"automatic_failover":true,"multi_az":true}`)
	wantFacts(t, o, "aws_nat_gateway.a", "ec2.nat_gateway", `{"subnet_id":"subnet-aaa","connectivity_type":"public"}`)
}

func TestBadStateObservations(t *testing.T) {
	o := observed(t, "state_bad.json")
	wantFacts(t, o, "aws_db_instance.legacy", "rds.db_instance", `{
	  "engine":"mysql","multi_az":false,"backup.retention_days":0,"backup.pitr_enabled":false,
	  "deletion_protection":false,"read_replicas.count":1,"storage_encrypted":false}`)
	wantFacts(t, o, "aws_db_instance.legacy_replica", "rds.db_instance", `{
	  "engine":"mysql","multi_az":false,"backup.retention_days":0,"backup.pitr_enabled":false,
	  "deletion_protection":false,"read_replicas.count":0,"storage_encrypted":false}`)
	// Legacy inline versioning block on the bucket itself.
	wantFacts(t, o, "aws_s3_bucket.uploads", "s3.bucket", `{
	  "versioning.status":"Disabled","public_access_block.block_public_acls":false,
	  "public_access_block.block_public_policy":false,"public_access_block.ignore_public_acls":false,
	  "public_access_block.restrict_public_buckets":false,"lifecycle.rules_count":0,"object_lock.enabled":false}`)
	if got := o["aws_s3_bucket.public"].facts; len(got) == 0 {
		t.Fatal("no facts for public bucket")
	}
	if got := factMap(t, o["aws_s3_bucket.public"])["versioning.status"]; got != "Enabled" {
		t.Errorf("legacy versioning.enabled=true gave %v, want Enabled", got)
	}
}

func TestGoodStateJoinsByBucketNameInsideModule(t *testing.T) {
	o := observed(t, "state_good.json")
	wantFacts(t, o, "module.data.aws_s3_bucket.archive", "s3.bucket", `{
	  "versioning.status":"Enabled","public_access_block.block_public_acls":true,
	  "public_access_block.block_public_policy":true,"public_access_block.ignore_public_acls":true,
	  "public_access_block.restrict_public_buckets":true,"lifecycle.rules_count":0,"object_lock.enabled":true}`)
}

func TestResourceRefCarriesTags(t *testing.T) {
	o := observed(t, "plan_bad.json")
	if diff := cmp.Diff(map[string]string{"env": "prod", "team": "orders"}, o["aws_db_instance.main"].ref.Tags); diff != "" {
		t.Errorf("tags (-want +got):\n%s", diff)
	}
	s := observed(t, "state_bad.json")
	if diff := cmp.Diff(map[string]string{"timmy": "never"}, s["aws_db_instance.legacy"].ref.Tags); diff != "" {
		t.Errorf("tags (-want +got):\n%s", diff)
	}
	if o["aws_nat_gateway.egress"].ref.Tags != nil {
		t.Errorf("untagged resource has tags %v", o["aws_nat_gateway.egress"].ref.Tags)
	}
}

func TestTfSourceFact(t *testing.T) {
	o := observed(t, "plan_bad.json")
	got := ""
	for _, kv := range o["aws_db_instance.main"].facts {
		if kv.key == "tf.source" {
			b, _ := json.Marshal(kv.value)
			got = string(b)
		}
	}
	want := `{"actions":["create"],"address":"aws_db_instance.main","document":"plan","file":"tf/plan_bad.json","type":"aws_db_instance"}`
	if got != want {
		t.Errorf("tf.source = %s, want %s", got, want)
	}
	mod := ""
	for _, kv := range o["module.web.aws_autoscaling_group.web"].facts {
		if kv.key == "tf.source" {
			b, _ := json.Marshal(kv.value)
			mod = string(b)
		}
	}
	wantMod := `{"address":"module.web.aws_autoscaling_group.web","document":"plan","file":"tf/plan_bad.json","module":"module.web","type":"aws_autoscaling_group"}`
	if mod != wantMod {
		t.Errorf("tf.source = %s, want %s", mod, wantMod)
	}
}
