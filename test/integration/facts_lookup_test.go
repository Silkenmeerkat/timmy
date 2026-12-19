//go:build integration

package integration

import "github.com/Silkenmeerkat/timmy/pkg/contracts"

// factByIDKey finds the fact with key on the resource whose id is id, whatever
// its kind. Tests know ids and keys; the key tells kinds that share an id apart
// (an Ingress and a Deployment both named legacy/api).
func factByIDKey(ix *contracts.FactIndex, id, key string) (contracts.Fact, bool) {
	for _, f := range ix.All() {
		if f.Resource.ID == id && f.Key == key {
			return f, true
		}
	}
	return contracts.Fact{}, false
}
