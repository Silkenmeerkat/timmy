package aws

import (
	"fmt"
	"strings"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// hit is what a rule found on one resource: the Facts it relied on and the
// deterministic prose of the Finding.
type hit struct {
	evidence    []string
	detail      string
	blast       string
	remediation string
	// terraform, when set, replaces everything after the first paragraph of
	// remediation for a resource read from Terraform, where the id is an
	// address (aws_db_instance.main) and not the name the AWS snippet uses.
	terraform string
}

// fromTerraform reports whether res came from the Terraform scout.
func fromTerraform(res contracts.ResourceRef) bool {
	return res.Provider == contracts.ProviderTerraform
}

// atAddress opens an in-place Terraform edit of res: the attribute lines to
// set follow a "# in <address>" comment, with no invented identifier.
func atAddress(res contracts.ResourceRef, attrs ...string) string {
	return "# in " + res.ID + "\n" + strings.Join(attrs, "\n")
}

// remediationFor is the remediation shown for res: the AWS snippet, or, for a
// Terraform resource, its first paragraph followed by the Terraform text.
func remediationFor(res contracts.ResourceRef, h hit) string {
	if !fromTerraform(res) || h.terraform == "" {
		return h.remediation
	}
	intro, _, _ := strings.Cut(h.remediation, "\n\n")
	return intro + "\n\n" + h.terraform
}

// evalFunc judges one resource. ok is false when the resource complies or the
// Facts it needs are missing or of the wrong type (unknown is never a finding).
type evalFunc func(ix *contracts.FactIndex, res contracts.ResourceRef) (h hit, ok bool)

// runEach adapts eval into a check body: it visits every resource of the
// meta's kinds in order and builds a validated Finding per hit.
func runEach(meta contracts.CheckMeta, hint string, eval evalFunc) func(*contracts.FactIndex) ([]contracts.Finding, error) {
	return func(ix *contracts.FactIndex) ([]contracts.Finding, error) {
		var out []contracts.Finding
		for _, kind := range meta.ResourceKinds {
			for _, res := range ix.ByKind(kind) {
				h, ok := eval(ix, res)
				if !ok {
					continue
				}
				f, err := check.FindingFor(meta, res, h.evidence, h.detail, h.blast, remediationFor(res, h), hint)
				if err != nil {
					return nil, err
				}
				out = append(out, f)
			}
		}
		return out, nil
	}
}

// register adds the check described by meta, judged by eval, to the registry.
func register(meta contracts.CheckMeta, hint string, eval evalFunc) {
	check.Register(check.Func(meta, runEach(meta, hint, eval)))
}

func rdsKinds() []string { return []string{"rds.db_instance", "rds.db_cluster"} }

// Typed Fact accessors. Each returns the Fact (for its id and CollectedAt) and
// ok=false when the Fact is absent, null or not of the wanted type.

func boolOf(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (contracts.Fact, bool, bool) {
	f, ok := ix.Value(res, key)
	if !ok {
		return f, false, false
	}
	v, ok := f.Bool()
	return f, v, ok
}

func intOf(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (contracts.Fact, int64, bool) {
	f, ok := ix.Value(res, key)
	if !ok {
		return f, 0, false
	}
	v, ok := f.Int()
	return f, v, ok
}

func strOf(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (contracts.Fact, string, bool) {
	f, ok := ix.Value(res, key)
	if !ok {
		return f, "", false
	}
	v, ok := f.Str()
	return f, v, ok
}

func listOf(ix *contracts.FactIndex, res contracts.ResourceRef, key string) (contracts.Fact, []string, bool) {
	f, ok := ix.Value(res, key)
	if !ok {
		return f, nil, false
	}
	v, ok := f.Strings()
	return f, v, ok
}

// shortName is the human name of a resource: whatever follows the last ':' or
// '/' of its id.
func shortName(id string) string {
	return id[strings.LastIndexAny(id, ":/")+1:]
}

// parseTime reads the timestamp formats scouts and operators use: RFC 3339 or
// a plain date.
func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

const day = 24 * time.Hour

// bucketRef is how a snippet names a bucket: the quoted bucket name for an AWS
// resource, or a reference to the Terraform resource by its address.
func bucketRef(res contracts.ResourceRef) string {
	if fromTerraform(res) {
		return res.ID + ".id"
	}
	return fmt.Sprintf("%q", shortName(res.ID))
}
