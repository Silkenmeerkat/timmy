package persona

import (
	_ "embed"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

//go:embed lines.yaml
var embeddedLines []byte

// ErrNoLine means no fallback line exists for any of the finding's tags.
var ErrNoLine = errors.New("persona: no fallback line for tag")

// Placeholders every fallback template must carry, so each jab names the
// resource, the evidence, the blast radius and the fix.
var placeholders = []string{"{resource}", "{evidence}", "{blast}", "{fix}"}

// Params fill a fallback template.
type Params struct {
	Resource string
	Evidence string
	Blast    string
	Fix      string
}

// ParamsFromFinding takes the resource id, Detail, BlastRadius and
// Remediation of f.
func ParamsFromFinding(f contracts.Finding) Params {
	return Params{Resource: f.Resource.ID, Evidence: f.Detail, Blast: f.BlastRadius, Fix: f.Remediation}
}

// Lines are deterministic fallback templates by check tag and attitude 1-3.
type Lines struct {
	byTag map[string]map[int]string
}

// ParseLines parses and validates a lines.yaml document: every tag has
// exactly attitudes 1-3, every template carries all placeholders and passes
// Lint.
func ParseLines(data []byte) (Lines, error) {
	var raw map[string]map[int]string
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return Lines{}, fmt.Errorf("persona: parse lines: %w", err)
	}
	if len(raw) == 0 {
		return Lines{}, errors.New("persona: lines document has no lines")
	}
	for tag, byAtt := range raw {
		for att, tpl := range byAtt {
			if att < AttitudeSmirk || att > AttitudeTantrum {
				return Lines{}, fmt.Errorf("persona: tag %q has attitude %d; only 1-3 are allowed", tag, att)
			}
			for _, ph := range placeholders {
				if !strings.Contains(tpl, ph) {
					return Lines{}, fmt.Errorf("persona: tag %q attitude %d lacks %s", tag, att, ph)
				}
			}
			if vs := Lint(tpl, false); len(vs) != 0 {
				return Lines{}, fmt.Errorf("persona: tag %q attitude %d: %s", tag, att, vs[0])
			}
		}
		for att := AttitudeSmirk; att <= AttitudeTantrum; att++ {
			if _, ok := byAtt[att]; !ok {
				return Lines{}, fmt.Errorf("persona: tag %q lacks attitude %d", tag, att)
			}
		}
	}
	return Lines{byTag: raw}, nil
}

func mustLines(data []byte) Lines {
	l, err := ParseLines(data)
	if err != nil {
		panic(err)
	}
	return l
}

var defaultLines = mustLines(embeddedLines)

// DefaultLines returns the embedded fallback lines.
func DefaultLines() Lines { return defaultLines }

// Tags returns the tags with lines, sorted.
func (l Lines) Tags() []string {
	tags := make([]string, 0, len(l.byTag))
	for t := range l.byTag {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	return tags
}

// Template returns the raw template for tag at attitude.
func (l Lines) Template(tag string, attitude int) (string, bool) {
	tpl, ok := l.byTag[tag][attitude]
	return tpl, ok
}

// Render fills the template for tag and attitude. Parameters lose trailing
// sentence punctuation so templates control the punctuation. The result must
// pass Lint.
func (l Lines) Render(tag string, attitude int, p Params) (string, error) {
	tpl, ok := l.Template(tag, attitude)
	if !ok {
		return "", fmt.Errorf("%w %q at attitude %d", ErrNoLine, tag, attitude)
	}
	fields := []struct{ name, key, val string }{
		{"resource", "{resource}", p.Resource},
		{"evidence", "{evidence}", p.Evidence},
		{"blast", "{blast}", p.Blast},
		{"fix", "{fix}", p.Fix},
	}
	var pairs []string
	for _, f := range fields {
		v := strings.TrimRight(strings.TrimSpace(f.val), ".!?")
		if v == "" {
			return "", fmt.Errorf("persona: %s is empty; a jab must name it", f.name)
		}
		pairs = append(pairs, f.key, v)
	}
	out := strings.NewReplacer(pairs...).Replace(tpl)
	if vs := Lint(out, false); len(vs) != 0 {
		return "", fmt.Errorf("persona: rendered line fails lint: %s", vs[0])
	}
	return out, nil
}

// Fallback writes the deterministic line for f: the first of tags with a
// template, escalated for repeat findings. Attitude 0 returns "" (no persona).
// Serious findings get a plain "Not joking:" line and are never escalated.
func (l Lines) Fallback(f contracts.Finding, tags []string, serious bool, attitude, timesSeen int) (string, error) {
	if attitude == AttitudeReportCard {
		return "", nil
	}
	if attitude < AttitudeSmirk || attitude > AttitudeTantrum {
		return "", fmt.Errorf("persona: attitude %d out of range 0-%d", attitude, AttitudeTantrum)
	}
	p := ParamsFromFinding(f)
	if serious {
		return plainLine(p)
	}
	for _, tag := range tags {
		if _, ok := l.Template(tag, attitude); ok {
			line, err := l.Render(tag, attitude, p)
			if err != nil {
				return "", err
			}
			return Escalate(line, timesSeen), nil
		}
	}
	return "", fmt.Errorf("%w in %v", ErrNoLine, tags)
}

func plainLine(p Params) (string, error) {
	for _, v := range [][2]string{{"resource", p.Resource}, {"evidence", p.Evidence}, {"blast", p.Blast}, {"fix", p.Fix}} {
		if strings.TrimSpace(v[1]) == "" {
			return "", fmt.Errorf("persona: %s is empty; a serious finding must state it", v[0])
		}
	}
	trim := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), ".!?") }
	out := fmt.Sprintf("%s %s: %s. Blast radius: %s. Fix: %s.", SeriousPrefix, trim(p.Resource), trim(p.Evidence), trim(p.Blast), trim(p.Fix))
	if vs := Lint(out, true); len(vs) != 0 {
		return "", fmt.Errorf("persona: serious line fails lint: %s", vs[0])
	}
	return out, nil
}
