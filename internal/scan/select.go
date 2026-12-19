// Package scan wires `timmy scan` and `timmy report`: scouts run in parallel
// and their facts go through the checks into memory; the brain (or its
// deterministic fallback) turns findings into stories; at level 1 drafts are
// run past the Referee; and one report, rebuilt from memory, is rendered. The
// LLM never executes anything and nothing here changes cloud or cluster state
// (docs/PLAN.md §2).
package scan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
)

// selectScouts decides which scouts a scan runs and returns the config they
// run with (the caller's is not modified).
//
//   - With only, exactly those scouts run, enabled or not.
//   - Otherwise the scouts enabled in the config run.
//   - Plans are added to scouts.terraform.state_files and make terraform run.
//
// known lists the registered scout names. Every mistake is a usage error.
func selectScouts(cfg config.Config, only, plans, known []string) (config.Config, []string, error) {
	cfg.Scouts.Terraform.StateFiles = slices.Concat(cfg.Scouts.Terraform.StateFiles, plans)
	var names []string
	for _, n := range only {
		if !slices.Contains(known, n) {
			return cfg, nil, cli.UsageError(fmt.Errorf("unknown scout %q (available: %s)", n, strings.Join(known, ", ")))
		}
		names = insertSorted(names, n)
	}
	if len(only) == 0 {
		names = enabledScouts(cfg, known)
	}
	if len(plans) > 0 {
		if len(only) > 0 && !slices.Contains(names, "terraform") {
			return cfg, nil, cli.UsageError(fmt.Errorf("--plan needs the terraform scout, but --only leaves it out"))
		}
		names = insertSorted(names, "terraform")
	}
	if len(names) == 0 {
		return cfg, nil, cli.UsageError(fmt.Errorf("no scouts are enabled: enable one under scouts: in timmy.yaml, or pass --only or --plan"))
	}
	if slices.Contains(names, "terraform") && len(cfg.Scouts.Terraform.StateFiles) == 0 {
		return cfg, nil, cli.UsageError(fmt.Errorf("the terraform scout needs a plan or state file: pass --plan <file> or set scouts.terraform.state_files"))
	}
	return cfg, names, nil
}

// enabledScouts lists the registered scouts the config enables, sorted.
func enabledScouts(cfg config.Config, known []string) []string {
	var names []string
	for _, e := range []struct {
		name string
		on   bool
	}{{"aws", cfg.Scouts.AWS.Enabled}, {"k8s", cfg.Scouts.K8s.Enabled}, {"terraform", cfg.Scouts.Terraform.Enabled}} {
		if e.on && slices.Contains(known, e.name) {
			names = append(names, e.name)
		}
	}
	return names
}

// insertSorted adds name to a sorted list unless it is already there.
func insertSorted(names []string, name string) []string {
	if slices.Contains(names, name) {
		return names
	}
	return slices.Sorted(slices.Values(append(slices.Clone(names), name)))
}
