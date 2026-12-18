//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/Silkenmeerkat/timmy/test/integration/harness"
)

func TestMain(m *testing.M) {
	code := m.Run()
	harness.Cleanup()
	os.Exit(code)
}
