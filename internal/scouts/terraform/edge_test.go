package terraform

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// plan builds a minimal plan document from resource JSON objects, an
// after_unknown map per address, and optional configuration JSON.
func plan(resources []string, unknown map[string]string, config string) []byte {
	res, changes := "", ""
	for i, r := range resources {
		if i > 0 {
			res += ","
		}
		res += r
	}
	first := true
	for _, addr := range sortedKeys(unknown) {
		if !first {
			changes += ","
		}
		first = false
		changes += fmt.Sprintf(`{"address":%q,"change":{"actions":["create"],"after_unknown":%s}}`, addr, unknown[addr])
	}
	if config == "" {
		config = `{"root_module":{}}`
	}
	return []byte(fmt.Sprintf(`{"format_version":"1.2","planned_values":{"root_module":{"resources":[%s]}},"resource_changes":[%s],"configuration":%s}`, res, changes, config))
}

func res(typ, name, values string) string {
	return fmt.Sprintf(`{"address":"%s.%s","mode":"managed","type":"%s","name":"%s","values":%s}`, typ, name, typ, name, values)
}

func observeDoc(t *testing.T, doc []byte) map[string]observation {
	t.Helper()
	d, err := parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]observation{}
	for _, o := range d.observations("p.json") {
		out[o.ref.ID] = o
	}
	return out
}

func keysOf(t *testing.T, o observation) []string {
	t.Helper()
	m := factMap(t, o)
	delete(m, "tf.source")
	return sortedKeys(m)
}

func TestASGEdgeCases(t *testing.T) {
	o := observeDoc(t, plan(
		[]string{res("aws_autoscaling_group", "a", `{"min_size":2,"max_size":4,"vpc_zone_identifier":["subnet-1"]}`)},
		map[string]string{"aws_autoscaling_group.a": `{"desired_capacity":true}`}, ""))
	got := o["aws_autoscaling_group.a"]
	// No availability_zones: spread cannot be known from the state, so no azs fact.
	// desired_capacity unknown: no desired fact. health_check_type defaults to EC2.
	if diff := cmp.Diff([]string{"health_check_type", "load_balancer.attached", "max_size", "min_size"}, keysOf(t, got)); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	if v := factMap(t, got)["health_check_type"]; v != "EC2" {
		t.Errorf("health_check_type = %v, want EC2", v)
	}
}

func TestASGUnknownAZsAreNotClaimed(t *testing.T) {
	o := observeDoc(t, plan(
		[]string{res("aws_autoscaling_group", "a", `{"min_size":1,"max_size":2,"desired_capacity":1,"health_check_type":"ELB"}`)},
		map[string]string{"aws_autoscaling_group.a": `{"availability_zones":true,"min_size":true}`}, ""))
	if diff := cmp.Diff([]string{"desired", "health_check_type", "load_balancer.attached", "max_size"}, keysOf(t, o["aws_autoscaling_group.a"])); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
}

func TestElastiCacheNodeCounts(t *testing.T) {
	tests := []struct {
		name, values string
		unknown      string
		want         any
	}{
		{"explicit cluster count", `{"num_cache_clusters":3,"num_node_groups":9}`, `{}`, 3.0},
		{"only replicas per group", `{"replicas_per_node_group":2}`, `{}`, 3.0},
		{"only node groups", `{"num_node_groups":2}`, `{}`, 2.0},
		{"nothing configured", `{}`, `{}`, nil},
		{"unknown count", `{"num_cache_clusters":3}`, `{"num_cache_clusters":true}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := observeDoc(t, plan([]string{res("aws_elasticache_replication_group", "r", tt.values)},
				map[string]string{"aws_elasticache_replication_group.r": tt.unknown}, ""))
			got, present := factMap(t, o["aws_elasticache_replication_group.r"])["num_nodes"]
			if tt.want == nil {
				if present {
					t.Errorf("num_nodes = %v, want no fact", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("num_nodes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNATGatewayUnknownSubnetAndDefaultConnectivity(t *testing.T) {
	o := observeDoc(t, plan([]string{res("aws_nat_gateway", "n", `{}`)},
		map[string]string{"aws_nat_gateway.n": `{"subnet_id":true}`}, ""))
	got := factMap(t, o["aws_nat_gateway.n"])
	delete(got, "tf.source")
	if diff := cmp.Diff(map[string]any{"connectivity_type": "public"}, got); diff != "" {
		t.Errorf("facts (-want +got):\n%s", diff)
	}
}

func TestRDSEdgeCases(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_rds_cluster", "one_az", `{"engine":"aurora-mysql","availability_zones":["a"]}`),
		res("aws_rds_cluster", "unknown_az", `{"engine":"aurora-mysql"}`),
		res("aws_db_instance", "noengine", `{"identifier":"x"}`),
	}, map[string]string{"aws_rds_cluster.unknown_az": `{"availability_zones":true}`}, ""))
	if v := factMap(t, o["aws_rds_cluster.one_az"])["multi_az"]; v != false {
		t.Errorf("one-AZ cluster multi_az = %v, want false", v)
	}
	if _, present := factMap(t, o["aws_rds_cluster.unknown_az"])["multi_az"]; present {
		t.Error("unknown availability_zones must not yield multi_az")
	}
	if _, present := factMap(t, o["aws_db_instance.noengine"])["engine"]; present {
		t.Error("absent engine must not yield an engine fact")
	}
	// Absent backup_retention_period reads as 0 days, so PITR is off.
	if v := factMap(t, o["aws_db_instance.noengine"])["backup.pitr_enabled"]; v != false {
		t.Errorf("pitr = %v, want false", v)
	}
}

func TestReplicaCountMatchesByIDAndExcludesSelf(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_db_instance", "src", `{"id":"db-1","identifier":"src"}`),
		res("aws_db_instance", "r1", `{"replicate_source_db":"db-1"}`),
		res("aws_db_instance", "r2", `{"replicate_source_db":"src"}`),
		res("aws_db_instance", "other", `{"replicate_source_db":"elsewhere"}`),
		res("aws_db_instance", "loner", `{}`),
	}, nil, ""))
	if got := factMap(t, o["aws_db_instance.src"])["read_replicas.count"]; got != 2.0 {
		t.Errorf("src replicas = %v, want 2", got)
	}
	if got := factMap(t, o["aws_db_instance.loner"])["read_replicas.count"]; got != 0.0 {
		t.Errorf("loner replicas = %v, want 0 (empty ids must not match)", got)
	}
}

func TestBucketJoinEdgeCases(t *testing.T) {
	cfg := `{"root_module":{"resources":[
	  {"address":"aws_s3_bucket_versioning.v","mode":"managed","type":"aws_s3_bucket_versioning","name":"v","expressions":{"bucket":{"references":["var.name","aws_s3_bucket.b[0].id"]}}},
	  {"address":"aws_s3_bucket_versioning.stray","mode":"managed","type":"aws_s3_bucket_versioning","name":"stray","expressions":{"bucket":{"references":["aws_s3_bucket.other.id","local.x"]},"extra":null}}
	]}}`
	doc := plan([]string{
		`{"address":"aws_s3_bucket.b[0]","mode":"managed","type":"aws_s3_bucket","name":"b","values":{}}`,
		res("aws_s3_bucket_versioning", "v", `{"versioning_configuration":[{"status":"Enabled"}]}`),
		res("aws_s3_bucket_versioning", "stray", `{"versioning_configuration":[{"status":"Suspended"}]}`),
		res("aws_s3_bucket_versioning", "nobucket", `{"bucket":"missing","versioning_configuration":[{"status":"Suspended"}]}`),
	}, nil, cfg)
	o := observeDoc(t, doc)
	if got := factMap(t, o["aws_s3_bucket.b[0]"])["versioning.status"]; got != "Enabled" {
		t.Errorf("versioning.status = %v, want Enabled via indexed reference", got)
	}
}

func TestFirstJoinedResourceWins(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_s3_bucket", "b", `{"bucket":"n"}`),
		res("aws_s3_bucket_versioning", "first", `{"bucket":"n","versioning_configuration":[{"status":"Enabled"}]}`),
		res("aws_s3_bucket_versioning", "second", `{"bucket":"n","versioning_configuration":[{"status":"Suspended"}]}`),
	}, nil, ""))
	if got := factMap(t, o["aws_s3_bucket.b"])["versioning.status"]; got != "Enabled" {
		t.Errorf("versioning.status = %v, want Enabled", got)
	}
}

func TestBucketNameCollisionKeepsFirstBucket(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_s3_bucket", "one", `{"bucket":"n","id":"n"}`),
		res("aws_s3_bucket", "two", `{"bucket":"n"}`),
		res("aws_s3_bucket_lifecycle_configuration", "l", `{"bucket":"n","rule":[{"id":"a"}]}`),
	}, nil, ""))
	if got := factMap(t, o["aws_s3_bucket.one"])["lifecycle.rules_count"]; got != 1.0 {
		t.Errorf("first bucket rules = %v, want 1", got)
	}
	if got := factMap(t, o["aws_s3_bucket.two"])["lifecycle.rules_count"]; got != 0.0 {
		t.Errorf("second bucket rules = %v, want 0", got)
	}
}

func TestBucketVersioningResourceWithoutStatusIsDisabled(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_s3_bucket", "b", `{"bucket":"n","versioning":[{"enabled":true}]}`),
		res("aws_s3_bucket_versioning", "v", `{"bucket":"n","versioning_configuration":[{}]}`),
	}, nil, ""))
	// The separate resource wins over the legacy inline block.
	if got := factMap(t, o["aws_s3_bucket.b"])["versioning.status"]; got != "Disabled" {
		t.Errorf("versioning.status = %v, want Disabled", got)
	}
}

func TestBucketUnknownPartsAreNotClaimed(t *testing.T) {
	o := observeDoc(t, plan([]string{
		res("aws_s3_bucket", "b", `{"bucket":"n"}`),
		res("aws_s3_bucket_versioning", "v", `{"bucket":"n"}`),
		res("aws_s3_bucket_public_access_block", "p", `{"bucket":"n","block_public_acls":true}`),
		res("aws_s3_bucket_lifecycle_configuration", "l", `{"bucket":"n"}`),
	}, map[string]string{
		"aws_s3_bucket_versioning.v":              `{"versioning_configuration":true}`,
		"aws_s3_bucket_public_access_block.p":     `{"block_public_policy":true}`,
		"aws_s3_bucket_lifecycle_configuration.l": `{"rule":true}`,
		"aws_s3_bucket.b":                         `{"object_lock_enabled":true}`,
	}, ""))
	want := []string{
		"public_access_block.block_public_acls", "public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets",
	}
	if diff := cmp.Diff(want, keysOf(t, o["aws_s3_bucket.b"])); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
}

func TestTagsKeepOnlyStrings(t *testing.T) {
	o := observeDoc(t, plan([]string{res("aws_nat_gateway", "n", `{"tags_all":{"a":"b","n":1},"tags":{"x":"y"}}`)}, nil, ""))
	if diff := cmp.Diff(map[string]string{"a": "b"}, o["aws_nat_gateway.n"].ref.Tags); diff != "" {
		t.Errorf("tags (-want +got):\n%s", diff)
	}
}

func TestParseToleratesMissingModules(t *testing.T) {
	d, err := parse([]byte(`{"format_version":"1.2","planned_values":{},
	  "configuration":{"root_module":{"module_calls":{"m":{"source":"./m"}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.resources) != 0 || len(d.refs) != 0 {
		t.Errorf("doc = %+v", d)
	}
}

func TestTwoAvailabilityZonesIsMultiAZ(t *testing.T) {
	o := observeDoc(t, plan([]string{res("aws_rds_cluster", "c", `{"engine":"aurora-mysql","availability_zones":["a","b"]}`)}, nil, ""))
	if v := factMap(t, o["aws_rds_cluster.c"])["multi_az"]; v != true {
		t.Errorf("multi_az = %v, want true for exactly two AZs", v)
	}
}

func TestResourcesWithoutReferencesHaveNoRefsEntry(t *testing.T) {
	d, err := parse(fixture(t, "plan_bad.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.refs["aws_s3_bucket.logs"]; ok {
		t.Error("a resource without references must not get a refs entry")
	}
}

func TestEnvironmentComesFromTheEnvTag(t *testing.T) {
	for name, tc := range map[string]struct {
		values string
		want   string
	}{
		"tags_all wins":        {`{"tags_all":{"env":"prod"},"tags":{"env":"dev"}}`, "prod"},
		"tags when no all":     {`{"tags":{"env":"staging"}}`, "staging"},
		"no env tag":           {`{"tags_all":{"team":"x"}}`, ""},
		"no tags":              {`{}`, ""},
		"non-string env":       {`{"tags_all":{"env":1}}`, ""},
		"tag key is lowercase": {`{"tags_all":{"Env":"prod"}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := observeDoc(t, plan([]string{res("aws_nat_gateway", "n", tc.values)}, nil, ""))
			if got := o["aws_nat_gateway.n"].ref.Environment; got != tc.want {
				t.Errorf("Environment = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestASGLoadBalancerAttached(t *testing.T) {
	for name, tc := range map[string]struct {
		values, unknown string
		want            any // nil: no fact
	}{
		"target groups":          {`{"target_group_arns":["arn:tg"]}`, `{}`, true},
		"classic load balancers": {`{"load_balancers":["clb"]}`, `{}`, true},
		"neither":                {`{"target_group_arns":[],"load_balancers":[]}`, `{}`, false},
		"attributes absent":      {`{}`, `{}`, false},
		"unknown target groups":  {`{"target_group_arns":[]}`, `{"target_group_arns":true}`, nil},
		"partly unknown list":    {`{"target_group_arns":[]}`, `{"target_group_arns":[true]}`, nil},
		"unknown classic":        {`{}`, `{"load_balancers":true}`, nil},
		"known beats unknown":    {`{"load_balancers":["clb"]}`, `{"target_group_arns":true}`, true},
		"known list, no unknown": {`{"target_group_arns":[]}`, `{"target_group_arns":[]}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := observeDoc(t, plan([]string{res("aws_autoscaling_group", "a", tc.values)}, map[string]string{"aws_autoscaling_group.a": tc.unknown}, ""))
			got, ok := factMap(t, o["aws_autoscaling_group.a"])["load_balancer.attached"]
			if tc.want == nil {
				if ok {
					t.Errorf("fact = %v, want none", got)
				}
				return
			}
			if got != tc.want {
				t.Errorf("load_balancer.attached = %v (present %v), want %v", got, ok, tc.want)
			}
		})
	}
}
