package scan

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
)

var known = []string{"aws", "k8s", "terraform"}

func enabled(aws, k8s, tf bool, files ...string) config.Config {
	cfg := config.Default()
	cfg.Scouts.AWS.Enabled = aws
	cfg.Scouts.K8s.Enabled = k8s
	cfg.Scouts.Terraform = config.TerraformScout{Enabled: tf, StateFiles: files}
	return cfg
}

func TestSelectScouts(t *testing.T) {
	tests := []struct {
		name      string
		cfg       config.Config
		only      []string
		plans     []string
		want      []string
		wantFiles []string
		wantErr   string
	}{
		{name: "enabled scouts run", cfg: enabled(true, false, true, "a.json"), want: []string{"aws", "terraform"}, wantFiles: []string{"a.json"}},
		{name: "only picks from the known scouts even when disabled", cfg: enabled(false, false, false, "a.json"), only: []string{"terraform"}, want: []string{"terraform"}, wantFiles: []string{"a.json"}},
		{name: "only narrows the enabled scouts", cfg: enabled(true, true, false), only: []string{"k8s"}, want: []string{"k8s"}},
		{name: "only is sorted and de-duplicated", cfg: enabled(true, true, false), only: []string{"k8s", "aws", "k8s"}, want: []string{"aws", "k8s"}},
		{name: "plan files enable terraform", cfg: enabled(true, false, false), plans: []string{"p.json"}, want: []string{"aws", "terraform"}, wantFiles: []string{"p.json"}},
		{name: "plan files are added to the configured ones", cfg: enabled(false, false, true, "a.json"), plans: []string{"p.json"}, want: []string{"terraform"}, wantFiles: []string{"a.json", "p.json"}},
		{name: "unknown scout", cfg: enabled(true, false, false), only: []string{"gcp"}, wantErr: `unknown scout "gcp" (available: aws, k8s, terraform)`},
		{name: "plan with only another scout", cfg: enabled(true, false, false), only: []string{"aws"}, plans: []string{"p.json"}, wantErr: "--plan needs the terraform scout"},
		{name: "nothing enabled", cfg: enabled(false, false, false), wantErr: "no scouts are enabled"},
		{name: "terraform without files", cfg: enabled(false, false, true), wantErr: "terraform scout needs a plan or state file"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := append([]string(nil), tc.cfg.Scouts.Terraform.StateFiles...)
			cfg, got, err := selectScouts(tc.cfg, tc.only, tc.plans, known)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				if cli.ExitCodeOf(err) != cli.ExitUsage {
					t.Errorf("err must be a usage error (exit %d), got exit %d", cli.ExitUsage, cli.ExitCodeOf(err))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("scouts (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantFiles, cfg.Scouts.Terraform.StateFiles); diff != "" && len(tc.wantFiles) > 0 {
				t.Errorf("state files (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(orig, tc.cfg.Scouts.Terraform.StateFiles); diff != "" {
				t.Errorf("selectScouts modified the caller's config (-before +after):\n%s", diff)
			}
		})
	}
}
