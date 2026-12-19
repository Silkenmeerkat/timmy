package formats

import "github.com/Silkenmeerkat/timmy/internal/render"

func init() {
	render.Register(HTML())
	render.Register(JSON())
	render.Register(Markdown())
	render.Register(SARIF(nil))
}
