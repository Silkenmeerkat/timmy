// Package render turns a Report into output formats. The Report shape is
// orchestrator-owned; WP-I implements the renderers.
package render

import (
	"io"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/registry"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Report is everything one scan produced, ready to render.
type Report struct {
	ScanID      string                      `json:"scan_id"`
	GeneratedAt time.Time                   `json:"generated_at"`
	Level       contracts.Level             `json:"level"`
	Attitude    int                         `json:"attitude"`
	FactCount   int                         `json:"fact_count"`
	Findings    []contracts.Finding         `json:"findings"`
	Stories     []contracts.Story           `json:"stories"`
	Drafts      []contracts.ExperimentDraft `json:"drafts"`
	Grudges     []Grudge                    `json:"grudges"`
	CheckErrors []string                    `json:"check_errors,omitempty"`
	// Facts back the findings; renderers that point at sources (SARIF) read them.
	Facts []contracts.Fact `json:"facts,omitempty"`
}

// Grudge is a Finding seen in two or more scans.
type Grudge struct {
	Finding   contracts.Finding `json:"finding"`
	TimesSeen int               `json:"times_seen"`
	FirstSeen time.Time         `json:"first_seen"`
}

// Renderer writes a Report in one format.
type Renderer interface {
	Format() string    // "md", "html", "json", "sarif"
	Extension() string // ".md", ".html", ".json", ".sarif"
	Render(w io.Writer, r Report) error
}

var renderers = registry.New[Renderer]()

// Register adds r under its format. It panics on duplicates.
func Register(r Renderer) { renderers.Register(r.Format(), r) }

// Lookup returns the renderer for format.
func Lookup(format string) (Renderer, bool) { return renderers.Get(format) }

// Formats returns registered formats, sorted.
func Formats() []string { return renderers.Names() }
