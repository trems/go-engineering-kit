// Command cli counts lines, words and bytes of its input files (or stdin).
// It is a deliberately small, clean utility: a flag parser, one app core,
// no invented "architecture".
package main

import (
	"fmt"
	"os"

	"example.com/fixtures/small-cli/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "cli:", err)
		os.Exit(1)
	}
}
