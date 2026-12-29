package analyzers_test

import (
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck/analyzers"
)

func TestDomainBoundaryArchitectureSummary(t *testing.T) {
	t.Run("appends summary when set", func(t *testing.T) {
		results := runWithConfig(t, analyzers.DomainBoundary, "arch_summary.yaml",
			"example.com/fixture/features/archsummary/domain",
		)
		sawDiag := false
		for _, res := range results {
			for _, d := range res.Diagnostics {
				sawDiag = true
				want := "[Architecture: transport -> service -> domain; adapters live in internal/storage]"
				if !strings.Contains(d.Message, want) {
					t.Errorf("diagnostic missing %q: %s", want, d.Message)
				}
			}
		}
		if !sawDiag {
			t.Fatal("expected at least one [ARCH004] diagnostic")
		}
	})

	t.Run("normalizes multiline summary to single line", func(t *testing.T) {
		results := runWithConfig(t, analyzers.DomainBoundary, "arch_summary_multiline.yaml",
			"example.com/fixture/features/archsummary/domain",
		)
		sawDiag := false
		for _, res := range results {
			for _, d := range res.Diagnostics {
				sawDiag = true
				if strings.Contains(d.Message, "\n") {
					t.Errorf("diagnostic must stay single-line: %q", d.Message)
				}
				want := "[Architecture: handlers call service; service calls domain]"
				if !strings.Contains(d.Message, want) {
					t.Errorf("diagnostic missing normalized %q: %s", want, d.Message)
				}
			}
		}
		if !sawDiag {
			t.Fatal("expected at least one [ARCH004] diagnostic")
		}
	})

	t.Run("omits suffix when unset or blank", func(t *testing.T) {
		results := runWithConfig(t, analyzers.DomainBoundary, "arch_summary_empty.yaml",
			"example.com/fixture/features/archsummary/domain",
		)
		sawDiag := false
		for _, res := range results {
			for _, d := range res.Diagnostics {
				sawDiag = true
				if strings.Contains(d.Message, "[Architecture:") {
					t.Errorf("empty architecture_summary must not append suffix: %s", d.Message)
				}
			}
		}
		if !sawDiag {
			t.Fatal("expected at least one [ARCH004] diagnostic")
		}
	})
}
