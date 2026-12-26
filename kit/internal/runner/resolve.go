package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go-engineering-kit/kit/internal/diff"
	"go-engineering-kit/kit/internal/modules"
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

// FindArchcheckBin resolves the archcheck binary in the documented order:
// explicit flag, <kit-root>/bin/archcheck, sibling of the canonicalized gek
// executable, then PATH. It never inspects the CWD, so an arbitrary repo's
// bin/archcheck can never silently execute.
func FindArchcheckBin(explicitBin, explicitKitRoot string) (string, string, error) {
	if explicitBin != "" {
		if err := checkExecutable(explicitBin); err != nil {
			return "", "", fmt.Errorf("--archcheck-bin: %w", err)
		}
		return explicitBin, "flag", nil
	}
	if explicitKitRoot != "" {
		candidate := filepath.Join(explicitKitRoot, "bin", "archcheck")
		if checkExecutable(candidate) == nil {
			return candidate, "kit-root", nil
		}
	}
	// A sibling archcheck next to the trusted gek binary wins over PATH; a
	// symlinked gek invocation resolves to its real directory first.
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(diff.EvalSymlinks(exe)), "archcheck")
		if checkExecutable(candidate) == nil {
			return candidate, "sibling", nil
		}
	}
	if bin, err := exec.LookPath("archcheck"); err == nil {
		return bin, "path", nil
	}
	return "", "", errors.New("archcheck binary not found; run 'make build-archcheck' in the kit checkout or pass --archcheck-bin")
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
// (flag, KIT_GO_TAGS, GOFLAGS or none).
func ResolveTagsSource(flagValue string, env []string) ([]string, string) {
	switch {
	case strings.TrimSpace(flagValue) != "":
		return ResolveTags(flagValue, env), "flag"
	case strings.TrimSpace(envValue(env, "KIT_GO_TAGS")) != "":
		return ResolveTags(flagValue, env), "KIT_GO_TAGS"
	case strings.Contains(envValue(env, "GOFLAGS"), "-tags"):
		return ResolveTags(flagValue, env), "GOFLAGS"
	default:
		return nil, "none"
	}
}
