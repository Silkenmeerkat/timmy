package k8s

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	kindDeployment  = "apps/v1/Deployment"
	kindStatefulSet = "apps/v1/StatefulSet"
	kindNode        = "v1/Node"
	kindCertificate = "cert-manager.io/v1/Certificate"

	providerK8s = "k8s"
)

// workloadKinds are the kinds the scout emits workload Facts for.
var workloadKinds = []string{kindDeployment, kindStatefulSet}

// workloads returns every Deployment, then every StatefulSet, in the index.
func workloads(ix *contracts.FactIndex) []contracts.ResourceRef {
	var out []contracts.ResourceRef
	for _, kind := range workloadKinds {
		out = append(out, ix.ByKind(kind)...)
	}
	return out
}

// intFact reads an integer Fact. ok is false when it is absent, null or not
// an integer.
func intFact(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (v int64, id string, ok bool) {
	f, found := ix.Value(res.ID, key)
	if !found {
		return 0, "", false
	}
	v, ok = f.Int()
	return v, f.ID, ok
}

// boolFact reads a boolean Fact. ok is false when it is absent, null or not
// a boolean.
func boolFact(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (v bool, id string, ok bool) {
	f, found := ix.Value(res.ID, key)
	if !found {
		return false, "", false
	}
	v, ok = f.Bool()
	return v, f.ID, ok
}

// containerFact is the Fact for one container key; Found is false when the
// scout did not emit it.
type containerFact struct {
	Name  string
	Fact  contracts.Fact
	Found bool
}

// containerFacts returns, for each container of the workload in order, the
// Fact "containers.<name>.<key>". ok is false when the container list is
// unknown.
func containerFacts(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (out []containerFact, ok bool) {
	list, found := ix.Value(res.ID, "workload.containers")
	if !found {
		return nil, false
	}
	names, ok := list.Strings()
	if !ok {
		return nil, false
	}
	for _, name := range names {
		f, found := ix.Value(res.ID, "containers."+name+"."+key)
		out = append(out, containerFact{Name: name, Fact: f, Found: found})
	}
	return out, true
}

// kindName is the bare kind: "Deployment" for "apps/v1/Deployment".
func kindName(res contracts.ResourceRef) string {
	return res.Kind[strings.LastIndex(res.Kind, "/")+1:]
}

// header is the apiVersion/kind/metadata YAML preamble for an object of the
// same kind and namespace/name as res, with kind overridden when non-empty.
func header(apiVersion, kind string, res contracts.ResourceRef) string {
	ns, name := splitID(res.ID)
	return fmt.Sprintf("apiVersion: %s\nkind: %s\nmetadata:\n  name: %s\n  namespace: %s\n", apiVersion, kind, name, ns)
}

// ownHeader is header for res itself.
func ownHeader(res contracts.ResourceRef) string {
	i := strings.LastIndex(res.Kind, "/")
	return header(res.Kind[:i], res.Kind[i+1:], res)
}

// subject is "Deployment ns/name".
func subject(res contracts.ResourceRef) string { return kindName(res) + " " + res.ID }

// containerSnippet wraps per-container YAML lines (already indented to sit
// under "containers:") in the workload spec path.
func containerSnippet(containers ...string) string {
	return "spec:\n  template:\n    spec:\n      containers:\n" + strings.Join(containers, "")
}

func joinNames(names []string) string { return strings.Join(names, ", ") }

// splitID returns the namespace and name of a "namespace/name" resource id.
func splitID(id string) (ns, name string) {
	ns, name, _ = strings.Cut(id, "/")
	return ns, name
}

// nameOf is the name part of the resource id.
func nameOf(res contracts.ResourceRef) string {
	_, name := splitID(res.ID)
	return name
}

// findings accumulates a check's Findings and the first construction error.
type findings struct {
	list []contracts.Finding
	err  error
}

// add builds a Finding with check.FindingFor; after a failure it does nothing.
func (b *findings) add(meta contracts.CheckMeta, res contracts.ResourceRef, evidence []string, detail, blast, remediation, hint string) {
	if b.err != nil {
		return
	}
	f, err := check.FindingFor(meta, res, evidence, detail, blast, remediation, hint)
	if err != nil {
		b.err = err
		return
	}
	b.list = append(b.list, f)
}
