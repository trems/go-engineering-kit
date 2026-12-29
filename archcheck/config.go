package archcheck

import "github.com/trems/go-engineering-kit/archcheck/internal/config"

// ValidateConfig checks archcheck YAML bytes strictly (unknown keys, globs,
// severities, multiple documents) using the same parser as `gek archcheck`.
// The typed Config stays internal; callers only need pass/fail.
func ValidateConfig(data []byte) error {
	_, err := config.Parse(data)
	return err
}
