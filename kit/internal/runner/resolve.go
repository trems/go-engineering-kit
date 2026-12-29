package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

// isValidProfile reports whether profile is one of the canonical names.
func isValidProfile(profile string) bool {
	switch profile {
	case "minimal", "standard", "strict":
		return true
	default:
		return false
	}
}

// ArchcheckInvocation describes how gek executes archcheck.
// By default gek invokes its built-in `gek archcheck` subcommand via the
// canonicalized running executable; an explicit --archcheck-bin overrides it.
type ArchcheckInvocation struct {
	Bin    string
	Prefix []string
	Source string // "built-in" or "flag"
}

// ResolveArchcheck resolves how gek invokes archcheck: an explicit
// --archcheck-bin (failing closed if missing or non-executable) or the
// built-in `gek archcheck` subcommand via os.Executable(). It never inspects
// the CWD or PATH, so an arbitrary repo's bin/archcheck can never silently
// execute.
func ResolveArchcheck(explicitBin string) (ArchcheckInvocation, error) {
	if explicitBin != "" {
		if err := checkExecutable(explicitBin); err != nil {
			return ArchcheckInvocation{}, fmt.Errorf("--archcheck-bin: %w", err)
		}
		return ArchcheckInvocation{Bin: explicitBin, Source: "flag"}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return ArchcheckInvocation{}, fmt.Errorf("resolve gek executable for built-in archcheck: %w", err)
	}
	return ArchcheckInvocation{
		Bin:    diff.EvalSymlinks(exe),
		Prefix: []string{"archcheck"},
		Source: "built-in",
	}, nil
}

func checkExecutable(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("not a regular file: " + path)
	}
	if fi.Mode()&0o111 == 0 {
		return errors.New("not executable: " + path)
	}
	return nil
}

// ResolveEffectiveGolangciConfig resolves the effective golangci-lint config
// for one module: explicit flag, nearest local config (walking up to
// scopeRoot), <kit-root>/profiles/<profile>/.golangci.yml, then the profile
// embedded in the gek binary. It never inspects the CWD, so an arbitrary
// repo's profiles/ tree can never shadow the embedded assets.
func ResolveEffectiveGolangciConfig(modAbsDir, scopeRoot, profile, explicitConfig, explicitKitRoot string) (string, string, error) {
	if !isValidProfile(profile) {
		return "", "", fmt.Errorf("unknown profile %q (want minimal, standard or strict)", profile)
	}
	if explicitConfig != "" {
		return explicitConfig, "flag", nil
	}
	if cfg := modules.ResolveGolangciConfig(modAbsDir, scopeRoot); cfg != "" {
		return cfg, "local", nil
	}
	if explicitKitRoot != "" {
		candidate := filepath.Join(explicitKitRoot, "profiles", profile, ".golangci.yml")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate, "kit-root", nil
		}
	}
	return embeddedConfigPath(profile), "embedded", nil
}

// ResolveTagsSource resolves build tags and reports where they came from
// (flag, KIT_GO_TAGS, GOFLAGS or none). The source is only reported when the
// extraction actually yielded tags, so e.g. GOFLAGS="-ldflags=-tags=x" or
// KIT_GO_TAGS=" , " resolve to (nil, "none").
func ResolveTagsSource(flagValue string, env []string) ([]string, string) {
	if strings.TrimSpace(flagValue) != "" {
		if tags := ParseTags(flagValue); len(tags) > 0 {
			return tags, "flag"
		}
		return nil, "none"
	}
	if strings.TrimSpace(envValue(env, "KIT_GO_TAGS")) != "" {
		if tags := ParseTags(envValue(env, "KIT_GO_TAGS")); len(tags) > 0 {
			return tags, "KIT_GO_TAGS"
		}
		return nil, "none"
	}
	if tags := ParseTags(extractGOFLAGSTags(envValue(env, "GOFLAGS"))); len(tags) > 0 {
		return tags, "GOFLAGS"
	}
	return nil, "none"
}
