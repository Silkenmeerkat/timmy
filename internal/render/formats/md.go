package formats

import (
	"fmt"
	"io"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type markdown struct{ d deps }

// Markdown returns the Markdown report-card renderer.
func Markdown() render.Renderer { return markdown{defaultDeps()} }

func (markdown) Format() string    { return "md" }
func (markdown) Extension() string { return ".md" }

// Render writes the report card as Markdown. All infrastructure-derived text
// is escaped, or placed in code spans, so it cannot form links, headings,
// lists or raw HTML.
func (m markdown) Render(w io.Writer, r render.Report) error {
	c := buildCard(r, m.d)
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	p("# Timmy report card: grade %s (%d/100)\n", c.Grade, c.Score)
	p("Scan %s, generated %s, level %d, attitude %d, %d facts.\n", mdCode(c.ScanID), c.Generated, c.Level, c.Attitude, c.FactCount)

	if len(c.Stories) > 0 {
		p("## Top stories\n")
		for i, s := range c.Stories {
			p("%d. **%s**: %s", i+1, mdEscape(s.Headline), mdEscape(s.Narrative))
			if s.Voice != "" {
				p("   > %s", mdEscape(s.Voice))
			}
		}
		p("")
	}

	p("## Findings by severity\n")
	if len(c.Groups) == 0 {
		p("No findings.\n")
	}
	for _, g := range c.Groups {
		p("### %s (%d)\n", severityLabel(g.Severity), len(g.Findings))
		for _, f := range g.Findings {
			p("- **%s**: %s (%s)", mdEscape(f.Title), mdCode(f.Resource.ID), mdCode(f.CheckID))
			p("  - Detail: %s", mdEscape(f.Detail))
			p("  - Blast radius: %s", mdEscape(f.BlastRadius))
			p("  - Fix: %s", mdEscape(f.Remediation))
		}
		p("")
	}

	if len(c.Drafts) > 0 {
		p("## Experiment drafts\n")
		p("Drafts are files only. Nothing has been run.\n")
		for _, d := range c.Drafts {
			p("- %s: %s on %s (%s), for finding %s", mdCode(d.Filename), mdEscape(d.Action), mdEscape(d.Environment), mdEscape(d.Engine), mdCode(d.FindingID))
			p("  - Hypothesis: %s", mdEscape(d.Hypothesis))
		}
		p("")
	}

	if len(c.Grudges) > 0 {
		p("## Grudges\n")
		for _, g := range c.Grudges {
			p("- %s (%s): seen %d times since %s", mdCode(g.Finding.Resource.ID), mdCode(g.Finding.CheckID), g.TimesSeen, g.FirstSeen)
			if g.Line != "" {
				p("  > %s", mdEscape(g.Line))
			}
		}
		p("")
	}

	if len(c.Errors) > 0 {
		p("## Check errors\n")
		for _, e := range c.Errors {
			p("- %s", mdEscape(e))
		}
		p("")
	}
	_, err := io.WriteString(w, strings.TrimRight(b.String(), "\n")+"\n")
	return err
}

func severityLabel(s contracts.Severity) string {
	str := string(s)
	if str == "" {
		return str
	}
	return strings.ToUpper(str[:1]) + str[1:]
}

// mdEscapes are the characters that can start Markdown or HTML syntax.
const mdEscapes = "\\`*_[]<>&|#!~"

// mdEscape makes untrusted text inert in Markdown: control characters and
// newlines collapse to single spaces, and syntax characters are backslash-escaped.
func mdEscape(s string) string {
	s = strings.Join(strings.Fields(cleanText(s)), " ")
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(mdEscapes, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// mdCode renders s as an inline code span whose fence is longer than any
// backtick run inside it.
func mdCode(s string) string {
	s = strings.Join(strings.Fields(cleanText(s)), " ")
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}
