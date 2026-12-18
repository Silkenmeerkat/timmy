// Package registry provides a small generic, concurrency-safe name→value
// registry used for scouts, checks and renderers.
package registry

import (
	"fmt"
	"slices"
	"sync"
)

// Registry maps names to values. Registration happens at init time, so
// mistakes (duplicates, empty names) panic.
type Registry[T any] struct {
	mu    sync.RWMutex
	items map[string]T
}

// New returns an empty registry.
func New[T any]() *Registry[T] { return &Registry[T]{items: map[string]T{}} }

// Register adds v under name. It panics on an empty or duplicate name.
func (r *Registry[T]) Register(name string, v T) {
	if name == "" {
		panic("registry: empty name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.items[name]; dup {
		panic(fmt.Sprintf("registry: duplicate registration of %q", name))
	}
	r.items[name] = v
}

// Get returns the value registered under name.
func (r *Registry[T]) Get(name string) (T, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.items[name]
	return v, ok
}

// Names returns every registered name, sorted, in a new slice.
func (r *Registry[T]) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.items))
	for n := range r.items {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Len returns the number of registered values.
func (r *Registry[T]) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.items)
}
