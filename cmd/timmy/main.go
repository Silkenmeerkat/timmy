// Command timmy is the Timmy CLI. All behaviour lives in internal/cli; main
// only wires the process (signals, args, exit code).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Silkenmeerkat/timmy/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
