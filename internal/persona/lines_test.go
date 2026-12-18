package persona

import (
	"errors"
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// requiredTags is the stub tag list for WP-E/F check packs (docs/PLAN.md WP-H).
var requiredTags = []string{
	"backup", "availability", "observability", "security", "data", "network",
	"certificates", "scaling", "capacity", "config", "kubernetes", "iam",
}

var sampleParams = Params{
	Resource: "db-prod-1",
	Evidence: "backup retention is 0 days",
	Blast:    "every order since March is gone",
	Fix:      "set backup_retention_period to 7",
}

func TestDefaultLinesCoverEveryTagAndAttitude(t *testing.T) {
	l := DefaultLines()
	for _, tag := range requiredTags {
		for att := AttitudeSmirk; att <= AttitudeTantrum; att++ {
			tpl, ok := l.Template(tag, att)
			if !ok || tpl == "" {
				t.Errorf("no line for tag %q attitude %d", tag, att)
			}
		}
	}
}

func TestDefaultLinesAreLintCleanAndCarryEverything(t *testing.T) {
	l := DefaultLines()
	for _, tag := range l.Tags() {
		for att := AttitudeSmirk; att <= AttitudeTantrum; att++ {
			out, err := l.Render(tag, att, sampleParams)
			if err != nil {
				t.Errorf("%s/%d: %v", tag, att, err)
				continue
			}
			if vs := Lint(out, false); len(vs) != 0 {
				t.Errorf("%s/%d violates lint: %v", tag, att, vs)
			}
			for _, want := range []string{sampleParams.Resource, sampleParams.Evidence, sampleParams.Blast, sampleParams.Fix} {
				if !strings.Contains(out, want) {
					t.Errorf("%s/%d line %q lacks %q", tag, att, out, want)
				}
			}
			if strings.ContainsAny(out, "{}") {
				t.Errorf("%s/%d has unreplaced placeholder: %q", tag, att, out)
			}
		}
	}
}

func TestDefaultLinesDifferByAttitude(t *testing.T) {
	l := DefaultLines()
	for _, tag := range l.Tags() {
		seen := map[string]int{}
		for att := AttitudeSmirk; att <= AttitudeTantrum; att++ {
			tpl, _ := l.Template(tag, att)
			if prev, dup := seen[tpl]; dup {
				t.Errorf("%s: attitude %d repeats attitude %d", tag, att, prev)
			}
			seen[tpl] = att
		}
	}
}

func TestTagsSorted(t *testing.T) {
	tags := DefaultLines().Tags()
	for i := 1; i < len(tags); i++ {
		if tags[i-1] >= tags[i] {
			t.Fatalf("tags not sorted/unique: %v", tags)
		}
	}
}

func TestTemplateMisses(t *testing.T) {
	l := DefaultLines()
	if _, ok := l.Template("nope", 1); ok {
		t.Error("unknown tag found")
	}
	if _, ok := l.Template("backup", 0); ok {
		t.Error("attitude 0 has no lines")
	}
}

func TestRenderDirect(t *testing.T) {
	l, err := ParseLines([]byte(`
backup:
  1: "{resource}: {evidence}. {blast}. {fix}."
  2: "{resource} again: {evidence}. {blast}. {fix}."
  3: "{resource} AGAIN: {evidence}. {blast}. {fix}."
`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Render("backup", 1, Params{Resource: "r", Evidence: "e.", Blast: " b ", Fix: "f!"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "r: e. b. f."; got != want {
		t.Errorf("Render = %q, want %q (trailing punctuation and spaces trimmed)", got, want)
	}
}

func TestRenderErrors(t *testing.T) {
	l := DefaultLines()
	if _, err := l.Render("nope", 1, sampleParams); !errors.Is(err, ErrNoLine) {
		t.Errorf("unknown tag err = %v, want ErrNoLine", err)
	}
	for _, field := range []string{"Resource", "Evidence", "Blast", "Fix"} {
		p := sampleParams
		switch field {
		case "Resource":
			p.Resource = " "
		case "Evidence":
			p.Evidence = ""
		case "Blast":
			p.Blast = ""
		case "Fix":
			p.Fix = ""
		}
		if _, err := l.Render("backup", 1, p); err == nil || !strings.Contains(err.Error(), strings.ToLower(field)) {
			t.Errorf("empty %s: err = %v", field, err)
		}
	}
	bad := sampleParams
	bad.Resource = "db owned by @dave"
	if _, err := l.Render("backup", 1, bad); err == nil || !strings.Contains(err.Error(), "@dave") {
		t.Errorf("handle in resource: err = %v, want lint failure naming @dave", err)
	}
}

func TestParseLinesErrors(t *testing.T) {
	full := func(tag string, mid string) string {
		return tag + ":\n  1: \"{resource} {evidence} {blast} {fix}\"\n" + mid + "  3: \"{resource} {evidence} {blast} {fix} c\"\n"
	}
	tests := []struct {
		name, yaml, want string
	}{
		{"not yaml", ":\n\t- [", "parse"},
		{"empty", "", "no lines"},
		{"missing attitude", "backup:\n  1: \"{resource} {evidence} {blast} {fix}\"\n  3: \"{resource} {evidence} {blast} {fix} c\"\n", "attitude 2"},
		{"missing top attitude", "backup:\n  1: \"{resource} {evidence} {blast} {fix}\"\n  2: \"{resource} {evidence} {blast} {fix} b\"\n", "attitude 3"},
		{"extra attitude", full("backup", "  2: \"{resource} {evidence} {blast} {fix} b\"\n  4: \"x\"\n"), "attitude 4"},
		{"missing placeholder", full("backup", "  2: \"{resource} {evidence} {blast}\"\n"), "{fix}"},
		{"lint failure", full("backup", "  2: \"idiot {resource} {evidence} {blast} {fix}\"\n"), "idiot"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseLines([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestMustLinesPanicsOnBadData(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("mustLines did not panic on invalid embedded data")
		}
	}()
	mustLines([]byte("not: [valid"))
}

func finding(t *testing.T) contracts.Finding {
	t.Helper()
	return contracts.Finding{
		ID:          "f1",
		CheckID:     "aws.rds.backup_retention",
		Resource:    contracts.ResourceRef{Provider: contracts.ProviderAWS, Kind: "rds.db_instance", ID: "db-prod-1"},
		Severity:    contracts.SeverityHigh,
		Title:       "Backups disabled",
		Detail:      "backup retention is 0 days.",
		Evidence:    []string{"fact1"},
		BlastRadius: "every order since March is gone",
		Remediation: "set backup_retention_period to 7",
	}
}

func TestParamsFromFinding(t *testing.T) {
	got := ParamsFromFinding(finding(t))
	want := Params{Resource: "db-prod-1", Evidence: "backup retention is 0 days.", Blast: "every order since March is gone", Fix: "set backup_retention_period to 7"}
	if got != want {
		t.Errorf("ParamsFromFinding = %+v, want %+v", got, want)
	}
}

func TestFallback(t *testing.T) {
	l := DefaultLines()
	f := finding(t)

	t.Run("attitude zero is silent", func(t *testing.T) {
		got, err := l.Fallback(f, []string{"backup"}, false, 0, 1)
		if err != nil || got != "" {
			t.Errorf("got %q, %v; want empty and nil", got, err)
		}
	})
	t.Run("first matching tag wins", func(t *testing.T) {
		got, err := l.Fallback(f, []string{"unknown", "backup", "data"}, false, 2, 1)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := l.Render("backup", 2, ParamsFromFinding(f))
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("no matching tag", func(t *testing.T) {
		_, err := l.Fallback(f, []string{"unknown"}, false, 1, 1)
		if !errors.Is(err, ErrNoLine) {
			t.Errorf("err = %v, want ErrNoLine", err)
		}
		_, err = l.Fallback(f, nil, false, 1, 1)
		if !errors.Is(err, ErrNoLine) {
			t.Errorf("nil tags err = %v, want ErrNoLine", err)
		}
	})
	t.Run("repeat finding is louder", func(t *testing.T) {
		once, _ := l.Fallback(f, []string{"backup"}, false, 3, 1)
		twice, err := l.Fallback(f, []string{"backup"}, false, 3, 2)
		if err != nil {
			t.Fatal(err)
		}
		if twice == once || !strings.Contains(twice, once) {
			t.Errorf("escalated %q should extend %q", twice, once)
		}
	})
	t.Run("serious is plain", func(t *testing.T) {
		got, err := l.Fallback(f, []string{"backup"}, true, 3, 5)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, SeriousPrefix) {
			t.Errorf("serious fallback %q lacks prefix", got)
		}
		for _, want := range []string{"db-prod-1", "backup retention is 0 days", f.BlastRadius, f.Remediation} {
			if !strings.Contains(got, want) {
				t.Errorf("serious fallback %q lacks %q", got, want)
			}
		}
		if vs := Lint(got, true); len(vs) != 0 {
			t.Errorf("serious fallback violates lint: %v", vs)
		}
		if strings.Contains(got, "Again") || strings.Contains(got, "AGAIN") {
			t.Errorf("serious fallback must not escalate: %q", got)
		}
	})
	t.Run("serious needs no tag line", func(t *testing.T) {
		if _, err := l.Fallback(f, nil, true, 1, 1); err != nil {
			t.Errorf("serious with no tags: %v", err)
		}
	})
	t.Run("serious with empty field errors", func(t *testing.T) {
		g := f
		g.Remediation = ""
		if _, err := l.Fallback(g, nil, true, 1, 1); err == nil {
			t.Error("want error for missing remediation")
		}
	})
	t.Run("serious lint failure", func(t *testing.T) {
		g := f
		g.Detail = "owned by @dave"
		if _, err := l.Fallback(g, nil, true, 1, 1); err == nil || !strings.Contains(err.Error(), "@dave") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("attitude out of range", func(t *testing.T) {
		if _, err := l.Fallback(f, []string{"backup"}, false, 4, 1); err == nil {
			t.Error("attitude 4 should error")
		}
	})
}

func TestFallbackRenderErrorPropagates(t *testing.T) {
	f := finding(t)
	f.Resource.ID = "db owned by @dave"
	_, err := DefaultLines().Fallback(f, []string{"backup"}, false, 1, 1)
	if err == nil || !strings.Contains(err.Error(), "@dave") {
		t.Errorf("err = %v, want lint failure naming @dave", err)
	}
}
