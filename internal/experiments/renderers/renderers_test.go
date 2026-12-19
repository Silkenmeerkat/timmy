package renderers

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	sampleDurationS = 120 // two minutes: above FIS's one-minute minimum
	samplePct       = 33
)

type sample struct {
	action string
	engine contracts.Engine
	target contracts.ResourceRef
}

func aws(kind, id string, tags map[string]string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: kind, ID: id, Region: "eu-west-1", Account: "123456789012", Environment: "staging", Tags: tags}
}

func k8s(kind, id string) contracts.ResourceRef {
	return contracts.ResourceRef{Provider: contracts.ProviderK8s, Kind: kind, ID: id, Environment: "staging"}
}

var (
	deploy  = k8s("apps/v1/Deployment", "shop/checkout")
	allow   = map[string]string{"timmy": "allowed", "team": "payments"}
	samples = []sample{
		{"ec2.terminate_one", contracts.EngineAWSFIS, aws("ec2.instance", "arn:aws:ec2:eu-west-1:123456789012:instance/i-0abc", allow)},
		{"ec2.az_outage_sim", contracts.EngineAWSFIS, aws("ec2.instance", "arn:aws:ec2:eu-west-1:123456789012:instance/i-0abc", allow)},
		{"rds.failover", contracts.EngineAWSFIS, aws("rds.db_instance", "arn:aws:rds:eu-west-1:123456789012:db:orders", allow)},
		{"elasticache.failover", contracts.EngineAWSFIS, aws("elasticache.replication_group", "arn:aws:elasticache:eu-west-1:123456789012:replicationgroup:cache", nil)},
		{"network.blackhole_az", contracts.EngineAWSFIS, aws("ec2.subnet", "arn:aws:ec2:eu-west-1:123456789012:subnet/subnet-1", allow)},
		{"k8s.pod_kill", contracts.EngineChaosMesh, deploy},
		{"k8s.node_drain_sim", contracts.EngineChaosMesh, k8s("v1/Node", "node-a")},
		{"k8s.cpu_stress", contracts.EngineChaosMesh, deploy},
		{"k8s.network_delay", contracts.EngineChaosMesh, deploy},
		{"k8s.zone_partition", contracts.EngineChaosMesh, deploy},
		{"dep.latency", contracts.EngineToxiproxy, k8s("v1/Service", "shop/payments")},
		{"k8s.pod_kill", contracts.EngineLitmus, deploy},
		{"k8s.cpu_stress", contracts.EngineLitmus, k8s("apps/v1/StatefulSet", "shop/db")},
		{"k8s.network_delay", contracts.EngineLitmus, deploy},
	}
)

func request(s sample) contracts.ExperimentRequest {
	stop := contracts.StopCondition{Kind: contracts.StopPrometheusQuery, Ref: "REPLACE_ME_PROMQL", Threshold: "REPLACE_ME"}
	if s.engine == contracts.EngineAWSFIS {
		stop = contracts.StopCondition{Kind: contracts.StopCloudWatchAlarm, Ref: "arn:aws:cloudwatch:eu-west-1:123456789012:alarm:stop"}
	}
	return contracts.ExperimentRequest{
		ID: "req-" + s.action, FindingID: "0123456789abcdef", Action: s.action, Engine: s.engine,
		Environment: "staging", Targets: []contracts.ResourceRef{s.target}, MaxTargets: 1,
		MaxCapacityPct: samplePct, DurationS: sampleDurationS, Hypothesis: "It survives.",
		StopConditions: []contracts.StopCondition{stop},
	}
}

func render(t *testing.T, req contracts.ExperimentRequest) contracts.ExperimentDraft {
	t.Helper()
	d, err := Render(experiments.Default(), req)
	if err != nil {
		t.Fatalf("Render(%s/%s): %v", req.Action, req.Engine, err)
	}
	return d
}

func TestGoldenFiles(t *testing.T) {
	for _, s := range samples {
		d := render(t, request(s))
		path := filepath.Join("testdata", "golden", d.Filename)
		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(d.Rendered), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if diff := cmp.Diff(string(want), d.Rendered); diff != "" {
			t.Errorf("%s (-want +got):\n%s", d.Filename, diff)
		}
	}
}

func TestDraftsAreValidAndDeterministic(t *testing.T) {
	names := map[string]bool{}
	for _, s := range samples {
		d := render(t, request(s))
		if err := d.Validate(); err != nil {
			t.Errorf("%s: %v", s.action, err)
		}
		if again := render(t, request(s)); again.Rendered != d.Rendered {
			t.Errorf("%s/%s is not deterministic", s.action, s.engine)
		}
		if names[d.Filename] {
			t.Errorf("duplicate filename %s", d.Filename)
		}
		names[d.Filename] = true
	}
}

func TestFilenames(t *testing.T) {
	want := map[string]string{
		"rds.failover/aws_fis":    "0123456789abcdef-rds-failover.fis.json",
		"k8s.pod_kill/chaos_mesh": "0123456789abcdef-k8s-pod_kill.chaos-mesh.yaml",
		"k8s.pod_kill/litmus":     "0123456789abcdef-k8s-pod_kill.litmus.yaml",
		"dep.latency/toxiproxy":   "0123456789abcdef-dep-latency.toxiproxy.json",
	}
	for _, s := range samples {
		key := s.action + "/" + string(s.engine)
		if w, ok := want[key]; ok {
			if got := render(t, request(s)).Filename; got != w {
				t.Errorf("%s: filename = %q, want %q", key, got, w)
			}
		}
	}
}

func fisDoc(t *testing.T, action string) map[string]any {
	t.Helper()
	for _, s := range samples {
		if s.action == action && s.engine == contracts.EngineAWSFIS {
			var doc map[string]any
			if err := json.Unmarshal([]byte(render(t, request(s)).Rendered), &doc); err != nil {
				t.Fatalf("FIS output is not JSON: %v", err)
			}
			return doc
		}
	}
	t.Fatalf("no sample for %s", action)
	return nil
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestFISTemplateKeys(t *testing.T) {
	doc := fisDoc(t, "rds.failover")
	want := []string{"actions", "description", "experimentOptions", "roleArn", "stopConditions", "tags", "targets"}
	if diff := cmp.Diff(want, keys(doc)); diff != "" {
		t.Fatalf("top-level keys (-want +got):\n%s", diff)
	}
	if got := doc["roleArn"]; got != "arn:aws:iam::123456789012:role/REPLACE_ME_FIS_EXPERIMENT_ROLE" {
		t.Errorf("roleArn = %v", got)
	}
	opts := doc["experimentOptions"].(map[string]any)
	if opts["accountTargeting"] != "single-account" || opts["emptyTargetResolutionMode"] != "fail" {
		t.Errorf("experimentOptions = %v", opts)
	}
	wantTags := map[string]any{"timmy:action": "rds.failover", "timmy:draft": "true", "timmy:finding": "0123456789abcdef", "timmy:request": "req-rds.failover"}
	if diff := cmp.Diff(wantTags, doc["tags"]); diff != "" {
		t.Errorf("tags (-want +got):\n%s", diff)
	}
	if !strings.Contains(doc["description"].(string), "It survives.") {
		t.Errorf("description lacks hypothesis: %v", doc["description"])
	}
	stop := doc["stopConditions"].([]any)[0].(map[string]any)
	if stop["source"] != "aws:cloudwatch:alarm" || stop["value"] != "arn:aws:cloudwatch:eu-west-1:123456789012:alarm:stop" {
		t.Errorf("stop condition = %v", stop)
	}
}

func TestFISActionMapping(t *testing.T) {
	tests := []struct {
		action, actionID, resourceType, targetKey string
		params                                    map[string]any
	}{
		{"ec2.terminate_one", "aws:ec2:terminate-instances", "aws:ec2:instance", "Instances", map[string]any{"skipOsShutdown": "false"}},
		{"ec2.az_outage_sim", "aws:ec2:stop-instances", "aws:ec2:instance", "Instances", map[string]any{"completeIfInstancesTerminated": "true", "startInstancesAfterDuration": "PT2M"}},
		{"rds.failover", "aws:rds:reboot-db-instances", "aws:rds:db", "DBInstances", map[string]any{"forceFailover": "true"}},
		{"elasticache.failover", "aws:elasticache:replicationgroup-interrupt-az-power", "aws:elasticache:replicationgroup", "ReplicationGroups", map[string]any{"duration": "PT2M"}},
		{"network.blackhole_az", "aws:network:disrupt-connectivity", "aws:ec2:subnet", "Subnets", map[string]any{"duration": "PT2M", "scope": "all"}},
	}
	for _, tc := range tests {
		t.Run(tc.action, func(t *testing.T) {
			doc := fisDoc(t, tc.action)
			acts := doc["actions"].(map[string]any)
			if len(acts) != 1 {
				t.Fatalf("actions = %v", acts)
			}
			a := acts["Run"].(map[string]any)
			if a["actionId"] != tc.actionID {
				t.Errorf("actionId = %v, want %s", a["actionId"], tc.actionID)
			}
			if diff := cmp.Diff(map[string]any{tc.targetKey: "Target"}, a["targets"]); diff != "" {
				t.Errorf("action targets (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.params, a["parameters"]); diff != "" {
				t.Errorf("parameters (-want +got):\n%s", diff)
			}
			tgt := doc["targets"].(map[string]any)["Target"].(map[string]any)
			if tgt["resourceType"] != tc.resourceType || tgt["selectionMode"] != "COUNT(1)" {
				t.Errorf("target = %v", tgt)
			}
		})
	}
}

func TestFISTargetsAreTagBasedWhenTagged(t *testing.T) {
	tgt := fisDoc(t, "rds.failover")["targets"].(map[string]any)["Target"].(map[string]any)
	if diff := cmp.Diff(map[string]any{"team": "payments", "timmy": "allowed"}, tgt["resourceTags"]); diff != "" {
		t.Errorf("resourceTags (-want +got):\n%s", diff)
	}
	if _, ok := tgt["resourceArns"]; ok {
		t.Error("tag-based target must not also list ARNs")
	}
}

func TestFISTargetsFallBackToARNs(t *testing.T) {
	tgt := fisDoc(t, "elasticache.failover")["targets"].(map[string]any)["Target"].(map[string]any)
	if diff := cmp.Diff([]any{"arn:aws:elasticache:eu-west-1:123456789012:replicationgroup:cache"}, tgt["resourceArns"]); diff != "" {
		t.Errorf("resourceArns (-want +got):\n%s", diff)
	}
	if _, ok := tgt["resourceTags"]; ok {
		t.Error("untagged target must not emit resourceTags")
	}
}

func TestFISAZOutageFiltersOnZonePlaceholder(t *testing.T) {
	tgt := fisDoc(t, "ec2.az_outage_sim")["targets"].(map[string]any)["Target"].(map[string]any)
	want := []any{map[string]any{"path": "Placement.AvailabilityZone", "values": []any{"REPLACE_ME_AZ"}}}
	if diff := cmp.Diff(want, tgt["filters"]); diff != "" {
		t.Errorf("filters (-want +got):\n%s", diff)
	}
	if _, ok := fisDoc(t, "rds.failover")["targets"].(map[string]any)["Target"].(map[string]any)["filters"]; ok {
		t.Error("only the AZ simulation filters on zone")
	}
}

func TestFISUsesMaxTargetsAndAccountFallback(t *testing.T) {
	req := request(samples[2])
	req.MaxTargets = 3
	req.Targets[0].Account = ""
	d := render(t, req)
	if !strings.Contains(d.Rendered, `"COUNT(3)"`) || !strings.Contains(d.Rendered, "arn:aws:iam::ACCOUNT_ID:role/") {
		t.Errorf("rendered:\n%s", d.Rendered)
	}
}

func TestFISDurationFormatting(t *testing.T) {
	req := request(samples[4]) // network.blackhole_az
	req.DurationS = 90
	if !strings.Contains(render(t, req).Rendered, `"duration": "PT90S"`) {
		t.Error("90s should render as PT90S")
	}
	req.DurationS = 180
	if !strings.Contains(render(t, req).Rendered, `"duration": "PT3M"`) {
		t.Error("180s should render as PT3M")
	}
}

func TestFISLongDescriptionIsTruncated(t *testing.T) {
	req := request(samples[2])
	req.Hypothesis = strings.Repeat("é", 600)
	var doc map[string]any
	if err := json.Unmarshal([]byte(render(t, req).Rendered), &doc); err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(doc["description"].(string))); got != 512 {
		t.Errorf("description length = %d runes, want 512 (FIS limit)", got)
	}
}

func TestFISRejections(t *testing.T) {
	tests := []struct {
		name string
		edit func(*contracts.ExperimentRequest)
		want string
	}{
		{"no cloudwatch stop", func(r *contracts.ExperimentRequest) {
			r.StopConditions = []contracts.StopCondition{{Kind: contracts.StopPrometheusQuery, Ref: "up"}}
		}, "aws_fis needs at least one cloudwatch_alarm stop condition"},
		{"too short", func(r *contracts.ExperimentRequest) { r.DurationS = 30 }, "duration_s must be at least 60 for AWS FIS"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := request(samples[4])
			tc.edit(&req)
			if _, err := Render(experiments.Default(), req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func yamlDoc(t *testing.T, s sample) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(render(t, request(s)).Rendered), &doc); err != nil {
		t.Fatalf("%s/%s: output is not YAML: %v", s.action, s.engine, err)
	}
	return doc
}

func TestChaosMeshKinds(t *testing.T) {
	tests := []struct{ action, kind, chaosAction string }{
		{"k8s.pod_kill", "PodChaos", "pod-kill"},
		{"k8s.node_drain_sim", "PodChaos", "pod-kill"},
		{"k8s.cpu_stress", "StressChaos", ""},
		{"k8s.network_delay", "NetworkChaos", "delay"},
		{"k8s.zone_partition", "NetworkChaos", "partition"},
	}
	for _, tc := range tests {
		t.Run(tc.action, func(t *testing.T) {
			for _, s := range samples {
				if s.action != tc.action || s.engine != contracts.EngineChaosMesh {
					continue
				}
				doc := yamlDoc(t, s)
				if doc["apiVersion"] != "chaos-mesh.org/v1alpha1" || doc["kind"] != tc.kind {
					t.Fatalf("apiVersion/kind = %v/%v", doc["apiVersion"], doc["kind"])
				}
				spec := doc["spec"].(map[string]any)
				if got, _ := spec["action"].(string); got != tc.chaosAction {
					t.Errorf("spec.action = %q, want %q", got, tc.chaosAction)
				}
				if spec["duration"] != "120s" {
					t.Errorf("duration = %v", spec["duration"])
				}
				meta := doc["metadata"].(map[string]any)
				ann := meta["annotations"].(map[string]any)
				if ann["timmy.dev/finding-id"] != "0123456789abcdef" || ann["timmy.dev/hypothesis"] != "It survives." {
					t.Errorf("annotations = %v", ann)
				}
				return
			}
			t.Fatal("no sample")
		})
	}
}

func chaosSpec(t *testing.T, req contracts.ExperimentRequest) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(render(t, req).Rendered), &doc); err != nil {
		t.Fatal(err)
	}
	return doc["spec"].(map[string]any)
}

func TestChaosMeshModeIsBoundedByCapacity(t *testing.T) {
	req := request(samples[5]) // pod_kill, MaxTargets 1
	spec := chaosSpec(t, req)
	if spec["mode"] != "one" {
		t.Errorf("mode = %v, want one", spec["mode"])
	}
	if _, ok := spec["value"]; ok {
		t.Error("mode one has no value")
	}
	req.MaxTargets = 4
	spec = chaosSpec(t, req)
	if spec["mode"] != "fixed-percent" || spec["value"] != "33" {
		t.Errorf("mode/value = %v/%v, want fixed-percent/33", spec["mode"], spec["value"])
	}
}

func TestChaosMeshNodeDrainAlwaysUsesPercentAndNodeSelector(t *testing.T) {
	spec := chaosSpec(t, request(samples[6]))
	if spec["mode"] != "fixed-percent" || spec["value"] != "33" {
		t.Errorf("mode/value = %v/%v", spec["mode"], spec["value"])
	}
	sel := spec["selector"].(map[string]any)
	if diff := cmp.Diff([]any{"node-a"}, sel["nodes"]); diff != "" {
		t.Errorf("nodes (-want +got):\n%s", diff)
	}
	if _, ok := sel["labelSelectors"]; ok {
		t.Error("node drain selects by node, not label")
	}
}

func TestChaosMeshSelectorAndPayloads(t *testing.T) {
	spec := chaosSpec(t, request(samples[5]))
	sel := spec["selector"].(map[string]any)
	if diff := cmp.Diff(map[string]any{"namespaces": []any{"shop"}, "labelSelectors": map[string]any{"app": "checkout"}}, sel); diff != "" {
		t.Errorf("selector (-want +got):\n%s", diff)
	}
	if spec["gracePeriod"] != 0 {
		t.Errorf("gracePeriod = %v", spec["gracePeriod"])
	}
	cpu := chaosSpec(t, request(samples[7]))["stressors"].(map[string]any)["cpu"].(map[string]any)
	if cpu["workers"] != 2 || cpu["load"] != 80 {
		t.Errorf("cpu = %v", cpu)
	}
	delay := chaosSpec(t, request(samples[8]))["delay"].(map[string]any)
	if delay["latency"] != "200ms" || delay["jitter"] != "20ms" || delay["correlation"] != "0" {
		t.Errorf("delay = %v", delay)
	}
	part := chaosSpec(t, request(samples[9]))
	if part["direction"] != "both" || cmp.Diff([]any{"REPLACE_ME_CIDR"}, part["externalTargets"]) != "" {
		t.Errorf("partition = %v", part)
	}
}

func TestChaosMeshUsesTargetTagsAsLabels(t *testing.T) {
	req := request(samples[5])
	req.Targets[0].Tags = map[string]string{"app.kubernetes.io/name": "checkout", "tier": "web"}
	sel := chaosSpec(t, req)["selector"].(map[string]any)
	want := map[string]any{"app.kubernetes.io/name": "checkout", "tier": "web"}
	if diff := cmp.Diff(want, sel["labelSelectors"]); diff != "" {
		t.Errorf("labelSelectors (-want +got):\n%s", diff)
	}
}

func TestK8sTargetsMustBeNamespaced(t *testing.T) {
	for _, engine := range []contracts.Engine{contracts.EngineChaosMesh, contracts.EngineLitmus} {
		req := request(samples[5])
		req.Engine = engine
		req.Targets[0].ID = "checkout"
		_, err := Render(experiments.Default(), req)
		if err == nil || !strings.Contains(err.Error(), "want namespace/name") {
			t.Errorf("%s: err = %v", engine, err)
		}
	}
	req := request(samples[10]) // toxiproxy service
	req.Targets[0].ID = "payments"
	if _, err := Render(experiments.Default(), req); err == nil || !strings.Contains(err.Error(), "want namespace/name") {
		t.Errorf("toxiproxy: err = %v", err)
	}
}

func TestLitmusEngines(t *testing.T) {
	tests := []struct {
		sampleIdx  int
		experiment string
		appKind    string
		env        map[string]string
	}{
		{11, "pod-delete", "deployment", map[string]string{"TOTAL_CHAOS_DURATION": "120", "PODS_AFFECTED_PERC": "33", "FORCE": "false"}},
		{12, "pod-cpu-hog", "statefulset", map[string]string{"TOTAL_CHAOS_DURATION": "120", "PODS_AFFECTED_PERC": "33", "CPU_CORES": "2", "CPU_LOAD": "80"}},
		{13, "pod-network-latency", "deployment", map[string]string{"TOTAL_CHAOS_DURATION": "120", "PODS_AFFECTED_PERC": "33", "NETWORK_LATENCY": "200", "JITTER": "20"}},
	}
	for _, tc := range tests {
		t.Run(tc.experiment, func(t *testing.T) {
			doc := yamlDoc(t, samples[tc.sampleIdx])
			if doc["apiVersion"] != "litmuschaos.io/v1alpha1" || doc["kind"] != "ChaosEngine" {
				t.Fatalf("apiVersion/kind = %v/%v", doc["apiVersion"], doc["kind"])
			}
			spec := doc["spec"].(map[string]any)
			if spec["engineState"] != "active" || spec["chaosServiceAccount"] != "REPLACE_ME_LITMUS_SERVICE_ACCOUNT" {
				t.Errorf("spec = %v", spec)
			}
			app := spec["appinfo"].(map[string]any)
			if app["appkind"] != tc.appKind || app["appns"] != "shop" {
				t.Errorf("appinfo = %v", app)
			}
			exp := spec["experiments"].([]any)[0].(map[string]any)
			if exp["name"] != tc.experiment {
				t.Errorf("experiment = %v", exp["name"])
			}
			espec := exp["spec"].(map[string]any)
			got := map[string]string{}
			for _, e := range espec["components"].(map[string]any)["env"].([]any) {
				m := e.(map[string]any)
				got[m["name"].(string)] = m["value"].(string)
			}
			if diff := cmp.Diff(tc.env, got); diff != "" {
				t.Errorf("env (-want +got):\n%s", diff)
			}
			probe := espec["probe"].([]any)[0].(map[string]any)
			in := probe["httpProbe/inputs"].(map[string]any)
			if probe["type"] != "httpProbe" || !strings.Contains(in["url"].(string), "REPLACE_ME_SERVICE.shop.svc.cluster.local") {
				t.Errorf("probe = %v", probe)
			}
		})
	}
}

func TestLitmusLabelSelectorFromTags(t *testing.T) {
	req := request(samples[11])
	req.Targets[0].Tags = map[string]string{"tier": "web", "app": "checkout"}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(render(t, req).Rendered), &doc); err != nil {
		t.Fatal(err)
	}
	app := doc["spec"].(map[string]any)["appinfo"].(map[string]any)
	if app["applabel"] != "app=checkout,tier=web" {
		t.Errorf("applabel = %v", app["applabel"])
	}
}

func TestLitmusDefaultLabel(t *testing.T) {
	app := yamlDoc(t, samples[11])["spec"].(map[string]any)["appinfo"].(map[string]any)
	if app["applabel"] != "app=checkout" {
		t.Errorf("applabel = %v", app["applabel"])
	}
}

func TestLitmusRejectsActionsWithoutAnExperiment(t *testing.T) {
	cat, err := experiments.Load([]byte(`
actions:
  - id: k8s.zone_partition
    engine: chaos_mesh
    alt_engines: [litmus]
    description: x
    resource_kinds: [apps/v1/Deployment]
    max_duration_s: 300
    hypothesis: h
`))
	if err != nil {
		t.Fatal(err)
	}
	req := request(samples[11])
	req.Action = "k8s.zone_partition"
	if _, err := Render(cat, req); err == nil || !strings.Contains(err.Error(), "no Litmus experiment for action 'k8s.zone_partition'") {
		t.Fatalf("err = %v", err)
	}
}

func TestToxiproxyPayload(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal([]byte(render(t, request(samples[10])).Rendered), &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"finding_id": "0123456789abcdef",
		"proxy":      "REPLACE_ME_PROXY_NAME",
		"duration_s": float64(120),
		"toxic": map[string]any{
			"name": "timmy-latency", "type": "latency", "stream": "downstream", "toxicity": float64(1),
			"attributes": map[string]any{"latency": float64(500), "jitter": float64(50)},
		},
	}
	if diff := cmp.Diff(want, doc); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestRenderRejectsInvalidRequests(t *testing.T) {
	req := request(samples[2])
	req.Action = "rds.delete_snapshot"
	_, err := Render(experiments.Default(), req)
	if err == nil || !strings.Contains(err.Error(), "Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover.") {
		t.Fatalf("err = %v", err)
	}
}

func TestRenderRejectsUnknownEngine(t *testing.T) {
	req := request(samples[0])
	req.Engine = contracts.Engine("bogus")
	if _, err := Render(experiments.Default(), req); err == nil || !strings.Contains(err.Error(), "engine") {
		t.Fatalf("err = %v, want an engine error", err)
	}
}

func TestUnmappedActionsAreRejectedPerEngine(t *testing.T) {
	cat, err := experiments.Load([]byte(`
actions:
  - {id: custom.fis, engine: aws_fis, description: d, resource_kinds: [ec2.instance], max_duration_s: 300, hypothesis: h}
  - {id: custom.mesh, engine: chaos_mesh, description: d, resource_kinds: [apps/v1/Deployment], max_duration_s: 300, hypothesis: h}
`))
	if err != nil {
		t.Fatal(err)
	}
	fis := request(samples[0])
	fis.Action = "custom.fis"
	mesh := request(samples[5])
	mesh.Action = "custom.mesh"
	for req, want := range map[string]contracts.ExperimentRequest{"no AWS FIS mapping for action 'custom.fis'": fis, "no Chaos Mesh mapping for action 'custom.mesh'": mesh} {
		if _, err := Render(cat, want); err == nil || !strings.Contains(err.Error(), req) {
			t.Errorf("err = %v, want %q", err, req)
		}
	}
}

func TestBoundaryValues(t *testing.T) {
	req := request(samples[4])
	req.DurationS = 60 // exactly FIS's minimum
	if _, err := Render(experiments.Default(), req); err != nil {
		t.Errorf("60s rejected: %v", err)
	}
	prefix := "Timmy draft: rds.failover on " + samples[2].target.ID + " (finding 0123456789abcdef). Hypothesis: "
	for _, extra := range []int{0, 1} { // description exactly at, then one over, the 512 limit
		r := request(samples[2])
		r.Hypothesis = strings.Repeat("x", 512-len([]rune(prefix))+extra)
		var doc map[string]any
		if err := json.Unmarshal([]byte(render(t, r).Rendered), &doc); err != nil {
			t.Fatal(err)
		}
		if got := len(doc["description"].(string)); got != 512 {
			t.Errorf("extra=%d: description length %d, want 512", extra, got)
		}
	}
	r := request(samples[5])
	r.FindingID = "12345678" // exactly the short id length
	if got := render(t, r).Rendered; !strings.Contains(got, "name: timmy-k8s-pod-kill-12345678\n") {
		t.Errorf("name wrong:\n%s", got)
	}
}

func TestFISTerraformTargetsGetARNPlaceholders(t *testing.T) {
	for addr, want := range map[string]string{
		"aws_db_instance.main":                          "REPLACE_ME_ARN_FOR_AWS_DB_INSTANCE_MAIN",
		"module.data.aws_rds_cluster.ledger":            "REPLACE_ME_ARN_FOR_MODULE_DATA_AWS_RDS_CLUSTER_LEDGER",
		`module.web.aws_autoscaling_group.web["blue"]`:  "REPLACE_ME_ARN_FOR_MODULE_WEB_AWS_AUTOSCALING_GROUP_WEB_BLUE",
		"aws_elasticache_replication_group.sessions[0]": "REPLACE_ME_ARN_FOR_AWS_ELASTICACHE_REPLICATION_GROUP_SESSIONS_0",
	} {
		t.Run(addr, func(t *testing.T) {
			req := request(samples[2]) // rds.failover
			req.Targets = []contracts.ResourceRef{{
				Provider: contracts.ProviderTerraform, Kind: "rds.db_instance", ID: addr, Environment: "staging",
				Tags: map[string]string{"env": "prod", "team": "orders"},
			}}
			d := render(t, req)
			var doc struct {
				Description string
				Targets     map[string]struct {
					ResourceArns []string
					ResourceTags map[string]string
				}
			}
			if err := json.Unmarshal([]byte(d.Rendered), &doc); err != nil {
				t.Fatal(err)
			}
			tgt := doc.Targets["Target"]
			if diff := cmp.Diff([]string{want}, tgt.ResourceArns); diff != "" {
				t.Errorf("resourceArns (-want +got):\n%s", diff)
			}
			if tgt.ResourceTags != nil {
				t.Errorf("a planned resource's tags must not select live resources: %v", tgt.ResourceTags)
			}
			for _, w := range []string{"Terraform address", addr, want} {
				if !strings.Contains(doc.Description, w) {
					t.Errorf("description must say the target is a Terraform address; lacks %q:\n%s", w, doc.Description)
				}
			}
			if strings.Contains(d.Rendered, `"`+addr+`"`) && !strings.Contains(addr, `"`) {
				t.Errorf("the address must not appear as an ARN:\n%s", d.Rendered)
			}
		})
	}
}

func TestFISTerraformNoteSurvivesDescriptionTruncation(t *testing.T) {
	req := request(samples[2])
	req.Hypothesis = strings.Repeat("long ", 200)
	req.Targets = []contracts.ResourceRef{{Provider: contracts.ProviderTerraform, Kind: "rds.db_instance", ID: "aws_db_instance.main", Environment: "staging"}}
	var doc struct{ Description string }
	if err := json.Unmarshal([]byte(render(t, req).Rendered), &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Description, "REPLACE_ME_ARN_FOR_AWS_DB_INSTANCE_MAIN") {
		t.Errorf("description:\n%s", doc.Description)
	}
}
