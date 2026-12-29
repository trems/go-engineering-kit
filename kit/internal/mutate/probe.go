package mutate

import (
	"context"

	"github.com/trems/go-engineering-kit/kit/internal/runner"
)

// ProbeResult is the outcome of probing for a Gremlins binary.
type ProbeResult struct {
	Path      string
	Found     bool
	Version   string
	Supported bool
}

// ProbeGremlins locates the Gremlins binary (explicit path or env PATH only)
// and checks it against the pin with the same strict banner/build-info
// cross-check as `gek mutate`, running --version once, without failing:
// doctor reports it as an optional tool and never lets it affect the exit
// code.
func ProbeGremlins(ctx context.Context, env []string, explicitPath string, exec runner.Executor) ProbeResult {
	bin := explicitPath
	if bin == "" {
		bin = lookPathEnv(env, "gremlins")
	}
	if bin == "" {
		return ProbeResult{}
	}
	if exec == nil {
		exec = runner.OSExecutor{}
	}
	res := exec.Run(ctx, "", env, bin, "--version")
	if res.Err != nil || res.ExitCode != 0 {
		return ProbeResult{Path: bin, Found: true}
	}
	banner := firstLine(string(res.Stdout))
	ver, ok := bannerVersion(banner)
	if !ok {
		return ProbeResult{Path: bin, Found: true}
	}
	// A pinned `go install ...@v0.10.2` reports `dev` from --version; the
	// authoritative version is the one in the build metadata.
	if biVer, biFound, biRead := buildinfoGremlinsVersion(bin); biRead && biFound {
		ver = biVer
	}
	return ProbeResult{
		Path:      bin,
		Found:     true,
		Version:   ver,
		Supported: verifyGremlinsBanner(bin, banner) == nil,
	}
}
