// Package k8sfixtures loads the recorded cluster manifests under
// good-cluster/ and bad-cluster/ for the Kubernetes scout's unit and
// integration tests.
package k8sfixtures

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/scheme"
)

//go:embed good-cluster/*.yaml bad-cluster/*.yaml
var files embed.FS

// Set is one fixture cluster.
type Set struct {
	// Typed holds objects of kinds known to client-go's scheme, with
	// Namespaces first, then Nodes, then everything else.
	Typed []runtime.Object
	// Custom holds custom resources (cert-manager Certificates).
	Custom []*unstructured.Unstructured
}

// Load reads every manifest in the named cluster directory
// ("good-cluster" or "bad-cluster").
func Load(cluster string) (Set, error) {
	entries, err := files.ReadDir(cluster)
	if err != nil {
		return Set{}, fmt.Errorf("k8sfixtures: %w", err)
	}
	var set Set
	for _, e := range entries {
		if err := set.loadFile(path.Join(cluster, e.Name())); err != nil {
			return Set{}, err
		}
	}
	rank := func(o runtime.Object) int {
		switch o.GetObjectKind().GroupVersionKind().Kind {
		case "Namespace":
			return 0
		case "Node":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(set.Typed, func(a, b runtime.Object) int { return rank(a) - rank(b) })
	return set, nil
}

func (s *Set) loadFile(name string) error {
	f, err := files.Open(name)
	if err != nil {
		return fmt.Errorf("k8sfixtures: %w", err)
	}
	defer func() { _ = f.Close() }()
	dec := utilyaml.NewYAMLOrJSONDecoder(f, 4096)
	for {
		u := map[string]any{}
		if err := dec.Decode(&u); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("k8sfixtures: %s: %w", name, err)
		}
		obj := &unstructured.Unstructured{Object: u}
		gvk := obj.GroupVersionKind()
		if !scheme.Scheme.Recognizes(gvk) {
			s.Custom = append(s.Custom, obj)
			continue
		}
		typed, err := scheme.Scheme.New(gvk)
		if err != nil {
			return fmt.Errorf("k8sfixtures: %s: %w", name, err)
		}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u, typed); err != nil {
			return fmt.Errorf("k8sfixtures: %s: %w", name, err)
		}
		typed.GetObjectKind().SetGroupVersionKind(gvk)
		s.Typed = append(s.Typed, typed)
	}
}
