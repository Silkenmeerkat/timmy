package scouts

import (
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/safety"
)

// Safety rule 2: scouts are read-only. This scans every scout package.
func TestScoutsAreReadOnly(t *testing.T) {
	v, err := safety.ScanReadOnly(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range v {
		t.Errorf("forbidden in a scout: %s", x)
	}
}
