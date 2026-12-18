package check

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

type fake struct{ meta contracts.CheckMeta }

func (f fake) Meta() contracts.CheckMeta                                   { return f.meta }
func (fake) Run(*contracts.FactIndex) ([]contracts.Finding, error) { return nil, nil }

func meta(id string) contracts.CheckMeta {
	return contracts.CheckMeta{ID: id, Title: "t", Provider: "aws", ResourceKinds: []string{"k"}, DefaultSeverity: contracts.SeverityLow, Docs: "d"}
}

func TestRegisterLookupAll(t *testing.T) {
	Register(fake{meta("test.z")})
	Register(fake{meta("test.a")})
	if c, ok := Lookup("test.a"); !ok || c.Meta().ID != "test.a" {
		t.Fatal("lookup failed")
	}
	if _, ok := Lookup("test.missing"); ok {
		t.Fatal("unknown check must not be found")
	}
	var ids []string
	for _, c := range All() {
		if strings.HasPrefix(c.Meta().ID, "test.") {
			ids = append(ids, c.Meta().ID)
		}
	}
	if len(ids) != 2 || ids[0] != "test.a" || ids[1] != "test.z" {
		t.Fatalf("All() must be sorted by id, got %v", ids)
	}
}

func TestRegisterRejectsInvalidMeta(t *testing.T) {
	bad := meta("test.bad")
	bad.Docs = ""
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), "docs") || !strings.Contains(r.(string), "test.bad") {
			t.Fatalf("panic = %v, want message naming the check and field", r)
		}
	}()
	Register(fake{bad})
}
