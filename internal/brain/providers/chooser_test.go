package providers

import (
	"errors"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestStaticModel(t *testing.T) {
	var c ModelChooser = StaticModel("anthropic/claude-sonnet-5-5")
	for _, job := range contracts.AllJobTypes() {
		got, err := c.Choose(job)
		if err != nil || got != "anthropic/claude-sonnet-5-5" {
			t.Fatalf("%s: %q, %v", job, got, err)
		}
	}
}

func TestStaticModelEmptyHasNoEligibleModel(t *testing.T) {
	if _, err := StaticModel("").Choose(contracts.JobRankFindings); !errors.Is(err, ErrNoModel) {
		t.Fatalf("err = %v, want ErrNoModel", err)
	}
}
