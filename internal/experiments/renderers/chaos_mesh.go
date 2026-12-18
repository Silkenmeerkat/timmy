package renderers

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	chaosMeshAPIVersion = "chaos-mesh.org/v1alpha1"
	chaosMeshNamespace  = "chaos-mesh" // home of cluster-scoped targets such as nodes
	modeOne             = "one"
	modePercent         = "fixed-percent"
	yamlIndent          = 2
)

type cmMeta struct {
	Name        string            `yaml:"name"`
	Namespace   string            `yaml:"namespace"`
	Annotations map[string]string `yaml:"annotations"`
}

type cmSelector struct {
	Namespaces     []string          `yaml:"namespaces,omitempty"`
	Nodes          []string          `yaml:"nodes,omitempty"`
	LabelSelectors map[string]string `yaml:"labelSelectors,omitempty"`
}

type cmCPU struct {
	Workers int `yaml:"workers"`
	Load    int `yaml:"load"`
}

type cmStressors struct {
	CPU cmCPU `yaml:"cpu"`
}

type cmDelay struct {
	Latency     string `yaml:"latency"`
	Jitter      string `yaml:"jitter"`
	Correlation string `yaml:"correlation"`
}

type cmSpec struct {
	Action          string       `yaml:"action,omitempty"`
	Mode            string       `yaml:"mode"`
	Value           string       `yaml:"value,omitempty"`
	Selector        cmSelector   `yaml:"selector"`
	GracePeriod     *int         `yaml:"gracePeriod,omitempty"`
	Stressors       *cmStressors `yaml:"stressors,omitempty"`
	Delay           *cmDelay     `yaml:"delay,omitempty"`
	Direction       string       `yaml:"direction,omitempty"`
	ExternalTargets []string     `yaml:"externalTargets,omitempty"`
	Duration        string       `yaml:"duration"`
}

type cmDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   cmMeta `yaml:"metadata"`
	Spec       cmSpec `yaml:"spec"`
}

// cmBuilder fills the kind-specific part of a Chaos Mesh object.
type cmBuilder struct {
	kind  string
	build func(a experiments.Action, spec *cmSpec)
}

var cmBuilders = map[string]cmBuilder{
	"k8s.pod_kill": {"PodChaos", func(a experiments.Action, s *cmSpec) {
		grace := a.IntParam("grace_period_s")
		s.Action, s.GracePeriod = "pod-kill", &grace
	}},
	"k8s.node_drain_sim": {"PodChaos", func(_ experiments.Action, s *cmSpec) { s.Action = "pod-kill" }},
	"k8s.cpu_stress": {"StressChaos", func(a experiments.Action, s *cmSpec) {
		s.Stressors = &cmStressors{CPU: cmCPU{Workers: a.IntParam("workers"), Load: a.IntParam("load_pct")}}
	}},
	"k8s.network_delay": {"NetworkChaos", func(a experiments.Action, s *cmSpec) {
		s.Action = "delay"
		s.Delay = &cmDelay{Latency: strconv.Itoa(a.IntParam("latency_ms")) + "ms", Jitter: strconv.Itoa(a.IntParam("jitter_ms")) + "ms", Correlation: "0"}
	}},
	"k8s.zone_partition": {"NetworkChaos", func(a experiments.Action, s *cmSpec) {
		s.Action, s.Direction, s.ExternalTargets = "partition", "both", []string{a.StrParam("external_target")}
	}},
}

// ChaosMesh renders a PodChaos, StressChaos or NetworkChaos manifest. The
// mode is `one` when max_targets is 1, otherwise `fixed-percent` bounded by
// max_capacity_pct; a node drain simulation always uses fixed-percent because
// it targets every pod on one node.
func ChaosMesh(req contracts.ExperimentRequest, a experiments.Action) (string, error) {
	b, ok := cmBuilders[a.ID]
	if !ok {
		return "", fmt.Errorf("no Chaos Mesh mapping for action '%s'", a.ID)
	}
	target := req.Targets[0]
	spec := cmSpec{Mode: modeOne, Duration: strconv.Itoa(req.DurationS) + "s"}
	if req.MaxTargets > 1 || a.ID == "k8s.node_drain_sim" {
		spec.Mode, spec.Value = modePercent, strconv.Itoa(req.MaxCapacityPct)
	}
	ns := chaosMeshNamespace
	if a.ID == "k8s.node_drain_sim" {
		spec.Selector = cmSelector{Nodes: []string{target.ID}}
	} else {
		var name string
		var err error
		if ns, name, err = splitNamespaced(target); err != nil {
			return "", err
		}
		spec.Selector = cmSelector{Namespaces: []string{ns}, LabelSelectors: labels(target, name)}
	}
	b.build(a, &spec)
	doc := cmDoc{
		APIVersion: chaosMeshAPIVersion,
		Kind:       b.kind,
		Metadata: cmMeta{Name: resourceName(req), Namespace: ns, Annotations: map[string]string{
			"timmy.dev/finding-id": req.FindingID, "timmy.dev/hypothesis": req.Hypothesis, "timmy.dev/request-id": req.ID,
		}},
		Spec: spec,
	}
	return marshalYAML(doc), nil
}

func marshalYAML(v any) string {
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(yamlIndent)
	_ = enc.Encode(v) // plain structs of strings and ints cannot fail to encode
	_ = enc.Close()
	return buf.String()
}
