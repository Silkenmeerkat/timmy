// Package scout defines Timmy's read-only collectors and their registry.
//
// Scouts register a Factory from init(); cmd/timmy/packs.go links them in with
// a blank import.
package scout

import (
	"context"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/registry"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Scout collects Facts using read-only APIs only (safety rule 2).
type Scout interface {
	Name() string
	// Collect streams Facts to emit. It must be safe to run concurrently
	// with other scouts; emit is safe for concurrent use.
	Collect(ctx context.Context, emit func(contracts.Fact)) error
}

// Env carries shared dependencies into scouts.
type Env struct {
	Clock contracts.Clock
	Audit audit.Sink // e.g. scout.permission_gap events
}

// Factory builds a scout from configuration.
type Factory func(cfg config.Config, env Env) (Scout, error)

var factories = registry.New[Factory]()

// Register adds a scout factory. It panics on duplicate names.
func Register(name string, f Factory) { factories.Register(name, f) }

// Lookup returns the factory registered under name.
func Lookup(name string) (Factory, bool) { return factories.Get(name) }

// Names returns registered scout names, sorted.
func Names() []string { return factories.Names() }
