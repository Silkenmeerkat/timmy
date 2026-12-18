package aws

import (
	"encoding/json"
	"flag"
	"os"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "rewrite test/fixtures/aws/fact_keys.json from FactKeys")

const factKeysFile = "../../../test/fixtures/aws/fact_keys.json"

func TestFactKeysFixtureMatches(t *testing.T) {
	if *update {
		b, err := json.MarshalIndent(FactKeys, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(factKeysFile, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(factKeysFile)
	if err != nil {
		t.Fatal(err)
	}
	var fromFile map[string][]string
	if err := json.Unmarshal(b, &fromFile); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(FactKeys, fromFile); diff != "" {
		t.Errorf("fact_keys.json is out of sync with aws.FactKeys (run go test ./internal/scouts/aws -run FactKeysFixture -update) (-code +file):\n%s", diff)
	}
}

// WP-C's stand-in file lists the kinds and keys Terraform-derived Facts use;
// the AWS scout must be a superset so AWS checks see the same keys.
func TestFactKeysCoverTerraformStandIn(t *testing.T) {
	b, err := os.ReadFile("../../../test/fixtures/terraform/aws_fact_keys.json")
	if err != nil {
		t.Skip("terraform fixture not present")
	}
	var tf map[string][]string
	if err := json.Unmarshal(b, &tf); err != nil {
		t.Fatal(err)
	}
	for kind, keys := range tf {
		for _, k := range keys {
			if !slices.Contains(FactKeys[kind], k) {
				t.Errorf("terraform uses %s/%s which the AWS scout does not emit", kind, k)
			}
		}
	}
}
