package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestSeverity(t *testing.T) {
	order := []Severity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}
	for i, s := range order {
		if !s.Valid() {
			t.Errorf("%s should be valid", s)
		}
		if s.Rank() != i+1 {
			t.Errorf("%s rank = %d want %d", s, s.Rank(), i+1)
		}
	}
	if Severity("urgent").Valid() || Severity("urgent").Rank() != 0 {
		t.Error("unknown severity should be invalid with rank 0")
	}
}

func TestParseSeverity(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Severity
	}{{"high", SeverityHigh}, {"CRITICAL", SeverityCritical}, {" Low ", SeverityLow}} {
		got, err := ParseSeverity(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseSeverity(%q) = %q, %v", tc.in, got, err)
		}
	}
	_, err := ParseSeverity("severe")
	wantField(t, err, "severity", "value")
	if !strings.Contains(err.Error(), "low, medium, high, critical") {
		t.Errorf("error should list allowed values: %v", err)
	}
}

func meta() CheckMeta {
	return CheckMeta{
		ID:              "aws.rds.backup_retention",
		Title:           "RDS backup retention under 7 days",
		Provider:        "aws",
		ResourceKinds:   []string{"rds.db_instance"},
		DefaultSeverity: SeverityHigh,
		Tags:            []string{"backup"},
		Docs:            "Backups shorter than a week leave little room to notice corruption.",
	}
}

func TestCheckMetaValidate(t *testing.T) {
	if err := meta().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mut   func(*CheckMeta)
		field string
	}{
		"id":       {func(m *CheckMeta) { m.ID = "" }, "id"},
		"title":    {func(m *CheckMeta) { m.Title = "" }, "title"},
		"provider": {func(m *CheckMeta) { m.Provider = "" }, "provider"},
		"kinds":    {func(m *CheckMeta) { m.ResourceKinds = nil }, "resource_kinds"},
		"severity": {func(m *CheckMeta) { m.DefaultSeverity = "x" }, "default_severity"},
		"docs":     {func(m *CheckMeta) { m.Docs = "" }, "docs"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			m := meta()
			tc.mut(&m)
			wantField(t, m.Validate(), "check_meta", tc.field)
		})
	}
}

func input() FindingInput {
	return FindingInput{
		Detail:         "Backup retention is 3 days.",
		Evidence:       []string{"abc123"},
		BlastRadius:    "Corruption older than 3 days is unrecoverable for orders.",
		Remediation:    "Set backup_retention_period = 7.",
		ExperimentHint: "",
	}
}

func TestFindingID(t *testing.T) {
	r := ResourceRef{Provider: ProviderAWS, Account: "111", Kind: "rds.db_instance", ID: "arn:x"}
	sum := sha256.Sum256([]byte("aws.rds.backup_retention\x00aws\x00111\x00rds.db_instance\x00arn:x"))
	if got := FindingID("aws.rds.backup_retention", r); got != hex.EncodeToString(sum[:])[:16] {
		t.Fatalf("got %s", got)
	}
}

func TestNewFindingDefaultsFromMeta(t *testing.T) {
	f, err := NewFinding(meta(), rdsRef(), input())
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != FindingID(meta().ID, rdsRef()) {
		t.Error("id not derived from check+resource")
	}
	if f.CheckID != meta().ID || f.Severity != SeverityHigh || f.Title != meta().Title {
		t.Errorf("defaults not applied: %+v", f)
	}
	if f.Detail != input().Detail || f.BlastRadius != input().BlastRadius || f.Remediation != input().Remediation {
		t.Errorf("input not copied: %+v", f)
	}
}

func TestNewFindingOverrides(t *testing.T) {
	in := input()
	in.Severity = SeverityCritical
	in.Title = "Custom"
	in.ExperimentHint = "rds.failover"
	f, err := NewFinding(meta(), rdsRef(), in)
	if err != nil {
		t.Fatal(err)
	}
	if f.Severity != SeverityCritical || f.Title != "Custom" || f.ExperimentHint != "rds.failover" {
		t.Errorf("overrides ignored: %+v", f)
	}
}

func TestNewFindingCopiesEvidence(t *testing.T) {
	in := input()
	f, _ := NewFinding(meta(), rdsRef(), in)
	in.Evidence[0] = "mutated"
	if f.Evidence[0] != "abc123" {
		t.Fatal("finding must not alias caller's evidence slice")
	}
}

func TestNewFindingRejects(t *testing.T) {
	badMeta := meta()
	badMeta.Docs = ""
	_, err := NewFinding(badMeta, rdsRef(), input())
	wantField(t, err, "check_meta", "docs")

	in := input()
	in.Evidence = nil
	_, err = NewFinding(meta(), rdsRef(), in)
	wantField(t, err, "finding", "evidence")
}

func validFinding(t *testing.T) Finding {
	t.Helper()
	f, err := NewFinding(meta(), rdsRef(), input())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFindingValidate(t *testing.T) {
	cases := map[string]struct {
		mut   func(*Finding)
		typ   string
		field string
	}{
		"id mismatch":          {func(f *Finding) { f.ID = "deadbeefdeadbeef" }, "finding", "id"},
		"check id":             {func(f *Finding) { f.CheckID = "" }, "finding", "check_id"},
		"resource":             {func(f *Finding) { f.Resource.Kind = "" }, "resource_ref", "kind"},
		"severity":             {func(f *Finding) { f.Severity = "meh" }, "finding", "severity"},
		"title":                {func(f *Finding) { f.Title = "" }, "finding", "title"},
		"detail":               {func(f *Finding) { f.Detail = "" }, "finding", "detail"},
		"no evidence":          {func(f *Finding) { f.Evidence = []string{} }, "finding", "evidence"},
		"blank evidence":       {func(f *Finding) { f.Evidence = []string{"ok", ""} }, "finding", "evidence"},
		"blank first evidence": {func(f *Finding) { f.Evidence = []string{""} }, "finding", "evidence"},
		"blast radius":         {func(f *Finding) { f.BlastRadius = "" }, "finding", "blast_radius"},
		"remediation":          {func(f *Finding) { f.Remediation = "  " }, "finding", "remediation"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := validFinding(t)
			tc.mut(&f)
			wantField(t, f.Validate(), tc.typ, tc.field)
		})
	}
}

func TestFindingJSONOmitsEmptyHint(t *testing.T) {
	b, _ := json.Marshal(validFinding(t))
	if strings.Contains(string(b), "experiment_hint") {
		t.Fatalf("empty hint should be omitted: %s", b)
	}
	for _, k := range []string{`"check_id"`, `"blast_radius"`, `"evidence"`, `"remediation"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("missing %s in %s", k, b)
		}
	}
}
