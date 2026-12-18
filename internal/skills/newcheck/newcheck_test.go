package newcheck

import (
	"bytes"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"
)

func spec() Spec {
	return Spec{ID: "aws.rds.backup_retention", Title: "RDS backups kept too briefly", Kind: "rds.db_instance", FactKey: "backup.retention_days", Severity: "high", Package: "awschecks"}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Spec)
		want   string
	}{
		{"valid", func(*Spec) {}, ""},
		{"no dot in id", func(s *Spec) { s.ID = "backup" }, "provider.name"},
		{"uppercase id", func(s *Spec) { s.ID = "aws.RDS.backup" }, "lowercase"},
		{"unknown provider", func(s *Spec) { s.ID = "gcp.sql.backup" }, `provider "gcp"`},
		{"empty segment", func(s *Spec) { s.ID = "aws..backup" }, "lowercase"},
		{"no kind", func(s *Spec) { s.Kind = "" }, "--kind"},
		{"no fact", func(s *Spec) { s.FactKey = "" }, "--fact"},
		{"bad severity", func(s *Spec) { s.Severity = "spicy" }, "severity"},
		{"bad package", func(s *Spec) { s.Package = "Not-A-Package" }, "package"},
		{"k8s is fine", func(s *Spec) { s.ID = "k8s.pod.limits" }, ""},
		{"terraform is fine", func(s *Spec) { s.ID = "terraform.s3.versioning" }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := spec()
			tt.mutate(&s)
			err := s.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestRenderProducesFormattedCompilableSource(t *testing.T) {
	got, err := Render(spec())
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckFile != "rds_backup_retention.go" || got.TestFile != "rds_backup_retention_test.go" {
		t.Errorf("files = %q, %q", got.CheckFile, got.TestFile)
	}
	for name, src := range map[string][]byte{got.CheckFile: got.Check, got.TestFile: got.Test} {
		if _, err := parser.ParseFile(token.NewFileSet(), name, src, parser.AllErrors); err != nil {
			t.Errorf("%s does not parse: %v\n%s", name, err, src)
		}
		formatted, err := format.Source(src)
		if err != nil || !bytes.Equal(formatted, src) {
			t.Errorf("%s is not gofmt-clean (%v)", name, err)
		}
	}
	for _, want := range []string{
		"package awschecks",
		`ID:              "aws.rds.backup_retention"`,
		`Title:           "RDS backups kept too briefly"`,
		"contracts.SeverityHigh",
		`ResourceKinds:   []string{"rds.db_instance"}`,
		"check.Register(check.Func(rdsBackupRetentionMeta, rdsBackupRetention))",
		`"backup.retention_days"`,
		"check.FindingFor",
	} {
		if !strings.Contains(string(got.Check), want) {
			t.Errorf("check source missing %q:\n%s", want, got.Check)
		}
	}
	for _, want := range []string{"func TestRdsBackupRetention(", "contracts.NewFact(", "rdsBackupRetention(", "Evidence"} {
		if !strings.Contains(string(got.Test), want) {
			t.Errorf("test source missing %q:\n%s", want, got.Test)
		}
	}
}

func TestRenderDefaultsTitleAndPackage(t *testing.T) {
	s := spec()
	s.Title, s.Package = "", ""
	got, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got.Check), "package awschecks") || !strings.Contains(string(got.Check), `"Rds backup retention"`) {
		t.Errorf("defaults not applied:\n%s", got.Check)
	}
}

func TestRenderRejectsInvalidSpecs(t *testing.T) {
	s := spec()
	s.Kind = ""
	if _, err := Render(s); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestRunWritesFilesAndRefusesToOverwrite(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	args := []string{"-id", "aws.rds.backup_retention", "-kind", "rds.db_instance", "-fact", "backup.retention_days", "-severity", "high", "-out", dir}
	if code := Run(args, &out, &errb); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	for _, f := range []string{"rds_backup_retention.go", "rds_backup_retention_test.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
		if !strings.Contains(out.String(), filepath.Join(dir, f)) {
			t.Errorf("stdout should list %s: %q", f, out.String())
		}
	}
	if !strings.Contains(out.String(), "go test") {
		t.Errorf("stdout should say what to do next: %q", out.String())
	}

	before, _ := os.ReadFile(filepath.Join(dir, "rds_backup_retention.go"))
	errb.Reset()
	if code := Run(args, &out, &errb); code != 1 || !strings.Contains(errb.String(), "already exists") {
		t.Fatalf("second run code = %d, stderr = %q", code, errb.String())
	}
	after, _ := os.ReadFile(filepath.Join(dir, "rds_backup_retention.go"))
	if !bytes.Equal(before, after) {
		t.Error("existing file was modified")
	}
}

func TestRunDoesNotWriteAnythingWhenOneFileExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rds_backup_retention_test.go"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	args := []string{"-id", "aws.rds.backup_retention", "-kind", "k", "-fact", "f", "-out", dir}
	if code := Run(args, &out, &errb); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "rds_backup_retention.go")); err == nil {
		t.Error("the check file must not be written when the test file would be overwritten")
	}
}

func TestRunUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no flags", nil, "-id"},
		{"unknown flag", []string{"-nope"}, "flag provided but not defined"},
		{"invalid spec", []string{"-id", "aws.x.y", "-kind", "k"}, "--fact"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := Run(tt.args, &out, &errb); code != 2 || !strings.Contains(errb.String(), tt.want) {
				t.Fatalf("code = %d, stderr = %q, want 2 containing %q", code, errb.String(), tt.want)
			}
		})
	}
}

func TestRunReportsUnwritableOutputDirectory(t *testing.T) {
	var out, errb bytes.Buffer
	args := []string{"-id", "aws.rds.backup_retention", "-kind", "k", "-fact", "f", "-out", filepath.Join(t.TempDir(), "missing")}
	if code := Run(args, &out, &errb); code != 1 || errb.Len() == 0 {
		t.Fatalf("code = %d, stderr = %q", code, errb.String())
	}
}

func TestRenderReportsTemplatesThatProduceInvalidGo(t *testing.T) {
	good := checkTemplate
	broken := template.Must(template.New("broken").Parse("package x\nfunc ("))
	if _, err := renderWith(spec(), broken, good); err == nil {
		t.Error("an invalid check template must be reported")
	}
	if _, err := renderWith(spec(), good, broken); err == nil {
		t.Error("an invalid test template must be reported")
	}
}
