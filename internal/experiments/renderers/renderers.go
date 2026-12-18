// Package renderers turns a validated ExperimentRequest into engine-specific
// experiment drafts: AWS FIS templates, Chaos Mesh and Litmus manifests and
// Toxiproxy toxics. Output is deterministic and never executed by Timmy.
package renderers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// shortIDLen is how much of a finding id goes into resource names.
const shortIDLen = 8

// Renderer renders one request for one catalog action.
type Renderer func(req contracts.ExperimentRequest, a experiments.Action) (string, error)

type engineRenderer struct {
	render Renderer
	ext    string // file extension including the engine, e.g. "fis.json"
}

var byEngine = map[contracts.Engine]engineRenderer{
	contracts.EngineAWSFIS:    {FIS, "fis.json"},
	contracts.EngineChaosMesh: {ChaosMesh, "chaos-mesh.yaml"},
	contracts.EngineLitmus:    {Litmus, "litmus.yaml"},
	contracts.EngineToxiproxy: {Toxiproxy, "toxiproxy.json"},
}

// Render validates req against cat, renders it for req.Engine and names the
// file <finding>-<action>.<engine>.<ext>. Nothing is executed.
func Render(cat *experiments.Catalog, req contracts.ExperimentRequest) (contracts.ExperimentDraft, error) {
	if msgs := cat.Validate(req); len(msgs) > 0 {
		return contracts.ExperimentDraft{}, fmt.Errorf("invalid experiment request: %s", strings.Join(msgs, " "))
	}
	a, _ := cat.Get(req.Action) // Validate proved it exists
	er := byEngine[req.Engine]
	out, err := er.render(req, a)
	if err != nil {
		return contracts.ExperimentDraft{}, err
	}
	name := req.FindingID + "-" + strings.ReplaceAll(a.ID, ".", "-") + "." + er.ext
	return contracts.ExperimentDraft{Request: req, Rendered: out, Filename: name}, nil
}

// splitNamespaced splits "namespace/name".
func splitNamespaced(r contracts.ResourceRef) (ns, name string, err error) {
	ns, name, ok := strings.Cut(r.ID, "/")
	if !ok || ns == "" || name == "" {
		return "", "", fmt.Errorf("target %s (%s): id %q is not namespaced, want namespace/name", r.ID, r.Kind, r.ID)
	}
	return ns, name, nil
}

// labels returns the pod label selector for a workload: its tags when it has
// any, otherwise app=<name>.
func labels(r contracts.ResourceRef, name string) map[string]string {
	if len(r.Tags) > 0 {
		return r.Tags
	}
	return map[string]string{"app": name}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// resourceName builds a DNS-1123 safe name for the generated object.
func resourceName(req contracts.ExperimentRequest) string {
	id := req.FindingID
	if len(id) > shortIDLen {
		id = id[:shortIDLen]
	}
	action := strings.NewReplacer(".", "-", "_", "-").Replace(req.Action)
	return "timmy-" + action + "-" + id
}
