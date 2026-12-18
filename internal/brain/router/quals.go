package router

import (
	"fmt"
	"io"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// MinPassRate is the share of a skill's evals a model must pass to become
// eligible for the skill's job. 0.8 tolerates one flaky case in five while
// still keeping models that fail the skill's core behaviours out.
const MinPassRate = 0.8

// Qualifications answers whether a model may be used for a job.
type Qualifications interface {
	Eligible(job contracts.JobType, model string) bool
}

// AllowAll qualifies every model for every job. Use it where the gate is
// not under test.
type AllowAll struct{}

// Eligible always returns true.
func (AllowAll) Eligible(contracts.JobType, string) bool { return true }

// EvalResult is one line of the eval-results JSONL: how one model did on one
// skill's evals. WP-Q's `timmy skills eval` writes this format.
//
//	{"skill":"draft-experiment","job":"draft_experiment","model":"ollama/qwen3-coder","passed":8,"total":10}
//
// Fields: skill is the skill name (informational), job the contracts.JobType
// the skill serves, model the "provider/model" string from config, passed
// and total the number of evals passed and run (total >= 1, 0 <= passed <=
// total). If a (job, model) pair appears more than once the last line wins.
type EvalResult struct {
	Skill  string            `json:"skill"`
	Job    contracts.JobType `json:"job"`
	Model  string            `json:"model"`
	Passed int               `json:"passed"`
	Total  int               `json:"total"`
}

// EvalResults is an in-memory Qualifications built from EvalResult records.
type EvalResults struct {
	rates map[storeKey]float64
}

// NewEvalResults returns an empty set, which qualifies nobody.
func NewEvalResults() *EvalResults { return &EvalResults{rates: map[storeKey]float64{}} }

// Add records r, replacing any earlier result for the same job and model.
func (e *EvalResults) Add(r EvalResult) error {
	if !r.Job.Valid() {
		return fmt.Errorf("job: unknown job type %q", r.Job)
	}
	if r.Model == "" {
		return fmt.Errorf("model: must not be empty")
	}
	if r.Total < 1 {
		return fmt.Errorf("total: must be at least 1, got %d", r.Total)
	}
	if r.Passed < 0 || r.Passed > r.Total {
		return fmt.Errorf("passed: must be within [0, %d], got %d", r.Total, r.Passed)
	}
	e.rates[storeKey{r.Job, r.Model}] = float64(r.Passed) / float64(r.Total)
	return nil
}

// Eligible reports whether model's latest pass rate for job is at least
// MinPassRate. Models with no result are not eligible.
func (e *EvalResults) Eligible(job contracts.JobType, model string) bool {
	rate, ok := e.rates[storeKey{job, model}]
	return ok && rate >= MinPassRate
}

// LoadEvalResults reads EvalResult JSONL (blank lines ignored).
func LoadEvalResults(r io.Reader) (*EvalResults, error) {
	e := NewEvalResults()
	if err := decodeLines(r, e.Add); err != nil {
		return nil, err
	}
	return e, nil
}

// LoadEvalResultsFile is LoadEvalResults on a file path.
func LoadEvalResultsFile(path string) (*EvalResults, error) {
	return readFile(path, LoadEvalResults)
}
