// Command discover builds a deterministic offline package inventory and
// validates a selector SHORTLIST response against it.
//
// Exit codes: 0 success, 2 invalid flags, read/parse failure or invalid selection.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "local Go module directory")
	selectionPath := fs.String("selection", "", "response file with final SHORTLIST line")
	includeGenerated := fs.Bool("include-generated", false, "include generated Go files")
	returnFields := fs.Bool("return-fields", false, "include experimental returns fields")
	var excludes []string
	fs.Func("exclude", "module-relative file or dir glob to exclude (repeatable)", func(value string) error {
		excludes = append(excludes, value)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "discover: unexpected positional arguments")
		return 2
	}
	if strings.TrimSpace(*dir) == "" {
		fmt.Fprintln(stderr, "discover: --dir is required")
		return 2
	}
	opts := inventoryOptions{
		IncludeGenerated: *includeGenerated,
		Excludes:         excludes,
		ReturnFields:     *returnFields,
	}
	inv, err := collectInventory(*dir, opts)
	if err != nil {
		fmt.Fprintf(stderr, "discover: %v\n", err)
		return 2
	}
	if *selectionPath == "" {
		if _, err := io.WriteString(stdout, inv.outline()); err != nil {
			fmt.Fprintf(stderr, "discover: write outline: %v\n", err)
			return 2
		}
		return 0
	}
	response, err := os.ReadFile(*selectionPath)
	if err != nil {
		fmt.Fprintf(stderr, "discover: read selection %q: %v\n", displayPath(*selectionPath), cleanErr(err))
		return 2
	}
	paths, err := inv.validateSelection(string(response))
	if err != nil {
		fmt.Fprintf(stderr, "discover: invalid selection: %v\n", err)
		return 2
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(reviewTasks(paths)); err != nil {
		fmt.Fprintf(stderr, "discover: write review tasks: %v\n", err)
		return 2
	}
	return 0
}
