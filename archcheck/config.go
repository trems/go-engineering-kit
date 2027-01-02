package archcheck

import "github.com/trems/go-engineering-kit/archcheck/internal/config"

// ValidateConfig checks archcheck YAML bytes strictly (unknown keys, globs,
// severities, multiple documents) using the same parser as `gek archcheck`.
// The typed Config stays internal; callers only need pass/fail.
func ValidateConfig(data []byte) error {
	_, err := config.Parse(data)
	return err
}

// ContractBoundary is one declared [ARCH004] domain boundary, read-only view.
type ContractBoundary struct {
	Name         string
	From         []string
	DenyImports  []string
	AllowImports []string
	// Severity is the effective configured tier (omitted defaults to
	// blocking; "off" means configured off and never enforced). Rule-specific
	// overrides are resolved by the caller.
	Severity    string
	IgnoreTests bool
	Reason      string
}

// ContractPackageLayout is a read-only view of the opt-in package_layout
// allowlist block. Present is true whenever the block appears in the YAML
// (including an explicit null/disabled block) so callers can distinguish
// "not configured" from "configured off".
type ContractPackageLayout struct {
	Present         bool
	Enabled         bool
	Severity        string
	IgnoreTests     bool
	AllowedPackages []string
	Reason          string
}

// Contract is a read-only view of one archcheck.yaml architecture contract.
type Contract struct {
	ArchitectureSummary string
	ProtectedPackages   []string
	Boundaries          []ContractBoundary
	// ExcludeGenerated, ExcludeTests, and ExcludePaths mirror the config's
	// file-exclusion rules so callers can classify a source file with the
	// same skip semantics as the analyzers.
	ExcludeGenerated bool
	ExcludeTests     bool
	ExcludePaths     []string
	// PackageLayout is nil when no package_layout block is present.
	PackageLayout *ContractPackageLayout
}

// LoadContract reads and validates one archcheck.yaml and returns a deep
// copy of its architecture contract. The internal config cache is never
// exposed: mutating the returned slices cannot corrupt later reads.
func LoadContract(path string) (Contract, error) {
	cfg, err := config.LoadFile(path)
	if err != nil {
		return Contract{}, err
	}
	return contractFromConfig(cfg), nil
}

// ParseContract validates archcheck YAML bytes strictly (same parser as
// `gek archcheck` and LoadContract) and returns a deep copy of the
// architecture contract. Callers can never reach the internal config cache.
func ParseContract(data []byte) (Contract, error) {
	cfg, err := config.Parse(data)
	if err != nil {
		return Contract{}, err
	}
	return contractFromConfig(cfg), nil
}

// MatchPattern reports whether target matches one archcheck glob pattern
// ("**" spans whole segments, "*" / "?" / "[...]" stay within one segment,
// literal patterns match themselves and segment-aligned descendants).
func MatchPattern(pattern, target string) bool {
	return config.Match(pattern, target)
}

// MatchFilePatterns reports whether filename, its base name, or pkgPath
// matches any slash-separated glob pattern (the exclude_paths semantics).
func MatchFilePatterns(patterns []string, filename, pkgPath string) bool {
	return config.MatchesFilePatterns(patterns, filename, pkgPath)
}

// contractFromConfig copies the internal config's architecture contract into
// a detached Contract view (fresh slices, internal types never escape).
func contractFromConfig(cfg *config.Config) Contract {
	c := Contract{
		ArchitectureSummary: cfg.ArchitectureSummary,
		Boundaries:          make([]ContractBoundary, 0, len(cfg.Boundaries)),
		ExcludeGenerated:    cfg.ExcludeGenerated,
		ExcludeTests:        cfg.ExcludeTests,
	}
	if len(cfg.ProtectedPackages) > 0 {
		c.ProtectedPackages = append([]string{}, cfg.ProtectedPackages...)
	}
	if len(cfg.ExcludePaths) > 0 {
		c.ExcludePaths = append([]string{}, cfg.ExcludePaths...)
	}
	if cfg.PackageLayout != nil {
		pl := &ContractPackageLayout{
			Present:     true,
			Enabled:     cfg.PackageLayout.Enabled,
			Severity:    string(cfg.PackageLayout.EffectiveSeverity()),
			IgnoreTests: cfg.PackageLayout.IgnoreTests,
			Reason:      cfg.PackageLayout.Reason,
		}
		if len(cfg.PackageLayout.AllowedPackages) > 0 {
			pl.AllowedPackages = append([]string{}, cfg.PackageLayout.AllowedPackages...)
		}
		c.PackageLayout = pl
	}
	for _, b := range cfg.Boundaries {
		bd := ContractBoundary{
			Name:        b.Name,
			Severity:    string(b.EffectiveSeverity()),
			IgnoreTests: b.IgnoreTests,
			Reason:      b.Reason,
		}
		if len(b.From) > 0 {
			bd.From = append([]string{}, b.From...)
		}
		if len(b.DenyImports) > 0 {
			bd.DenyImports = append([]string{}, b.DenyImports...)
		}
		if len(b.AllowImports) > 0 {
			bd.AllowImports = append([]string{}, b.AllowImports...)
		}
		c.Boundaries = append(c.Boundaries, bd)
	}
	return c
}
