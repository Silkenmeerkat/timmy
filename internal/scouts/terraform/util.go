package terraform

import (
	"cmp"
	"slices"
)

// sortedKeys returns the keys of m in ascending order, so output never
// depends on map iteration order.
func sortedKeys[V any, K cmp.Ordered](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
