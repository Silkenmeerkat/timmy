package scan

import (
	"context"
	"fmt"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// BenchmarkScan500Resources is the performance budget of docs/PLAN.md: a scan
// of 500 resources, LLM excluded, stays far below 10 seconds. The integration
// test TestScanOfFiveHundredResourcesIsFast asserts the budget on the binary.
func BenchmarkScan500Resources(b *testing.B) {
	w := newWorld(b)
	var facts []contracts.Fact
	for i := range 500 {
		facts = append(facts, dbFact(b, contracts.ProviderAWS, fmt.Sprintf("db-%03d", i), i%3 != 0, "staging"))
	}
	for i := 0; b.Loop(); i++ {
		w.aws(facts...)
		w.in.StateDir = b.TempDir() // a fresh database per iteration
		w.in.Config.Outputs.OutDir = b.TempDir()
		if _, err := Run(context.Background(), w.in, Options{Only: []string{"aws"}}); err != nil {
			b.Fatal(err)
		}
	}
}
