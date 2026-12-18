package check

import "github.com/Silkenmeerkat/timmy/pkg/contracts"

type funcCheck struct {
	meta contracts.CheckMeta
	fn   func(*contracts.FactIndex) ([]contracts.Finding, error)
}

func (f funcCheck) Meta() contracts.CheckMeta { return f.meta }

func (f funcCheck) Run(ix *contracts.FactIndex) ([]contracts.Finding, error) { return f.fn(ix) }

// Func adapts a plain function into a Check.
func Func(meta contracts.CheckMeta, fn func(*contracts.FactIndex) ([]contracts.Finding, error)) Check {
	return funcCheck{meta: meta, fn: fn}
}

// FindingFor builds a validated Finding for meta on resource res. evidence
// holds the ids of the Facts that justify it (at least one); hint is an
// optional experiment catalog action id.
func FindingFor(meta contracts.CheckMeta, res contracts.ResourceRef, evidence []string, detail, blast, remediation, hint string) (contracts.Finding, error) {
	return contracts.NewFinding(meta, res, contracts.FindingInput{
		Detail:         detail,
		Evidence:       evidence,
		BlastRadius:    blast,
		Remediation:    remediation,
		ExperimentHint: hint,
	})
}
