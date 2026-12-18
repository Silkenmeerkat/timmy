// Package skills loads Agent Skills (docs/PLAN.md §4.2). M0 defines the
// interfaces; WP-Q implements the loader, linter and eval harness.
package skills

import "github.com/Silkenmeerkat/timmy/pkg/contracts"

// SkillMeta is a skill's frontmatter plus location.
type SkillMeta struct {
	Name        string
	Description string
	Dir         string            // skill directory within its filesystem
	Job         contracts.JobType // "" for contributor-only skills
}

// LoadedSkill is a skill ready to become a system prompt.
type LoadedSkill struct {
	Meta         SkillMeta
	Body         string   // SKILL.md without frontmatter
	AlwaysInline []string // reference files to inline for models without tools
}

// Validator checks a decoded LLM output. An empty result means it passed;
// otherwise each message says exactly what is wrong and how to fix it.
type Validator func(output any) []string

// Loader finds skills and runs their validators. ReadFile is read-only and
// scoped to the skill's directory.
type Loader interface {
	List() []SkillMeta
	ForJob(job contracts.JobType) (LoadedSkill, error)
	ReadFile(skill, relPath string) (string, error)
	Validate(skill string, output any) []string
}
