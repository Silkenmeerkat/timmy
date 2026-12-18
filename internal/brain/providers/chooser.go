package providers

import (
	"errors"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// ErrNoModel means no model is configured for a job.
var ErrNoModel = errors.New("no model configured")

// ModelChooser picks the model for a job. router.Router satisfies it, so the
// orchestrator can plug the model router in without this package importing it.
type ModelChooser interface {
	Choose(job contracts.JobType) (string, error)
}

// StaticModel always chooses the same model ("provider/name").
type StaticModel string

// Choose implements ModelChooser.
func (m StaticModel) Choose(contracts.JobType) (string, error) {
	if m == "" {
		return "", ErrNoModel
	}
	return string(m), nil
}
