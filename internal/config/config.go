// Package config loads and validates timmy.yaml.
//
// Decoding is strict: unknown keys are errors, which also means secrets have
// nowhere to live in the file (they come from environment variables).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Config is the whole timmy.yaml document.
type Config struct {
	Level        contracts.Level        `yaml:"level"`
	Attitude     int                    `yaml:"attitude"` // 0 report-card | 1 smirk | 2 brat | 3 tantrum
	Environments map[string]Environment `yaml:"environments"`
	Scouts       Scouts                 `yaml:"scouts"`
	Checks       Checks                 `yaml:"checks"`
	LLM          LLM                    `yaml:"llm"`
	Policy       Policy                 `yaml:"policy"`
	Outputs      Outputs                `yaml:"outputs"`
	Slack        Slack                  `yaml:"slack"`
	Storage      Storage                `yaml:"storage"`
	Skills       Skills                 `yaml:"skills"`
}

// Environment maps accounts and kube contexts to a named environment.
type Environment struct {
	AWSAccounts []string `yaml:"aws_accounts"`
	K8sContexts []string `yaml:"k8s_contexts"`
	Protected   bool     `yaml:"protected"`
}

// Scouts configures each scout.
type Scouts struct {
	AWS       AWSScout       `yaml:"aws"`
	K8s       K8sScout       `yaml:"k8s"`
	Terraform TerraformScout `yaml:"terraform"`
}

// AWSScout configures the AWS scout.
type AWSScout struct {
	Enabled  bool     `yaml:"enabled"`
	Regions  []string `yaml:"regions"`
	Profile  string   `yaml:"profile"`
	Endpoint string   `yaml:"endpoint"` // override for local emulators (moto); empty = AWS
}

// K8sScout configures the Kubernetes scout.
type K8sScout struct {
	Enabled    bool     `yaml:"enabled"`
	Contexts   []string `yaml:"contexts"`
	Kubeconfig string   `yaml:"kubeconfig"` // empty = default loading rules
}

// TerraformScout configures the Terraform state/plan scout.
type TerraformScout struct {
	Enabled    bool     `yaml:"enabled"`
	StateFiles []string `yaml:"state_files"`
}

// Checks tunes the check engine.
type Checks struct {
	Disabled          []string                      `yaml:"disabled"`
	SeverityOverrides map[string]contracts.Severity `yaml:"severity_overrides"`
}

// LLM configures the brain.
type LLM struct {
	Enabled          bool              `yaml:"enabled"`
	Models           []string          `yaml:"models"`    // "provider/model"
	Endpoints        map[string]string `yaml:"endpoints"` // provider prefix -> OpenAI-compatible base URL
	Pricing          map[string]Price  `yaml:"pricing"`
	Router           Router            `yaml:"router"`
	BudgetUSDPerScan float64           `yaml:"budget_usd_per_scan"`
}

// Price is a model's cost per million tokens.
type Price struct {
	InputPerMTok  float64 `yaml:"input_per_mtok"`
	OutputPerMTok float64 `yaml:"output_per_mtok"`
}

// Router configures model selection.
type Router struct {
	Strategy      string   `yaml:"strategy"`
	Window        int      `yaml:"window"`
	ExploreFloor  float64  `yaml:"explore_floor"`
	CostWeight    float64  `yaml:"cost_weight"`
	LatencyWeight float64  `yaml:"latency_weight"`
	Shadow        []string `yaml:"shadow"`
}

// Policy configures the Referee.
type Policy struct {
	DenyTags          map[string]string `yaml:"deny_tags"`
	AllowTags         map[string]string `yaml:"allow_tags"`
	MaxCapacityPct    int               `yaml:"max_capacity_pct"`
	MaxDurationS      int               `yaml:"max_duration_s"`
	BusinessHoursOnly bool              `yaml:"business_hours_only"`
	AllowProtected    bool              `yaml:"allow_protected"`
}

// Outputs configures report rendering.
type Outputs struct {
	Formats []string `yaml:"formats"`
	OutDir  string   `yaml:"out_dir"`
}

// Slack configures the Slack integration. Tokens come from the environment.
type Slack struct {
	Enabled    bool   `yaml:"enabled"`
	Channel    string `yaml:"channel"`
	SocketMode bool   `yaml:"socket_mode"`
}

// Storage configures the memory database.
type Storage struct {
	URL string `yaml:"url"`
}

// Skills configures extra Agent Skill directories.
type Skills struct {
	Paths []string `yaml:"paths"`
}

// Named defaults, each matching docs/PLAN.md §4.1.
const (
	defaultAttitude       = 1    // smirk
	defaultWindow         = 300  // outcomes per (job, model) the router remembers
	defaultExploreFloor   = 0.05 // minimum chance of trying a non-leader model
	defaultBudgetUSD      = 0.50 // per scan
	defaultMaxCapacityPct = 33   // never touch more than a third of a fleet
	defaultMaxDurationS   = 300  // five minutes
	maxAttitude           = 3
	maxPct                = 100
)

// Formats Timmy can render.
var knownFormats = []string{"md", "html", "json", "sarif"}

var storageSchemes = []string{"sqlite://", "postgres://", "postgresql://"}

// Default returns the configuration used when no file exists. Nothing is
// scanned until a scout is explicitly enabled.
func Default() Config {
	return Config{
		Attitude:     defaultAttitude,
		Environments: map[string]Environment{},
		Checks:       Checks{SeverityOverrides: map[string]contracts.Severity{}},
		LLM: LLM{
			Enabled:          true,
			Endpoints:        map[string]string{},
			Pricing:          map[string]Price{},
			Router:           Router{Strategy: "thompson", Window: defaultWindow, ExploreFloor: defaultExploreFloor},
			BudgetUSDPerScan: defaultBudgetUSD,
		},
		Policy: Policy{
			DenyTags:          map[string]string{"timmy": "never"},
			AllowTags:         map[string]string{"timmy": "allowed"},
			MaxCapacityPct:    defaultMaxCapacityPct,
			MaxDurationS:      defaultMaxDurationS,
			BusinessHoursOnly: true,
		},
		Outputs: Outputs{Formats: []string{"md"}, OutDir: "./timmy-report"},
		Storage: Storage{URL: "sqlite://.timmy/timmy.db"},
		Skills:  Skills{Paths: []string{"skills/"}},
	}
}

// Parse decodes YAML over the defaults and validates the result.
func Parse(data []byte) (Config, error) {
	c := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// LoadFile reads and parses path. A missing file wraps fs.ErrNotExist.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	c, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Validate reports every problem at once, joined.
func (c Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf("config: "+format, args...)) }

	switch {
	case !c.Level.Valid():
		add("level: must be 0-3, got %d", int(c.Level))
	case !c.Level.SupportedInV01():
		add("level: %d (%s) is not available in v0.1; use 0 (tattletale) or 1 (dare)", int(c.Level), c.Level)
	}
	if c.Attitude < 0 || c.Attitude > maxAttitude {
		add("attitude: must be 0-%d, got %d", maxAttitude, c.Attitude)
	}
	for _, id := range sortedKeys(c.Checks.SeverityOverrides) {
		if s := c.Checks.SeverityOverrides[id]; !s.Valid() {
			add("checks.severity_overrides[%q]: unknown severity %q", id, s)
		}
	}

	l := c.LLM
	if l.BudgetUSDPerScan < 0 {
		add("llm.budget_usd_per_scan: must not be negative, got %v", l.BudgetUSDPerScan)
	}
	for i, m := range l.Models {
		if p, name, ok := strings.Cut(m, "/"); !ok || p == "" || name == "" {
			add("llm.models[%d]: %q must look like provider/model", i, m)
		}
	}
	for _, m := range sortedKeys(l.Pricing) {
		if p := l.Pricing[m]; p.InputPerMTok < 0 || p.OutputPerMTok < 0 {
			add("llm.pricing[%q]: prices must not be negative", m)
		}
	}
	if l.Router.Strategy != "thompson" {
		add("llm.router.strategy: unknown strategy %q (want thompson)", l.Router.Strategy)
	}
	if l.Router.Window < 1 {
		add("llm.router.window: must be at least 1, got %d", l.Router.Window)
	}
	if l.Router.ExploreFloor < 0 || l.Router.ExploreFloor > 1 {
		add("llm.router.explore_floor: must be within [0, 1], got %v", l.Router.ExploreFloor)
	}
	if l.Router.CostWeight < 0 {
		add("llm.router.cost_weight: must not be negative")
	}
	if l.Router.LatencyWeight < 0 {
		add("llm.router.latency_weight: must not be negative")
	}

	if c.Policy.MaxCapacityPct < 1 || c.Policy.MaxCapacityPct > maxPct {
		add("policy.max_capacity_pct: must be 1-%d, got %d", maxPct, c.Policy.MaxCapacityPct)
	}
	if c.Policy.MaxDurationS < 1 || c.Policy.MaxDurationS > contracts.MaxExperimentDurationS {
		add("policy.max_duration_s: must be 1-%d, got %d", contracts.MaxExperimentDurationS, c.Policy.MaxDurationS)
	}

	if len(c.Outputs.Formats) == 0 {
		add("outputs.formats: at least one format is required (%s)", strings.Join(knownFormats, ", "))
	}
	for i, f := range c.Outputs.Formats {
		if !slices.Contains(knownFormats, f) {
			add("outputs.formats[%d]: unknown format %q (want %s)", i, f, strings.Join(knownFormats, ", "))
		}
	}
	if strings.TrimSpace(c.Outputs.OutDir) == "" {
		add("outputs.out_dir: must not be empty")
	}
	if !slices.ContainsFunc(storageSchemes, func(s string) bool { return strings.HasPrefix(c.Storage.URL, s) }) {
		add("storage.url: unsupported scheme in %q (want sqlite://, postgres:// or postgresql://)", c.Storage.URL)
	}
	return errors.Join(errs...)
}

// EnvironmentForAWSAccount returns the environment listing account. If several
// do, the alphabetically first name wins.
func (c Config) EnvironmentForAWSAccount(account string) (string, Environment, bool) {
	return c.findEnv(func(e Environment) []string { return e.AWSAccounts }, account)
}

// EnvironmentForK8sContext returns the environment listing kube context ctx.
func (c Config) EnvironmentForK8sContext(ctx string) (string, Environment, bool) {
	return c.findEnv(func(e Environment) []string { return e.K8sContexts }, ctx)
}

func (c Config) findEnv(field func(Environment) []string, v string) (string, Environment, bool) {
	for _, name := range sortedKeys(c.Environments) {
		if e := c.Environments[name]; slices.Contains(field(e), v) {
			return name, e, true
		}
	}
	return "", Environment{}, false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
