// Package builtin registers the validators of the skills compiled into the
// timmy binary. Each job skill's scripts/validate.go is the single source of
// truth for its output; this package only wires them into internal/skills.
package builtin

import (
	"github.com/Silkenmeerkat/timmy/internal/skills"
	drafting "github.com/Silkenmeerkat/timmy/skills/drafting-chaos-experiments/scripts"
	voice "github.com/Silkenmeerkat/timmy/skills/writing-timmy-voice/scripts"
)

func init() {
	skills.RegisterValidator("writing-timmy-voice", voice.Validate)
	skills.RegisterValidator("drafting-chaos-experiments", drafting.Validate)
}
