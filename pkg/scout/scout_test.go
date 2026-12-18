package scout

import (
	"context"
	"slices"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type fake struct{ name string }

func (f fake) Name() string                                            { return f.name }
func (fake) Collect(context.Context, func(contracts.Fact)) error { return nil }

func TestRegisterLookupNames(t *testing.T) {
	var built config.Config
	Register("test-fake", func(cfg config.Config, env Env) (Scout, error) {
		built = cfg
		return fake{name: "test-fake"}, nil
	})
	f, ok := Lookup("test-fake")
	if !ok {
		t.Fatal("registered factory not found")
	}
	cfg := config.Default()
	cfg.Attitude = 3
	s, err := f(cfg, Env{Clock: contracts.FixedClock{}})
	if err != nil || s.Name() != "test-fake" || built.Attitude != 3 {
		t.Fatalf("factory not invoked with config: %v %v %+v", s, err, built)
	}
	if _, ok := Lookup("nope"); ok {
		t.Fatal("unknown scout must not be found")
	}
	if !slices.Contains(Names(), "test-fake") {
		t.Fatalf("Names() = %v", Names())
	}
}
