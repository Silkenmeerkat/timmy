// Package formats implements the Timmy report renderers: Markdown, HTML,
// JSON and SARIF 2.1.0. Markdown and HTML share one report-card model (grade,
// top stories, findings by severity, drafts, grudges). Output is a pure
// function of the Report: timestamps come from Report.GeneratedAt, ordering is
// fully sorted, and every string that originates in infrastructure is treated
// as data and escaped for its format.
package formats

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Silkenmeerkat/timmy/internal/persona"
	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Grade formula: score = max(0, 100 - sum of per-finding penalties). The
// grade is the first row of gradeBands whose minimum the score reaches.
const (
	penaltyCritical = 25 // one critical finding alone drops the grade to C
	penaltyHigh     = 10 // one high finding leaves an A, two make a B
	penaltyMedium   = 4  // medium findings add up slowly
	penaltyLow      = 1  // low findings barely register
	maxScore        = 100
	maxStories      = 5 // the report card shows the top five stories
	dateLen         = len("2006-01-02")
)

var gradeBands = []struct {
	min   int
	grade string
}{{90, "A"}, {80, "B"}, {70, "C"}, {60, "D"}, {0, "F"}}

var severityPenalty = map[contracts.Severity]int{
	contracts.SeverityCritical: penaltyCritical,
	contracts.SeverityHigh:     penaltyHigh,
	contracts.SeverityMedium:   penaltyMedium,
	contracts.SeverityLow:      penaltyLow,
}

// severitiesDesc lists severities from worst to mildest.
var severitiesDesc = []contracts.Severity{contracts.SeverityCritical, contracts.SeverityHigh, contracts.SeverityMedium, contracts.SeverityLow}

// grade returns the letter grade and score for findings.
func grade(fs []contracts.Finding) (string, int) {
	score := maxScore
	for _, f := range fs {
		score -= severityPenalty[f.Severity]
	}
	score = max(score, 0)
	last := len(gradeBands) - 1
	for _, b := range gradeBands[:last] {
		if score >= b.min {
			return b.grade, score
		}
	}
	return gradeBands[last].grade, score
}

// deps are the renderer's injectable collaborators.
type deps struct {
	checks func(id string) (contracts.CheckMeta, bool)
	lines  persona.Lines
}

func defaultDeps() deps {
	return deps{
		checks: func(id string) (contracts.CheckMeta, bool) {
			c, ok := check.Lookup(id)
			if !ok {
				return contracts.CheckMeta{}, false
			}
			return c.Meta(), true
		},
		lines: persona.DefaultLines(),
	}
}

type card struct {
	ScanID    string
	Generated string
	Level     contracts.Level
	Attitude  int
	FactCount int
	Grade     string
	Score     int
	Groups    []severityGroup
	Stories   []storyView
	Drafts    []draftView
	Grudges   []grudgeView
	Errors    []string
}

type severityGroup struct {
	Severity contracts.Severity
	Findings []contracts.Finding
}

type storyView struct {
	Rank      int
	Headline  string
	Narrative string
	Voice     string
	Findings  []string
}

type draftView struct {
	Filename, Action, Engine, Environment, FindingID, Hypothesis string
}

type grudgeView struct {
	Finding   contracts.Finding
	TimesSeen int
	FirstSeen string
	Line      string
}

func buildCard(r render.Report, d deps) card {
	g, score := grade(r.Findings)
	c := card{
		ScanID: r.ScanID, Generated: r.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		Level: r.Level, Attitude: r.Attitude, FactCount: r.FactCount,
		Grade: g, Score: score, Errors: r.CheckErrors,
	}
	byID := map[string]contracts.Finding{}
	for _, f := range r.Findings {
		byID[f.ID] = f
	}
	for _, sev := range severitiesDesc {
		var fs []contracts.Finding
		for _, f := range r.Findings {
			if f.Severity == sev {
				fs = append(fs, f)
			}
		}
		if len(fs) == 0 {
			continue
		}
		slices.SortFunc(fs, func(a, b contracts.Finding) int {
			return cmp.Or(strings.Compare(a.CheckID, b.CheckID), strings.Compare(a.Resource.ID, b.Resource.ID))
		})
		c.Groups = append(c.Groups, severityGroup{Severity: sev, Findings: fs})
	}
	stories := slices.Clone(r.Stories)
	slices.SortStableFunc(stories, func(a, b contracts.Story) int {
		return cmp.Or(cmp.Compare(a.Rank, b.Rank), strings.Compare(a.Headline, b.Headline))
	})
	stories = stories[:min(len(stories), maxStories)]
	for _, s := range stories {
		c.Stories = append(c.Stories, storyView{
			Rank: s.Rank, Headline: s.Headline, Narrative: s.Narrative, Findings: s.FindingIDs,
			Voice: d.storyVoice(r.Attitude, s, byID),
		})
	}
	for _, dr := range r.Drafts {
		q := dr.Request
		c.Drafts = append(c.Drafts, draftView{
			Filename: dr.Filename, Action: q.Action, Engine: string(q.Engine),
			Environment: q.Environment, FindingID: q.FindingID, Hypothesis: q.Hypothesis,
		})
	}
	for _, gr := range r.Grudges {
		c.Grudges = append(c.Grudges, grudgeView{
			Finding: gr.Finding, TimesSeen: gr.TimesSeen, FirstSeen: gr.FirstSeen.UTC().Format("2006-01-02"),
			Line: d.fallback(r.Attitude, gr.Finding, gr.TimesSeen),
		})
	}
	return c
}

func personaOn(attitude int) bool {
	return attitude >= persona.AttitudeSmirk && attitude <= persona.AttitudeTantrum
}

// tagsAndSerious reads the persona inputs from the finding's check.
func (d deps) tagsAndSerious(f contracts.Finding) ([]string, bool) {
	m, ok := d.checks(f.CheckID)
	if !ok {
		return nil, false
	}
	return m.Tags, m.Serious
}

// fallback is the deterministic persona line for f, or "" when none applies.
func (d deps) fallback(attitude int, f contracts.Finding, timesSeen int) string {
	if !personaOn(attitude) {
		return ""
	}
	tags, serious := d.tagsAndSerious(f)
	line, err := d.lines.Fallback(f, tags, serious, attitude, timesSeen)
	if err != nil {
		return ""
	}
	return line
}

// storyVoice keeps the story's own voice when it passes persona.Lint (as
// serious text if any of its findings is serious); otherwise it falls back to
// the deterministic line for the story's first known finding.
func (d deps) storyVoice(attitude int, s contracts.Story, byID map[string]contracts.Finding) string {
	if !personaOn(attitude) {
		return ""
	}
	var first *contracts.Finding
	serious := false
	for _, id := range s.FindingIDs {
		f, ok := byID[id]
		if !ok {
			continue
		}
		if first == nil {
			first = &f
		}
		if _, sr := d.tagsAndSerious(f); sr {
			serious = true
		}
	}
	if v := strings.TrimSpace(s.Voice); v != "" && len(persona.Lint(v, serious)) == 0 {
		return v
	}
	if first == nil {
		return ""
	}
	return d.fallback(attitude, *first, 0)
}

// cleanText makes untrusted text safe to embed: invalid UTF-8 becomes U+FFFD,
// CR LF becomes LF and other control characters become spaces (newlines are
// kept).
func cleanText(s string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// Grade returns the letter grade and score (D-I2) that the reports show for
// findings, so `timmy scan` can print the same grade in its summary.
func Grade(findings []contracts.Finding) (string, int) { return grade(findings) }
