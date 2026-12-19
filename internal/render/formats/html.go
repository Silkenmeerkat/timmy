package formats

import (
	_ "embed"
	"html/template"
	"io"

	"github.com/Silkenmeerkat/timmy/internal/render"
)

//go:embed report.html.tmpl
var htmlTemplateSource string

// htmlTemplate is parsed once. html/template escapes every interpolation for
// its context; "clean" additionally strips control characters.
var htmlTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"clean": cleanText,
	"label": severityLabel,
}).Parse(htmlTemplateSource))

type htmlRenderer struct{ d deps }

// HTML returns the self-contained HTML report-card renderer: one document,
// inline CSS, no scripts, links or external assets.
func HTML() render.Renderer { return htmlRenderer{defaultDeps()} }

func (htmlRenderer) Format() string    { return "html" }
func (htmlRenderer) Extension() string { return ".html" }

func (h htmlRenderer) Render(w io.Writer, r render.Report) error {
	return htmlTemplate.Execute(w, buildCard(r, h.d))
}
