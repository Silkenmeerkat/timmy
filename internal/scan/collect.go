package scan

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// collected is what the scouts brought back.
type collected struct {
	facts []contracts.Fact
	// ran lists the providers whose scout completed without error. Only these
	// can have their open findings marked fixed.
	ran      []contracts.Provider
	warnings []string
}

// outcome is one scout's result.
type outcome struct {
	facts []contracts.Fact
	err   error
}

// collect builds the named scouts and runs them in parallel. A scout that
// cannot be built is an error (the configuration is wrong). A scout that fails
// while collecting only produces a warning: its facts are kept, but its
// provider does not count as scanned. If no scout completes, collect fails.
func collect(ctx context.Context, cfg config.Config, names []string, lookup func(string) (scout.Factory, bool), env scout.Env) (collected, error) {
	scouts := make([]scout.Scout, len(names))
	for i, name := range names {
		factory, ok := lookup(name)
		if !ok {
			return collected{}, fmt.Errorf("scout %q is not registered", name)
		}
		s, err := factory(cfg, env)
		if err != nil {
			return collected{}, fmt.Errorf("%s scout: %w", name, err)
		}
		scouts[i] = s
	}

	results := make([]outcome, len(scouts))
	var g errgroup.Group
	for i, s := range scouts {
		g.Go(func() error {
			var mu sync.Mutex
			results[i].err = s.Collect(ctx, func(f contracts.Fact) {
				mu.Lock()
				defer mu.Unlock()
				results[i].facts = append(results[i].facts, f)
			})
			return nil // a failing scout must not stop the others
		})
	}
	_ = g.Wait() // goroutines never return an error
	if err := ctx.Err(); err != nil {
		return collected{}, fmt.Errorf("scan cancelled: %w", err) // a half-collected scan is never recorded
	}

	var out collected
	var failures []error
	for i, name := range names {
		out.facts = append(out.facts, results[i].facts...)
		if err := results[i].err; err != nil {
			out.warnings = append(out.warnings, fmt.Sprintf("%s scout: %v", name, err))
			failures = append(failures, fmt.Errorf("%s scout: %w", name, err))
			continue
		}
		out.ran = append(out.ran, contracts.Provider(name))
	}
	if len(out.ran) == 0 {
		return collected{}, fmt.Errorf("no scout completed: %w", errors.Join(failures...))
	}
	return out, nil
}

// resolveEnvironments returns facts with the environment of Terraform
// resources filled in: Terraform plans carry no account, so the resource's
// env (or environment) tag names it, and fallback covers the rest. Resources
// that already have an environment, and other providers' resources, are left
// alone. The Referee refuses a draft whose environment it does not know, so an
// empty fallback leaves untagged resources undraftable.
func resolveEnvironments(facts []contracts.Fact, fallback string) []contracts.Fact {
	out := make([]contracts.Fact, len(facts))
	for i, f := range facts {
		r := &f.Resource
		if r.Provider == contracts.ProviderTerraform && r.Environment == "" {
			r.Environment = firstNonEmpty(r.Tags["env"], r.Tags["environment"], fallback)
		}
		out[i] = f
	}
	return out
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
