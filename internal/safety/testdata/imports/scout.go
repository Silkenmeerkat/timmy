package imports

import (
	str "strings"

	"github.com/example/rds"
)

func f(s string) string {
	_ = rds.DeleteDBInstance("orders") // third-party package call: flagged
	return str.Replace(s, "a", "b", 1) // aliased stdlib: ignored
}
