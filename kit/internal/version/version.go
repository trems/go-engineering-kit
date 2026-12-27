// Package version holds gek build metadata injected at link time via
// -ldflags "-X github.com/trems/go-engineering-kit/kit/internal/version.<Var>=...".
package version

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strings"
)

// Build metadata; defaults apply to untagged (source) builds and are never
// derived from git at runtime.
var (
	Version = "0.4.0-dev" //nolint:gochecknoglobals // injected at link time via -ldflags -X
	Commit  = "unknown"   //nolint:gochecknoglobals // injected at link time via -ldflags -X
	Date    = "unknown"   //nolint:gochecknoglobals // injected at link time via -ldflags -X
)

// Supported toolchain versions this release is verified against.
const (
	SupportedGo           = "1.27.4"
	SupportedGolangciLint = "2.16.0"
)

// Supported lists the toolchain versions a kit release is verified against.
type Supported struct {
	Go           string `json:"go"`
	GolangciLint string `json:"golangci_lint"`
	Archcheck    string `json:"archcheck"`
}

// Info is the build and support matrix of a gek binary.
type Info struct {
	Version   string    `json:"version"`
	Commit    string    `json:"commit"`
	Date      string    `json:"date"`
	GoVersion string    `json:"go_version"`
	OS        string    `json:"os"`
	Arch      string    `json:"arch"`
	Supported Supported `json:"supported"`
}

// Current reports the build metadata of the running binary.
func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		Date:      Date,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Supported: Supported{
			Go:           SupportedGo,
			GolangciLint: SupportedGolangciLint,
			// -ldflags -X cannot inject consts, so the pinned archcheck
			// version rides on the injectable kit Version itself.
			Archcheck: Version,
		},
	}
}

// Render formats the info; format is "text" (the default) or "json".
func Render(format string) (string, error) {
	info := Current()
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
		return fmt.Sprintf("gek %s (commit %s, built %s, %s, %s/%s)\n"+
			"supported: go %s, golangci-lint %s, archcheck %s\n",
			info.Version, info.Commit, info.Date, info.GoVersion, info.OS, info.Arch,
			info.Supported.Go, info.Supported.GolangciLint, info.Supported.Archcheck), nil
	case "json":
		b, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return "", fmt.Errorf("render version json: %w", err)
		}
		return string(b) + "\n", nil
	default:
		return "", fmt.Errorf("unknown format %q (want text or json)", format)
	}
}

const versionUsage = "Usage: gek version [-format=text|json]\n\nFlags:\n  -format string\n        text | json (default \"text\")\n"

// Run prints version info for args (-format=text|json) and returns the
// process exit code: 0 on success or help, 2 on usage or format errors.
func Run(args []string, stdout, stderr io.Writer) int {
	format := "text"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "-help" || arg == "--h" || arg == "--help":
			fmt.Fprint(stderr, versionUsage)
			return 0
		case arg == "-format" || arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "gek version: -format requires a value (text|json)")
				return 2
			}
			i++
			format = args[i]
		case strings.HasPrefix(arg, "-format="):
			format = strings.TrimPrefix(arg, "-format=")
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		default:
			fmt.Fprintf(stderr, "gek version: unknown argument %q (usage: gek version [-format=text|json])\n", arg)
			return 2
		}
	}
	out, err := Render(format)
	if err != nil {
		fmt.Fprintf(stderr, "gek version: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, out)
	return 0
}
