package formats

import (
	"encoding/json"
	"io"

	"github.com/Silkenmeerkat/timmy/internal/render"
)

type jsonRenderer struct{}

// JSON returns the renderer that writes the Report as indented JSON, exactly
// as render.Report marshals (HTML characters are not escaped).
func JSON() render.Renderer { return jsonRenderer{} }

func (jsonRenderer) Format() string    { return "json" }
func (jsonRenderer) Extension() string { return ".json" }

func (jsonRenderer) Render(w io.Writer, r render.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
