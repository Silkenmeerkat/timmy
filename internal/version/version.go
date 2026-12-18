// Package version holds the product name and build stamp. Rename the project
// by changing these constants (and go.mod).
package version

import "fmt"

// Product identity.
const (
	Name   = "timmy"
	Module = "github.com/Silkenmeerkat/timmy"
)

// Build stamp, set with -ldflags "-X .../internal/version.Version=v0.1.0 -X .../internal/version.Commit=<sha>".
var (
	Version = "dev"
	Commit  = "none"
)

// String is the human-readable version line.
func String() string { return fmt.Sprintf("%s %s (%s)", Name, Version, Commit) }
