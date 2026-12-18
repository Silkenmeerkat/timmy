package skills

import (
	"fmt"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/registry"
)

// ValidatorTimeout bounds one validator call.
const ValidatorTimeout = 5 * time.Second // validators are pure schema checks; slower is a bug

var validators = registry.New[Validator]()

// RegisterValidator makes v the validator for the named skill. It panics on
// a duplicate name. The orchestrator wires each skill's scripts/validate.go
// here at startup.
func RegisterValidator(skill string, v Validator) { validators.Register(skill, v) }

func lookupValidator(skill string) (Validator, bool) { return validators.Get(skill) }

// Validate runs the skill's registered validator on a decoded LLM output.
// It fails closed: a missing validator, a panic or a timeout is reported as
// a message rather than treated as a pass.
func (l *FSLoader) Validate(skill string, output any) []string {
	v, ok := l.lookup(skill)
	if !ok {
		return []string{fmt.Sprintf("skill %q has no validator registered; register one with RegisterValidator before validating its output", skill)}
	}
	done := make(chan []string, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- []string{fmt.Sprintf("validator for skill %q panicked: %v", skill, r)}
			}
		}()
		done <- v(output)
	}()
	timer := time.NewTimer(l.timeout)
	defer timer.Stop()
	select {
	case msgs := <-done:
		return msgs
	case <-timer.C:
		return []string{fmt.Sprintf("validator for skill %q did not finish within %s; validators must be pure schema checks", skill, l.timeout)}
	}
}
