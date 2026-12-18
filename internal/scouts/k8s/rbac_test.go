package k8s

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

func loadViewerRole(t *testing.T) rbacv1.ClusterRole {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "rbac", "timmy-viewer.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var role rbacv1.ClusterRole
	if err := yaml.UnmarshalStrict(b, &role); err != nil {
		t.Fatal(err)
	}
	return role
}

func TestViewerClusterRoleIsReadOnly(t *testing.T) {
	role := loadViewerRole(t)
	if role.Kind != "ClusterRole" || role.Name != "timmy-viewer" {
		t.Fatalf("got %s/%s, want ClusterRole/timmy-viewer", role.Kind, role.Name)
	}
	for _, rule := range role.Rules {
		for _, v := range rule.Verbs {
			if !slices.Contains([]string{"get", "list", "watch"}, v) {
				t.Errorf("rule %v grants forbidden verb %q", rule.Resources, v)
			}
		}
	}
}

// TestViewerClusterRoleMatchesWhatTheScoutReads runs the scout against fakes
// and compares the API calls it made to the ClusterRole, both ways: every
// call must be permitted and every permission must be used.
func TestViewerClusterRoleMatchesWhatTheScoutReads(t *testing.T) {
	r := newRig(t, "good-cluster")
	r.mustCollect(t)

	used := map[string]bool{} // "group/resource/verb"
	for _, a := range append(r.kube.Actions(), r.dyn.Actions()...) {
		used[a.GetResource().Group+"/"+a.GetResource().Resource+"/"+a.GetVerb()] = true
	}
	granted := map[string]bool{}
	for _, rule := range loadViewerRole(t).Rules {
		for _, g := range rule.APIGroups {
			for _, res := range rule.Resources {
				for _, v := range rule.Verbs {
					granted[g+"/"+res+"/"+v] = true
				}
			}
		}
	}
	for k := range used {
		if !granted[k] {
			t.Errorf("scout calls %s but the ClusterRole does not grant it", k)
		}
	}
	// The role may grant "watch" for future use, but nothing beyond list/get
	// of resources that are actually read.
	for k := range granted {
		if strings.HasSuffix(k, "/watch") || strings.HasSuffix(k, "/get") {
			continue
		}
		if !used[k] {
			t.Errorf("ClusterRole grants %s which the scout never uses", k)
		}
	}
	var usedVerbs []string
	for k := range used {
		usedVerbs = append(usedVerbs, k[strings.LastIndex(k, "/")+1:])
	}
	slices.Sort(usedVerbs)
	if diff := cmp.Diff([]string{"list"}, slices.Compact(usedVerbs)); diff != "" {
		t.Errorf("the scout should only list (-want +got):\n%s", diff)
	}
}
