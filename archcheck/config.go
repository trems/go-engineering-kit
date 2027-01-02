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
	// blocking); rule-specific overrides are resolved by the caller.
	Severity    string
	IgnoreTests bool
	Reason      string
}

// Contract is a read-only view of one archcheck.yaml architecture contract.
type Contract struct {
	ArchitectureSummary string
	ProtectedPackages   []string
	Boundaries          []ContractBoundary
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

// contractFromConfig copies the internal config's architecture contract into
// a detached Contract view (fresh slices, internal types never escape).
func contractFromConfig(cfg *config.Config) Contract {
	c := Contract{
		ArchitectureSummary: cfg.ArchitectureSummary,
		Boundaries:          make([]ContractBoundary, 0, len(cfg.Boundaries)),
	}
	if len(cfg.ProtectedPackages) > 0 {
		c.ProtectedPackages = append([]string{}, cfg.ProtectedPackages...)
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
