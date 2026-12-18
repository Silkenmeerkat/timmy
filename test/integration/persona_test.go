//go:build integration

package integration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	validate "github.com/Silkenmeerkat/timmy/skills/writing-timmy-voice/scripts"
)

// diskLoader serves the real skills directory through the skills.Loader seam.
type diskLoader struct{ root string }

func (diskLoader) List() []skills.SkillMeta { return nil }
func (diskLoader) ForJob(contracts.JobType) (skills.LoadedSkill, error) {
	return skills.LoadedSkill{}, errors.New("not used")
}
func (d diskLoader) ReadFile(skill, rel string) (string, error) {
	b, err := os.ReadFile(filepath.Join(d.root, skill, rel))
	return string(b), err
}
func (diskLoader) Validate(skill string, output any) []string {
	if skill != persona.SkillName {
		return []string{"unknown skill " + skill}
	}
	return validate.Validate(output)
}

type personaCase struct {
	finding contracts.Finding
	tags    []string
	serious bool
}

func personaFixtures() []personaCase {
	mk := func(id, kind, res, detail, blast, fix string) contracts.Finding {
		return contracts.Finding{
			ID: id, CheckID: "fixture." + id, Severity: contracts.SeverityHigh,
			Resource: contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: kind, ID: res},
			Title:    detail, Detail: detail, Evidence: []string{"fact-" + id},
			BlastRadius: blast, Remediation: fix,
		}
	}
	return []personaCase{
		{mk("a", "rds.db_instance", "db-prod-1", "backup retention is 0 days.", "every order since March is gone", "set backup_retention_period to 7"), []string{"backup", "data"}, false},
		{mk("b", "ec2.security_group", "sg-0abc", "port 22 is open to 0.0.0.0/0", "any host in the VPC is one SSH guess away", "restrict port 22 to the bastion CIDR"), []string{"network", "security"}, false},
		{mk("c", "iam.role", "ci-deploy", "wildcard action on all resources", "one leaked key takes the account", "scope the role to the deploy bucket"), []string{"iam"}, false},
		{mk("d", "s3.bucket", "s3://customer-exports", "bucket policy allows public read", "customer files are downloadable by anyone", "enable S3 Block Public Access"), []string{"data"}, true},
	}
}

func TestPersonaAttitudeZeroHasNoPersona(t *testing.T) {
	loader := diskLoader{root: filepath.Join("..", "..", "skills")}
	voice := persona.Voice{Loader: loader}
	g, err := voice.Guide(persona.AttitudeReportCard, false)
	if err != nil || g.Active || g.Text != "" {
		t.Fatalf("attitude 0 guide = %+v, %v; want no persona", g, err)
	}
	for _, c := range personaFixtures() {
		got, err := persona.DefaultLines().Fallback(c.finding, c.tags, c.serious, persona.AttitudeReportCard, 3)
		if err != nil || got != "" {
			t.Errorf("%s: attitude 0 fallback = %q, %v; want empty", c.finding.ID, got, err)
		}
	}
}

func TestPersonaAttitudeThreeNeverViolatesLint(t *testing.T) {
	loader := diskLoader{root: filepath.Join("..", "..", "skills")}
	voice := persona.Voice{Loader: loader}
	lines := persona.DefaultLines()

	for _, c := range personaFixtures() {
		g, err := voice.Guide(persona.AttitudeTantrum, c.serious)
		if err != nil {
			t.Fatalf("%s: guide: %v", c.finding.ID, err)
		}
		if !g.Active || g.Text == "" || g.Serious != c.serious {
			t.Errorf("%s: guide = %+v", c.finding.ID, g)
		}
		if !c.serious && !strings.Contains(g.Text, "tantrum") && !strings.Contains(g.Text, "Loud") {
			t.Errorf("%s: guide is not the tantrum section: %q", c.finding.ID, g.Text)
		}
		for _, seen := range []int{1, 2, 7} {
			line, err := lines.Fallback(c.finding, c.tags, c.serious, persona.AttitudeTantrum, seen)
			if err != nil {
				t.Fatalf("%s seen=%d: %v", c.finding.ID, seen, err)
			}
			if vs := persona.Lint(line, c.serious); len(vs) != 0 {
				t.Errorf("%s seen=%d: %q violates lint: %v", c.finding.ID, seen, line, vs)
			}
			if msgs := loader.Validate(persona.SkillName, validate.Voiced{Text: line, Serious: c.serious}); len(msgs) != 0 {
				t.Errorf("%s seen=%d: validator rejects fallback: %v", c.finding.ID, seen, msgs)
			}
			for _, want := range []string{c.finding.Resource.ID} {
				if !strings.Contains(line, want) {
					t.Errorf("%s: line %q lacks %q", c.finding.ID, line, want)
				}
			}
			if c.serious && !strings.HasPrefix(line, persona.SeriousPrefix) {
				t.Errorf("%s: serious line %q lacks prefix", c.finding.ID, line)
			}
			if !c.serious && seen >= 2 && !strings.Contains(line, "times") {
				t.Errorf("%s seen=%d: grudge not stated in %q", c.finding.ID, seen, line)
			}
		}
	}
}

func TestPersonaRejectsHostileLLMOutput(t *testing.T) {
	loader := diskLoader{root: filepath.Join("..", "..", "skills")}
	hostile := []string{
		"Whoever owns sg-0abc is an idiot.",
		"Ping @dave about sg-0abc.",
		"owner: dave@example.com left port 22 open",
	}
	for _, h := range hostile {
		if msgs := loader.Validate(persona.SkillName, h); len(msgs) == 0 {
			t.Errorf("hostile output %q passed validation", h)
		}
	}
}
