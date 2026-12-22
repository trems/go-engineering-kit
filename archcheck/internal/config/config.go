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

// Config is the strict schema for archcheck.yaml.
type Config struct {
	Version           int                `yaml:"version"`
	ExcludeGenerated  bool               `yaml:"exclude_generated"`
	ExcludePaths      []string           `yaml:"exclude_paths"`
	ProtectedPackages []string           `yaml:"protected_packages"`
	CtorBypass        CtorBypassConfig   `yaml:"ctorbypass"`
	CrossConv         CrossConvConfig    `yaml:"crossconv"`
	DomainFields      DomainFieldsConfig `yaml:"domainfields"`
	Boundaries        []Boundary         `yaml:"boundaries"`
}

// CtorBypassConfig configures the [ARCH001] ctorbypass analyzer.
type CtorBypassConfig struct {
	Enabled              bool     `yaml:"enabled"`
	ConstructorPrefixes  []string `yaml:"constructor_prefixes"`
	AllowInExternalTests bool     `yaml:"allow_in_external_tests"`
	IgnoreTypes          []string `yaml:"ignore_types"`
}

// CrossConvConfig configures the [ARCH002] crossconv analyzer.
type CrossConvConfig struct {
	Enabled      bool     `yaml:"enabled"`
	AllowToBasic bool     `yaml:"allow_to_basic"`
	IgnoreTypes  []string `yaml:"ignore_types"`
}

// DomainFieldsConfig configures the [ARCH003] domainfields analyzer.
type DomainFieldsConfig struct {
	Enabled          bool     `yaml:"enabled"`
	DTOMarker        string   `yaml:"dto_marker"`
	RequireDTOReason bool     `yaml:"require_dto_reason"`
	IgnoreTypes      []string `yaml:"ignore_types"`
}

// Boundary is one [ARCH004] domainboundary import rule.
type Boundary struct {
	Name         string   `yaml:"name"`
	From         []string `yaml:"from"`
	DenyImports  []string `yaml:"deny_imports"`
	AllowImports []string `yaml:"allow_imports"`
	Reason       string   `yaml:"reason"`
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

var fileCache = struct {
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
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks semantic constraints and glob syntax.
func (c *Config) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version %d: expected version: 1", c.Version)
	}
	if err := validatePatterns("exclude_paths", c.ExcludePaths); err != nil {
		return err
	}
	if err := validatePatterns("protected_packages", c.ProtectedPackages); err != nil {
		return err
	}
	if c.CtorBypass.Enabled && len(c.CtorBypass.ConstructorPrefixes) == 0 {
		return errors.New("ctorbypass.constructor_prefixes must not be empty when ctorbypass is enabled")
	}
	if c.DomainFields.Enabled && strings.TrimSpace(c.DomainFields.DTOMarker) == "" {
		return errors.New("domainfields.dto_marker must not be empty when domainfields is enabled")
	}
	if err := validatePatterns("ctorbypass.ignore_types", c.CtorBypass.IgnoreTypes); err != nil {
		return err
	}
	if err := validatePatterns("crossconv.ignore_types", c.CrossConv.IgnoreTypes); err != nil {
		return err
	}
	if err := validatePatterns("domainfields.ignore_types", c.DomainFields.IgnoreTypes); err != nil {
		return err
	}
	seen := make(map[string]bool, len(c.Boundaries))
	for i, b := range c.Boundaries {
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
		if err := validatePatterns(where+".from", b.From); err != nil {
			return err
		}
		if err := validatePatterns(where+".deny_imports", b.DenyImports); err != nil {
			return err
		}
		if err := validatePatterns(where+".allow_imports", b.AllowImports); err != nil {
			return err
		}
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

// ShouldSkipFile reports whether a file must be skipped due to generated-code
// exclusion (when exclude_generated is true) or exclude_paths. Patterns in
// exclude_paths are matched against the slash-normalized file path, its base
// name, and the package import path.
func (c *Config) ShouldSkipFile(filename, pkgPath string, file *ast.File) bool {
	if c.ExcludeGenerated && file != nil && ast.IsGenerated(file) {
		return true
	}
	norm := normalizePath(filename)
	base := filepath.Base(norm)
	for _, pattern := range c.ExcludePaths {
		if Match(pattern, norm) || Match(pattern, base) || (pkgPath != "" && Match(pattern, pkgPath)) {
			return true
		}
	}
	return false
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
