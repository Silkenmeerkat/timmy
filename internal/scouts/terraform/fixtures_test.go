package terraform

import (
	"os"
	"path/filepath"
	"testing"
)

const fixtureDir = "../../../test/fixtures/terraform"

// fixture returns the bytes of a shared Terraform JSON fixture.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
