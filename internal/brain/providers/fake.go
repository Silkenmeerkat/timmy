package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// ErrNoFixture means the FakeProvider has no recorded answer for a request.
// Callers treat it like any provider failure and fall back to deterministic
// output.
var ErrNoFixture = errors.New("no fixture for this job and prompt")

// InputPrefix marks a prompt_hash that is an InputHash (messages only).
const InputPrefix = "input:"

// AnyPrompt is the prompt_hash that matches every prompt of a job.
const AnyPrompt = "*"

type fixture struct {
	Job        contracts.JobType `json:"job"`
	PromptHash string            `json:"prompt_hash"`
	Response   json.RawMessage   `json:"response"`
	Usage      struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

type fixtureKey struct {
	job  contracts.JobType
	hash string
}

// Fake answers from recorded fixtures (test/fixtures/llm/*.json). It is the
// default provider when TIMMY_FAKE_LLM=1 or no models are configured.
type Fake struct {
	fixtures map[fixtureKey]fixture
}

// NewFake loads every *.json file under fsys. A fixture names its job, the
// prompt hash it answers (or AnyPrompt) and the response.
func NewFake(fsys fs.FS) (*Fake, error) {
	f := &Fake{fixtures: map[fixtureKey]fixture{}}
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		var fx fixture
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fx); err != nil {
			return fmt.Errorf("fixture %s: %w", path, err)
		}
		if !fx.Job.Valid() {
			return fmt.Errorf("fixture %s: unknown job %q", path, fx.Job)
		}
		if fx.PromptHash == "" || len(fx.Response) == 0 {
			return fmt.Errorf("fixture %s: prompt_hash and response are required", path)
		}
		k := fixtureKey{fx.Job, fx.PromptHash}
		if _, dup := f.fixtures[k]; dup {
			return fmt.Errorf("fixture %s: duplicate fixture for job %s and prompt hash %s", path, fx.Job, fx.PromptHash)
		}
		f.fixtures[k] = fx
		return nil
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Complete implements Provider.
func (f *Fake) Complete(_ context.Context, req Request) (Response, error) {
	fx, ok := f.fixtures[fixtureKey{req.Job, PromptHash(req)}]
	if !ok {
		fx, ok = f.fixtures[fixtureKey{req.Job, InputPrefix + InputHash(req)}]
	}
	if !ok {
		fx, ok = f.fixtures[fixtureKey{req.Job, AnyPrompt}]
	}
	if !ok {
		return Response{}, fmt.Errorf("%w: job %s", ErrNoFixture, req.Job)
	}
	return Response{
		JSON:  bytes.Clone(fx.Response),
		Usage: Usage{InputTokens: fx.Usage.InputTokens, OutputTokens: fx.Usage.OutputTokens},
	}, nil
}

// SupportsTools is false: the fake behaves like a model without tool support,
// so skill references are inlined.
func (*Fake) SupportsTools(string) bool { return false }
