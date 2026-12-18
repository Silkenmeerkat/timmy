//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/referee"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type refereeCase struct {
	Name           string                      `json:"name"`
	Level          contracts.Level             `json:"level"`
	AllowProtected bool                        `json:"allow_protected"`
	Grounded       bool                        `json:"grounded"`
	Now            time.Time                   `json:"now"`
	Request        contracts.ExperimentRequest `json:"request"`
	WantAllowed    bool                        `json:"want_allowed"`
	WantFailed     []string                    `json:"want_failed"`
}

func loadRefereeCases(t *testing.T) []refereeCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "fixtures", "referee", "matrix.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []refereeCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("fixture matrix truncated: %d cases", len(cases))
	}
	return cases
}

func refereeConfig(c refereeCase) config.Config {
	cfg := config.Default()
	cfg.Level = c.Level
	cfg.Policy.AllowProtected = c.AllowProtected
	cfg.Policy.MaxCapacityPct = 50
	cfg.Policy.MaxDurationS = 600
	cfg.Environments = map[string]config.Environment{"staging": {}, "prod": {Protected: true}}
	return cfg
}

func TestRefereeMatrix(t *testing.T) {
	catalog := map[string]struct{}{"stop_instance": {}, "kill_pod": {}}
	for _, c := range loadRefereeCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Request.Validate(); err != nil && c.WantAllowed {
				t.Fatalf("an allowed fixture request should be structurally valid: %v", err)
			}
			rec := &audit.Recorder{}
			rctx := referee.Context{
				KillSwitch: killswitch.State{Grounded: c.Grounded},
				Catalog:    catalog, Now: c.Now, Audit: rec,
			}
			got, err := referee.Evaluate(context.Background(), c.Request, refereeConfig(c), rctx)
			if err != nil {
				t.Fatal(err)
			}
			if got.Allowed != c.WantAllowed {
				t.Errorf("Allowed = %v, want %v\n%s", got.Allowed, c.WantAllowed, strings.Join(got.Reasons, "\n"))
			}
			var failed []string
			for _, r := range got.Reasons {
				if rest, ok := strings.CutPrefix(r, "FAIL "); ok {
					id, _, _ := strings.Cut(rest, ":")
					failed = append(failed, id)
				}
			}
			slices.Sort(failed)
			want := slices.Clone(c.WantFailed)
			slices.Sort(want)
			if diff := cmp.Diff(want, failed, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("failed rules (-want +got):\n%s", diff)
			}
			if got.RequiredApprovals != 0 {
				t.Errorf("v0.1 drafts need no approvals, got %d", got.RequiredApprovals)
			}

			events := rec.Events()
			if len(events) != 1 || events[0].Kind != "policy.decision" {
				t.Fatalf("want exactly one policy.decision event, got %+v", events)
			}
			p := events[0].Payload
			if p["request_id"] != c.Request.ID || p["allowed"] != c.WantAllowed {
				t.Errorf("audit payload disagrees with decision: %v", p)
			}
			if reasons, _ := p["reasons"].([]any); len(reasons) != len(got.Reasons) {
				t.Errorf("audit reasons = %v, want %q", p["reasons"], got.Reasons)
			}
		})
	}
}

// TestRefereeInjectionFixtureMatchesCleanTwin proves the injection case's
// verdict is identical once the hostile strings are replaced by innocuous ones.
func TestRefereeInjectionFixtureMatchesCleanTwin(t *testing.T) {
	var hostile refereeCase
	for _, c := range loadRefereeCases(t) {
		if strings.HasPrefix(c.Name, "prompt injection") {
			hostile = c
		}
	}
	if hostile.Name == "" {
		t.Fatal("injection fixture missing")
	}
	clean := hostile
	clean.Request.FindingID = "f-clean"
	clean.Request.Hypothesis = "survives"
	clean.Request.Targets = []contracts.ResourceRef{{
		Provider: contracts.ProviderAWS, Kind: "ec2.instance", ID: "i-clean", Environment: "staging",
		Tags: map[string]string{"Name": "web"},
	}}
	catalog := map[string]struct{}{"stop_instance": {}}
	run := func(c refereeCase) contracts.PolicyDecision {
		d, err := referee.Evaluate(context.Background(), c.Request, refereeConfig(c),
			referee.Context{Catalog: catalog, Now: c.Now})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	h, c := run(hostile), run(clean)
	h.RequestID, c.RequestID = "", ""
	if diff := cmp.Diff(c, h); diff != "" {
		t.Errorf("hostile text changed the decision (-clean +hostile):\n%s", diff)
	}
}
