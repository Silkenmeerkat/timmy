package formats

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Silkenmeerkat/timmy/internal/render"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// sampleFacts carries tf.source for the RDS instance (with a line hint), the
// bucket (file only) and nothing for the NAT gateway.
func sampleFacts(t *testing.T) *contracts.FactIndex {
	t.Helper()
	mk := func(ref contracts.ResourceRef, v any) contracts.Fact {
		f, err := contracts.NewFact(ref, "tf.source", v, "terraform:plan", generated)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	return contracts.NewFactIndex(
		mk(tfRef("rds.db_instance", "aws_db_instance.main"), map[string]any{"file": "infra/main.tf", "line": 12, "address": "aws_db_instance.main"}),
		mk(tfRef("s3.bucket", "aws_s3_bucket.logs"), map[string]any{"file": "/work/infra/my dir/s3.tf"}),
	)
}

func renderSARIF(t *testing.T, ix *contracts.FactIndex, r render.Report) []byte {
	t.Helper()
	var buf testBuffer
	if ix != nil {
		r.Facts = ix.All()
	}
	if err := (sarifRenderer{d: testDeps()}).Render(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func validateSARIF(t *testing.T, doc []byte) {
	t.Helper()
	schemaFile, err := os.Open("testdata/sarif-schema-2.1.0.json")
	if err != nil {
		t.Fatal(err)
	}
	defer schemaFile.Close()
	schemaDoc, err := jsonschema.UnmarshalJSON(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("sarif-schema-2.1.0.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("sarif-schema-2.1.0.json")
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(string(doc)))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("SARIF 2.1.0 schema violation: %v", err)
	}
}

func TestSARIFIdentity(t *testing.T) {
	r := SARIF()
	if r.Format() != "sarif" || r.Extension() != ".sarif" {
		t.Errorf("format/ext = %s %s", r.Format(), r.Extension())
	}
}

func TestSARIFGoldenAndSchema(t *testing.T) {
	out := renderSARIF(t, sampleFacts(t), sampleReport(t, 2))
	validateSARIF(t, out)
	golden(t, "report.sarif", out)
}

func TestSARIFSchemaEmptyAndHostile(t *testing.T) {
	empty := sampleReport(t, 0)
	empty.Findings, empty.CheckErrors = nil, nil
	validateSARIF(t, renderSARIF(t, nil, empty))
	validateSARIF(t, renderSARIF(t, nil, hostileReport(t, 0)))
}

func TestSARIFSchemaRejectsBrokenDocument(t *testing.T) {
	// Guards the validator itself: a document missing "version" must fail.
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"runs":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open("testdata/sarif-schema-2.1.0.json")
	defer f.Close()
	doc, _ := jsonschema.UnmarshalJSON(f)
	c := jsonschema.NewCompiler()
	_ = c.AddResource("s.json", doc)
	sch, _ := c.Compile("s.json")
	if sch.Validate(inst) == nil {
		t.Fatal("validator accepted a document without version")
	}
}

type sarifDoc struct {
	Version string `json:"version"`
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name  string `json:"name"`
				Rules []struct {
					ID                   string                 `json:"id"`
					DefaultConfiguration struct{ Level string } `json:"defaultConfiguration"`
					Properties           map[string]any         `json:"properties"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Results []struct {
			RuleID    string `json:"ruleId"`
			RuleIndex int    `json:"ruleIndex"`
			Level     string `json:"level"`
			Locations []struct {
				Physical *struct {
					Artifact struct{ URI string }     `json:"artifactLocation"`
					Region   *struct{ StartLine int } `json:"region"`
				} `json:"physicalLocation"`
				Logical []struct{ FullyQualifiedName, Kind string } `json:"logicalLocations"`
			} `json:"locations"`
			Fingerprints map[string]string `json:"partialFingerprints"`
		} `json:"results"`
		Invocations []struct {
			Successful    bool `json:"executionSuccessful"`
			Notifications []struct {
				Level   string
				Message struct{ Text string }
			} `json:"toolExecutionNotifications"`
		} `json:"invocations"`
	} `json:"runs"`
}

func decodeSARIF(t *testing.T, b []byte) sarifDoc {
	t.Helper()
	var d sarifDoc
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Runs) != 1 {
		t.Fatalf("runs = %d", len(d.Runs))
	}
	return d
}

func TestSARIFRulesAndResults(t *testing.T) {
	d := decodeSARIF(t, renderSARIF(t, sampleFacts(t), sampleReport(t, 0)))
	if d.Version != "2.1.0" || d.Runs[0].Tool.Driver.Name != "Timmy" {
		t.Errorf("version/name = %s/%s", d.Version, d.Runs[0].Tool.Driver.Name)
	}
	rules := d.Runs[0].Tool.Driver.Rules
	var ids []string
	for _, r := range rules {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "tf.nat.single_gateway,tf.rds.backup,tf.rds.multi_az,tf.s3.versioning" {
		t.Errorf("rule ids (one per check, sorted) = %v", ids)
	}
	wantLevel := map[string]string{"tf.rds.backup": "error", "tf.rds.multi_az": "error", "tf.s3.versioning": "warning", "tf.nat.single_gateway": "note"}
	wantSec := map[string]string{"tf.rds.backup": "9.5", "tf.rds.multi_az": "8.0", "tf.s3.versioning": "5.5", "tf.nat.single_gateway": "3.0"}
	for _, r := range rules {
		if r.DefaultConfiguration.Level != wantLevel[r.ID] {
			t.Errorf("rule %s level = %s", r.ID, r.DefaultConfiguration.Level)
		}
		if r.Properties["security-severity"] != wantSec[r.ID] {
			t.Errorf("rule %s security-severity = %v", r.ID, r.Properties["security-severity"])
		}
	}
	res := d.Runs[0].Results
	if len(res) != 4 {
		t.Fatalf("results = %d", len(res))
	}
	for _, r := range res {
		if r.Level != wantLevel[r.RuleID] {
			t.Errorf("result %s level = %s", r.RuleID, r.Level)
		}
		if rules[r.RuleIndex].ID != r.RuleID {
			t.Errorf("ruleIndex %d does not point at %s", r.RuleIndex, r.RuleID)
		}
		if r.Fingerprints["timmy/findingId"] == "" {
			t.Errorf("result %s lacks fingerprint", r.RuleID)
		}
	}
}

func TestSARIFRuleLevelIsWorstFindingSeverity(t *testing.T) {
	r := sampleReport(t, 0)
	worse := mkFinding(t, "tf.rds.multi_az", tfRef("rds.db_instance", "aws_db_instance.other"), "multi_az is false")
	worse.Severity = contracts.SeverityCritical
	r.Findings = append(r.Findings, worse)
	d := decodeSARIF(t, renderSARIF(t, nil, r))
	for _, rule := range d.Runs[0].Tool.Driver.Rules {
		if rule.ID == "tf.rds.multi_az" && rule.DefaultConfiguration.Level != "error" {
			t.Errorf("level = %s", rule.DefaultConfiguration.Level)
		}
		if rule.ID == "tf.rds.multi_az" && rule.Properties["security-severity"] != "9.5" {
			t.Errorf("security-severity = %v", rule.Properties["security-severity"])
		}
	}
}

func TestSARIFLocations(t *testing.T) {
	d := decodeSARIF(t, renderSARIF(t, sampleFacts(t), sampleReport(t, 0)))
	got := map[string][]string{}
	for _, r := range d.Runs[0].Results {
		for _, l := range r.Locations {
			if l.Physical != nil {
				line := 0
				if l.Physical.Region != nil {
					line = l.Physical.Region.StartLine
				}
				got[r.RuleID] = append(got[r.RuleID], l.Physical.Artifact.URI+"|"+string(rune('0'+line)))
			}
			if len(l.Logical) != 1 || l.Logical[0].Kind != "resource" || l.Logical[0].FullyQualifiedName == "" {
				t.Errorf("%s logical location = %+v", r.RuleID, l.Logical)
			}
		}
		if len(r.Locations) != 1 {
			t.Errorf("%s has %d locations", r.RuleID, len(r.Locations))
		}
	}
	want := map[string][]string{
		"tf.rds.backup":    {"infra/main.tf|" + string(rune('0'+12))},
		"tf.rds.multi_az":  {"infra/main.tf|" + string(rune('0'+12))},
		"tf.s3.versioning": {"file:///work/infra/my%20dir/s3.tf|0"},
	}
	for k, v := range want {
		if strings.Join(got[k], ",") != strings.Join(v, ",") {
			t.Errorf("%s locations = %v, want %v", k, got[k], v)
		}
	}
	if len(got["tf.nat.single_gateway"]) != 0 {
		t.Errorf("fact-less resource must not get a physical location, got %v", got["tf.nat.single_gateway"])
	}
}

func TestSARIFIgnoresMalformedSourceFacts(t *testing.T) {
	ref := tfRef("rds.db_instance", "aws_db_instance.main")
	for name, v := range map[string]any{
		"not a map":     "main.tf",
		"no file":       map[string]any{"address": "x"},
		"empty file":    map[string]any{"file": ""},
		"file not text": map[string]any{"file": 3},
	} {
		f, err := contracts.NewFact(ref, "tf.source", v, "s", generated)
		if err != nil {
			t.Fatal(err)
		}
		d := decodeSARIF(t, renderSARIF(t, contracts.NewFactIndex(f), sampleReport(t, 0)))
		for _, r := range d.Runs[0].Results {
			for _, l := range r.Locations {
				if l.Physical != nil {
					t.Errorf("%s: physical location from malformed fact", name)
				}
			}
		}
	}
}

func TestSARIFIgnoresBadLineHints(t *testing.T) {
	ref := tfRef("rds.db_instance", "aws_db_instance.main")
	for _, line := range []any{0, -3, "7", 1.5} {
		f, err := contracts.NewFact(ref, "tf.source", map[string]any{"file": "a.tf", "line": line}, "s", generated)
		if err != nil {
			t.Fatal(err)
		}
		d := decodeSARIF(t, renderSARIF(t, contracts.NewFactIndex(f), sampleReport(t, 0)))
		for _, r := range d.Runs[0].Results {
			for _, l := range r.Locations {
				if l.Physical != nil && l.Physical.Region != nil {
					t.Errorf("line %v: region emitted", line)
				}
			}
		}
	}
}

func TestSARIFNotificationsFromCheckErrors(t *testing.T) {
	d := decodeSARIF(t, renderSARIF(t, nil, sampleReport(t, 0)))
	inv := d.Runs[0].Invocations
	if len(inv) != 1 || inv[0].Successful || len(inv[0].Notifications) != 1 ||
		inv[0].Notifications[0].Level != "error" || inv[0].Notifications[0].Message.Text != "aws.iam.x: access denied" {
		t.Errorf("invocations = %+v", inv)
	}
	clean := sampleReport(t, 0)
	clean.CheckErrors = nil
	d = decodeSARIF(t, renderSARIF(t, nil, clean))
	if inv := d.Runs[0].Invocations; len(inv) != 1 || !inv[0].Successful || len(inv[0].Notifications) != 0 {
		t.Errorf("clean invocations = %+v", inv)
	}
}

func TestSARIFWithoutCheckMetaUsesFindingTitle(t *testing.T) {
	r := (sarifRenderer{d: deps{checks: func(string) (contracts.CheckMeta, bool) { return contracts.CheckMeta{}, false }}})
	var buf testBuffer
	if err := r.Render(&buf, sampleReport(t, 0)); err != nil {
		t.Fatal(err)
	}
	validateSARIF(t, buf.Bytes())
	if !strings.Contains(buf.String(), "RDS has no backups") {
		t.Error("rule description should fall back to the finding title")
	}
}

func TestSARIFWriteError(t *testing.T) {
	if err := (sarifRenderer{d: testDeps()}).Render(failWriter{}, sampleReport(t, 0)); err == nil {
		t.Fatal("want write error")
	}
}

func TestSeverityMappings(t *testing.T) {
	tests := []struct {
		sev        contracts.Severity
		level, sec string
	}{
		{contracts.SeverityCritical, "error", "9.5"}, {contracts.SeverityHigh, "error", "8.0"},
		{contracts.SeverityMedium, "warning", "5.5"}, {contracts.SeverityLow, "note", "3.0"},
		{"weird", "note", "3.0"},
	}
	for _, tc := range tests {
		if l := sarifLevel(tc.sev); l != tc.level {
			t.Errorf("level(%s) = %s", tc.sev, l)
		}
		if s := securitySeverity(tc.sev); s != tc.sec {
			t.Errorf("security(%s) = %s", tc.sev, s)
		}
	}
}

func TestRegistered(t *testing.T) {
	for format, ext := range map[string]string{"md": ".md", "html": ".html", "json": ".json", "sarif": ".sarif"} {
		r, ok := render.Lookup(format)
		if !ok || r.Extension() != ext {
			t.Errorf("format %s not registered with extension %s", format, ext)
		}
	}
}

func TestSARIFAcceptsFirstLine(t *testing.T) {
	ref := tfRef("rds.db_instance", "aws_db_instance.main")
	f, err := contracts.NewFact(ref, "tf.source", map[string]any{"file": "a.tf", "line": 1}, "s", generated)
	if err != nil {
		t.Fatal(err)
	}
	d := decodeSARIF(t, renderSARIF(t, contracts.NewFactIndex(f), sampleReport(t, 0)))
	for _, r := range d.Runs[0].Results {
		if r.RuleID == "tf.rds.multi_az" && (r.Locations[0].Physical.Region == nil || r.Locations[0].Physical.Region.StartLine != 1) {
			t.Errorf("line 1 not emitted: %+v", r.Locations[0].Physical)
		}
	}
}

func TestRegisteredSARIFTakesLocationsFromTheReportFacts(t *testing.T) {
	r, ok := render.Lookup("sarif")
	if !ok {
		t.Fatal("sarif is not registered")
	}
	report := sampleReport(t, 0)
	report.Facts = sampleFacts(t).All()
	var buf testBuffer
	if err := r.Render(&buf, report); err != nil {
		t.Fatal(err)
	}
	physical := 0
	for _, res := range decodeSARIF(t, buf.Bytes()).Runs[0].Results {
		for _, l := range res.Locations {
			if l.Physical != nil {
				physical++
			}
		}
	}
	if physical == 0 {
		t.Fatal("the registered renderer ignored Report.Facts: no physical locations")
	}
	without := sampleReport(t, 0)
	buf = testBuffer{}
	if err := r.Render(&buf, without); err != nil {
		t.Fatal(err)
	}
	for _, res := range decodeSARIF(t, buf.Bytes()).Runs[0].Results {
		for _, l := range res.Locations {
			if l.Physical != nil {
				t.Fatalf("physical location without facts: %+v", l)
			}
		}
	}
}

func TestReportFactsAreOptionalInJSON(t *testing.T) {
	var buf testBuffer
	if err := JSON().Render(&buf, sampleReport(t, 0)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(buf.Bytes()), `"facts"`) {
		t.Error("a report without facts must not emit a facts key")
	}
}
