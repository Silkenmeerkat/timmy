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
