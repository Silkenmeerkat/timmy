package experiments

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const validDoc = `
actions:
  - id: rds.failover
    engine: aws_fis
    description: Force a Multi-AZ failover.
    resource_kinds: [rds.db_instance]
    params:
      force_failover: {type: bool, default: true, description: Force failover.}
      count: {type: int, default: 3, description: How many.}
      mode: {type: string, default: one, description: Mode.}
    max_duration_s: 300
    destructive: false
    hypothesis: "{resource} survives for {duration}s."
`

func TestEmbeddedCatalogHasTheElevenActions(t *testing.T) {
	want := []string{
		"dep.latency", "ec2.az_outage_sim", "ec2.terminate_one", "elasticache.failover",
		"k8s.cpu_stress", "k8s.network_delay", "k8s.node_drain_sim", "k8s.pod_kill",
		"k8s.zone_partition", "network.blackhole_az", "rds.failover",
	}
	var got []string
	for _, a := range Default().Actions() {
		got = append(got, a.ID)
		if a.Destructive {
			t.Errorf("%s is destructive", a.ID)
		}
		if !a.Engine.Valid() || a.MaxDurationS < 1 || len(a.ResourceKinds) == 0 || a.Hypothesis == "" || a.Description == "" {
			t.Errorf("%s incomplete: %+v", a.ID, a)
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("action ids (-want +got):\n%s", diff)
	}
}

func TestEmbeddedCatalogEngines(t *testing.T) {
	want := map[string]contracts.Engine{
		"ec2.terminate_one": contracts.EngineAWSFIS, "ec2.az_outage_sim": contracts.EngineAWSFIS,
		"rds.failover": contracts.EngineAWSFIS, "elasticache.failover": contracts.EngineAWSFIS,
		"network.blackhole_az": contracts.EngineAWSFIS, "k8s.pod_kill": contracts.EngineChaosMesh,
		"k8s.node_drain_sim": contracts.EngineChaosMesh, "k8s.cpu_stress": contracts.EngineChaosMesh,
		"k8s.network_delay": contracts.EngineChaosMesh, "k8s.zone_partition": contracts.EngineChaosMesh,
		"dep.latency": contracts.EngineToxiproxy,
	}
	for id, eng := range want {
		a, ok := Default().Get(id)
		if !ok || a.Engine != eng {
			t.Errorf("%s: engine = %q ok=%v, want %q", id, a.Engine, ok, eng)
		}
	}
	pod, _ := Default().Get("k8s.pod_kill")
	if !pod.SupportsEngine(contracts.EngineLitmus) || !pod.SupportsEngine(contracts.EngineChaosMesh) || pod.SupportsEngine(contracts.EngineAWSFIS) {
		t.Errorf("k8s.pod_kill engines wrong: %+v", pod)
	}
}

func TestLoadParsesAction(t *testing.T) {
	c, err := Load([]byte(validDoc))
	if err != nil {
		t.Fatal(err)
	}
	a, ok := c.Get("rds.failover")
	if !ok {
		t.Fatal("missing action")
	}
	if a.Engine != contracts.EngineAWSFIS || a.MaxDurationS != 300 || !slices.Equal(a.ResourceKinds, []string{"rds.db_instance"}) {
		t.Fatalf("action = %+v", a)
	}
	if got := a.IntParam("count"); got != 3 {
		t.Errorf("IntParam = %d", got)
	}
	if got := a.StrParam("mode"); got != "one" {
		t.Errorf("StrParam = %q", got)
	}
	if !a.BoolParam("force_failover") {
		t.Error("BoolParam = false")
	}
	if a.IntParam("absent") != 0 || a.StrParam("absent") != "" || a.BoolParam("absent") {
		t.Error("absent params must yield zero values")
	}
	if _, ok := c.Get("nope"); ok {
		t.Error("Get(nope) ok")
	}
}

func TestLoadRejections(t *testing.T) {
	mut := func(old, repl string) string { return strings.Replace(validDoc, old, repl, 1) }
	dup := validDoc + strings.TrimPrefix(validDoc, "\nactions:\n")
	tests := []struct{ name, doc, want string }{
		{"bad yaml", "actions: [", "catalog:"},
		{"unknown key", mut("destructive: false", "destructive: false\n    sneaky: 1"), "sneaky"},
		{"empty", "actions: []", "no actions"},
		{"destructive", mut("destructive: false", "destructive: true"), "action 'rds.failover': destructive actions are not allowed"},
		{"unknown engine", mut("aws_fis", "skynet"), "action 'rds.failover': unknown engine 'skynet'"},
		{"unknown alt engine", mut("engine: aws_fis", "engine: aws_fis\n    alt_engines: [skynet]"), "unknown alt engine 'skynet'"},
		{"duplicate", dup, "duplicate action id 'rds.failover'"},
		{"empty id", mut("id: rds.failover", "id: ''"), "action id must not be empty"},
		{"delete verb", mut("rds.failover", "rds.delete_snapshot"), "deletes data"},
		{"destroy verb", mut("rds.failover", "rds.destroy_it"), "deletes data"},
		{"snapshot noun", mut("rds.failover", "rds.snapshot_things"), "touches snapshots, backups or volumes"},
		{"backup kind", mut("rds.db_instance", "rds.backup"), "touches snapshots, backups or volumes"},
		{"volume kind", mut("rds.db_instance", "ebs.volume"), "touches snapshots, backups or volumes"},
		{"no kinds", mut("[rds.db_instance]", "[]"), "requires at least one resource kind"},
		{"zero duration", mut("max_duration_s: 300", "max_duration_s: 0"), "max_duration_s must be 1-3600"},
		{"too long", mut("max_duration_s: 300", "max_duration_s: 3601"), "max_duration_s must be 1-3600"},
		{"no description", mut("description: Force a Multi-AZ failover.", "description: ''"), "description must not be empty"},
		{"no hypothesis", mut(`hypothesis: "{resource} survives for {duration}s."`, "hypothesis: ''"), "hypothesis must not be empty"},
		{"bad param type", mut("type: bool", "type: float"), "param 'force_failover': unknown type 'float'"},
		{"mismatched default", mut("default: true", "default: yes please"), "param 'force_failover': default"},
		{"mismatched int default", mut("default: 3", "default: three"), "param 'count': default"},
		{"mismatched string default", mut("default: one", "default: 4"), "param 'mode': default"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load([]byte(tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestMustLoadPanicsOnBadCatalog(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	mustLoad([]byte("actions: []"))
}

func TestForKind(t *testing.T) {
	ids := func(as []Action) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.ID)
		}
		return out
	}
	if diff := cmp.Diff([]string{"rds.failover"}, ids(Default().ForKind("rds.db_instance"))); diff != "" {
		t.Fatalf("(-want +got)\n%s", diff)
	}
	if got := Default().ForKind("nonsense.kind"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func goodRequest() contracts.ExperimentRequest {
	return contracts.ExperimentRequest{
		ID: "r1", FindingID: "f1", Action: "rds.failover", Engine: contracts.EngineAWSFIS,
		Environment: "staging",
		Targets:     []contracts.ResourceRef{{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "arn:aws:rds:eu-west-1:1:db:x"}},
		MaxTargets:  1, MaxCapacityPct: 33, DurationS: 300, Hypothesis: "It fails over.",
		StopConditions: []contracts.StopCondition{{Kind: contracts.StopCloudWatchAlarm, Ref: "arn:alarm"}},
	}
}

func TestValidateRequest(t *testing.T) {
	tests := []struct {
		name string
		edit func(*contracts.ExperimentRequest)
		want []string
	}{
		{"ok", func(*contracts.ExperimentRequest) {}, nil},
		{"unknown action with kind", func(r *contracts.ExperimentRequest) { r.Action = "rds.delete_snapshot" },
			[]string{"Action 'rds.delete_snapshot' not in catalog. Available actions for rds.db_instance: rds.failover."}},
		{"unknown action unknown kind", func(r *contracts.ExperimentRequest) {
			r.Action = "x.y"
			r.Targets[0].Kind = "mystery.thing"
		}, []string{"Action 'x.y' not in catalog. No catalog action supports resource kind mystery.thing. Available actions: " + strings.Join(Default().IDs(), ", ") + "."}},
		{"engine mismatch", func(r *contracts.ExperimentRequest) { r.Engine = contracts.EngineChaosMesh },
			[]string{"Action 'rds.failover' runs on engine aws_fis, not chaos_mesh."}},
		{"kind mismatch", func(r *contracts.ExperimentRequest) { r.Targets[0].Kind = "ec2.instance" },
			[]string{"Action 'rds.failover' does not support target kind ec2.instance (target arn:aws:rds:eu-west-1:1:db:x). Supported kinds: rds.db_instance, rds.db_cluster."}},
		{"too long", func(r *contracts.ExperimentRequest) { r.DurationS = 301 },
			[]string{"duration_s 301 exceeds max_duration_s 300 for action 'rds.failover'."}},
		{"structural", func(r *contracts.ExperimentRequest) { r.StopConditions = nil },
			[]string{"contracts: experiment_request.stop_conditions: requires at least one stop condition"}},
		{"alt engine ok", func(r *contracts.ExperimentRequest) {
			r.Action = "k8s.pod_kill"
			r.Engine = contracts.EngineLitmus
			r.Targets[0].Kind = "apps/v1/Deployment"
			r.Targets[0].Provider = contracts.ProviderK8s
		}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := goodRequest()
			tc.edit(&r)
			if diff := cmp.Diff(tc.want, Default().Validate(r)); diff != "" {
				t.Fatalf("(-want +got)\n%s", diff)
			}
		})
	}
}

func TestValidateReportsEveryKindMismatch(t *testing.T) {
	r := goodRequest()
	r.Targets = append(r.Targets, contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "ec2.instance", ID: "i-1"})
	r.Targets = append(r.Targets, contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "ec2.subnet", ID: "s-1"})
	got := Default().Validate(r)
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestValidateUnknownActionWithoutTargets(t *testing.T) {
	r := goodRequest()
	r.Action = "rds.delete_snapshot"
	r.Targets = nil
	got := Default().Validate(r)
	want := "Action 'rds.delete_snapshot' not in catalog. Available actions: " + strings.Join(Default().IDs(), ", ") + "."
	if len(got) != 2 || got[1] != want {
		t.Fatalf("got %q", got)
	}
}

func TestActionsReturnsCopy(t *testing.T) {
	as := Default().Actions()
	as[0].ID = "mutated"
	if Default().Actions()[0].ID == "mutated" {
		t.Fatal("Actions leaked internal slice")
	}
}

func TestNotInCatalog(t *testing.T) {
	c := Default()
	if got, want := c.NotInCatalog("x.y", "rds.db_instance"), "Action 'x.y' not in catalog. Available actions for rds.db_instance: rds.failover."; got != want {
		t.Errorf("got %q", got)
	}
	if got, want := c.NotInCatalog("x.y", ""), "Action 'x.y' not in catalog. Available actions: "+strings.Join(c.IDs(), ", ")+"."; got != want {
		t.Errorf("got %q", got)
	}
}

func TestCheckHypothesis(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"ok", "Orders reconnects within 30s.", ""},
		{"max length counts characters", strings.Repeat("é", MaxHypothesisChars), ""},
		{"blank", "  \t ", "hypothesis must not be blank"},
		{"newline", "a\nb", "hypothesis must be a single line of plain text"},
		{"control", "a\x07", "hypothesis must be a single line of plain text"},
		{"too long", strings.Repeat("x", MaxHypothesisChars+1), "hypothesis must be at most 400 characters, got 401"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckHypothesis(tc.in); got != tc.want {
				t.Errorf("CheckHypothesis = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoadDurationBoundaries(t *testing.T) {
	for _, d := range []string{"1", "3600"} {
		doc := strings.Replace(validDoc, "max_duration_s: 300", "max_duration_s: "+d, 1)
		if _, err := Load([]byte(doc)); err != nil {
			t.Errorf("max_duration_s %s rejected: %v", d, err)
		}
	}
}
