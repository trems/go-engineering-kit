// Command kit-engine is the Go core of go-engineering-kit's quality gate.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"go-engineering-kit/kit/internal/cli"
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
