// Command newcheck scaffolds a Timmy check and a failing test for it. Run it
// from the repository root, for example:
//
//	go run ./skills/authoring-timmy-checks/scripts/newcheck \
//	  -id aws.rds.backup_retention -kind rds.db_instance \
//	  -fact backup.retention_days -severity high -out internal/checks/aws
//
// It is a developer tool: Timmy never runs it and no model runs it.
package main

import (
	"os"

	"github.com/Silkenmeerkat/timmy/internal/skills/newcheck"
)

func main() { os.Exit(newcheck.Run(os.Args[1:], os.Stdout, os.Stderr)) }
