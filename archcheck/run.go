// Package archcheck runs the go-engineering-kit architecture analyzers over
// Go packages via the `gek archcheck` subcommand.
//
// Usage:
//
//	gek archcheck [-config <path>] [-min-severity <blocking|advisory|audit>] [go/analysis flags] ./...
//
// Config resolution order: -config flag, per-analyzer -<name>.config flag,
// ARCHCHECK_CONFIG environment variable, then auto-discovery of archcheck.yaml
// or .archcheck.yaml walking upward from the package directory and stopping at
// go.mod. If no config is found the tool fails closed with exit code 1.
package archcheck

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/trems/go-engineering-kit/archcheck/analyzers"
	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

const usageText = `Usage: gek archcheck [-config <path>] [-min-severity <blocking|advisory|audit>] [go/analysis flags] <packages>...

Flags:
  -config string
        path to archcheck.yaml (fallback: ARCHCHECK_CONFIG, then upward auto-discovery to go.mod)
  -min-severity string
        minimum severity to report: blocking | advisory | audit (default "audit")
  -json
        emit JSON diagnostics (exits 0 even with findings; non-zero on config/load error)
  -version
        print archcheck version banner and exit 0 (standalone single argument only)

Exit codes:
  0  clean (or -json output)
  1  config, validation, or package load error (fail closed)
  2  flag parse error
  3  findings reported (text mode)
`

// Run executes the archcheck subcommand with args (without the subcommand
// name). Standalone -version/-h requests and config validation errors return
// directly; valid analysis runs invoke multichecker.Main, which exits the
// process with 0, 1, 2, or 3.
func Run(args []string, versionBanner string, stdout, stderr io.Writer) int {
	if isVersionRequest(args) {
		fmt.Fprintln(stdout, versionBanner)
		return 0
	}
	if isHelpRequest(args) {
		fmt.Fprint(stderr, usageText)
		return 0
	}
	configPath, args, err := extractConfigFlag(args)
	if err != nil {
		fmt.Fprintf(stderr, "archcheck: %v\n", err)
		return 1
	}
	minSeverity, args, err := extractMinSeverityFlag(args)
	if err != nil {
		fmt.Fprintf(stderr, "archcheck: %v\n", err)
		return 1
	}
	if configPath != "" {
		// Validate early so a bad/missing explicit config fails before package
		// loading, then pass it to every analyzer invocation in this process.
		if _, err := config.LoadFile(configPath); err != nil {
			fmt.Fprintf(stderr, "archcheck: %v\n", err)
			return 1
		}
		if err := os.Setenv(config.EnvVar, configPath); err != nil {
			fmt.Fprintf(stderr, "archcheck: set %s: %v\n", config.EnvVar, err)
			return 1
		}
	}
	var sev config.Severity
	if minSeverity != "" {
		sev, err = config.ParseMinSeverity(minSeverity)
	} else {
		sev, err = config.LoadMinSeverity()
	}
	if err != nil {
		fmt.Fprintf(stderr, "archcheck: %v\n", err)
		return 1
	}
	if err := os.Setenv(config.EnvMinSeverity, string(sev)); err != nil {
		fmt.Fprintf(stderr, "archcheck: set %s: %v\n", config.EnvMinSeverity, err)
		return 1
	}
	os.Args = append([]string{"gek archcheck"}, args...)
	multichecker.Main(analyzers.All...)
	return 0
}

// isVersionRequest matches ONLY a standalone single -version/--version
// argument. Scanning all args would let "gek archcheck -config missing.yaml
// --version ./..." bypass fail-closed config validation, so mixed usage must
// fall through to the normal (failing) path.
func isVersionRequest(args []string) bool {
	return len(args) == 1 && (args[0] == "-version" || args[0] == "--version")
}

// isHelpRequest matches ONLY a standalone single -h/--help/-help/--h argument
// so mixed usage with a broken -config still fails closed.
func isHelpRequest(args []string) bool {
	if len(args) != 1 {
		return false
	}
	switch args[0] {
	case "-h", "--help", "-help", "--h":
		return true
	default:
		return false
	}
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
