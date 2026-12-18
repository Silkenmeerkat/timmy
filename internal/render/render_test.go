package render

import (
	"io"
	"slices"
	"testing"
)

type fake struct{}

func (fake) Format() string                 { return "test-fmt" }
func (fake) Extension() string              { return ".txt" }
func (fake) Render(io.Writer, Report) error { return nil }

func TestRegistry(t *testing.T) {
	Register(fake{})
	r, ok := Lookup("test-fmt")
	if !ok || r.Extension() != ".txt" {
		t.Fatal("lookup failed")
	}
	if _, ok := Lookup("pdf"); ok {
		t.Fatal("unknown format must not be found")
	}
	if !slices.Contains(Formats(), "test-fmt") {
		t.Fatalf("Formats() = %v", Formats())
	}
}
