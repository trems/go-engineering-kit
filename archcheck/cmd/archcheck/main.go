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
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/trems/go-engineering-kit/archcheck/analyzers"
	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// Build metadata injected via -ldflags "-X main.<var>=...".
var (
	version = "0.4.0-dev"
	commit  = "unknown" //nolint:gochecknoglobals // injected at link time via -ldflags -X
	date    = "unknown" //nolint:gochecknoglobals // injected at link time via -ldflags -X
)

func main() {
	if isVersionRequest(os.Args[1:]) {
		printVersion(os.Stdout)
		os.Exit(0)
	}
	configPath, args, err := extractConfigFlag(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "archcheck: %v\n", err)
		os.Exit(1)
	}
	minSeverity, args, err := extractMinSeverityFlag(args)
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
	var sev config.Severity
	if minSeverity != "" {
		sev, err = config.ParseMinSeverity(minSeverity)
	} else {
		sev, err = config.LoadMinSeverity()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "archcheck: %v\n", err)
		os.Exit(1)
	}
	if err := os.Setenv(config.EnvMinSeverity, string(sev)); err != nil {
		fmt.Fprintf(os.Stderr, "archcheck: set %s: %v\n", config.EnvMinSeverity, err)
		os.Exit(1)
	}
	os.Args = append([]string{os.Args[0]}, args...)
	multichecker.Main(analyzers.All...)
}

// isVersionRequest matches ONLY a standalone single -version/--version
// argument. Scanning all args would let "archcheck -config missing.yaml
// --version ./..." bypass fail-closed config validation, so mixed usage must
// fall through to the normal (failing) path. No flag is registered or parsed
// here, so the multichecker/unitchecker flag parser stays untouched
// (go vet -vettool passes its own arguments and never a bare -version).
func isVersionRequest(args []string) bool {
	return len(args) == 1 && (args[0] == "-version" || args[0] == "--version")
}

func printVersion(w io.Writer) {
	fmt.Fprintf(w, "archcheck %s (commit %s, built %s, %s)\n", version, commit, date, runtime.Version())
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

// extractMinSeverityFlag removes -min-severity/--min-severity from args.
func extractMinSeverityFlag(args []string) (string, []string, error) {
	var value string
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-min-severity" || arg == "--min-severity":
			if i+1 >= len(args) {
				return "", nil, errors.New("-min-severity requires a value (blocking|advisory|audit)")
			}
			i++
			value = args[i]
		case strings.HasPrefix(arg, "-min-severity="):
			value = strings.TrimPrefix(arg, "-min-severity=")
		case strings.HasPrefix(arg, "--min-severity="):
			value = strings.TrimPrefix(arg, "--min-severity=")
		default:
			rest = append(rest, arg)
		}
	}
	if value == "" && len(rest) != len(args) {
		return "", nil, errors.New("-min-severity requires a non-empty value (blocking|advisory|audit)")
	}
	return value, rest, nil
}
