package newcheck

import "text/template"

var checkTemplate = template.Must(template.New("check").Parse(`// Package {{.Package}} holds Timmy checks.
package {{.Package}}

import (
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var {{.Camel}}Meta = contracts.CheckMeta{
	ID: {{printf "%q" .ID}},
	Title: {{printf "%q" .Title}},
	Provider: {{printf "%q" .Provider}},
	ResourceKinds: []string{ {{printf "%q" .Kind}} },
	DefaultSeverity: contracts.{{.SeverityName}},
	Docs: "TODO: explain why this matters and how to fix it.",
}

func init() { check.Register(check.Func({{.Camel}}Meta, {{.Camel}})) }

// {{.Camel}} reports resources of kind {{.Kind}} that violate the rule.
func {{.Camel}}(facts *contracts.FactIndex) ([]contracts.Finding, error) {
	var findings []contracts.Finding
	for _, res := range facts.ByKind({{printf "%q" .Kind}}) {
		fact, ok := facts.Value(res.ID, {{printf "%q" .FactKey}})
		if !ok {
			continue // no evidence, no finding
		}
		_ = fact // TODO: read the value with fact.Bool, fact.Int or fact.Str and decide.
		// When the resource violates the rule, append:
		//   f, err := check.FindingFor({{.Camel}}Meta, res, []string{fact.ID}, "detail", "blast radius", "remediation", "")
	}
	return findings, nil
}
`))

var testTemplate = template.Must(template.New("test").Parse(`package {{.Package}}

import (
	"testing"
	"time"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

func {{.Camel}}Facts(t *testing.T, value any) (*contracts.FactIndex, contracts.ResourceRef) {
	t.Helper()
	res := contracts.ResourceRef{Provider: contracts.{{.ProviderConst}}, Kind: {{printf "%q" .Kind}}, ID: "example-1"}
	fact, err := contracts.NewFact(res, {{printf "%q" .FactKey}}, value, "test", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	return contracts.NewFactIndex(fact), res
}

func Test{{.Pascal}}(t *testing.T) {
	tests := []struct {
		name         string
		value        any // TODO: real values for {{.FactKey}}
		wantFindings int
	}{
		{name: "violating resource is reported", value: nil, wantFindings: 1},
		{name: "compliant resource passes", value: nil, wantFindings: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts, res := {{.Camel}}Facts(t, tt.value)
			got, err := {{.Camel}}(facts)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tt.wantFindings {
				t.Fatalf("findings = %d, want %d", len(got), tt.wantFindings)
			}
			for _, f := range got {
				if len(f.Evidence) != 1 || f.Evidence[0] != contracts.FactID(res.ID, {{printf "%q" .FactKey}}) {
					t.Errorf("Evidence = %v, want the fact it read", f.Evidence)
				}
			}
		})
	}
}
`))
