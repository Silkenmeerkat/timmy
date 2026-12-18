// Package terraform is Timmy's read-only Terraform scout. It turns
// `terraform show -json` state and plan documents into Facts that use the
// same kinds and keys as the AWS scout, so AWS checks can review
// infrastructure-as-code before anything is deployed.
//
// The scout only reads the files named in scouts.terraform.state_files; it
// never runs Terraform and never touches a cloud API.
package terraform

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// Name is the scout's registered name.
const Name = "terraform"

func init() {
	scout.Register(Name, func(cfg config.Config, env scout.Env) (scout.Scout, error) {
		return New(cfg, env)
	})
}

// Scout reads Terraform state and plan JSON files.
type Scout struct {
	files []string
	clock contracts.Clock
	read  func(path string) ([]byte, error)
}

// New builds the scout from scouts.terraform.state_files.
func New(cfg config.Config, env scout.Env) (*Scout, error) {
	files := cfg.Scouts.Terraform.StateFiles
	if len(files) == 0 {
		return nil, errors.New("terraform scout: scouts.terraform.state_files is empty")
	}
	if env.Clock == nil {
		return nil, errors.New("terraform scout: a clock is required")
	}
	return newScout(files, env, os.ReadFile), nil
}

func newScout(files []string, env scout.Env, read func(string) ([]byte, error)) *Scout {
	return &Scout{files: files, clock: env.Clock, read: read}
}

// Name implements scout.Scout.
func (*Scout) Name() string { return Name }

// Collect emits Facts for every supported resource in every file. A file
// that cannot be read or parsed does not stop the others; all failures are
// returned together.
func (s *Scout) Collect(ctx context.Context, emit func(contracts.Fact)) error {
	var errs []error
	for _, path := range s.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.collectFile(path, emit); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Scout) collectFile(path string, emit func(contracts.Fact)) error {
	data, err := s.read(path)
	if err != nil {
		return err
	}
	doc, err := parse(data)
	if err != nil {
		return err
	}
	at := s.clock.Now()
	for _, o := range doc.observations(path) {
		for _, kv := range o.facts {
			f, err := contracts.NewFact(o.ref, kv.key, kv.value, o.source, at)
			if err != nil {
				return err
			}
			emit(f)
		}
	}
	return nil
}
