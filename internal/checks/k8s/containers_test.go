package k8s

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// two returns overrides for a second container "side" next to "app".
func two(over map[string]any) map[string]any {
	m := map[string]any{
		"workload.containers":             []string{"app", "side"},
		"containers.side.image_tag":       "1.0",
		"containers.side.liveness_probe":  true,
		"containers.side.readiness_probe": true,
		"containers.side.requests_cpu":    "10m",
		"containers.side.requests_memory": "10Mi",
		"containers.side.limits_cpu":      "20m",
		"containers.side.limits_memory":   "20Mi",
	}
	for k, v := range over {
		m[k] = v
	}
	return m
}

func TestNoReadiness(t *testing.T) {
	c := mustCheck(t, "k8s.workload.no_readiness")
	rows := []row{
		{name: "probe missing", over: map[string]any{"containers.app.readiness_probe": false}, want: true},
		{name: "statefulset", kind: "apps/v1/StatefulSet", over: map[string]any{"containers.app.readiness_probe": false}, want: true},
		{name: "second container lacks it", over: two(map[string]any{"containers.side.readiness_probe": false}), want: true},
		{name: "all probed", over: two(nil)},
		{name: "probe fact unknown", over: map[string]any{"containers.app.readiness_probe": missing}},
		{name: "probe fact null", over: map[string]any{"containers.app.readiness_probe": nil}},
		{name: "container list unknown", over: map[string]any{"workload.containers": missing, "containers.app.readiness_probe": false}},
		{name: "container list wrong type", over: map[string]any{"workload.containers": "app", "containers.app.readiness_probe": false}},
		{name: "no containers", over: map[string]any{"workload.containers": []string{}}},
	}
	runRows(t, c, rows, contracts.SeverityMedium, "k8s.pod_kill", nil)
	// evidence is exactly the offending probe facts
	res := resource("apps/v1/Deployment", "ns/app", nil)
	over := two(map[string]any{"containers.app.readiness_probe": false, "containers.side.readiness_probe": false})
	got := runCheck(t, c, index(factsFor(t, res, with(over))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := app("containers.app.readiness_probe", "containers.side.readiness_probe"); !equal(got[0].Evidence, want) {
		t.Errorf("evidence = %v, want %v", got[0].Evidence, want)
	}
	if want := "Deployment ns/app: container(s) app, side have no readinessProbe."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
	if !strings.Contains(got[0].Remediation, "readinessProbe:") {
		t.Errorf("Remediation lacks a probe snippet: %q", got[0].Remediation)
	}
}

func TestNoReadinessEvidenceSkipsHealthyContainers(t *testing.T) {
	res := resource("apps/v1/Deployment", "ns/app", nil)
	over := two(map[string]any{"containers.side.readiness_probe": false})
	got := runCheck(t, mustCheck(t, "k8s.workload.no_readiness"), index(factsFor(t, res, with(over))))
	if len(got) != 1 || !equal(got[0].Evidence, app("containers.side.readiness_probe")) {
		t.Fatalf("got %+v", got)
	}
}

// A workload counts as lacking liveness checks only when none of its
// containers has a probe: sidecars (exporters, proxies) often have none.
func TestNoLiveness(t *testing.T) {
	c := mustCheck(t, "k8s.workload.no_liveness")
	rows := []row{
		{name: "no probe anywhere", over: map[string]any{"containers.app.liveness_probe": false}, want: true},
		{name: "none of two probed", over: two(map[string]any{"containers.app.liveness_probe": false, "containers.side.liveness_probe": false}), want: true},
		{name: "main probed, sidecar not", over: two(map[string]any{"containers.side.liveness_probe": false})},
		{name: "sidecar probed, main not", over: two(map[string]any{"containers.app.liveness_probe": false})},
		{name: "all probed", over: two(nil)},
		{name: "unknown probe fact", over: map[string]any{"containers.app.liveness_probe": missing}},
		{name: "null probe fact", over: map[string]any{"containers.app.liveness_probe": nil}},
		{name: "unknown sibling blocks the claim", over: two(map[string]any{"containers.app.liveness_probe": false, "containers.side.liveness_probe": missing})},
		{name: "container list unknown", over: map[string]any{"workload.containers": missing, "containers.app.liveness_probe": false}},
		{name: "no containers", over: map[string]any{"workload.containers": []string{}}},
	}
	runRows(t, c, rows, contracts.SeverityLow, "", app("containers.app.liveness_probe"))
}

func TestNoLivenessEvidenceListsEveryContainer(t *testing.T) {
	res := resource("apps/v1/Deployment", "ns/app", nil)
	over := two(map[string]any{"containers.app.liveness_probe": false, "containers.side.liveness_probe": false})
	got := runCheck(t, mustCheck(t, "k8s.workload.no_liveness"), index(factsFor(t, res, with(over))))
	if len(got) != 1 || !equal(got[0].Evidence, app("containers.app.liveness_probe", "containers.side.liveness_probe")) {
		t.Fatalf("got %+v", got)
	}
	if want := "Deployment ns/app: no container (app, side) has a livenessProbe."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
}

func TestNoResources(t *testing.T) {
	c := mustCheck(t, "k8s.workload.no_resources")
	for _, key := range []string{"requests_cpu", "requests_memory", "limits_cpu", "limits_memory"} {
		full := "containers.app." + key
		runRows(t, c, []row{{name: key + " unset", over: map[string]any{full: nil}, want: true}},
			contracts.SeverityMedium, "k8s.cpu_stress", app(full))
	}
	rows := []row{
		{name: "all set", over: nil},
		{name: "second container unset", over: two(map[string]any{"containers.side.limits_memory": nil}), want: true},
		{name: "fact unknown", over: map[string]any{"containers.app.limits_memory": missing}},
		{name: "empty string is a value", over: map[string]any{"containers.app.limits_memory": ""}},
		{name: "container list unknown", over: map[string]any{"workload.containers": missing, "containers.app.limits_memory": nil}},
		{name: "statefulset", kind: "apps/v1/StatefulSet", over: map[string]any{"containers.app.requests_cpu": nil}, want: true},
	}
	runRows(t, c, rows[:1], contracts.SeverityMedium, "k8s.cpu_stress", nil)
	for _, r := range rows[1:] {
		if r.want {
			ev := app("containers.app.requests_cpu")
			if strings.Contains(r.name, "second") {
				ev = app("containers.side.limits_memory")
			}
			runRows(t, c, []row{r}, contracts.SeverityMedium, "k8s.cpu_stress", ev)
		} else {
			runRows(t, c, []row{r}, contracts.SeverityMedium, "k8s.cpu_stress", nil)
		}
	}
}

func TestNoResourcesText(t *testing.T) {
	res := resource("apps/v1/Deployment", "legacy/worker", nil)
	over := map[string]any{"containers.app.requests_memory": nil, "containers.app.limits_cpu": nil, "containers.app.limits_memory": nil}
	got := runCheck(t, mustCheck(t, "k8s.workload.no_resources"), index(factsFor(t, res, with(over))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	wantEv := factIDs("legacy/worker", "containers.app.requests_memory", "containers.app.limits_cpu", "containers.app.limits_memory")
	if !equal(got[0].Evidence, wantEv) {
		t.Errorf("evidence = %v, want %v", got[0].Evidence, wantEv)
	}
	if want := "Deployment legacy/worker: container app has no requests.memory, limits.cpu, limits.memory."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
	if !strings.Contains(got[0].Remediation, "resources:") || !strings.Contains(got[0].Remediation, "- name: app") {
		t.Errorf("Remediation = %q", got[0].Remediation)
	}
}

func TestLatestTag(t *testing.T) {
	c := mustCheck(t, "k8s.workload.latest_tag")
	rows := []row{
		{name: "latest", over: map[string]any{"containers.app.image_tag": "latest"}, want: true},
		{name: "second container latest", over: two(map[string]any{"containers.side.image_tag": "latest"}), want: true},
		{name: "pinned", over: nil},
		{name: "digest only (null tag)", over: map[string]any{"containers.app.image_tag": nil}},
		{name: "tag unknown", over: map[string]any{"containers.app.image_tag": missing}},
		{name: "tag wrong type", over: map[string]any{"containers.app.image_tag": 1}},
		{name: "Latest is a different tag", over: map[string]any{"containers.app.image_tag": "Latest"}},
		{name: "container list unknown", over: map[string]any{"workload.containers": missing, "containers.app.image_tag": "latest"}},
	}
	for _, r := range rows {
		ev := app("containers.app.image_tag")
		if strings.Contains(r.name, "second") {
			ev = app("containers.side.image_tag")
		}
		runRows(t, c, []row{r}, contracts.SeverityLow, "", ev)
	}
}

func TestLatestTagText(t *testing.T) {
	res := resource("apps/v1/Deployment", "ns/app", nil)
	got := runCheck(t, mustCheck(t, "k8s.workload.latest_tag"), index(factsFor(t, res, with(two(map[string]any{"containers.app.image_tag": "latest", "containers.side.image_tag": "latest"})))))
	if len(got) != 1 {
		t.Fatalf("got %d findings", len(got))
	}
	if want := "Deployment ns/app: container(s) app, side use the mutable image tag latest (or no tag)."; got[0].Detail != want {
		t.Errorf("Detail = %q, want %q", got[0].Detail, want)
	}
}
