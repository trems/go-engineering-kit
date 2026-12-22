package analyzers_test

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"go-engineering-kit/archcheck/analyzers"
)

// runWithConfig sets the analyzer's -config flag for one analysistest run and
// restores it afterwards. Tests that use it must not run in parallel because
// the flag lives on the package-level analyzer.
func runWithConfig(t *testing.T, a *analysis.Analyzer, cfgName string, patterns ...string) []*analysistest.Result {
	t.Helper()
	f := a.Flags.Lookup("config")
	if f == nil {
		t.Fatal("analyzer has no -config flag")
	}
	previous := f.Value.String()
	cfgPath, err := filepath.Abs(filepath.Join(analysistest.TestData(), "configs", cfgName))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Flags.Set("config", cfgPath); err != nil {
		t.Fatalf("set -config: %v", err)
	}
	t.Cleanup(func() { _ = a.Flags.Set("config", previous) })
	return analysistest.Run(t, analysistest.TestData(), a, patterns...)
}

func requireExternalTestPackageAnalyzed(t *testing.T, results []*analysistest.Result) {
	t.Helper()
	for _, r := range results {
		if r.Action != nil && r.Action.Package != nil &&
			strings.HasSuffix(r.Action.Package.Name, "_test") {
			return
		}
	}
	t.Fatal("external _test package was not analyzed; fixture does not exercise external tests")
}

func TestCtorBypass(t *testing.T) {
	t.Run("base config", func(t *testing.T) {
		results := runWithConfig(t, analyzers.CtorBypass, "base.yaml",
			"example.com/fixture/ctorbypass_service",
			"example.com/fixture/ct/nonstandard/pkg/core",
			"example.com/fixture/ct/nonstandard/adapters/pg",
			"example.com/fixture/domain/taggedct",
			"example.com/fixture/domain/genskipped",
			"example.com/fixture/excluded/domain",
			"example.com/fixture/exttest",
		)
		requireExternalTestPackageAnalyzed(t, results)
	})
	t.Run("allow in external tests", func(t *testing.T) {
		results := runWithConfig(t, analyzers.CtorBypass, "allow_ext_tests.yaml",
			"example.com/fixture/allowext",
		)
		requireExternalTestPackageAnalyzed(t, results)
	})
	t.Run("include generated files", func(t *testing.T) {
		runWithConfig(t, analyzers.CtorBypass, "include_generated.yaml",
			"example.com/fixture/domain/genct",
		)
	})
	t.Run("custom constructor prefixes", func(t *testing.T) {
		runWithConfig(t, analyzers.CtorBypass, "prefixes.yaml",
			"example.com/fixture/prefixesservice",
		)
	})
}

func TestCrossConv(t *testing.T) {
	t.Run("base config", func(t *testing.T) {
		runWithConfig(t, analyzers.CrossConv, "base.yaml",
			"example.com/fixture/crossconv_service",
			"example.com/fixture/domain/conversions/domain",
			"example.com/fixture/cc/nonstandard/pkg/core",
			"example.com/fixture/cc/nonstandard/adapters/pg",
			"example.com/fixture/domain/taggedcc",
			"example.com/fixture/domain/genskipped",
			"example.com/fixture/excluded/domain",
		)
	})
	t.Run("allow to basic", func(t *testing.T) {
		runWithConfig(t, analyzers.CrossConv, "allow_basic.yaml",
			"example.com/fixture/allowbasicservice",
		)
	})
	t.Run("include generated files", func(t *testing.T) {
		runWithConfig(t, analyzers.CrossConv, "include_generated.yaml",
			"example.com/fixture/domain/gencc",
		)
	})
}

func TestDomainFields(t *testing.T) {
	t.Run("base config", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainFields, "base.yaml",
			"example.com/fixture/domain",
			"example.com/fixture/df/nonstandard/pkg/core",
			"example.com/fixture/domain/taggeddf",
			"example.com/fixture/domain/genskipped",
			"example.com/fixture/excluded/domain",
		)
	})
	t.Run("bare dto marker allowed when reason not required", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainFields, "dto_no_reason.yaml",
			"example.com/fixture/domain/dtooptional",
		)
	})
	t.Run("include generated files", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainFields, "include_generated.yaml",
			"example.com/fixture/domain/gendf",
		)
	})
}

func TestDomainBoundary(t *testing.T) {
	t.Run("base config", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainBoundary, "base.yaml",
			"example.com/fixture/layered/internal/domain",
			"example.com/fixture/layered/internal/domain/sub",
			"example.com/fixture/db/nonstandard/pkg/core",
			"example.com/fixture/db/nonstandard/adapters/pg",
			"example.com/fixture/domain/taggeddb",
			"example.com/fixture/domain/genskipped",
			"example.com/fixture/excluded/domain",
		)
	})
	t.Run("include generated files", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainBoundary, "include_generated.yaml",
			"example.com/fixture/domain/gendb",
		)
	})
}
