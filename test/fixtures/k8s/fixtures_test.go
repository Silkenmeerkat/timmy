package k8sfixtures

import "testing"

func TestLoadBothClusters(t *testing.T) {
	for _, tc := range []struct {
		cluster     string
		typed       int
		customCerts int
	}{
		{"good-cluster", 18, 1},
		{"bad-cluster", 13, 1},
	} {
		set, err := Load(tc.cluster)
		if err != nil {
			t.Fatalf("%s: %v", tc.cluster, err)
		}
		if len(set.Typed) != tc.typed || len(set.Custom) != tc.customCerts {
			t.Errorf("%s: %d typed / %d custom, want %d / %d", tc.cluster, len(set.Typed), len(set.Custom), tc.typed, tc.customCerts)
		}
		if k := set.Typed[0].GetObjectKind().GroupVersionKind().Kind; k != "Namespace" {
			t.Errorf("%s: first object is %s, want Namespace (apply order)", tc.cluster, k)
		}
	}
}

func TestLoadUnknownCluster(t *testing.T) {
	if _, err := Load("nope"); err == nil {
		t.Fatal("want an error for an unknown cluster")
	}
}
