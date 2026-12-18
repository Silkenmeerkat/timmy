package k8s

import (
	"regexp"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var containerKey = regexp.MustCompile(`^containers\.[^.]+\.`)

// TestFactKeysListsExactlyWhatIsEmitted keeps FactKeys (the contract the K8s
// check pack codes against) in step with the facts the scout emits. Per
// container keys appear as "containers.*.<key>".
func TestFactKeysListsExactlyWhatIsEmitted(t *testing.T) {
	emitted := map[string]map[string]bool{}
	for _, cluster := range []string{"good-cluster", "bad-cluster"} {
		for _, f := range newRig(t, cluster).mustCollect(t) {
			if emitted[f.Resource.Kind] == nil {
				emitted[f.Resource.Kind] = map[string]bool{}
			}
			emitted[f.Resource.Kind][containerKey.ReplaceAllString(f.Key, "containers.*.")] = true
		}
	}
	got := map[string][]string{}
	for kind, keys := range emitted {
		for k := range keys {
			got[kind] = append(got[kind], k)
		}
		slices.Sort(got[kind])
	}
	want := map[string][]string{}
	for kind, keys := range FactKeys {
		want[kind] = slices.Sorted(slices.Values(keys))
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("FactKeys mismatch (-FactKeys +emitted):\n%s", diff)
	}
}
