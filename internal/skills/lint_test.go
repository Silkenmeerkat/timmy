package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
)

const fixtures = "../../test/fixtures/skills/testdata"

func lintDir(t *testing.T, dir string) []Issue {
	t.Helper()
	return LintFS(os.DirFS(dir), LintOptions{CheckScripts: true})
}

func find(issues []Issue, rule string) []Issue {
	var out []Issue
	for _, i := range issues {
		if i.Rule == rule {
			out = append(out, i)
		}
	}
	return out
}

func TestPassingFixturesHaveNoIssues(t *testing.T) {
	for _, dir := range []string{"pass", "pass-job"} {
		if got := lintDir(t, filepath.Join(fixtures, dir)); len(got) != 0 {
			t.Errorf("%s: unexpected issues: %v", dir, got)
		}
	}
}

func TestEveryFailingFixtureTriggersItsRule(t *testing.T) {
	warnings := map[string]bool{"name-gerund": true, "body-long": true}
	entries, err := os.ReadDir(filepath.Join(fixtures, "fail"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 25 {
		t.Fatalf("only %d failing fixtures; every rule needs one", len(entries))
	}
	for _, e := range entries {
		rule := e.Name()
		t.Run(rule, func(t *testing.T) {
			got := find(lintDir(t, filepath.Join(fixtures, "fail", rule)), rule)
			if len(got) == 0 {
				t.Fatalf("fixture produced no %q issue", rule)
			}
			want := SeverityError
			if warnings[rule] {
				want = SeverityWarning
			}
			if got[0].Severity != want {
				t.Errorf("severity = %s, want %s", got[0].Severity, want)
			}
			if got[0].Message == "" || got[0].Skill == "" {
				t.Errorf("issue lacks detail: %+v", got[0])
			}
		})
	}
}

func TestIssueFormatting(t *testing.T) {
	tests := []struct {
		issue Issue
		want  string
	}{
		{Issue{Skill: "demo", File: "SKILL.md", Line: 7, Rule: "link-broken", Severity: SeverityError, Message: "x"}, "demo/SKILL.md:7: error [link-broken]: x"},
		{Issue{Skill: "demo", File: "SKILL.md", Rule: "body-long", Severity: SeverityWarning, Message: "y"}, "demo/SKILL.md: warning [body-long]: y"},
		{Issue{Skill: "demo", Rule: "evals-count", Severity: SeverityError, Message: "z"}, "demo: error [evals-count]: z"},
	}
	for _, tt := range tests {
		if got := tt.issue.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
	if HasErrors([]Issue{{Severity: SeverityWarning}}) {
		t.Error("warnings alone must not fail lint")
	}
	if !HasErrors([]Issue{{Severity: SeverityWarning}, {Severity: SeverityError}}) {
		t.Error("an error must fail lint")
	}
	if HasErrors(nil) {
		t.Error("no issues, no errors")
	}
}

// base returns a minimal valid skill named testing-things; tests override files.
func base(overrides map[string]string) fstest.MapFS {
	files := map[string]string{
		"SKILL.md":            "---\nname: testing-things\ndescription: Tests things for Timmy. Use when testing.\n---\n# Testing things\n",
		"evals/a.jsonl":       "{\"id\":\"1\",\"input\":\"a\",\"checks\":[{\"type\":\"json\"}]}\n{\"id\":\"2\",\"input\":\"b\",\"checks\":[{\"type\":\"json\"}]}\n{\"id\":\"3\",\"input\":\"c\",\"checks\":[{\"type\":\"json\"}]}\n",
		"scripts/validate.go": "// Package validate checks things.\npackage validate\n\n// Validate checks output.\nfunc Validate(output any) []string { return nil }\n",
	}
	for k, v := range overrides {
		if v == "\x00" {
			delete(files, k)
			continue
		}
		files[k] = v
	}
	fsys := fstest.MapFS{}
	for k, v := range files {
		fsys["testing-things/"+k] = &fstest.MapFile{Data: []byte(v)}
	}
	return fsys
}

func lintMap(overrides map[string]string, scripts bool) []Issue {
	return LintFS(base(overrides), LintOptions{CheckScripts: scripts})
}

func skillWith(desc string) string {
	return "---\nname: testing-things\ndescription: " + desc + "\n---\nbody\n"
}

func ruleSet(issues []Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Rule)
	}
	return out
}

func TestBaseSkillIsClean(t *testing.T) {
	if got := lintMap(nil, true); len(got) != 0 {
		t.Fatalf("base skill must be clean: %v", got)
	}
}

func TestNameRules(t *testing.T) {
	tests := []struct {
		name, header string
		want         []string
	}{
		{"max length is valid", "name: " + strings.Repeat("a", 64), []string{"name-dir-mismatch", "name-gerund"}},
		{"too long", "name: " + strings.Repeat("a", 65), []string{"name-format", "name-dir-mismatch", "name-gerund"}},
		{"empty", "name:", []string{"name-format", "name-dir-mismatch", "name-gerund"}},
		{"digits and hyphens", "name: testing-2-things", []string{"name-dir-mismatch"}},
		{"uppercase", "name: Testing-things", []string{"name-format", "name-dir-mismatch"}},
		{"anthropic", "name: anthropic-testing", []string{"name-reserved", "name-dir-mismatch", "name-gerund"}},
		{"claude", "name: testing-claude", []string{"name-reserved", "name-dir-mismatch"}},
		{"gerund is judged on the first word", "name: test-things", []string{"name-dir-mismatch", "name-gerund"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skill := "---\n" + tt.header + "\ndescription: d. Use when testing.\n---\nbody\n"
			// The name-length rows are not in a directory with that name, so
			// mismatch rules apply; asserted by the want lists.
			got := ruleSet(lintMap(map[string]string{"SKILL.md": skill}, false))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("rules (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDescriptionRules(t *testing.T) {
	tests := []struct {
		name, desc string
		want       []string
	}{
		{"exactly 1024 chars", strings.Repeat("x", 1024-len(". Use when testing.")) + ". Use when testing.", nil},
		{"1025 chars", strings.Repeat("x", 1025-len(". Use when testing.")) + ". Use when testing.", []string{"description-length"}},
		{"multi-byte runes count as characters", strings.Repeat("é", 1024-len(". Use when testing.")) + ". Use when testing.", nil},
		{"empty", "", []string{"description-length", "description-use-when"}},
		{"xml tag", "Checks <b>things</b>. Use when testing.", []string{"description-xml"}},
		{"closing tag", "Checks things</data>. Use when testing.", []string{"description-xml"}},
		{"comparison is not a tag", "Checks things where a < b and c > d. Use when testing.", nil},
		{"first person", "I check things. Use when testing.", []string{"description-person"}},
		{"first person plural", "Checks our things. Use when testing.", []string{"description-person"}},
		{"second person", "Checks things for you. Use when testing.", []string{"description-person"}},
		{"i.e. is fine", "Checks things, i.e. all of them. Use when testing.", nil},
		{"missing use when", "Checks things whenever.", []string{"description-use-when"}},
		{"use when is case-insensitive", "Checks things. use WHEN testing.", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ruleSet(lintMap(map[string]string{"SKILL.md": skillWith(tt.desc)}, false))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("rules (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMissingAndBrokenSkillFiles(t *testing.T) {
	got := lintMap(map[string]string{"SKILL.md": "\x00"}, true)
	if diff := cmp.Diff([]string{"skillmd-missing"}, ruleSet(got)); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	got = lintMap(map[string]string{"SKILL.md": "# nothing"}, true)
	if diff := cmp.Diff([]string{"frontmatter-invalid"}, ruleSet(got)); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	if got[0].File != "SKILL.md" || !strings.Contains(got[0].Message, "---") {
		t.Errorf("issue = %+v", got[0])
	}
}

func TestBodyLengthBoundaries(t *testing.T) {
	front := "---\nname: testing-things\ndescription: d. Use when testing.\n---\n"
	lines := func(n int) string { return front + strings.Repeat("line\n", n) }
	tests := []struct {
		lines int
		want  []string
	}{
		{1, nil},
		{200, nil},
		{201, []string{"body-long"}},
		{499, []string{"body-long"}},
		{500, []string{"body-too-long"}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.lines), func(t *testing.T) {
			got := ruleSet(lintMap(map[string]string{"SKILL.md": lines(tt.lines)}, false))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("rules (-want +got):\n%s", diff)
			}
		})
	}
	got := lintMap(map[string]string{"SKILL.md": lines(500)}, false)
	if !strings.Contains(got[0].Message, "500") {
		t.Errorf("message should state the count: %q", got[0].Message)
	}
}

func TestLinkRules(t *testing.T) {
	ref := "# Ref\n"
	tests := []struct {
		name  string
		files map[string]string
		want  []string
		line  int
	}{
		{"resolving link", map[string]string{"REF.md": ref, "SKILL.md": skillWith("d. Use when x.") + "See [r](REF.md).\n"}, nil, 0},
		{"anchor into reference", map[string]string{"REF.md": ref, "SKILL.md": skillWith("d. Use when x.") + "See [r](REF.md#top).\n"}, nil, 0},
		{"url and mailto and anchor", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "[a](https://example.com/x.md) [b](mailto:a@b.c) [c](#top)\n"}, nil, 0},
		{"broken link reports its line", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "ok\nSee [r](GONE.md).\n"}, []string{"link-broken"}, 7},
		{"link inside code fence is ignored", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "```\n[r](GONE.md)\n```\n"}, nil, 0},
		{"link after a closed fence is checked", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "```\nx\n```\n[r](GONE.md)\n"}, []string{"link-broken"}, 9},
		{"tilde fence is ignored too", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "~~~\n[r](GONE.md)\n~~~\n"}, nil, 0},
		{"escaping link", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "[r](../other/REF.md)\n"}, []string{"link-escapes"}, 6},
		{"sibling directory with the same prefix escapes", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "[r](../testing-things-evil/REF.md)\n"}, []string{"link-escapes"}, 6},
		{"link to a directory resolves", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "[r](evals/)\n"}, nil, 0},
		{"link back to SKILL.md is not a reference", map[string]string{"SKILL.md": skillWith("d. Use when x.") + "[r](SKILL.md)\n"}, nil, 0},
		{"reference links to another reference", map[string]string{"REF.md": "# Ref\n[o](OTHER.md)\n", "OTHER.md": "# Other\n", "SKILL.md": skillWith("d. Use when x.") + "[r](REF.md) [o](OTHER.md)\n"}, []string{"reference-nesting"}, 2},
		{"reference may link to itself and to anchors", map[string]string{"REF.md": "# Ref\n[s](REF.md#a) [t](#b) [u](https://example.com/z.md)\n", "SKILL.md": skillWith("d. Use when x.") + "[r](REF.md)\n"}, nil, 0},
		{"reference may link to non-markdown files", map[string]string{"REF.md": "# Ref\n[s](scripts/validate.go)\n", "SKILL.md": skillWith("d. Use when x.") + "[r](REF.md)\n"}, nil, 0},
		{"unlinked markdown files are not references", map[string]string{"STRAY.md": "# Stray\n[o](OTHER.md)\n", "SKILL.md": skillWith("d. Use when x.") + "body\n"}, nil, 0},
		{"reference in a subdirectory resolves relative to itself", map[string]string{"docs/REF.md": "# Ref\n[o](SIBLING.md)\n", "docs/SIBLING.md": "# s\n", "SKILL.md": skillWith("d. Use when x.") + "[r](docs/REF.md)\n"}, []string{"reference-nesting"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lintMap(tt.files, false)
			if diff := cmp.Diff(tt.want, ruleSet(got)); diff != "" {
				t.Fatalf("rules (-want +got):\n%s", diff)
			}
			if len(got) > 0 && got[0].Line != tt.line {
				t.Errorf("line = %d, want %d (%v)", got[0].Line, tt.line, got[0])
			}
		})
	}
}

func TestReferenceTableOfContents(t *testing.T) {
	long := func(head string) string { return head + strings.Repeat("text line\n", 100) }
	link := "---\nname: testing-things\ndescription: d. Use when x.\n---\n[r](REF.md)\n"
	tests := []struct {
		name, ref string
		want      []string
	}{
		{"short reference needs none", "# Ref\n" + strings.Repeat("text\n", 99), nil},
		{"101 lines need one", long("# Ref\n"), []string{"toc-missing"}},
		{"100 lines need none", "# Ref\n" + strings.Repeat("text\n", 99), nil},
		{"contents heading", long("# Ref\n\n## Contents\n- a\n"), nil},
		{"table of contents heading", long("# Ref\n\n## Table of contents\n- a\n"), nil},
		{"two anchor links", long("# Ref\n\n- [a](#a)\n- [b](#b)\n"), nil},
		{"one anchor link is not a toc", long("# Ref\n\n- [a](#a)\n"), []string{"toc-missing"}},
		{"contents far down is too late", "# Ref\n" + strings.Repeat("text\n", 40) + "## Contents\n" + strings.Repeat("text\n", 60), []string{"toc-missing"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lintMap(map[string]string{"SKILL.md": link, "REF.md": tt.ref}, false)
			if diff := cmp.Diff(tt.want, ruleSet(got)); diff != "" {
				t.Errorf("rules (-want +got):\n%s", diff)
			}
		})
	}
}

func TestProseRulesApplyToSkillAndReferences(t *testing.T) {
	front := "---\nname: testing-things\ndescription: d. Use when x.\n---\n"
	tests := []struct {
		name, text string
		want       []string
	}{
		{"backslash path", "Run scripts\\validate.go now.\n", []string{"backslash-path"}},
		{"backslash outside a path is fine", "Use `\\d+` for digits and a trailing \\\n", nil},
		{"backslash in fenced code is fine", "```\nscripts\\validate.go\n```\n", nil},
		{"iso date", "Released 2025-03-14 ok.\n", []string{"time-sensitive"}},
		{"month and year", "Since March 2025 things changed.\n", []string{"time-sensitive"}},
		{"abbreviated month and day", "On Sept. 3, 2025 it changed.\n", []string{"time-sensitive"}},
		{"currently", "This is Currently true.\n", []string{"time-sensitive"}},
		{"as of", "As of now.\n", []string{"time-sensitive"}},
		{"new in", "New in v2.\n", []string{"time-sensitive"}},
		{"words that merely contain the phrases", "The current state, a recurrently used word, and a renew in place.\n", nil},
		{"a bare year is not a date", "There are 2025 widgets.\n", nil},
		{"may as a verb", "You may 2025 times.\n", []string{"time-sensitive"}},
		{"fenced dates are fine", "```\n2025-03-14\n```\n", nil},
		{"old patterns section is exempt", "## Old patterns\nUntil 2024-01-01 do this.\n## Next\nplain\n", nil},
		{"old patterns ends at the next heading of the same level", "## Old patterns\nold\n## Next\nSince 2024-01-01.\n", []string{"time-sensitive"}},
		{"old patterns spans deeper headings", "## Old patterns\n### Detail\nUntil 2024-01-01.\n", nil},
		{"old patterns ends at a shallower heading", "### Old patterns\nold\n## Back\nUntil 2024-01-01.\n", []string{"time-sensitive"}},
	}
	for _, tt := range tests {
		for _, where := range []string{"SKILL.md", "REF.md"} {
			t.Run(tt.name+" in "+where, func(t *testing.T) {
				files := map[string]string{"SKILL.md": front + "[r](REF.md)\n", "REF.md": "# Ref\n"}
				if where == "SKILL.md" {
					files["SKILL.md"] = front + "[r](REF.md)\n" + tt.text
				} else {
					files["REF.md"] += tt.text
				}
				got := lintMap(files, false)
				if diff := cmp.Diff(tt.want, ruleSet(got)); diff != "" {
					t.Fatalf("rules (-want +got):\n%s", diff)
				}
				if len(got) > 0 && got[0].File != where {
					t.Errorf("file = %q, want %q", got[0].File, where)
				}
			})
		}
	}
}

func TestScriptRules(t *testing.T) {
	ok := "// Package validate checks things.\npackage validate\n\n"
	fn := "// Validate checks output.\nfunc Validate(output any) []string { return nil }\n"
	tests := []struct {
		name, src string
		want      []string
	}{
		{"valid", ok + fn, nil},
		{"zero and one literals are fine", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\tx := []int{0, 1}\n\tf := 0.0 + 1.0\n\t_, _ = x, f\n\treturn nil\n}\n", nil},
		{"string and char literals are fine", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\t_ = '\\n'\n\treturn []string{\"2\"}\n}\n", nil},
		{"parse error", "package validate\nfunc (", []string{"script-parse"}},
		{"no package comment", "package validate\n\n" + fn, []string{"script-package-doc"}},
		{"wrong package name", "// Package other checks things.\npackage other\n\n" + fn, []string{"script-package-name"}},
		{"no Validate func", ok + "// Check checks.\nfunc Check(output any) []string { return nil }\n", []string{"script-validate-func"}},
		{"Validate method is not the func", ok + "type T struct{}\n\n// Validate checks.\nfunc (T) Validate(output any) []string { return nil }\n", []string{"script-validate-func"}},
		{"int literal in function", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\tif len(\"x\") > 3 {\n\t\treturn nil\n\t}\n\treturn nil\n}\n", []string{"script-magic-number"}},
		{"float literal", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\t_ = 2.5\n\treturn nil\n}\n", []string{"script-magic-number"}},
		{"hex literal", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\t_ = 0x10\n\treturn nil\n}\n", []string{"script-magic-number"}},
		{"imaginary literal", ok + "// Validate checks output.\nfunc Validate(output any) []string {\n\t_ = 1i\n\treturn nil\n}\n", []string{"script-magic-number"}},
		{"literal in package var", ok + "var limit = 42\n\n" + fn, []string{"script-magic-number"}},
		{"literal inside const is fine", ok + "// Limit is the limit.\nconst Limit = 42\n\n" + fn, nil},
		{"const without comment", ok + "const Limit = 42\n\n" + fn, []string{"script-const-comment"}},
		{"const with trailing comment", ok + "const Limit = 42 // why 42\n\n" + fn, nil},
		{"grouped const needs comments per name", ok + "const (\n\tA = 2 // two\n\tB = 3\n)\n\n" + fn, []string{"script-const-comment"}},
		{"grouped const with doc comments", ok + "const (\n\t// A is two.\n\tA = 2\n\t// B is three.\n\tB = 3\n)\n\n" + fn, nil},
		{"group doc does not cover members", ok + "// Limits.\nconst (\n\tA = 2\n)\n\n" + fn, []string{"script-const-comment"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"SKILL.md":            "---\nname: testing-things\ndescription: d. Use when x.\n---\nValidator: [validate.go](scripts/validate.go)\n",
				"scripts/validate.go": tt.src,
			}
			got := lintMap(files, true)
			if diff := cmp.Diff(tt.want, ruleSet(got)); diff != "" {
				t.Fatalf("rules (-want +got):\n%s", diff)
			}
			if len(got) > 0 && got[0].File != "scripts/validate.go" {
				t.Errorf("file = %q", got[0].File)
			}
		})
	}
}

func TestScriptIssueLinesAndNames(t *testing.T) {
	src := "// Package validate checks things.\npackage validate\n\nconst Limit = 42\n\n// Validate checks.\nfunc Validate(output any) []string {\n\t_ = 7\n\treturn nil\n}\n"
	files := map[string]string{
		"SKILL.md":            "---\nname: testing-things\ndescription: d. Use when x.\n---\nscripts/validate.go\n",
		"scripts/validate.go": src,
	}
	got := lintMap(files, true)
	if len(got) != 2 {
		t.Fatalf("issues = %v", got)
	}
	byRule := map[string]Issue{}
	for _, i := range got {
		byRule[i.Rule] = i
	}
	if i := byRule["script-const-comment"]; i.Line != 4 || !strings.Contains(i.Message, "Limit") {
		t.Errorf("const issue = %+v", i)
	}
	if i := byRule["script-magic-number"]; i.Line != 8 || !strings.Contains(i.Message, "7") {
		t.Errorf("magic issue = %+v", i)
	}
}

func TestScriptChecksAreOptionalAndOnlyWhenReferenced(t *testing.T) {
	ref := "---\nname: testing-things\ndescription: d. Use when x.\n---\nRun scripts/validate.go.\n"
	if got := lintMap(map[string]string{"SKILL.md": ref, "scripts/validate.go": "\x00"}, false); len(got) != 0 {
		t.Errorf("embedded sources have no scripts to check: %v", got)
	}
	if got := lintMap(map[string]string{"SKILL.md": ref, "scripts/validate.go": "\x00"}, true); len(got) != 1 || got[0].Rule != "script-missing" {
		t.Errorf("issues = %v, want script-missing", got)
	}
	// An unreferenced script is not linted.
	if got := lintMap(map[string]string{"scripts/validate.go": "not go"}, true); len(got) != 0 {
		t.Errorf("unreferenced script must be ignored: %v", got)
	}
}

func TestEvalRules(t *testing.T) {
	scenario := func(id string) string {
		return fmt.Sprintf("{\"id\":%q,\"input\":\"x\",\"checks\":[{\"type\":\"contains\",\"value\":\"v\"}]}\n", id)
	}
	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"three scenarios in one file", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3")}, nil},
		{"scenarios across files add up", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2"), "evals/b.jsonl": scenario("3")}, nil},
		{"blank lines are ignored", map[string]string{"evals/a.jsonl": scenario("1") + "\n" + scenario("2") + "\n  \n" + scenario("3")}, nil},
		{"two scenarios", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2")}, []string{"evals-count"}},
		{"no evals directory", map[string]string{"evals/a.jsonl": "\x00"}, []string{"evals-count"}},
		{"non-jsonl files do not count", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2"), "evals/notes.md": scenario("3")}, []string{"evals-count"}},
		{"invalid json", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{nope\n"}, []string{"evals-format"}},
		{"missing id", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{\"input\":\"x\",\"checks\":[{\"type\":\"json\"}]}\n"}, []string{"evals-format"}},
		{"missing input", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{\"id\":\"4\",\"checks\":[{\"type\":\"json\"}]}\n"}, []string{"evals-format"}},
		{"no checks", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{\"id\":\"4\",\"input\":\"x\",\"checks\":[]}\n"}, []string{"evals-format"}},
		{"unknown check type", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{\"id\":\"4\",\"input\":\"x\",\"checks\":[{\"type\":\"vibes\"}]}\n"}, []string{"evals-format"}},
		{"duplicate ids", map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + scenario("3")}, []string{"evals-format"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lintMap(tt.files, false)
			if diff := cmp.Diff(tt.want, ruleSet(got)); diff != "" {
				t.Fatalf("rules (-want +got):\n%s", diff)
			}
		})
	}
	got := lintMap(map[string]string{"evals/a.jsonl": scenario("1") + scenario("2") + scenario("3") + "{nope\n"}, false)
	if got[0].File != "evals/a.jsonl" || got[0].Line != 4 {
		t.Errorf("format issue should point at evals/a.jsonl:4, got %+v", got[0])
	}
}

func TestEvalResultsRequiredForJobSkills(t *testing.T) {
	rename := func(name string, extra map[string]string) fstest.MapFS {
		out := fstest.MapFS{}
		for k, v := range base(nil) {
			out[name+"/"+strings.TrimPrefix(k, "testing-things/")] = v
		}
		out[name+"/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: " + name + "\ndescription: d. Use when x.\n---\nbody\n")}
		for k, v := range extra {
			out[name+"/"+k] = &fstest.MapFile{Data: []byte(v)}
		}
		return out
	}
	got := LintFS(rename("writing-remediations", nil), LintOptions{})
	if len(got) != 1 || got[0].Rule != "eval-results-missing" || got[0].File != "EVAL_RESULTS.md" {
		t.Fatalf("issues = %v", got)
	}
	if got := LintFS(rename("writing-remediations", map[string]string{"EVAL_RESULTS.md": "# r\n"}), LintOptions{}); len(got) != 0 {
		t.Fatalf("issues = %v", got)
	}
	if got := LintFS(rename("authoring-timmy-checks", nil), LintOptions{}); len(got) != 0 {
		t.Fatalf("contributor skills need no EVAL_RESULTS.md: %v", got)
	}
}

func TestLintFSIgnoresHiddenAndFiles(t *testing.T) {
	fsys := base(nil)
	fsys[".git/config"] = &fstest.MapFile{Data: []byte("x")}
	fsys["README.md"] = &fstest.MapFile{Data: []byte("x")}
	if got := LintFS(fsys, LintOptions{}); len(got) != 0 {
		t.Errorf("issues = %v", got)
	}
}

func TestLoaderLintUsesEffectiveSkillsAndSourceKind(t *testing.T) {
	embedded := base(map[string]string{"SKILL.md": "---\nname: testing-things\ndescription: bad\n---\n[x](scripts/validate.go)\n", "scripts/validate.go": "\x00", "evals/a.jsonl": "\x00"})
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "testing-things")
	if err := os.MkdirAll(skillDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: testing-things\ndescription: Fine. Use when x.\n---\nok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Alone, the embedded copy has problems (but never script ones).
	l := NewLoader(Source{Label: "embedded", FS: embedded})
	rules := ruleSet(l.Lint())
	if diff := cmp.Diff([]string{"description-use-when", "evals-count"}, rules[:2]); diff != "" {
		t.Errorf("embedded rules (-want +got):\n%s", diff)
	}
	for _, r := range rules {
		if strings.HasPrefix(r, "script-") {
			t.Errorf("embedded sources must not get script checks, got %q", r)
		}
	}

	// A later on-disk copy replaces it, so only the winner is linted.
	src, err := OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	l = NewLoader(Source{Label: "embedded", FS: embedded}, src.Source)
	if diff := cmp.Diff([]string{"evals-count"}, ruleSet(l.Lint())); diff != "" {
		t.Errorf("effective rules (-want +got):\n%s", diff)
	}
}
