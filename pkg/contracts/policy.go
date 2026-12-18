package contracts

import "fmt"

// Level is Timmy's permission level.
type Level int

// Permission levels. v0.1 supports only Tattletale and Dare.
const (
	LevelTattletale Level = iota
	LevelDare
	LevelSupervised
	LevelUnleashed
)

var levelNames = [...]string{"tattletale", "dare", "supervised", "unleashed"}

// Valid reports whether l is a defined level.
func (l Level) Valid() bool { return l >= LevelTattletale && l <= LevelUnleashed }

// SupportedInV01 reports whether this build allows l (safety rule 6).
func (l Level) SupportedInV01() bool { return l == LevelTattletale || l == LevelDare }

func (l Level) String() string {
	if !l.Valid() {
		return fmt.Sprintf("level(%d)", int(l))
	}
	return levelNames[l]
}

// PolicyDecision is the Referee's verdict on an ExperimentRequest.
type PolicyDecision struct {
	RequestID         string   `json:"request_id"`
	Allowed           bool     `json:"allowed"`
	Level             Level    `json:"level"`
	Reasons           []string `json:"reasons"`            // every rule evaluated, pass or fail
	RequiredApprovals int      `json:"required_approvals"` // 0 for drafts
}

// Validate checks the decision is complete.
func (d PolicyDecision) Validate() error {
	const typ = "policy_decision"
	switch {
	case blank(d.RequestID):
		return invalid(typ, "request_id", "must not be empty")
	case !d.Level.Valid():
		return invalid(typ, "level", "unknown level %d", int(d.Level))
	case len(d.Reasons) == 0:
		return invalid(typ, "reasons", "must list every rule evaluated")
	case d.RequiredApprovals < 0:
		return invalid(typ, "required_approvals", "must not be negative")
	}
	return nil
}
