// Command archcheck runs the architecture analyzers in archcheck/analyzers
// over Go packages.
//
// Usage:
//
//	archcheck [-config <path>] [go/analysis flags] ./...
//	go vet -vettool=$(which archcheck) ./...
//
// Config resolution order: -config flag, per-analyzer -<name>.config flag,
// ARCHCHECK_CONFIG environment variable, then auto-discovery of archcheck.yaml
// or .archcheck.yaml walking upward from the package directory and stopping at
// go.mod. If no config is found the tool fails with exit code 1.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/tools/go/analysis/multichecker"

	"go-engineering-kit/archcheck/analyzers"
	"go-engineering-kit/archcheck/internal/config"
)

func main() {
	configPath, args, err := extractConfigFlag(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "archcheck: %v\n", err)
		os.Exit(1)
	}
	if configPath != "" {
		// Validate early so a bad/missing explicit config fails before package
		// loading, then pass it to every analyzer invocation in this process.
		if _, err := config.LoadFile(configPath); err != nil {
			fmt.Fprintf(os.Stderr, "archcheck: %v\n", err)
			os.Exit(1)
		}
		if err := os.Setenv(config.EnvVar, configPath); err != nil {
			fmt.Fprintf(os.Stderr, "archcheck: set %s: %v\n", config.EnvVar, err)
			os.Exit(1)
		}
	}
	os.Args = append([]string{os.Args[0]}, args...)
	multichecker.Main(analyzers.All...)
}

// extractConfigFlag removes -config/--config from args and returns its value.
// It only intercepts the top-level -config flag so analyzer-specific flags such
// as -ctorbypass.config are left for the analysis flag parser.
func extractConfigFlag(args []string) (string, []string, error) {
	var path string
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			if i+1 >= len(args) {
				return "", nil, errors.New("-config requires a path argument")
			}
			i++
			path = args[i]
		case strings.HasPrefix(arg, "-config="):
			path = strings.TrimPrefix(arg, "-config=")
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimPrefix(arg, "--config=")
		default:
			rest = append(rest, arg)
		}
	}
	if path == "" && len(rest) != len(args) {
		return "", nil, errors.New("-config requires a non-empty path argument")
	}
	return path, rest, nil
}
