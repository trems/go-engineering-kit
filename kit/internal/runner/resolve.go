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

// FindArchcheckBin resolves the archcheck binary in the documented order:
// explicit flag, <kit-root>/bin/archcheck, sibling of the canonicalized gek
// executable, then PATH (the process environment). It never inspects the
// CWD, so an arbitrary repo's bin/archcheck can never silently execute.
func FindArchcheckBin(explicitBin, explicitKitRoot string) (string, string, error) {
	return FindArchcheckBinEnv(explicitBin, explicitKitRoot, os.Environ())
}

// FindArchcheckBinEnv is FindArchcheckBin with the PATH fallback resolved
// strictly against env (last-wins PATH=, empty and relative entries skipped),
// so callers that bind a custom env get a lookup consistent with it.
func FindArchcheckBinEnv(explicitBin, explicitKitRoot string, env []string) (string, string, error) {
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
	if bin := lookPathEnv(env, "archcheck"); bin != "" {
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

// lookPathEnv resolves name against env's PATH (last-wins PATH=, matching
// child-process env dedup). Empty and non-absolute entries are skipped, so
// tools are never discovered via the CWD.
func lookPathEnv(env []string, name string) string {
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if fi, err := os.Stat(candidate); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}
