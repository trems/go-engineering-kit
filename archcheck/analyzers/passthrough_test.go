package analyzers_test

import (
	"testing"

	"github.com/trems/go-engineering-kit/archcheck/analyzers"
)

func TestPassThrough(t *testing.T) {
	t.Run("omitted config is off", func(t *testing.T) {
		runWithConfig(t, analyzers.PassThrough, "base.yaml",
			"example.com/fixture/pt_off",
		)
	})
	t.Run("enabled defaults to audit severity", func(t *testing.T) {
		runWithConfig(t, analyzers.PassThrough, "passthrough_audit.yaml",
			"example.com/fixture/pt_pos",
			"example.com/fixture/pt_neg",
		)
	})
	t.Run("explicit blocking severity", func(t *testing.T) {
		runWithConfig(t, analyzers.PassThrough, "passthrough_blocking.yaml",
			"example.com/fixture/pt_block",
		)
	})
	t.Run("allow_in_paths ignore_funcs ignore_tests", func(t *testing.T) {
		runWithConfig(t, analyzers.PassThrough, "passthrough_scoped.yaml",
			"example.com/fixture/pt_scoped/allowed",
			"example.com/fixture/pt_scoped/kept",
		)
	})
}
