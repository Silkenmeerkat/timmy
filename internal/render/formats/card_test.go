package formats

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func TestGrade(t *testing.T) {
	sev := func(ss ...contracts.Severity) []contracts.Finding {
		var fs []contracts.Finding
		for _, s := range ss {
			fs = append(fs, contracts.Finding{Severity: s})
		}
		return fs
	}
	c, h, m, l := contracts.SeverityCritical, contracts.SeverityHigh, contracts.SeverityMedium, contracts.SeverityLow
	tests := []struct {
		name      string
		fs        []contracts.Finding
		wantGrade string
		wantScore int
	}{
		{"none", nil, "A", 100},
		{"one low", sev(l), "A", 99},
		{"boundary A", sev(h), "A", 90},
		{"just below A", sev(h, l), "B", 89},
		{"boundary B", sev(h, h), "B", 80},
		{"just below B", sev(h, h, l), "C", 79},
		{"critical", sev(c), "C", 75},
		{"boundary C", sev(c, m, l), "C", 70},
		{"just below C", sev(c, m, m), "D", 67},
		{"boundary D", sev(c, h, m, l), "D", 60},
		{"just below D", sev(c, h, m, l, l), "F", 59},
		{"F", sev(c, c), "F", 50},
		{"floor", sev(c, c, c, c, c), "F", 0},
		{"unknown severity counts as nothing", sev("weird"), "A", 100},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g, s := grade(tc.fs)
			if g != tc.wantGrade || s != tc.wantScore {
				t.Errorf("grade = %s/%d, want %s/%d", g, s, tc.wantGrade, tc.wantScore)
			}
		})
	}
}

func TestBuildCardAttitudeZeroHasNoPersona(t *testing.T) {
	c := buildCard(sampleReport(t, 0), testDeps())
	for _, s := range c.Stories {
		if s.Voice != "" {
			t.Errorf("story %q has voice %q at attitude 0", s.Headline, s.Voice)
		}
	}
	for _, g := range c.Grudges {
		if g.Line != "" {
			t.Errorf("grudge has line %q at attitude 0", g.Line)
		}
	}
}

func TestBuildCardStructure(t *testing.T) {
	c := buildCard(sampleReport(t, 0), testDeps())
	if c.Grade != "D" || c.Score != 60 {
		// critical 25 + high 10 + medium 4 + low 1 = 40 penalty
		t.Errorf("grade = %s/%d", c.Grade, c.Score)
	}
	var heads []string
	for _, s := range c.Stories {
		heads = append(heads, s.Headline)
	}
	if diff := cmp.Diff([]string{"No backups", "Single-AZ database", "Unversioned logs"}, heads); diff != "" {
		t.Errorf("story order (-want +got):\n%s", diff)
	}
	var groups []string
	for _, g := range c.Groups {
		var ids []string
		for _, f := range g.Findings {
			ids = append(ids, f.Resource.ID)
		}
		groups = append(groups, string(g.Severity)+":"+strings.Join(ids, ","))
	}
	want := []string{"critical:aws_db_instance.main", "high:aws_db_instance.main", "medium:aws_s3_bucket.logs", "low:aws_nat_gateway.a"}
	if diff := cmp.Diff(want, groups); diff != "" {
		t.Errorf("groups (-want +got):\n%s", diff)
	}
	if c.Generated != "2026-12-18T09:30:00Z" {
		t.Errorf("generated = %q", c.Generated)
	}
	if len(c.Drafts) != 1 || c.Drafts[0].Filename != "exp-1.json" || c.Drafts[0].Action != "rds:failover" {
		t.Errorf("drafts = %+v", c.Drafts)
	}
	if len(c.Grudges) != 1 || c.Grudges[0].FirstSeen != "2026-11-01" || c.Grudges[0].TimesSeen != 3 {
		t.Errorf("grudges = %+v", c.Grudges)
	}
}

func TestGroupOrderingIsStable(t *testing.T) {
	r := sampleReport(t, 0)
	extra := mkFinding(t, "tf.rds.multi_az", tfRef("rds.db_instance", "aws_db_instance.alpha"), "multi_az is false")
	other := mkFinding(t, "tf.rds.backup", tfRef("rds.db_instance", "aws_db_instance.alpha"), "backup retention is 0 days")
	r.Findings = append(r.Findings, extra, other)
	c := buildCard(r, testDeps())
	var high []string
	for _, f := range c.Groups[1].Findings {
		high = append(high, f.Resource.ID)
	}
	if diff := cmp.Diff([]string{"aws_db_instance.alpha", "aws_db_instance.main"}, high); diff != "" {
		t.Errorf("high group (-want +got):\n%s", diff)
	}
	var crit []string
	for _, f := range c.Groups[0].Findings {
		crit = append(crit, f.CheckID+" "+f.Resource.ID)
	}
	if diff := cmp.Diff([]string{"tf.rds.backup aws_db_instance.alpha", "tf.rds.backup aws_db_instance.main"}, crit); diff != "" {
		t.Errorf("critical group (-want +got):\n%s", diff)
	}
}

func TestTopStoriesCappedAtFive(t *testing.T) {
	r := sampleReport(t, 0)
	r.Stories = nil
	f := r.Findings[0]
	for i := 6; i >= 1; i-- {
		r.Stories = append(r.Stories, contracts.Story{FindingIDs: []string{f.ID}, Rank: i, Headline: "s" + string(rune('0'+i)), Narrative: "n", CitedFactIDs: f.Evidence})
	}
	c := buildCard(r, testDeps())
	if len(c.Stories) != maxStories || c.Stories[0].Headline != "s1" || c.Stories[4].Headline != "s5" {
		t.Errorf("stories = %+v", c.Stories)
	}
}

func TestStoryTiesBreakByHeadline(t *testing.T) {
	r := sampleReport(t, 0)
	f := r.Findings[0]
	r.Stories = []contracts.Story{
		{FindingIDs: []string{f.ID}, Rank: 1, Headline: "b", Narrative: "n", CitedFactIDs: f.Evidence},
		{FindingIDs: []string{f.ID}, Rank: 1, Headline: "a", Narrative: "n", CitedFactIDs: f.Evidence},
	}
	c := buildCard(r, testDeps())
	if c.Stories[0].Headline != "a" {
		t.Errorf("stories = %+v", c.Stories)
	}
}

func TestPersonaVoiceUsedWhenLintClean(t *testing.T) {
	c := buildCard(sampleReport(t, 2), testDeps())
	if c.Stories[0].Voice != "Not joking: the database has no backups." {
		t.Errorf("serious voice = %q", c.Stories[0].Voice)
	}
	if c.Stories[1].Voice != "One zone is not a plan." {
		t.Errorf("voice = %q", c.Stories[1].Voice)
	}
}

func TestPersonaFallbackWhenVoiceMissingOrDirty(t *testing.T) {
	r := sampleReport(t, 2)
	// Story 3 (s3, "data" tag) has no voice; story 2 gets a lint violation;
	// story 1 is serious and lacks the plain prefix.
	r.Stories[0].Voice = "you people never learn"
	r.Stories[1].Voice = "Joking around, no prefix."
	c := buildCard(r, testDeps())
	if got := c.Stories[0].Voice; !strings.HasPrefix(got, "Not joking: aws_db_instance.main:") {
		t.Errorf("serious fallback = %q", got)
	}
	if got := c.Stories[1].Voice; !strings.Contains(got, "aws_db_instance.main") || strings.Contains(got, "you people") {
		t.Errorf("dirty fallback = %q", got)
	}
	if got := c.Stories[2].Voice; !strings.Contains(got, "aws_s3_bucket.logs") {
		t.Errorf("missing-voice fallback = %q", got)
	}
}

func TestPersonaSeriousVoiceNeedsPrefix(t *testing.T) {
	r := sampleReport(t, 1)
	r.Stories[1].Voice = "Backups are missing, sadly."
	c := buildCard(r, testDeps())
	if got := c.Stories[0].Voice; !strings.HasPrefix(got, "Not joking:") {
		t.Errorf("voice = %q", got)
	}
}

func TestPersonaOmittedWhenNothingCanBeSaid(t *testing.T) {
	r := sampleReport(t, 1)
	d := deps{checks: func(string) (contracts.CheckMeta, bool) { return contracts.CheckMeta{}, false }, lines: persona.DefaultLines()}
	r.Stories[0].Voice = ""
	c := buildCard(r, d)
	if c.Stories[1].Voice != "" || c.Grudges[0].Line != "" {
		t.Errorf("voice %q grudge %q, want none", c.Stories[1].Voice, c.Grudges[0].Line)
	}
}

func TestPersonaOutOfRangeAttitudeIsSilent(t *testing.T) {
	for _, a := range []int{-1, 4} {
		c := buildCard(sampleReport(t, a), testDeps())
		for _, s := range c.Stories {
			if s.Voice != "" {
				t.Errorf("attitude %d: voice %q", a, s.Voice)
			}
		}
		if c.Grudges[0].Line != "" {
			t.Errorf("attitude %d: grudge line %q", a, c.Grudges[0].Line)
		}
	}
}

func TestStoryWithUnknownFindingKeepsGivenVoiceOnly(t *testing.T) {
	r := sampleReport(t, 1)
	r.Stories = []contracts.Story{{FindingIDs: []string{"gone"}, Rank: 1, Headline: "h", Narrative: "n", CitedFactIDs: []string{"x"}}}
	c := buildCard(r, testDeps())
	if c.Stories[0].Voice != "" {
		t.Errorf("voice = %q", c.Stories[0].Voice)
	}
}

func TestGrudgeLineEscalatesAndLints(t *testing.T) {
	c := buildCard(sampleReport(t, 1), testDeps())
	line := c.Grudges[0].Line
	if !strings.HasPrefix(line, "Again. ") || !strings.Contains(line, "3 times") {
		t.Errorf("grudge line = %q", line)
	}
	if vs := persona.Lint(line, false); len(vs) != 0 {
		t.Errorf("lint: %v", vs)
	}
}

func TestEveryPersonaLineIsLintClean(t *testing.T) {
	for a := 1; a <= 3; a++ {
		c := buildCard(sampleReport(t, a), testDeps())
		for _, s := range c.Stories {
			serious := strings.HasPrefix(s.Voice, persona.SeriousPrefix)
			if vs := persona.Lint(s.Voice, serious); len(vs) != 0 {
				t.Errorf("attitude %d story %q: %v", a, s.Headline, vs)
			}
		}
	}
}

func TestDefaultDepsUseCheckRegistryAndEmbeddedLines(t *testing.T) {
	d := defaultDeps()
	if _, ok := d.checks("no.such.check"); ok {
		t.Error("unknown check must not resolve")
	}
	if len(d.lines.Tags()) == 0 {
		t.Error("no embedded lines")
	}
}

func TestCleanText(t *testing.T) {
	tests := map[string]string{
		"plain":          "plain",
		"a\x1b[31mred":   "a [31mred",
		"tab\there":      "tab here",
		"line1\nline2":   "line1\nline2",
		"nul\x00byte":    "nul byte",
		"bad\xffutf8":    "bad\ufffdutf8",
		"keep ünï © 日本語": "keep ünï © 日本語",
		"cr\r\nlf":       "cr\nlf",
	}
	for in, want := range tests {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDefaultDepsResolveRegisteredChecks(t *testing.T) {
	meta := testMetas["tf.rds.multi_az"]
	meta.ID = "test.formats.registered"
	check.Register(check.Func(meta, func(*contracts.FactIndex) ([]contracts.Finding, error) { return nil, nil }))
	got, ok := defaultDeps().checks(meta.ID)
	if !ok || got.ID != meta.ID || got.Serious != meta.Serious {
		t.Errorf("checks(%s) = %+v, %v", meta.ID, got, ok)
	}
}

func TestGradeIsExportedForTheScanSummary(t *testing.T) {
	g, s := Grade([]contracts.Finding{{Severity: contracts.SeverityCritical}})
	if g != "C" || s != 75 {
		t.Fatalf("Grade(one critical) = %s %d, want C 75", g, s)
	}
}
