// Package check defines deterministic Checks and their registry. Community
// check packs import this package, register from init(), and are linked into
// a custom timmy build with a blank import.
package check

import (
	"fmt"

	"github.com/Silkenmeerkat/timmy/internal/registry"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Check turns Facts into Findings. It must be deterministic and must cite
// evidence for every Finding.
type Check interface {
	Meta() contracts.CheckMeta
	Run(facts *contracts.FactIndex) ([]contracts.Finding, error)
}

var checks = registry.New[Check]()

// Register adds c under its meta id. It panics on invalid metadata or a
// duplicate id: both are programming errors caught at startup.
func Register(c Check) {
	m := c.Meta()
	if err := m.Validate(); err != nil {
		panic(fmt.Sprintf("check %q: %v", m.ID, err))
	}
	checks.Register(m.ID, c)
}

// Lookup returns the check with id.
func Lookup(id string) (Check, bool) { return checks.Get(id) }

// All returns every registered check, sorted by id.
func All() []Check {
	ids := checks.Names()
	out := make([]Check, len(ids))
	for i, id := range ids {
		out[i], _ = checks.Get(id)
	}
	return out
}
