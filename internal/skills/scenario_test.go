package skills

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
)

func TestParseScenarios(t *testing.T) {
	data := `{"id":"a","input":"hello","checks":[{"type":"contains","value":"x"},{"type":"matches","value":"^x+$"},{"type":"json"},{"type":"validator"},{"type":"not_contains","value":"y"}]}

{"id":"b","input":{"k":1},"checks":[{"type":"json"}]}
`
	got, errs := parseScenarios([]byte(data))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if len(got) != 2 || got[0].ID != "a" || len(got[0].Checks) != 5 || string(got[1].Input) != `{"k":1}` {
		t.Fatalf("scenarios = %+v", got)
	}
}

func TestParseScenariosAcceptsAnthropicStyleRubrics(t *testing.T) {
	data := `{"id":"r1","skills":["demo"],"attitude":2,"query":"Do it.","input":{"a":1},"expected_behavior":["Names the resource"]}` + "\n"
	got, errs := parseScenarios([]byte(data))
	if len(errs) != 0 || len(got) != 1 {
		t.Fatalf("got %+v, errs %v", got, errs)
	}
	if got[0].Query != "Do it." || len(got[0].ExpectedBehavior) != 1 {
		t.Errorf("scenario = %+v", got[0])
	}
	if len(got[0].Checks) != 1 || got[0].Checks[0].Type != CheckValidator {
		t.Errorf("a rubric without checks must default to the skill validator, got %+v", got[0].Checks)
	}
	explicit := `{"id":"r2","input":"x","expected_behavior":["a"],"checks":[{"type":"json"}]}` + "\n"
	got, _ = parseScenarios([]byte(explicit))
	if len(got[0].Checks) != 1 || got[0].Checks[0].Type != CheckJSON {
		t.Errorf("explicit checks must win, got %+v", got[0].Checks)
	}
}

func TestParseScenariosReportsEachProblemWithItsLine(t *testing.T) {
	data := strings.Join([]string{
		`{"id":"ok","input":"x","checks":[{"type":"json"}]}`,
		`{"id":"","input":"x","checks":[{"type":"json"}]}`,
		`{"id":"noinput","checks":[{"type":"json"}]}`,
		`{"id":"nochecks","input":"x","checks":[]}`,
		`{"id":"unknown","input":"x","checks":[{"type":"vibes"}]}`,
		`{"id":"novalue","input":"x","checks":[{"type":"contains"}]}`,
		`{"id":"badre","input":"x","checks":[{"type":"matches","value":"("}]}`,
		`nope`,
	}, "\n")
	_, errs := parseScenarios([]byte(data))
	want := map[int]string{
		2: `non-empty "id"`,
		3: `needs an "input"`,
		4: "at least one check or an expected_behavior",
		5: `unknown check type "vibes"`,
		6: `needs a "value"`,
		7: "invalid regular expression",
		8: "not valid JSON",
	}
	got := map[int]string{}
	for _, e := range errs {
		got[e.Line] = e.Msg
	}
	if len(got) != len(want) {
		t.Fatalf("errors = %v", errs)
	}
	for line, sub := range want {
		if !strings.Contains(got[line], sub) {
			t.Errorf("line %d: %q does not contain %q", line, got[line], sub)
		}
	}
}

func TestLintReportsUnreadableFiles(t *testing.T) {
	fsys := flakyFS{MapFS: fstest.MapFS{
		"demo/SKILL.md":               skillFile("demo", "d. Use when x.", "[r](unreadable.md)\n"),
		"demo/unreadable.md":          &fstest.MapFile{Data: []byte("x")},
		"demo/evals/unreadable.jsonl": &fstest.MapFile{Data: []byte("x")},
	}}
	got := LintFS(fsys, LintOptions{})
	rules := ruleSet(got)
	if diff := cmp.Diff([]string{"name-gerund", "link-broken", "evals-format", "evals-count"}, rules); diff != "" {
		t.Errorf("rules (-want +got):\n%s", diff)
	}
}
