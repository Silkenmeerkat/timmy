// Package skillsfs embeds the built-in Agent Skills so the timmy binary
// carries its own instructions. Only skill content is embedded (SKILL.md,
// reference markdown, eval scenarios and eval results); the Go validators in
// scripts/ are compiled into the binary instead.
package skillsfs

import "embed"

// FS holds <skill-name>/... for every built-in skill.
//
//go:embed */SKILL.md */*.md */evals/*.jsonl
var FS embed.FS
