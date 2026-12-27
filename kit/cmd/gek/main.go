// Command gek is the unified quality-gate CLI of go-engineering-kit.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/trems/go-engineering-kit/kit/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := cli.RunContext(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if ctx.Err() != nil {
		code = 2
	}
	os.Exit(code)
}
