package scan

import (
	"io/fs"
	"net/http"

	"github.com/Silkenmeerkat/timmy/internal/skills"
	"github.com/Silkenmeerkat/timmy/pkg/check"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// Env holds the collaborators a scan reaches out to, so tests can substitute
// them. The zero value of every field means the production default.
type Env struct {
	// Getenv reads environment variables (API keys come only from here).
	Getenv func(string) string
	// Fixtures are the recorded model answers of the fake LLM (TIMMY_FAKE_LLM=1).
	Fixtures fs.FS
	// HTTPClient is used for model calls; nil means the SDK default.
	HTTPClient *http.Client
	// Scouts looks up a scout by name; nil means scout.Lookup.
	Scouts func(name string) (scout.Factory, bool)
	// ScoutNames lists the registered scouts; nil means scout.Names.
	ScoutNames func() []string
	// Checks lists the checks to run; nil means check.All.
	Checks func() []check.Check
	// Skills serves the Agent Skills; nil means the embedded ones plus skills.paths.
	Skills skills.Loader
}
