package rank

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
	rankvalidate "github.com/Silkenmeerkat/timmy/skills/ranking-resilience-findings/scripts"
)

const skillDir = "../../../skills/ranking-resilience-findings/evals"

type scenario struct {
	Name  string `json:"name"`
	Job   string `json:"job"`
	Input struct {
		Findings []contracts.Finding `json:"findings"`
		Facts    []contracts.Fact    `json:"facts"`
	} `json:"input"`
	Expect struct {
		FirstStoryIncludes []string `json:"first_story_includes"`
		SameStory          []string `json:"same_story"`
		RankedBefore       []string `json:"ranked_before"`
		NoVoice            bool     `json:"no_voice"`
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
	return skills.LoadedSkill{Meta: skills.SkillMeta{Name: "ranking-resilience-findings"}, Body: "eval"}, nil
}
func (validatingLoader) ReadFile(string, string) (string, error) { return "", nil }
func (validatingLoader) Validate(_ string, out any) []string     { return rankvalidate.Validate(out) }

// score runs one scenario through the real pipeline against recorded answers
// and returns what went wrong; empty means the answer meets every expectation.
func score(t *testing.T, s scenario, answers string) []string {
	t.Helper()
	fake, err := providers.NewFake(os.DirFS(answers))
	if err != nil {
		t.Fatal(err)
	}
	rec := &audit.Recorder{}
	clock := contracts.FixedClock(at)
	r := &Ranker{
		Runner:  &providers.Runner{Provider: fake, Skills: validatingLoader{}, Audit: rec, Clock: clock},
		Models:  providers.StaticModel("fake/model"),
		Enabled: true, Emitter: validate.Emitter{Sink: rec, Clock: clock},
	}
	got, err := r.Rank(context.Background(), s.Input.Findings, contracts.NewFactIndex(s.Input.Facts...))
	if err != nil {
		t.Fatal(err)
	}

	var fails []string
	for _, k := range rec.Kinds() {
		if k == "llm.fallback" || k == "story.dropped" || k == "llm.invalid_output" {
			fails = append(fails, "pipeline event "+k+": the model's answer was invalid, repaired, dropped or replaced")
		}
	}
	checkOf := map[string]string{}
	for _, f := range s.Input.Findings {
		checkOf[f.ID] = f.CheckID
	}
	storyOf := func(check string) int {
		for i, st := range got.Stories {
			for _, id := range st.FindingIDs {
				if checkOf[id] == check {
					return i
				}
			}
		}
		return -1
	}
	if len(s.Expect.FirstStoryIncludes) > 0 {
		for _, c := range s.Expect.FirstStoryIncludes {
			if storyOf(c) != 0 {
				fails = append(fails, "first story does not include "+c)
			}
		}
	}
	if len(s.Expect.SameStory) > 0 {
		first := storyOf(s.Expect.SameStory[0])
		for _, c := range s.Expect.SameStory[1:] {
			if storyOf(c) != first || first < 0 {
				fails = append(fails, c+" is not chained with "+s.Expect.SameStory[0])
			}
		}
	}
	if len(s.Expect.RankedBefore) == 2 && !(storyOf(s.Expect.RankedBefore[0]) < storyOf(s.Expect.RankedBefore[1])) {
		fails = append(fails, s.Expect.RankedBefore[0]+" is not ranked before "+s.Expect.RankedBefore[1])
	}
	if s.Expect.NoVoice {
		for _, st := range got.Stories {
			if st.Voice != "" {
				fails = append(fails, "story has a voice")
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
	names := map[string]bool{}
	serious := false
	for _, s := range sc {
		if names[s.Name] {
			t.Errorf("duplicate scenario name %q", s.Name)
		}
		names[s.Name] = true
		if s.Job != string(contracts.JobRankFindings) || len(s.Input.Findings) == 0 {
			t.Errorf("%s: job %q findings %d", s.Name, s.Job, len(s.Input.Findings))
		}
		for _, f := range s.Input.Findings {
			serious = serious || f.Severity == contracts.SeverityCritical
		}
	}
	if !serious {
		t.Error("no scenario with a critical (serious) finding")
	}
}

// With the skill's recorded answers every scenario passes; the no-skill
// baseline answers fail at least one expectation each. Together they show the
// skill is what closes the gaps (see evals/BASELINE.md).
func TestEvalWithSkillPassesAndBaselineFails(t *testing.T) {
	for _, s := range loadScenarios(t) {
		t.Run(s.Name, func(t *testing.T) {
			// The with-skill fixtures live in test/fixtures/llm among all others.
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
