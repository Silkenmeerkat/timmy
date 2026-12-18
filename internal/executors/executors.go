// Package executors holds experiment executors. In v0.1 every executor is a
// stub that refuses to run: execution is disabled until M3.
package executors

import (
	"context"
	"errors"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// ErrExecutionDisabled is returned by every executor in this build.
var ErrExecutionDisabled = errors.New("executors are disabled until M3")

// Executor runs an approved experiment draft against a chaos engine.
type Executor interface {
	Engine() contracts.Engine
	Run(ctx context.Context, draft contracts.ExperimentDraft, decision contracts.PolicyDecision) error
}

type stub struct{ engine contracts.Engine }

// For returns the executor for engine. In v0.1 it is always a refusing stub.
func For(engine contracts.Engine) Executor { return stub{engine: engine} }

func (s stub) Engine() contracts.Engine { return s.engine }

// Run never runs anything, whatever the decision says.
func (stub) Run(context.Context, contracts.ExperimentDraft, contracts.PolicyDecision) error {
	return ErrExecutionDisabled
}
