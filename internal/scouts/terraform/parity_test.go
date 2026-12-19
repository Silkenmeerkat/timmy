package terraform

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	awsKeysFile = "../../../test/fixtures/aws/fact_keys.json"           // written by WP-A; canonical
	tfKeysFile  = "../../../test/fixtures/terraform/aws_fact_keys.json" // stand-in derived from the WP-A spec
)

// parityKeys loads the AWS scout's key list, preferring WP-A's own file.
func parityKeys(t *testing.T) map[string][]string {
	t.Helper()
	path := tfKeysFile
	if _, err := os.Stat(awsKeysFile); err == nil {
		path = awsKeysFile
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string][]string
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return keys
}

// Terraform-derived facts must use the AWS scout's kinds and keys, or AWS
// checks would silently see nothing. Only tf.* keys are Terraform-specific.
func TestFactKeyParityWithAWSScout(t *testing.T) {
	aws := parityKeys(t)
	seenKinds := map[string]bool{}
	for _, name := range []string{"plan_bad.json", "plan_good.json", "state_bad.json", "state_good.json"} {
		for addr, o := range observed(t, name) {
			seenKinds[o.ref.Kind] = true
			allowed, ok := aws[o.ref.Kind]
			if !ok {
				t.Errorf("%s: kind %q of %s is unknown to the AWS scout", name, o.ref.Kind, addr)
				continue
			}
			for _, kv := range o.facts {
				if strings.HasPrefix(kv.key, "tf.") {
					continue
				}
				if !slices.Contains(allowed, kv.key) {
					t.Errorf("%s: %s emits key %q that the AWS scout does not use for %s", name, addr, kv.key, o.ref.Kind)
				}
			}
		}
	}
	for _, kind := range []string{kindRDSInstance, kindRDSCluster, kindS3Bucket, kindASG, kindElastiCache, kindNATGateway} {
		if !seenKinds[kind] {
			t.Errorf("fixtures never exercise kind %q", kind)
		}
	}
}

// awsOnlyKeys are keys the AWS scout emits that the Terraform scout
// deliberately does not, because the state does not answer them: alarms are
// separate aws_cloudwatch_metric_alarm resources and Route 53 records are not
// mapped. Checks that read them stay silent on Terraform findings (a missing
// Fact is unknown). A key listed here must really be absent from Terraform
// output and present in the AWS list, so the list cannot rot.
var awsOnlyKeys = map[string][]string{
	kindRDSInstance:  {"alarms.count"},
	kindRDSCluster:   {"alarms.count"},
	kindASG:          {"alarms.count"},
	kindElastiCache:  {"alarms.count"},
	"route53.record": {"health_check.attached", "type", "routing_policy"},
}

func TestAWSOnlyKeysAreHonest(t *testing.T) {
	aws := parityKeys(t)
	emitted := map[string]map[string]bool{}
	for _, name := range []string{"plan_bad.json", "plan_good.json", "state_bad.json", "state_good.json"} {
		for _, o := range observed(t, name) {
			if emitted[o.ref.Kind] == nil {
				emitted[o.ref.Kind] = map[string]bool{}
			}
			for _, kv := range o.facts {
				emitted[o.ref.Kind][kv.key] = true
			}
		}
	}
	for kind, keys := range awsOnlyKeys {
		for _, k := range keys {
			if !slices.Contains(aws[kind], k) {
				t.Errorf("%s/%s is listed as AWS-only but the AWS scout does not emit it", kind, k)
			}
			if emitted[kind][k] {
				t.Errorf("%s/%s is listed as AWS-only but Terraform emits it", kind, k)
			}
		}
	}
}
