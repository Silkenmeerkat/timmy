package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/internal/experiments"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// wantChecks is the pack's contract: id → severity, serious flag, hint.
var wantChecks = map[string]struct {
	sev     contracts.Severity
	serious bool
	hint    string
}{
	"aws.rds.backup_retention":       {contracts.SeverityHigh, false, ""},
	"aws.rds.pitr_disabled":          {contracts.SeverityCritical, true, ""},
	"aws.rds.single_az":              {contracts.SeverityHigh, false, "ec2.az_outage_sim"},
	"aws.rds.no_deletion_protection": {contracts.SeverityHigh, false, ""},
	"aws.rds.no_read_replica":        {contracts.SeverityMedium, false, "rds.failover"},
	"aws.rds.restore_untested":       {contracts.SeverityMedium, false, ""},
	"aws.s3.versioning_off":          {contracts.SeverityHigh, false, ""},
	"aws.s3.public":                  {contracts.SeverityCritical, true, ""},
	"aws.s3.no_lifecycle":            {contracts.SeverityLow, false, ""},
	"aws.asg.min_one":                {contracts.SeverityHigh, false, "ec2.terminate_one"},
	"aws.asg.single_az":              {contracts.SeverityHigh, false, "ec2.az_outage_sim"},
	"aws.asg.ec2_health_only":        {contracts.SeverityMedium, false, "ec2.terminate_one"},
	"aws.ebs.no_backup":              {contracts.SeverityMedium, false, ""},
	"aws.elasticache.no_failover":    {contracts.SeverityMedium, false, "elasticache.failover"},
	"aws.vpc.single_nat":             {contracts.SeverityMedium, false, "network.blackhole_az"},
	"aws.acm.expiring":               {contracts.SeverityHigh, false, ""},
	"aws.route53.no_health_check":    {contracts.SeverityMedium, false, ""},
	"aws.cloudwatch.no_alarm":        {contracts.SeverityHigh, false, ""},
	"aws.iam.root_keys":              {contracts.SeverityCritical, true, ""},
	"aws.iam.root_no_mfa":            {contracts.SeverityCritical, true, ""},
}

// personaTags is the tag vocabulary the persona has lines for.
var personaTags = []string{"backup", "availability", "observability", "security", "data", "network", "certificates", "scaling", "capacity", "config", "kubernetes", "iam"}

func TestPackRegistersExactlyTheTwentyChecks(t *testing.T) {
	seen := 0
	for _, c := range check.All() {
		m := c.Meta()
		want, ok := wantChecks[m.ID]
		if !ok {
			t.Errorf("unexpected check %s", m.ID)
			continue
		}
		seen++
		if m.DefaultSeverity != want.sev || m.Serious != want.serious || m.Provider != "aws" {
			t.Errorf("%s meta = %+v", m.ID, m)
		}
		if len(m.Tags) == 0 {
			t.Errorf("%s has no tags", m.ID)
		}
		for _, tag := range m.Tags {
			if !contains(personaTags, tag) {
				t.Errorf("%s: tag %q is not in the persona vocabulary", m.ID, tag)
			}
		}
		if !strings.HasPrefix(m.ID, "aws.") || m.Docs == "" || m.Title == "" {
			t.Errorf("%s: incomplete meta %+v", m.ID, m)
		}
	}
	if seen != len(wantChecks) {
		t.Errorf("registered %d of %d checks", seen, len(wantChecks))
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Every experiment hint must be a catalog action that supports the kind of
// resource the check reports on, otherwise `timmy draft` could not use it.
func TestHintsAreCatalogActionsForTheCheckKinds(t *testing.T) {
	cat := experiments.Default()
	for id, want := range wantChecks {
		if want.hint == "" {
			continue
		}
		a, ok := cat.Get(want.hint)
		if !ok {
			t.Errorf("%s: hint %q is not in the catalog", id, want.hint)
			continue
		}
		for _, kind := range lookup(t, id).Meta().ResourceKinds {
			if !contains(a.ResourceKinds, kind) && !knownHintGaps[id+" "+kind] {
				t.Errorf("%s: catalog action %s does not support kind %s (supports %v)", id, a.ID, kind, a.ResourceKinds)
			}
		}
	}
}

func TestRunWrapsFindingErrors(t *testing.T) {
	meta := contracts.CheckMeta{ID: "aws.x.y", Title: "t", Provider: "aws", ResourceKinds: []string{"x.y"}, DefaultSeverity: contracts.SeverityLow, Docs: "d"}
	r := ref("x.y", "arn:x")
	ix := contracts.NewFactIndex(fact(t, r, "k", true))
	fn := runEach(meta, "", func(*contracts.FactIndex, contracts.ResourceRef) (hit, bool) {
		return hit{detail: "d", blast: "b", remediation: "r"}, true // no evidence
	})
	if _, err := fn(ix); err == nil {
		t.Fatal("a hit without evidence must surface the FindingFor error")
	}
}

func TestRunEachSkipsOtherKindsAndNonHits(t *testing.T) {
	meta := contracts.CheckMeta{ID: "aws.x.y", Title: "t", Provider: "aws", ResourceKinds: []string{"x.y"}, DefaultSeverity: contracts.SeverityLow, Docs: "d"}
	a, b := ref("x.y", "arn:a"), ref("other.kind", "arn:b")
	ix := contracts.NewFactIndex(fact(t, a, "k", true), fact(t, b, "k", true))
	var seen []string
	fn := runEach(meta, "", func(_ *contracts.FactIndex, r contracts.ResourceRef) (hit, bool) {
		seen = append(seen, r.ID)
		return hit{}, false
	})
	got, err := fn(ix)
	if err != nil || len(got) != 0 || len(seen) != 1 || seen[0] != "arn:a" {
		t.Fatalf("got %v %v seen %v", got, err, seen)
	}
}

func TestShortName(t *testing.T) {
	for in, want := range map[string]string{
		"arn:aws:rds:us-east-1:1:db:prod-db": "prod-db",
		"arn:aws:s3:::bucket":                "bucket",
		"arn:aws:autoscaling:r:1:autoScalingGroup:uuid:autoScalingGroupName/web": "web",
		"plain": "plain",
		"":      "",
	} {
		if got := shortName(in); got != want {
			t.Errorf("shortName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseTime(t *testing.T) {
	for _, c := range []struct {
		in string
		ok bool
	}{{"2026-03-01T10:00:00Z", true}, {"2026-03-01", true}, {"yesterday", false}, {"", false}} {
		if _, ok := parseTime(c.in); ok != c.ok {
			t.Errorf("parseTime(%q) ok = %v", c.in, ok)
		}
	}
}

func TestAccessorsRejectWrongTypesAndNull(t *testing.T) {
	r := ref("k.k", "arn:k")
	ix := contracts.NewFactIndex(
		fact(t, r, "s", "text"), fact(t, r, "n", 3), fact(t, r, "b", true), fact(t, r, "l", []string{"a"}), fact(t, r, "nil", nil),
		fact(t, r, "frac", 1.5), fact(t, r, "mixed", []any{"a", 1}),
	)
	if _, _, ok := boolOf(ix, r, "s"); ok {
		t.Error("string is not a bool")
	}
	if _, _, ok := boolOf(ix, r, "missing"); ok {
		t.Error("missing is not ok")
	}
	if _, v, ok := boolOf(ix, r, "b"); !ok || !v {
		t.Error("bool read")
	}
	if _, _, ok := intOf(ix, r, "s"); ok {
		t.Error("string is not an int")
	}
	if _, _, ok := intOf(ix, r, "frac"); ok {
		t.Error("1.5 is not an int")
	}
	if _, _, ok := intOf(ix, r, "nil"); ok {
		t.Error("null is not an int")
	}
	if _, v, ok := intOf(ix, r, "n"); !ok || v != 3 {
		t.Error("int read")
	}
	if _, _, ok := strOf(ix, r, "n"); ok {
		t.Error("number is not a string")
	}
	if _, v, ok := strOf(ix, r, "s"); !ok || v != "text" {
		t.Error("string read")
	}
	if _, _, ok := listOf(ix, r, "mixed"); ok {
		t.Error("mixed list is not a string list")
	}
	if _, v, ok := listOf(ix, r, "l"); !ok || len(v) != 1 {
		t.Error("list read")
	}
}

// knownHintGaps are (check, kind) pairs whose mandated hint the catalog cannot
// serve: ec2.az_outage_sim stops EC2 instances, which says nothing about an RDS
// instance. The plan fixes the hint; a follow-up asks for a better action.
var knownHintGaps = map[string]bool{
	"aws.rds.single_az rds.db_instance": true,
	"aws.rds.single_az rds.db_cluster":  true,
}
