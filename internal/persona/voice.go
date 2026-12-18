package persona

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/skills"
)

// Skill file names under skills/writing-timmy-voice.
const (
	SkillName     = "writing-timmy-voice"
	AttitudesFile = "ATTITUDES.md"
	SeriousFile   = "SERIOUS.md"
)

// Attitude levels (internal/config Attitude).
const (
	AttitudeReportCard = 0
	AttitudeSmirk      = 1
	AttitudeBrat       = 2
	AttitudeTantrum    = 3
)

var attitudeNames = []string{"report-card", "smirk", "brat", "tantrum"}

// AttitudeName returns the level's name, or "" if it is out of range.
func AttitudeName(attitude int) string {
	if attitude < AttitudeReportCard || attitude > AttitudeTantrum {
		return ""
	}
	return attitudeNames[attitude]
}

// Voice selects what persona guidance the LLM gets.
type Voice struct {
	Loader skills.Loader
}

// Guide is the persona guidance for one write-up.
type Guide struct {
	Active   bool   // false at attitude 0: no persona skill is loaded
	Attitude int    // configured level
	Serious  bool   // plain-language guidance instead of an attitude section
	Text     string // the ATTITUDES.md section, or SERIOUS.md
}

// Guide returns the guidance for attitude. Attitude 0 returns an inactive
// guide without touching the loader. A serious finding gets SERIOUS.md in
// place of the attitude section.
func (v Voice) Guide(attitude int, serious bool) (Guide, error) {
	if attitude == AttitudeReportCard {
		return Guide{}, nil
	}
	if attitude < AttitudeSmirk || attitude > AttitudeTantrum {
		return Guide{}, fmt.Errorf("persona: attitude %d out of range 0-%d", attitude, AttitudeTantrum)
	}
	g := Guide{Active: true, Attitude: attitude, Serious: serious}
	if serious {
		text, err := v.Loader.ReadFile(SkillName, SeriousFile)
		if err != nil {
			return Guide{}, fmt.Errorf("persona: read %s: %w", SeriousFile, err)
		}
		g.Text = text
		return g, nil
	}
	doc, err := v.Loader.ReadFile(SkillName, AttitudesFile)
	if err != nil {
		return Guide{}, fmt.Errorf("persona: read %s: %w", AttitudesFile, err)
	}
	g.Text, err = section(doc, attitude)
	return g, err
}

// section extracts the "## Level N" section of an ATTITUDES.md document.
func section(doc string, attitude int) (string, error) {
	heading := fmt.Sprintf("## Level %d", attitude)
	var body []string
	in := false
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			in = strings.HasPrefix(line, heading)
			continue
		}
		if in {
			body = append(body, line)
		}
	}
	if !in {
		return "", fmt.Errorf("persona: %s has no %q section", AttitudesFile, heading)
	}
	text := strings.TrimSpace(strings.Join(body, "\n"))
	if text == "" {
		return "", fmt.Errorf("persona: %s section %q is empty", AttitudesFile, heading)
	}
	return text, nil
}
