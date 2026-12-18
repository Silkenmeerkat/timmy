package skills

import (
	"bytes"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Frontmatter is the YAML header of a SKILL.md. Only name and description
// are part of the Agent Skills format.
type Frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

const fence = "---"

// ParseSkillMD splits a SKILL.md into its frontmatter and body.
func ParseSkillMD(src []byte) (Frontmatter, string, error) {
	var fm Frontmatter
	rest, ok := cutLine(src, fence)
	if !ok {
		return fm, "", errors.New("SKILL.md must start with a '---' frontmatter fence")
	}
	var header []byte
	for {
		line, next, more := nextLine(rest)
		if string(bytes.TrimRight(line, "\r")) == fence {
			rest = next
			break
		}
		if !more {
			return fm, "", errors.New("frontmatter is not closed by a '---' line")
		}
		header = append(header, line...)
		header = append(header, '\n')
		rest = next
	}
	if err := yaml.Unmarshal(header, &fm); err != nil {
		return fm, "", fmt.Errorf("frontmatter is not valid YAML: %w", err)
	}
	return fm, string(rest), nil
}

// cutLine reports whether src starts with line (followed by a newline) and
// returns what follows it.
func cutLine(src []byte, line string) ([]byte, bool) {
	first, rest, _ := nextLine(src)
	if string(bytes.TrimRight(first, "\r")) != line {
		return nil, false
	}
	return rest, true
}

// nextLine returns the first line of b without its newline, the remainder,
// and whether a newline was present.
func nextLine(b []byte) (line, rest []byte, more bool) {
	i := bytes.IndexByte(b, '\n')
	if i < 0 {
		return b, nil, false
	}
	return b[:i], b[i+1:], true
}
