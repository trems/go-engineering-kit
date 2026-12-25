// Package severity implements the three-tier finding severity model.
package severity

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Level is one severity tier. Lowercase strings are part of the CLI contract.
type Level string

const (
	Blocking Level = "blocking"
	Advisory Level = "advisory"
	Audit    Level = "audit"
	Off      Level = "off"
)

// ParseLevel validates and normalizes a severity level.
func ParseLevel(s string) (Level, error) {
	switch Level(strings.ToLower(strings.TrimSpace(s))) {
	case Blocking:
		return Blocking, nil
	case Advisory:
		return Advisory, nil
	case Audit:
		return Audit, nil
	case Off:
		return Off, nil
	default:
		return "", fmt.Errorf("invalid severity %q (want blocking, advisory, audit or off)", s)
	}
}

// BaseRule returns the fallback rule ID for a qualified rule such as ARCH004:<name>.
func BaseRule(rule string) string {
	if i := strings.IndexByte(rule, ':'); i >= 0 {
		return rule[:i]
	}
	return rule
}

// Classifier is implemented by Engine; findings carry an optional tagged severity.
type Classifier interface {
	Classify(rule, baseRule, tagged string) (Level, bool)
}

// Engine resolves rule severities from layered sources, highest priority first:
// CLI overrides, severity-config file, archcheck.yaml.
type Engine struct {
	layers []map[string]Level
}

// New builds an Engine from an optional archcheck.yaml path, optional
// severity-config YAML path, and repeatable rule=level CLI overrides.
func New(archcheckPath, severityConfigPath string, overrides []string) (*Engine, error) {
	e := &Engine{}
	cli, err := parseOverrides(overrides)
	if err != nil {
		return nil, err
	}
	sev, err := loadSeverityConfig(severityConfigPath)
	if err != nil {
		return nil, err
	}
	arch, err := loadArchcheckSeverities(archcheckPath)
	if err != nil {
		return nil, err
	}
	// Highest priority first.
	if len(cli) > 0 {
		e.layers = append(e.layers, cli)
	}
	if len(sev) > 0 {
		e.layers = append(e.layers, sev)
	}
	if len(arch) > 0 {
		e.layers = append(e.layers, arch)
	}
	return e, nil
}

// Lookup returns the explicitly configured level for rule, if any.
func (e *Engine) Lookup(rule string) (Level, bool) {
	if e == nil {
		return "", false
	}
	base := BaseRule(rule)
	for _, layer := range e.layers {
		if lvl, ok := layer[rule]; ok {
			return lvl, true
		}
		if base != rule {
			if lvl, ok := layer[base]; ok {
				return lvl, true
			}
		}
	}
	return "", false
}

// Classify returns the effective level for a finding. An explicit config entry
// wins over an archcheck-emitted tag; a tag wins over the blocking default.
func (e *Engine) Classify(rule, baseRule, tagged string) (Level, bool) {
	if lvl, ok := e.Lookup(rule); ok {
		return lvl, true
	}
	if tagged != "" {
		if lvl, err := ParseLevel(tagged); err == nil && lvl != Off {
			return lvl, false
		}
	}
	_ = baseRule
	return Blocking, false
}

func parseOverrides(overrides []string) (map[string]Level, error) {
	if len(overrides) == 0 {
		return map[string]Level{}, nil
	}
	m := make(map[string]Level, len(overrides))
	for _, raw := range overrides {
		rule, lvlText, ok := strings.Cut(raw, "=")
		rule = strings.TrimSpace(rule)
		if !ok || rule == "" {
			return nil, fmt.Errorf("invalid --rule-severity %q (want <rule>=<level>)", raw)
		}
		lvl, err := ParseLevel(lvlText)
		if err != nil {
			return nil, fmt.Errorf("invalid --rule-severity %q: %w", raw, err)
		}
		m[rule] = lvl
	}
	return m, nil
}

type severityConfigFile struct {
	Version *int              `yaml:"version"`
	Rules   map[string]string `yaml:"rules"`
}

func loadSeverityConfig(path string) (map[string]Level, error) {
	if path == "" {
		return map[string]Level{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read severity config %q: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg severityConfigFile
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid severity config %q: %w", path, err)
	}
	if cfg.Version == nil || *cfg.Version != 1 {
		return nil, fmt.Errorf("invalid severity config %q: version must be 1", path)
	}
	if cfg.Rules == nil {
		return nil, errors.New("invalid severity config: missing rules map")
	}
	m := make(map[string]Level, len(cfg.Rules))
	for rule, lvlText := range cfg.Rules {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			return nil, fmt.Errorf("invalid severity config %q: empty rule id", path)
		}
		lvl, err := ParseLevel(lvlText)
		if err != nil {
			return nil, fmt.Errorf("invalid severity config %q: rule %s: %w", path, rule, err)
		}
		m[rule] = lvl
	}
	return m, nil
}

type archAnalyzer struct {
	Enabled  *bool  `yaml:"enabled"`
	Severity string `yaml:"severity"`
}

type archBoundary struct {
	Name     string `yaml:"name"`
	Severity string `yaml:"severity"`
}

type archcheckFile struct {
	CtorBypass   *archAnalyzer  `yaml:"ctorbypass"`
	CrossConv    *archAnalyzer  `yaml:"crossconv"`
	DomainFields *archAnalyzer  `yaml:"domainfields"`
	PassThrough  *archAnalyzer  `yaml:"passthrough"`
	Boundaries   []archBoundary `yaml:"boundaries"`
}

func loadArchcheckSeverities(path string) (map[string]Level, error) {
	if path == "" {
		return map[string]Level{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read archcheck config %q: %w", path, err)
	}
	var cfg archcheckFile
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("invalid archcheck config %q: %w", path, err)
	}
	m := map[string]Level{}
	for _, item := range []struct {
		rule string
		a    *archAnalyzer
	}{
		{"ARCH001", cfg.CtorBypass},
		{"ARCH002", cfg.CrossConv},
		{"ARCH003", cfg.DomainFields},
	} {
		lvl, set, err := analyzerLevel(path, item.rule, item.a, Blocking, false)
		if err != nil {
			return nil, err
		}
		if set {
			m[item.rule] = lvl
		}
	}
	// ARCH005 (experimental) defaults to audit and emits that default as an
	// explicit entry, unlike the blocking-implicit ARCH001-ARCH003.
	lvl, set, err := analyzerLevel(path, "ARCH005", cfg.PassThrough, Audit, true)
	if err != nil {
		return nil, err
	}
	if set {
		m["ARCH005"] = lvl
	}
	for _, b := range cfg.Boundaries {
		if strings.TrimSpace(b.Severity) == "" {
			continue
		}
		lvl, err := ParseLevel(b.Severity)
		if err != nil {
			return nil, fmt.Errorf("invalid archcheck config %q: boundary %q severity: %w", path, b.Name, err)
		}
		// Plain ARCH004 stays unset (default blocking unless explicitly
		// overridden) so one boundary's severity cannot shadow another.
		if b.Name != "" {
			m["ARCH004:"+b.Name] = lvl
		}
	}
	return m, nil
}

// analyzerLevel resolves one analyzer's configured level: disabled means
// off, an explicit severity wins, and an enabled analyzer without a
// severity uses defaultLevel. set reports whether the analyzer configured
// a level at all; the enabled-default becomes an explicit entry only when
// emitEnabledDefault is true (ARCH005's experimental audit default, vs the
// implicit blocking default of ARCH001-ARCH003).
func analyzerLevel(path, rule string, a *archAnalyzer, defaultLevel Level, emitEnabledDefault bool) (lvl Level, set bool, err error) {
	if a == nil {
		return "", false, nil
	}
	if a.Enabled != nil && !*a.Enabled {
		if s := strings.TrimSpace(a.Severity); s != "" {
			parsed, parseErr := ParseLevel(s)
			if parseErr != nil {
				return "", false, fmt.Errorf("invalid archcheck config %q: %s.severity: %w", path, rule, parseErr)
			}
			if parsed != Off {
				return "", false, fmt.Errorf("invalid archcheck config %q: %s.enabled is false but severity is %q", path, rule, a.Severity)
			}
		}
		return Off, true, nil
	}
	if s := strings.TrimSpace(a.Severity); s != "" {
		parsed, parseErr := ParseLevel(s)
		if parseErr != nil {
			return "", false, fmt.Errorf("invalid archcheck config %q: %s.severity: %w", path, rule, parseErr)
		}
		return parsed, true, nil
	}
	return defaultLevel, emitEnabledDefault && a.Enabled != nil, nil
}
