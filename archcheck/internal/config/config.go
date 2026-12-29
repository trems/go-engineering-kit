// Package config loads and validates archcheck.yaml configuration files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// EnvVar names the environment variable that selects a config file. It is
// lower priority than an explicit -config flag and higher priority than
// auto-discovery.
const EnvVar = "ARCHCHECK_CONFIG"

// EnvMinSeverity names the environment variable that sets the minimum
// severity reported by analyzers. Default is audit (report all non-off rules).
const EnvMinSeverity = "ARCHCHECK_MIN_SEVERITY"

// Severity is the independent reporting tier of a rule or boundary.
type Severity string

// Severity levels.
const (
	SeverityBlocking Severity = "blocking"
	SeverityAdvisory Severity = "advisory"
	SeverityAudit    Severity = "audit"
	SeverityOff      Severity = "off"
)

// Config is the strict schema for archcheck.yaml.
type Config struct {
	Version           int                `yaml:"version"`
	ExcludeGenerated  bool               `yaml:"exclude_generated"`
	ExcludeTests      bool               `yaml:"exclude_tests"`
	ExcludePaths      []string           `yaml:"exclude_paths"`
	ProtectedPackages []string           `yaml:"protected_packages"`
	CtorBypass        CtorBypassConfig   `yaml:"ctorbypass"`
	CrossConv         CrossConvConfig    `yaml:"crossconv"`
	DomainFields      DomainFieldsConfig `yaml:"domainfields"`
	PassThrough       PassThroughConfig  `yaml:"passthrough"`
	Boundaries        []Boundary         `yaml:"boundaries"`
	// ArchitectureSummary is an optional one-line description of the intended
	// architecture, appended to [ARCH004] diagnostics for agent context.
	ArchitectureSummary string `yaml:"architecture_summary"`
}

// CtorBypassConfig configures the [ARCH001] ctorbypass analyzer.
type CtorBypassConfig struct {
	Enabled              bool     `yaml:"enabled"`
	Severity             Severity `yaml:"severity"`
	IgnoreTests          bool     `yaml:"ignore_tests"`
	ConstructorPrefixes  []string `yaml:"constructor_prefixes"`
	AllowInExternalTests bool     `yaml:"allow_in_external_tests"`
	AllowInPaths         []string `yaml:"allow_in_paths"`
	AllowInFuncs         []string `yaml:"allow_in_funcs"`
	IgnoreTypes          []string `yaml:"ignore_types"`
}

// CrossConvConfig configures the [ARCH002] crossconv analyzer.
type CrossConvConfig struct {
	Enabled             bool     `yaml:"enabled"`
	Severity            Severity `yaml:"severity"`
	IgnoreTests         bool     `yaml:"ignore_tests"`
	AllowToBasic        bool     `yaml:"allow_to_basic"`
	AllowTargetPackages []string `yaml:"allow_target_packages"`
	IgnoreTypes         []string `yaml:"ignore_types"`
}

// DomainFieldsConfig configures the [ARCH003] domainfields analyzer.
type DomainFieldsConfig struct {
	Enabled          bool     `yaml:"enabled"`
	Severity         Severity `yaml:"severity"`
	IgnoreTests      bool     `yaml:"ignore_tests"`
	DTOMarker        string   `yaml:"dto_marker"`
	RequireDTOReason bool     `yaml:"require_dto_reason"`
	IgnoreTypes      []string `yaml:"ignore_types"`
}

// PassThroughConfig configures the [ARCH005] passthrough analyzer.
type PassThroughConfig struct {
	Enabled      bool     `yaml:"enabled"`
	Severity     Severity `yaml:"severity"`
	IgnoreTests  bool     `yaml:"ignore_tests"`
	AllowInPaths []string `yaml:"allow_in_paths"`
	IgnoreFuncs  []string `yaml:"ignore_funcs"`
}

// Boundary is one [ARCH004] domainboundary import rule.
type Boundary struct {
	Name         string   `yaml:"name"`
	From         []string `yaml:"from"`
	DenyImports  []string `yaml:"deny_imports"`
	AllowImports []string `yaml:"allow_imports"`
	Severity     Severity `yaml:"severity"`
	IgnoreTests  bool     `yaml:"ignore_tests"`
	Reason       string   `yaml:"reason"`
}

// EffectiveSeverity returns the ctorbypass reporting tier. Omitted severity
// defaults to blocking when enabled and off when disabled.
func (c CtorBypassConfig) EffectiveSeverity() Severity {
	return effectiveSeverity(c.Enabled, c.Severity)
}

// EffectiveSeverity returns the crossconv reporting tier.
func (c CrossConvConfig) EffectiveSeverity() Severity {
	return effectiveSeverity(c.Enabled, c.Severity)
}

// EffectiveSeverity returns the domainfields reporting tier.
func (c DomainFieldsConfig) EffectiveSeverity() Severity {
	return effectiveSeverity(c.Enabled, c.Severity)
}

// EffectiveSeverity returns the passthrough reporting tier. Omitted severity
// defaults to audit when enabled and off when disabled.
func (c PassThroughConfig) EffectiveSeverity() Severity {
	return effectiveSeverityDefault(c.Enabled, c.Severity, SeverityAudit)
}

// EffectiveSeverity returns the boundary reporting tier (default blocking).
func (b Boundary) EffectiveSeverity() Severity {
	return effectiveSeverity(true, b.Severity)
}

func effectiveSeverity(enabled bool, raw Severity) Severity {
	return effectiveSeverityDefault(enabled, raw, SeverityBlocking)
}

func effectiveSeverityDefault(enabled bool, raw, defaultSev Severity) Severity {
	if !enabled {
		return SeverityOff
	}
	sev := normalizeSeverity(raw)
	if sev == "" {
		return defaultSev
	}
	return sev
}

func normalizeSeverity(raw Severity) Severity {
	return Severity(strings.TrimSpace(string(raw)))
}

// ParseMinSeverity parses a minimum severity value. Empty means audit.
func ParseMinSeverity(raw string) (Severity, error) {
	sev := normalizeSeverity(Severity(raw))
	if sev == "" {
		return SeverityAudit, nil
	}
	switch sev {
	case SeverityBlocking, SeverityAdvisory, SeverityAudit:
		return sev, nil
	case SeverityOff:
		return "", fmt.Errorf("invalid min severity %q: expected blocking, advisory, or audit", raw)
	default:
		return "", fmt.Errorf("invalid min severity %q: expected blocking, advisory, or audit", raw)
	}
}

// LoadMinSeverity reads ARCHCHECK_MIN_SEVERITY, defaulting to audit.
func LoadMinSeverity() (Severity, error) {
	sev, err := ParseMinSeverity(os.Getenv(EnvMinSeverity))
	if err != nil {
		return "", fmt.Errorf("%s: %w", EnvMinSeverity, err)
	}
	return sev, nil
}

func severityRank(sev Severity) int {
	switch sev {
	case SeverityBlocking:
		return 0
	case SeverityAdvisory:
		return 1
	case SeverityAudit:
		return 2
	case SeverityOff:
		return -1
	default:
		return -1
	}
}

// ReportAt reports whether sev should be emitted when minSev is the configured
// minimum reporting severity. Off and unknown values never report.
func (s Severity) ReportAt(minSev Severity) bool {
	rank := severityRank(s)
	if rank < 0 {
		return false
	}
	minRank := severityRank(minSev)
	if normalizeSeverity(minSev) == "" {
		minRank = severityRank(SeverityAudit)
	}
	if minRank < 0 {
		return false
	}
	return rank <= minRank
}

// Default returns the configuration used as a base for YAML decoding, so
// omitted sections keep safe defaults instead of zero values.
func Default() *Config {
	return &Config{
		Version:          1,
		ExcludeGenerated: true,
		CtorBypass: CtorBypassConfig{
			Enabled:             true,
			ConstructorPrefixes: []string{"New", "Parse"},
		},
		CrossConv: CrossConvConfig{Enabled: true},
		DomainFields: DomainFieldsConfig{
			Enabled:          true,
			DTOMarker:        "archcheck:dto",
			RequireDTOReason: true,
		},
	}
}

// Load resolves a configuration path in the documented order:
// explicit flag path -> ARCHCHECK_CONFIG -> auto-discovery from startDir
// walking upward and stopping at the directory containing go.mod.
//
// It never falls back to an empty configuration: if nothing is found, or the
// file is invalid, it returns an actionable error.
func Load(explicitPath, startDir string) (*Config, error) {
	if explicitPath != "" {
		return LoadFile(explicitPath)
	}
	if envPath := strings.TrimSpace(os.Getenv(EnvVar)); envPath != "" {
		return LoadFile(envPath)
	}

	start := startDir
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("archcheck: cannot determine working directory: %w", err)
		}
		start = wd
	}
	path, err := Discover(start)
	if err != nil {
		return nil, err
	}
	return LoadFile(path)
}

// Discover walks upward from startDir looking for archcheck.yaml or
// .archcheck.yaml. It stops after inspecting a directory that contains a
// go.mod file, so multi-module repositories pick the nearest module's config
// and never inherit a config from outside their module.
func Discover(startDir string) (string, error) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("archcheck: resolve config search directory %q: %w", startDir, err)
	}
	for {
		for _, name := range []string{"archcheck.yaml", ".archcheck.yaml"} {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf(
		"archcheck: no configuration found: searched from %q upward for archcheck.yaml or .archcheck.yaml (stopped at go.mod); "+
			"create archcheck.yaml at your module root, pass -config <path>, or set %s=<path>",
		startDir, EnvVar,
	)
}

// fileCacheEntry caches a parsed config keyed by its resolved path and the
// file's mtime/size so temp configs rewritten by tests are picked up.
type fileCacheEntry struct {
	modTime time.Time
	size    int64
	cfg     *Config
}

var fileCache = struct { //nolint:gochecknoglobals // process-wide parsed config cache guarded by RWMutex
	sync.RWMutex
	entries map[string]fileCacheEntry
}{entries: make(map[string]fileCacheEntry)}

// LoadFile reads, strictly decodes, and validates one config file. Unknown
// YAML keys and malformed values are errors. Parsed configs are cached by
// resolved path + mtime/size; callers must treat the returned *Config as
// read-only.
func LoadFile(path string) (*Config, error) {
	key := path
	if abs, err := filepath.Abs(path); err == nil {
		key = abs
	}
	if info, err := os.Stat(key); err == nil && !info.IsDir() {
		fileCache.RLock()
		entry, ok := fileCache.entries[key]
		fileCache.RUnlock()
		if ok && entry.modTime.Equal(info.ModTime()) && entry.size == info.Size() {
			return entry.cfg, nil
		}
	}

	data, err := os.ReadFile(key)
	if err != nil {
		return nil, fmt.Errorf("archcheck: cannot read config %q: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("archcheck: invalid config %q: %w", path, err)
	}
	if info, err := os.Stat(key); err == nil && !info.IsDir() {
		fileCache.Lock()
		fileCache.entries[key] = fileCacheEntry{modTime: info.ModTime(), size: info.Size(), cfg: cfg}
		fileCache.Unlock()
	}
	return cfg, nil
}

// Parse strictly decodes YAML bytes using the archcheck schema.
func Parse(data []byte) (*Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("config is empty; expected a YAML document with version: 1")
	}
	cfg := Default()
	// Require an explicit version field in YAML even though Default sets it.
	cfg.Version = 0
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return nil, err
	}
	var extra any
	err := dec.Decode(&extra)
	if err == nil {
		return nil, errors.New("multiple YAML documents are not supported")
	}
	if !errors.Is(err, io.EOF) {
		return nil, err
	}
	// architecture_summary must be a string (or null/omitted); the strictString
	// wrapper fails closed on other YAML types, including values arriving via
	// aliases or merge keys, using yaml.v3's native resolution semantics.
	var check struct {
		ArchitectureSummary strictString `yaml:"architecture_summary"`
	}
	if err := yaml.Unmarshal(data, &check); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// strictString accepts only !!str or !!null YAML nodes, failing closed on
// ints, floats, bools, sequences, mappings — including values arriving via
// aliases or merge keys, which yaml.v3 resolves before calling UnmarshalYAML.
type strictString string

func (s *strictString) UnmarshalYAML(n *yaml.Node) error {
	switch n.ShortTag() {
	case "!!str", "!!null":
		*s = strictString(n.Value)
		return nil
	default:
		return fmt.Errorf("architecture_summary must be a string (got %s)", n.ShortTag())
	}
}

// Validate checks semantic constraints and glob syntax.
func (c *Config) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version %d: expected version: 1", c.Version)
	}
	if err := c.validateTopLevel(); err != nil {
		return err
	}
	if err := c.validateRules(); err != nil {
		return err
	}
	return c.validateBoundaries()
}

func (c *Config) validateTopLevel() error {
	if err := validatePatterns("exclude_paths", c.ExcludePaths); err != nil {
		return err
	}
	return validatePatterns("protected_packages", c.ProtectedPackages)
}

func (c *Config) validateRules() error {
	if err := validateRuleSeverity("ctorbypass", c.CtorBypass.Enabled, c.CtorBypass.Severity); err != nil {
		return err
	}
	if err := validateRuleSeverity("crossconv", c.CrossConv.Enabled, c.CrossConv.Severity); err != nil {
		return err
	}
	if err := validateRuleSeverity("domainfields", c.DomainFields.Enabled, c.DomainFields.Severity); err != nil {
		return err
	}
	if err := validateRuleSeverity("passthrough", c.PassThrough.Enabled, c.PassThrough.Severity); err != nil {
		return err
	}
	if c.CtorBypass.Enabled && len(c.CtorBypass.ConstructorPrefixes) == 0 {
		return errors.New("ctorbypass.constructor_prefixes must not be empty when ctorbypass is enabled")
	}
	if c.DomainFields.Enabled && strings.TrimSpace(c.DomainFields.DTOMarker) == "" {
		return errors.New("domainfields.dto_marker must not be empty when domainfields is enabled")
	}
	checks := []struct {
		field    string
		patterns []string
	}{
		{"ctorbypass.ignore_types", c.CtorBypass.IgnoreTypes},
		{"ctorbypass.allow_in_paths", c.CtorBypass.AllowInPaths},
		{"ctorbypass.allow_in_funcs", c.CtorBypass.AllowInFuncs},
		{"crossconv.ignore_types", c.CrossConv.IgnoreTypes},
		{"crossconv.allow_target_packages", c.CrossConv.AllowTargetPackages},
		{"domainfields.ignore_types", c.DomainFields.IgnoreTypes},
		{"passthrough.allow_in_paths", c.PassThrough.AllowInPaths},
		{"passthrough.ignore_funcs", c.PassThrough.IgnoreFuncs},
	}
	for _, check := range checks {
		if err := validatePatterns(check.field, check.patterns); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateBoundaries() error {
	seen := make(map[string]bool, len(c.Boundaries))
	for i, b := range c.Boundaries {
		if err := validateBoundary(i, b, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateBoundary(i int, b Boundary, seen map[string]bool) error {
	where := fmt.Sprintf("boundaries[%d]", i)
	if strings.TrimSpace(b.Name) == "" {
		return fmt.Errorf("%s.name must not be empty", where)
	}
	if seen[b.Name] {
		return fmt.Errorf("duplicate boundary name %q", b.Name)
	}
	seen[b.Name] = true
	if len(b.From) == 0 {
		return fmt.Errorf("%s (%s): from must list at least one package pattern", where, b.Name)
	}
	if len(b.DenyImports) == 0 {
		return fmt.Errorf("%s (%s): deny_imports must list at least one import pattern", where, b.Name)
	}
	if err := validateRuleSeverity(where, true, b.Severity); err != nil {
		return err
	}
	if err := validatePatterns(where+".from", b.From); err != nil {
		return err
	}
	if err := validatePatterns(where+".deny_imports", b.DenyImports); err != nil {
		return err
	}
	return validatePatterns(where+".allow_imports", b.AllowImports)
}

func validateRuleSeverity(where string, enabled bool, raw Severity) error {
	sev := normalizeSeverity(raw)
	if sev != "" {
		switch sev {
		case SeverityBlocking, SeverityAdvisory, SeverityAudit, SeverityOff:
		default:
			return fmt.Errorf("%s.severity %q is invalid: expected blocking, advisory, audit, or off", where, raw)
		}
	}
	if !enabled && sev != "" && sev != SeverityOff {
		return fmt.Errorf("%s: enabled is false but severity is %q; use severity: off or omit severity", where, sev)
	}
	return nil
}

func validatePatterns(field string, patterns []string) error {
	for _, p := range patterns {
		if err := ValidatePattern(p); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	return nil
}

// Protected reports whether pkgPath matches protected_packages.
func (c *Config) Protected(pkgPath string) bool {
	return matchesAny(c.ProtectedPackages, pkgPath)
}

// IsTestFile reports whether filename is a Go _test.go file.
func IsTestFile(filename string) bool {
	return strings.HasSuffix(filepath.Base(normalizePath(filename)), "_test.go")
}

// MatchesFilePatterns reports whether filename, its base name, or pkgPath
// matches any slash-separated glob pattern.
func MatchesFilePatterns(patterns []string, filename, pkgPath string) bool {
	if len(patterns) == 0 {
		return false
	}
	norm := normalizePath(filename)
	base := filepath.Base(norm)
	for _, pattern := range patterns {
		if Match(pattern, norm) || Match(pattern, base) || (pkgPath != "" && Match(pattern, pkgPath)) {
			return true
		}
	}
	return false
}

// ShouldSkipFile reports whether a file must be skipped due to generated-code
// exclusion (when exclude_generated is true), exclude_tests, or exclude_paths.
// Patterns in exclude_paths are matched against the slash-normalized file
// path, its base name, and the package import path.
func (c *Config) ShouldSkipFile(filename, pkgPath string, file *ast.File) bool {
	return c.ShouldSkipFileFor(filename, pkgPath, file, false)
}

// ShouldSkipFileFor is ShouldSkipFile plus a per-rule ignore_tests flag.
func (c *Config) ShouldSkipFileFor(filename, pkgPath string, file *ast.File, ignoreTests bool) bool {
	if c.ExcludeGenerated && file != nil && ast.IsGenerated(file) {
		return true
	}
	if (c.ExcludeTests || ignoreTests) && IsTestFile(filename) {
		return true
	}
	return MatchesFilePatterns(c.ExcludePaths, filename, pkgPath)
}

// ConstructorPrefixes returns the configured constructor prefixes, falling
// back to New/Parse.
func (c *Config) ConstructorPrefixes() []string {
	if len(c.CtorBypass.ConstructorPrefixes) > 0 {
		return c.CtorBypass.ConstructorPrefixes
	}
	return []string{"New", "Parse"}
}

// MatchAny reports whether value matches any pattern.
func MatchAny(patterns []string, value string) bool {
	return matchesAny(patterns, value)
}

func matchesAny(patterns []string, value string) bool {
	for _, p := range patterns {
		if Match(p, value) {
			return true
		}
	}
	return false
}
