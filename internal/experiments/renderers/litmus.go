package renderers

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const litmusAPIVersion = "litmuschaos.io/v1alpha1"

type litmusEnv struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

type litmusMethodGet struct {
	Criteria     string `yaml:"criteria"`
	ResponseCode string `yaml:"responseCode"`
}

type litmusHTTPInputs struct {
	URL    string                     `yaml:"url"`
	Method map[string]litmusMethodGet `yaml:"method"`
}

type litmusRunProps struct {
	ProbeTimeout string `yaml:"probeTimeout"`
	Interval     string `yaml:"interval"`
	Retry        int    `yaml:"retry"`
}

type litmusProbe struct {
	Name          string           `yaml:"name"`
	Type          string           `yaml:"type"`
	Mode          string           `yaml:"mode"`
	HTTPInputs    litmusHTTPInputs `yaml:"httpProbe/inputs"`
	RunProperties litmusRunProps   `yaml:"runProperties"`
}

type litmusComponents struct {
	Env []litmusEnv `yaml:"env"`
}

type litmusExpSpec struct {
	Components litmusComponents `yaml:"components"`
	Probe      []litmusProbe    `yaml:"probe"`
}

type litmusExperiment struct {
	Name string        `yaml:"name"`
	Spec litmusExpSpec `yaml:"spec"`
}

type litmusAppInfo struct {
	AppNS    string `yaml:"appns"`
	AppLabel string `yaml:"applabel"`
	AppKind  string `yaml:"appkind"`
}

type litmusSpec struct {
	EngineState         string             `yaml:"engineState"`
	AnnotationCheck     string             `yaml:"annotationCheck"`
	AppInfo             litmusAppInfo      `yaml:"appinfo"`
	ChaosServiceAccount string             `yaml:"chaosServiceAccount"`
	Experiments         []litmusExperiment `yaml:"experiments"`
}

type litmusDoc struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Metadata   cmMeta     `yaml:"metadata"`
	Spec       litmusSpec `yaml:"spec"`
}

// litmusExperiments maps a catalog action to a Litmus experiment and its env.
var litmusExperiments = map[string]struct {
	name string
	env  func(a experiments.Action) []litmusEnv
}{
	"k8s.pod_kill": {"pod-delete", func(experiments.Action) []litmusEnv { return []litmusEnv{{"FORCE", "false"}} }},
	"k8s.cpu_stress": {"pod-cpu-hog", func(a experiments.Action) []litmusEnv {
		return []litmusEnv{{"CPU_CORES", strconv.Itoa(a.IntParam("workers"))}, {"CPU_LOAD", strconv.Itoa(a.IntParam("load_pct"))}}
	}},
	"k8s.network_delay": {"pod-network-latency", func(a experiments.Action) []litmusEnv {
		return []litmusEnv{{"NETWORK_LATENCY", strconv.Itoa(a.IntParam("latency_ms"))}, {"JITTER", strconv.Itoa(a.IntParam("jitter_ms"))}}
	}},
}

// Litmus renders a LitmusChaos ChaosEngine with an HTTP probe placeholder.
// The service account and probe URL are placeholders for the operator.
func Litmus(req contracts.ExperimentRequest, a experiments.Action) (string, error) {
	exp, ok := litmusExperiments[a.ID]
	if !ok {
		return "", fmt.Errorf("no Litmus experiment for action '%s'", a.ID)
	}
	target := req.Targets[0]
	ns, name, err := splitNamespaced(target)
	if err != nil {
		return "", err
	}
	var sel []string
	lbls := labels(target, name)
	for _, k := range sortedKeys(lbls) {
		sel = append(sel, k+"="+lbls[k])
	}
	env := append([]litmusEnv{
		{"TOTAL_CHAOS_DURATION", strconv.Itoa(req.DurationS)},
		{"PODS_AFFECTED_PERC", strconv.Itoa(req.MaxCapacityPct)},
	}, exp.env(a)...)
	doc := litmusDoc{
		APIVersion: litmusAPIVersion,
		Kind:       "ChaosEngine",
		Metadata: cmMeta{Name: resourceName(req), Namespace: ns, Annotations: map[string]string{
			"timmy.dev/finding-id": req.FindingID, "timmy.dev/hypothesis": req.Hypothesis, "timmy.dev/request-id": req.ID,
		}},
		Spec: litmusSpec{
			EngineState:         "active",
			AnnotationCheck:     "false",
			AppInfo:             litmusAppInfo{AppNS: ns, AppLabel: strings.Join(sel, ","), AppKind: strings.ToLower(target.Kind[strings.LastIndex(target.Kind, "/")+1:])},
			ChaosServiceAccount: "REPLACE_ME_LITMUS_SERVICE_ACCOUNT",
			Experiments: []litmusExperiment{{Name: exp.name, Spec: litmusExpSpec{
				Components: litmusComponents{Env: env},
				Probe: []litmusProbe{{
					Name: "http-health", Type: "httpProbe", Mode: "Continuous",
					HTTPInputs: litmusHTTPInputs{
						URL:    "http://REPLACE_ME_SERVICE." + ns + ".svc.cluster.local:8080/healthz",
						Method: map[string]litmusMethodGet{"get": {Criteria: "==", ResponseCode: "200"}},
					},
					RunProperties: litmusRunProps{ProbeTimeout: "5s", Interval: "5s", Retry: 1},
				}},
			}}},
		},
	}
	return marshalYAML(doc), nil
}
