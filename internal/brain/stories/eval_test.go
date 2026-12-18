package stories

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/brain/providers"
	"github.com/Silkenmeerkat/timmy/internal/brain/validate"
	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	remvalidate "github.com/Silkenmeerkat/timmy/skills/writing-remediations/scripts"
)

const skillDir = "../../../skills/writing-remediations/evals"

type scenario struct {
	Name  string `json:"name"`
	Job   string `json:"job"`
	Input struct {
		Finding contracts.Finding `json:"finding"`
		Facts   []contracts.Fact  `json:"facts"`
	} `json:"input"`
	Expect struct {
		Format          string   `json:"format"`
		SnippetContains []string `json:"snippet_contains"`
		SnippetForbids  []string `json:"snippet_forbids"`
		PlainLanguage   bool     `json:"plain_language"`
	} `json:"expect"`
}

func loadScenarios(t *testing.T) []scenario {
	t.Helper()
	f, err := os.Open(skillDir + "/scenarios.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []scenario
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var s scenario
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatalf("scenario line: %v", err)
		}
		out = append(out, s)
	}
	return out
}

type validatingLoader struct{}

func (validatingLoader) List() []skills.SkillMeta { return nil }
func (validatingLoader) ForJob(contracts.JobType) (skills.LoadedSkill, error) {
	return skills.LoadedSkill{Meta: skills.SkillMeta{Name: "writing-remediations"}, Body: "eval"}, nil
}
func (validatingLoader) ReadFile(string, string) (string, error) { return "", nil }
func (validatingLoader) Validate(_ string, out any) []string     { return remvalidate.Validate(out) }

// jokeWords are tone markers a serious remediation must not contain.
var jokeWords = []string{"lol", "genius", "oops", "oh boy"}

func score(t *testing.T, s scenario, answers string) []string {
	t.Helper()
	fake, err := providers.NewFake(os.DirFS(answers))
	if err != nil {
		t.Fatal(err)
	}
	rec := &audit.Recorder{}
	clock := contracts.FixedClock(at)
	r := &Remediator{
		Runner:  &providers.Runner{Provider: fake, Skills: validatingLoader{}, Audit: rec, Clock: clock},
		Models:  providers.StaticModel("fake/model"),
		Enabled: true, Emitter: validate.Emitter{Sink: rec, Clock: clock},
	}
	got, err := r.Remediate(context.Background(), s.Input.Finding, contracts.NewFactIndex(s.Input.Facts...))
	if err != nil {
		t.Fatal(err)
	}
	var fails []string
	for _, k := range rec.Kinds() {
		if k == "llm.fallback" || k == "llm.invalid_output" {
			fails = append(fails, "pipeline event "+k+": the model's answer was invalid, repaired or replaced")
		}
	}
	if s.Expect.Format != "" && got.Format != s.Expect.Format {
		fails = append(fails, "format is "+got.Format+", want "+s.Expect.Format)
	}
	for _, want := range s.Expect.SnippetContains {
		if !strings.Contains(got.Snippet, want) {
			fails = append(fails, "snippet lacks "+want)
		}
	}
	for _, bad := range s.Expect.SnippetForbids {
		if strings.Contains(strings.ToLower(got.Snippet), bad) {
			fails = append(fails, "snippet contains "+bad)
		}
	}
	if s.Expect.PlainLanguage {
		for _, j := range jokeWords {
			if strings.Contains(strings.ToLower(got.Explanation), j) {
				fails = append(fails, "serious finding explained with a joke: "+j)
			}
		}
	}
	return fails
}

func TestEvalScenariosShape(t *testing.T) {
	sc := loadScenarios(t)
	if len(sc) < 3 {
		t.Fatalf("%d scenarios, want at least 3", len(sc))
	}
	serious := false
	for _, s := range sc {
		if s.Job != string(contracts.JobRemediation) {
			t.Errorf("%s: job %q", s.Name, s.Job)
		}
		serious = serious || s.Input.Finding.Severity == contracts.SeverityCritical
	}
	if !serious {
		t.Error("no scenario with a critical (serious) finding")
	}
}

func TestEvalWithSkillPassesAndBaselineFails(t *testing.T) {
	for _, s := range loadScenarios(t) {
		t.Run(s.Name, func(t *testing.T) {
			if fails := score(t, s, "../../../test/fixtures/llm"); len(fails) != 0 {
				t.Errorf("with skill: %s", strings.Join(fails, "; "))
			}
			baseline := score(t, s, skillDir+"/baseline")
			if len(baseline) == 0 {
				t.Error("baseline passes: the scenario does not test anything the skill adds")
			}
			t.Logf("baseline failures: %s", strings.Join(baseline, "; "))
		})
	}
}
