package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestDefaultIsValidAndSafe(t *testing.T) {
	d := Default()
	if err := d.Validate(); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
	if d.Level != contracts.LevelTattletale {
		t.Errorf("default level must be tattletale, got %v", d.Level)
	}
	if d.Attitude != 1 {
		t.Errorf("default attitude = %d, want 1 (smirk)", d.Attitude)
	}
	if d.Scouts.AWS.Enabled || d.Scouts.K8s.Enabled || d.Scouts.Terraform.Enabled {
		t.Error("no scout may be enabled without explicit config")
	}
	if d.Policy.AllowProtected {
		t.Error("allow_protected must default to false")
	}
	if diff := cmp.Diff(map[string]string{"timmy": "never"}, d.Policy.DenyTags); diff != "" {
		t.Errorf("deny tags (-want +got):\n%s", diff)
	}
	if d.Policy.MaxCapacityPct != 33 || d.Policy.MaxDurationS != 300 || !d.Policy.BusinessHoursOnly {
		t.Errorf("policy defaults: %+v", d.Policy)
	}
	if !d.LLM.Enabled || d.LLM.BudgetUSDPerScan != 0.50 || d.LLM.Router.Strategy != "thompson" || d.LLM.Router.Window != 300 || d.LLM.Router.ExploreFloor != 0.05 {
		t.Errorf("llm defaults: %+v", d.LLM)
	}
	if diff := cmp.Diff([]string{"md"}, d.Outputs.Formats); diff != "" {
		t.Errorf("formats: %s", diff)
	}
	if d.Outputs.OutDir != "./timmy-report" || d.Storage.URL != "sqlite://.timmy/timmy.db" {
		t.Errorf("paths: %+v %+v", d.Outputs, d.Storage)
	}
	if diff := cmp.Diff([]string{"skills/"}, d.Skills.Paths); diff != "" {
		t.Errorf("skills paths: %s", diff)
	}
}

const fullYAML = `
level: 1
attitude: 2
environments:
  staging: { aws_accounts: ["111111111111"], k8s_contexts: ["staging"] }
  prod:    { aws_accounts: ["222222222222"], k8s_contexts: ["prod"], protected: true }
scouts:
  aws: { enabled: true, regions: ["us-east-1", "eu-west-1"], profile: ro, endpoint: "http://localhost:5000" }
  k8s: { enabled: true, contexts: ["staging"], kubeconfig: /tmp/kc }
  terraform: { enabled: true, state_files: ["plan.json"] }
checks: { disabled: ["aws.s3.no_lifecycle"], severity_overrides: { aws.rds.single_az: critical } }
llm:
  enabled: false
  models: ["anthropic/claude-sonnet-5-5", "ollama/qwen3:32b"]
  endpoints: { ollama: "http://localhost:11434/v1" }
  pricing: { "anthropic/claude-sonnet-5-5": { input_per_mtok: 3, output_per_mtok: 15 } }
  router: { strategy: thompson, window: 50, explore_floor: 0.1, cost_weight: 0.2, latency_weight: 0.1, shadow: ["ollama/qwen3:32b"] }
  budget_usd_per_scan: 1.25
policy:
  deny_tags: { timmy: never }
  allow_tags: { timmy: allowed }
  max_capacity_pct: 10
  max_duration_s: 120
  business_hours_only: false
  allow_protected: true
outputs: { formats: ["md", "html", "json", "sarif"], out_dir: out }
slack: { enabled: true, channel: "#chaos", socket_mode: true }
storage: { url: "postgres://timmy@localhost/timmy" }
skills: { paths: ["skills/", "/opt/org-skills"] }
`

func TestParseFull(t *testing.T) {
	c, err := Parse([]byte(fullYAML))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Level:    contracts.LevelDare,
		Attitude: 2,
		Environments: map[string]Environment{
			"staging": {AWSAccounts: []string{"111111111111"}, K8sContexts: []string{"staging"}},
			"prod":    {AWSAccounts: []string{"222222222222"}, K8sContexts: []string{"prod"}, Protected: true},
		},
		Scouts: Scouts{
			AWS:       AWSScout{Enabled: true, Regions: []string{"us-east-1", "eu-west-1"}, Profile: "ro", Endpoint: "http://localhost:5000"},
			K8s:       K8sScout{Enabled: true, Contexts: []string{"staging"}, Kubeconfig: "/tmp/kc"},
			Terraform: TerraformScout{Enabled: true, StateFiles: []string{"plan.json"}},
		},
		Checks: Checks{Disabled: []string{"aws.s3.no_lifecycle"}, SeverityOverrides: map[string]contracts.Severity{"aws.rds.single_az": contracts.SeverityCritical}},
		LLM: LLM{
			Enabled:          false,
			Models:           []string{"anthropic/claude-sonnet-5-5", "ollama/qwen3:32b"},
			Endpoints:        map[string]string{"ollama": "http://localhost:11434/v1"},
			Pricing:          map[string]Price{"anthropic/claude-sonnet-5-5": {InputPerMTok: 3, OutputPerMTok: 15}},
			Router:           Router{Strategy: "thompson", Window: 50, ExploreFloor: 0.1, CostWeight: 0.2, LatencyWeight: 0.1, Shadow: []string{"ollama/qwen3:32b"}},
			BudgetUSDPerScan: 1.25,
		},
		Policy: Policy{
			DenyTags: map[string]string{"timmy": "never"}, AllowTags: map[string]string{"timmy": "allowed"},
			MaxCapacityPct: 10, MaxDurationS: 120, BusinessHoursOnly: false, AllowProtected: true,
		},
		Outputs: Outputs{Formats: []string{"md", "html", "json", "sarif"}, OutDir: "out"},
		Slack:   Slack{Enabled: true, Channel: "#chaos", SocketMode: true},
		Storage: Storage{URL: "postgres://timmy@localhost/timmy"},
		Skills:  Skills{Paths: []string{"skills/", "/opt/org-skills"}},
	}
	if diff := cmp.Diff(want, c); diff != "" {
		t.Fatalf("parsed config (-want +got):\n%s", diff)
	}
}

func TestParsePartialKeepsDefaults(t *testing.T) {
	c, err := Parse([]byte("attitude: 3\nscouts:\n  k8s: { enabled: true, contexts: [kind] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Attitude != 3 || !c.Scouts.K8s.Enabled {
		t.Errorf("overrides not applied: %+v", c)
	}
	if c.Policy.MaxDurationS != 300 || c.Outputs.OutDir != "./timmy-report" || !c.LLM.Enabled {
		t.Error("unspecified fields must keep defaults")
	}
}

func TestParseEmptyIsDefault(t *testing.T) {
	for _, in := range []string{"", "   \n", "# just a comment\n"} {
		c, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if diff := cmp.Diff(Default(), c); diff != "" {
			t.Fatalf("%q should equal defaults:\n%s", in, diff)
		}
	}
}

func TestParseRejectsUnknownKeys(t *testing.T) {
	// Strict decoding also keeps secrets out of the file: there is no key to put them in.
	_, err := Parse([]byte("llm:\n  api_key: sk-123\n"))
	if err == nil || !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("unknown key must be rejected by name, got %v", err)
	}
}

func TestParseRejectsMalformedYAML(t *testing.T) {
	_, err := Parse([]byte("level: [1\n"))
	if err == nil || !strings.HasPrefix(err.Error(), "config: ") {
		t.Fatalf("want config parse error, got %v", err)
	}
}

func TestParseRejectsLevelsAboveDare(t *testing.T) {
	for lvl, name := range map[string]string{"2": "supervised", "3": "unleashed"} {
		_, err := Parse([]byte("level: " + lvl))
		if err == nil {
			t.Fatalf("level %s must be rejected", lvl)
		}
		msg := err.Error()
		if !strings.Contains(msg, name) || !strings.Contains(msg, "not available in v0.1") {
			t.Errorf("level %s error should name the level and v0.1: %v", lvl, msg)
		}
	}
}

func TestValidateCollectsEveryProblem(t *testing.T) {
	c := Default()
	c.Level = 9
	c.Attitude = 4
	c.Checks.SeverityOverrides = map[string]contracts.Severity{"x": "severe"}
	c.LLM.BudgetUSDPerScan = -1
	c.LLM.Models = []string{"no-provider-prefix"}
	c.LLM.Pricing = map[string]Price{"a/b": {InputPerMTok: -1}}
	c.LLM.Router = Router{Strategy: "random", Window: 0, ExploreFloor: 1.5, CostWeight: -1, LatencyWeight: -1}
	c.Policy.MaxCapacityPct = 0
	c.Policy.MaxDurationS = 4000
	c.Outputs.Formats = []string{"pdf"}
	c.Outputs.OutDir = ""
	c.Storage.URL = "mysql://x"

	err := c.Validate()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{
		"level: must be 0-3, got 9",
		"attitude: must be 0-3, got 4",
		`checks.severity_overrides["x"]`,
		"llm.budget_usd_per_scan",
		`llm.models[0]: "no-provider-prefix"`,
		`llm.pricing["a/b"]`,
		`llm.router.strategy: unknown strategy "random"`,
		"llm.router.window",
		"llm.router.explore_floor",
		"llm.router.cost_weight",
		"llm.router.latency_weight",
		"policy.max_capacity_pct",
		"policy.max_duration_s",
		`outputs.formats[0]: unknown format "pdf"`,
		"outputs.out_dir",
		`storage.url: unsupported scheme in "mysql://x"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing problem %q in:\n%v", want, err)
		}
	}
}

func TestValidateRequiresAtLeastOneFormat(t *testing.T) {
	c := Default()
	c.Outputs.Formats = nil
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "outputs.formats: at least one") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateAcceptsAllStorageSchemes(t *testing.T) {
	for _, u := range []string{"sqlite://a.db", "postgres://h/db", "postgresql://h/db"} {
		c := Default()
		c.Storage.URL = u
		if err := c.Validate(); err != nil {
			t.Errorf("%s rejected: %v", u, err)
		}
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "timmy.yaml")
	if err := os.WriteFile(p, []byte("attitude: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFile(p)
	if err != nil || c.Attitude != 0 {
		t.Fatalf("LoadFile: %+v %v", c, err)
	}

	_, err = LoadFile(filepath.Join(dir, "missing.yaml"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file should wrap fs.ErrNotExist, got %v", err)
	}

	bad := filepath.Join(dir, "bad.yaml")
	_ = os.WriteFile(bad, []byte("level: 3\n"), 0o600)
	if _, err := LoadFile(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("invalid file error should name the path, got %v", err)
	}
}

func TestEnvironmentLookup(t *testing.T) {
	c, err := Parse([]byte(fullYAML))
	if err != nil {
		t.Fatal(err)
	}
	name, env, ok := c.EnvironmentForAWSAccount("222222222222")
	if !ok || name != "prod" || !env.Protected {
		t.Errorf("aws lookup: %q %+v %v", name, env, ok)
	}
	name, _, ok = c.EnvironmentForK8sContext("staging")
	if !ok || name != "staging" {
		t.Errorf("k8s lookup: %q %v", name, ok)
	}
	if _, _, ok := c.EnvironmentForAWSAccount("999"); ok {
		t.Error("unknown account should not match")
	}
	if _, _, ok := c.EnvironmentForK8sContext("nope"); ok {
		t.Error("unknown context should not match")
	}
}

func TestEnvironmentLookupIsDeterministic(t *testing.T) {
	// When two environments claim the same account, the alphabetically first wins.
	c := Default()
	c.Environments = map[string]Environment{
		"zeta":  {AWSAccounts: []string{"1"}},
		"alpha": {AWSAccounts: []string{"1"}},
	}
	for range 20 {
		if name, _, _ := c.EnvironmentForAWSAccount("1"); name != "alpha" {
			t.Fatalf("got %q", name)
		}
	}
}

func TestValidateBoundariesAreInclusive(t *testing.T) {
	type knob struct {
		name string
		set  func(*Config, float64)
		ok   []float64
		bad  []float64
	}
	knobs := []knob{
		{"attitude", func(c *Config, v float64) { c.Attitude = int(v) }, []float64{0, 3}, []float64{-1, 4}},
		{"llm.router.window", func(c *Config, v float64) { c.LLM.Router.Window = int(v) }, []float64{1}, []float64{0}},
		{"llm.router.explore_floor", func(c *Config, v float64) { c.LLM.Router.ExploreFloor = v }, []float64{0, 1}, []float64{-0.01, 1.01}},
		{"llm.budget_usd_per_scan", func(c *Config, v float64) { c.LLM.BudgetUSDPerScan = v }, []float64{0}, []float64{-0.01}},
		{"llm.router.cost_weight", func(c *Config, v float64) { c.LLM.Router.CostWeight = v }, []float64{0}, []float64{-0.01}},
		{"llm.router.latency_weight", func(c *Config, v float64) { c.LLM.Router.LatencyWeight = v }, []float64{0}, []float64{-0.01}},
		{"policy.max_capacity_pct", func(c *Config, v float64) { c.Policy.MaxCapacityPct = int(v) }, []float64{1, 100}, []float64{0, 101}},
		{"policy.max_duration_s", func(c *Config, v float64) { c.Policy.MaxDurationS = int(v) }, []float64{1, 3600}, []float64{0, 3601}},
	}
	for _, k := range knobs {
		for _, v := range k.ok {
			c := Default()
			k.set(&c, v)
			if err := c.Validate(); err != nil {
				t.Errorf("%s=%v should be accepted: %v", k.name, v, err)
			}
		}
		for _, v := range k.bad {
			c := Default()
			k.set(&c, v)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), k.name) {
				t.Errorf("%s=%v should be rejected, got %v", k.name, v, err)
			}
		}
	}
	c := Default()
	c.LLM.Pricing = map[string]Price{"a/b": {InputPerMTok: 0, OutputPerMTok: 0}}
	if err := c.Validate(); err != nil {
		t.Errorf("zero prices (local models) must be accepted: %v", err)
	}
	c.LLM.Pricing = map[string]Price{"a/b": {OutputPerMTok: -1}}
	if err := c.Validate(); err == nil {
		t.Error("negative output price must be rejected")
	}
}
