// Package projectcfg implements the optional gek.yaml / .gek.yaml project
// defaults file: strict parsing, deterministic discovery and precedence
// resolution shared by the runner and doctor commands.
package projectcfg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/internal/pathmatch"
	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"gopkg.in/yaml.v3"
)

// Config is the parsed gek.yaml document. Every field stays nil when the key
// is omitted, so "absent" and "explicit value" remain distinguishable.
type Config struct {
	Version        *int      `yaml:"version"`
	Profile        *string   `yaml:"profile"`
	Tags           *[]string `yaml:"tags"`
	MultiModule    *string   `yaml:"multi_module"`
	SeverityConfig *string   `yaml:"severity_config"`
	FailOnAdvisory *bool     `yaml:"fail_on_advisory"`
	FailOnGate     *bool     `yaml:"fail_on_gate"`
	CleanPackages  *[]string `yaml:"clean_packages"`
}

// Presence records which CLI flags were explicitly set (flag.Set semantics).
type Presence struct {
	Profile        bool
	Tags           bool
	MultiModule    bool
	SeverityConfig bool
	FailOnAdvisory bool
	FailOnGate     bool
}

// Selection is one discovered project config file (or the absent selection).
type Selection struct {
	Path     string // canonical file path, "" when absent
	Dir      string // directory of the config (config dir for severity_config)
	Config   *Config
	RawBytes []byte
	SHA256   string
	FromFlag bool
}

// Input carries the caller's current option values and flag presence.
type Input struct {
	Profile        string
	Tags           string
	MultiModule    string
	SeverityConfig string
	FailOnAdvisory bool
	FailOnGate     bool
	Env            []string
	Set            Presence
}

// Result is the fully resolved effective configuration with provenance.
type Result struct {
	Present        bool
	ConfigSHA256   string
	Profile        string
	ProfileSource  string
	Tags           []string
	TagSource      string
	ClearEnvTags   bool
	MultiModule    string
	MultiSource    string
	SeverityConfig string
	SeveritySource string
	FailOnAdvisory bool
	AdvisorySource string
	FailOnGate     bool
	GateSource     string
	CleanPackages  []string
	// CleanPackagesSource is "project" when the key is present (including
	// an empty list) and "default" when omitted.
	CleanPackagesSource string
}

// Apply selects which resolved fields a command copies into its options.
type Apply struct {
	Profile     bool
	Tags        bool
	MultiModule bool
	Severity    bool
	Advisory    bool
	Gate        bool
}

// Applicability per command (see docs: gek.yaml applies a subset of fields
// to each command; check never enables severity or advisory policies).
func ApplyDiff() Apply {
	return Apply{Profile: true, Tags: true, MultiModule: true, Severity: true, Advisory: true, Gate: true}
}

func ApplyCheck() Apply {
	return Apply{Profile: true, Tags: true, MultiModule: true}
}

func ApplyVerify() Apply {
	return Apply{Profile: true, Tags: true, MultiModule: true, Severity: true, Advisory: true}
}

func ApplyAudit() Apply { return ApplyVerify() }

func ApplyArch() Apply {
	return Apply{Tags: true, MultiModule: true, Severity: true, Advisory: true}
}

func ApplyTest() Apply {
	return Apply{Tags: true, MultiModule: true}
}

func ApplyDoctor() Apply {
	return Apply{Profile: true, Tags: true, MultiModule: true}
}

func knownKey(k string) bool {
	switch k {
	case "version", "profile", "tags", "multi_module", "severity_config", "fail_on_advisory", "fail_on_gate", "clean_packages":
		return true
	}
	return false
}

func validProfile(p string) bool {
	return p == "minimal" || p == "standard" || p == "strict"
}

func validMulti(m string) bool {
	return m == "auto" || m == "on" || m == "off"
}

// Parse strictly parses one gek.yaml document: version 1, known keys only,
// no nulls, no duplicates, no merge keys, single document, exact scalar types.
func Parse(data []byte, name string) (*Config, error) {
	root, err := decodeRoot(data, name)
	if err != nil {
		return nil, err
	}
	cfg, err := decodeConfig(data, name)
	if err != nil {
		return nil, err
	}
	return cfg, validateConfig(cfg, root, name)
}

// decodeRoot decodes the first document as a mapping node and rejects
// multi-document input.
func decodeRoot(data []byte, name string) (yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return root, fmt.Errorf("%s: empty document", name)
		}
		return root, fmt.Errorf("%s: invalid YAML: %w", name, err)
	}
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) != 1 {
			return root, fmt.Errorf("%s: multi-document YAML is not supported", name)
		}
		root = *root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return root, fmt.Errorf("%s: root must be a mapping", name)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return root, fmt.Errorf("%s: invalid YAML: %w", name, err)
		}
		return root, fmt.Errorf("%s: multi-document YAML is not supported", name)
	}
	return root, nil
}

// decodeConfig decodes the document into Config with unknown-key rejection.
func decodeConfig(data []byte, name string) (*Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &cfg, nil
}

// validateConfig enforces the per-key node types and enums fail-closed.
func validateConfig(cfg *Config, root yaml.Node, name string) error {
	if err := validateKeys(root, name); err != nil {
		return err
	}
	if cfg.Version == nil || rootScalar(root, "version") != "!!int" || *cfg.Version != 1 {
		return fmt.Errorf("%s: version must be the integer 1", name)
	}
	if cfg.Profile != nil && (rootScalar(root, "profile") != "!!str" || !validProfile(*cfg.Profile)) {
		return fmt.Errorf("%s: profile must be minimal, standard or strict", name)
	}
	if cfg.MultiModule != nil && (rootScalar(root, "multi_module") != "!!str" || !validMulti(*cfg.MultiModule)) {
		return fmt.Errorf("%s: multi_module must be auto, on or off", name)
	}
	if cfg.SeverityConfig != nil && rootScalar(root, "severity_config") != "!!str" {
		return fmt.Errorf("%s: severity_config must be a string", name)
	}
	for _, item := range []struct {
		key     string
		present bool
		tag     string
	}{
		{"fail_on_advisory", cfg.FailOnAdvisory != nil, "fail_on_advisory"},
		{"fail_on_gate", cfg.FailOnGate != nil, "fail_on_gate"},
	} {
		if item.present && rootScalar(root, item.key) != "!!bool" {
			return fmt.Errorf("%s: %s must be true or false", name, item.tag)
		}
	}
	if err := validateTags(root, name); err != nil {
		return err
	}
	return validateCleanPackages(root, name)
}

// ValidateCleanPackagePattern validates and normalizes one clean_packages
// pattern: repo-relative, slash-separated, "." / ".." / empty segments
// rejected, backslashes and absolute/drive paths rejected, standalone "**"
// segments allowed. Returns the normalized pattern (at most one leading "./"
// and one trailing "/" stripped).
func ValidateCleanPackagePattern(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("clean_packages pattern must not be empty")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("clean_packages pattern must not contain NUL bytes")
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("clean_packages pattern %q must use / separators, not \\", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("clean_packages pattern %q must be relative to the config directory", raw)
	}
	if len(raw) >= 2 && isASCIIAlpha(raw[0]) && raw[1] == ':' {
		return "", fmt.Errorf("clean_packages pattern %q must not be drive-qualified", raw)
	}
	norm := strings.TrimSuffix(strings.TrimPrefix(raw, "./"), "/")
	if strings.TrimSpace(norm) == "" {
		return "", fmt.Errorf("clean_packages pattern %q normalizes to an empty path", raw)
	}
	if len(norm) >= 2 && isASCIIAlpha(norm[0]) && norm[1] == ':' {
		return "", fmt.Errorf("clean_packages pattern %q must not be drive-qualified", raw)
	}
	for _, seg := range strings.Split(norm, "/") {
		switch {
		case seg == "":
			return "", fmt.Errorf("clean_packages pattern %q has an empty path segment", raw)
		case seg == ".":
			return "", fmt.Errorf("clean_packages pattern %q must not contain \".\" segments", raw)
		case seg == "..":
			return "", fmt.Errorf("clean_packages pattern %q must not contain \"..\" segments", raw)
		case seg == "**":
			continue
		case strings.Contains(seg, "**"):
			return "", fmt.Errorf("clean_packages pattern %q: \"**\" is only valid as a whole path segment", raw)
		}
		if err := pathmatch.ValidateSegment(seg); err != nil {
			return "", fmt.Errorf("clean_packages pattern %q: %w", raw, err)
		}
	}
	return norm, nil
}

func isASCIIAlpha(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// validateCleanPackages enforces clean_packages as a list of valid patterns.
func validateCleanPackages(root yaml.Node, name string) error {
	node := nodeOf(root, "clean_packages")
	if node == nil {
		return nil
	}
	if node.Tag != "!!seq" {
		return fmt.Errorf("%s: clean_packages must be a list of strings", name)
	}
	for _, el := range node.Content {
		if el.Tag != "!!str" {
			return fmt.Errorf("%s: clean_packages must be a list of strings", name)
		}
		if _, err := ValidateCleanPackagePattern(el.Value); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// MatchCleanPackage reports whether repoFile (git-root-relative slash path)
// falls under any clean_packages pattern. Patterns are relative to the
// config directory; files outside it never match.
func MatchCleanPackage(patterns []string, configDir, gitRoot, repoFile string) bool {
	if len(patterns) == 0 || configDir == "" || repoFile == "" {
		return false
	}
	var absFile string
	if filepath.IsAbs(repoFile) {
		absFile = filepath.Clean(repoFile)
	} else {
		absFile = filepath.Join(gitRoot, filepath.FromSlash(repoFile))
	}
	rel, err := filepath.Rel(configDir, absFile)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, pattern := range patterns {
		norm, err := ValidateCleanPackagePattern(pattern)
		if err != nil {
			continue
		}
		if pathmatch.MatchRelative(norm, rel) {
			return true
		}
	}
	return false
}

// validateKeys rejects merge keys, duplicate keys, unknown keys and null
// values in the root mapping.
func validateKeys(root yaml.Node, name string) error {
	seen := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch {
		case k.Tag == "!!merge" || k.Value == "<<":
			return fmt.Errorf("%s: merge keys are not supported", name)
		case seen[k.Value]:
			return fmt.Errorf("%s: duplicate key %q", name, k.Value)
		case !knownKey(k.Value):
			return fmt.Errorf("%s: unknown key %q", name, k.Value)
		case v.Tag == "!!null":
			return fmt.Errorf("%s: key %q must not be null", name, k.Value)
		}
		seen[k.Value] = true
	}
	return nil
}

// validateTags enforces tags as a list of non-empty strings.
func validateTags(root yaml.Node, name string) error {
	tags := nodeOf(root, "tags")
	if tags == nil {
		return nil
	}
	if tags.Tag != "!!seq" {
		return fmt.Errorf("%s: tags must be a list of strings", name)
	}
	for _, el := range tags.Content {
		if el.Tag != "!!str" || strings.TrimSpace(el.Value) == "" {
			return fmt.Errorf("%s: tags must be non-empty strings", name)
		}
	}
	return nil
}

// nodeOf returns the value node for key in a mapping.
func nodeOf(root yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1]
		}
	}
	return nil
}

// rootScalar returns the YAML tag of the value node for key in a mapping.
func rootScalar(root yaml.Node, key string) string {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1].Tag
		}
	}
	return ""
}

const (
	cfgName    = "gek.yaml"
	dotCfgName = ".gek.yaml"
)

// Discover resolves the project config: explicit --gek-config (CWD-relative,
// bypassing auto-discovery) or nearest gek.yaml/.gek.yaml walking ancestors
// from dir up to the Git root, else to the nearest go.mod ancestor, else dir
// only. Nearest wins; there is no merge or inheritance.
func Discover(ctx context.Context, dir, explicit string, explicitSet bool) (Selection, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if explicitSet {
		return discoverExplicit(explicit)
	}
	root := diff.EvalSymlinks(mustAbs(dir))
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return Selection{}, fmt.Errorf("directory not found: %s", dir)
	}
	boundary, err := discoveryBoundary(ctx, root)
	if err != nil {
		return Selection{}, err
	}
	boundary = diff.EvalSymlinks(boundary)
	for {
		sel, found, err := inspectDir(ctx, root)
		if err != nil {
			return Selection{}, err
		}
		if found {
			return sel, nil
		}
		if root == boundary {
			return Selection{Dir: boundary}, nil
		}
		parent := filepath.Dir(root)
		// Guard: never walk past the boundary (or up to /) even if a
		// helper's canonicalization changes.
		if parent == root || !within(parent, boundary) {
			return Selection{Dir: boundary}, nil
		}
		root = parent
	}
}

// within reports whether path is boundary itself or below it.
func within(path, boundary string) bool {
	rel, err := filepath.Rel(boundary, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// discoveryBoundary returns the highest ancestor that may hold a config: the
// Git worktree root, else the nearest ancestor (inclusive) with a go.mod
// file, else dir itself.
func discoveryBoundary(ctx context.Context, dir string) (string, error) {
	if gitRoot, err := diff.FindGitRoot(ctx, dir); err == nil {
		return gitRoot, nil
	}
	d := dir
	for {
		// Lstat first: a broken-symlink go.mod still bounds discovery; any
		// other stat error fails closed instead of climbing past the module.
		fi, err := os.Lstat(filepath.Join(d, "go.mod"))
		switch {
		case err == nil && !fi.IsDir():
			return d, nil
		case err == nil:
			// a directory named go.mod is not a manifest: keep climbing
		case errors.Is(err, fs.ErrNotExist):
		default:
			return "", fmt.Errorf("inspect %s: %w", filepath.Join(d, "go.mod"), err)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir, nil
		}
		d = parent
	}
}

// inspectDir checks one directory for gek.yaml / .gek.yaml. found is false
// only when neither name exists; any present-but-unusable file is an error
// (fail closed, no fallthrough).
func inspectDir(ctx context.Context, dir string) (Selection, bool, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, false, err
	}
	var hit string
	ambiguous := false
	for _, name := range []string{cfgName, dotCfgName} {
		_, err := os.Lstat(filepath.Join(dir, name))
		switch {
		case err == nil:
			if hit != "" {
				ambiguous = true
			}
			hit = name
		case errors.Is(err, fs.ErrNotExist):
			// genuinely absent: keep looking
		default:
			// Any other Lstat error (e.g. EACCES) must not silently
			// fall through to a parent config.
			return Selection{}, false, fmt.Errorf("inspect project config in %s: %w", dir, err)
		}
		if ambiguous {
			break
		}
	}
	if ambiguous {
		return Selection{}, false, fmt.Errorf("ambiguous project config in %s: both %s and %s exist", dir, cfgName, dotCfgName)
	}
	if hit == "" {
		return Selection{}, false, nil
	}
	path := filepath.Join(dir, hit)
	resolved := diff.EvalSymlinks(path)
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() {
		return Selection{}, false, fmt.Errorf("project config %s is not a readable regular file", path)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return Selection{}, false, fmt.Errorf("read project config %s: %w", path, err)
	}
	cfg, err := Parse(data, hit)
	if err != nil {
		return Selection{}, false, err
	}
	sum := sha256.Sum256(data)
	return Selection{
		Path:     resolved,
		Dir:      filepath.Dir(resolved),
		Config:   cfg,
		RawBytes: data,
		SHA256:   hex.EncodeToString(sum[:]),
	}, true, nil
}

// discoverExplicit resolves an explicit --gek-config value: CWD-relative,
// symlink-resolved, must be a readable regular file.
func discoverExplicit(explicit string) (Selection, error) {
	if strings.TrimSpace(explicit) == "" {
		return Selection{}, errors.New("--gek-config must not be empty")
	}
	path := explicit
	if !filepath.IsAbs(path) {
		path = filepath.Join(mustAbs("."), path)
	}
	resolved := diff.EvalSymlinks(path)
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() {
		return Selection{}, fmt.Errorf("--gek-config: not a readable regular file: %s", explicit)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return Selection{}, fmt.Errorf("read --gek-config %s: %w", explicit, err)
	}
	cfg, err := Parse(data, filepath.Base(resolved))
	if err != nil {
		return Selection{}, fmt.Errorf("--gek-config: %w", err)
	}
	sum := sha256.Sum256(data)
	return Selection{
		Path:     resolved,
		Dir:      filepath.Dir(resolved),
		Config:   cfg,
		RawBytes: data,
		SHA256:   hex.EncodeToString(sum[:]),
		FromFlag: true,
	}, nil
}

// Resolve applies the precedence chain: explicit CLI flag > internal
// non-empty caller value > project config key > env > default.
func Resolve(sel Selection, in Input) (Result, error) {
	cfg := sel.Config
	var res Result
	res.Present = cfg != nil
	res.ConfigSHA256 = sel.SHA256

	switch {
	case in.Set.Profile:
		if strings.TrimSpace(in.Profile) == "" {
			return res, errors.New("explicit --profile must not be empty")
		}
		if !validProfile(in.Profile) {
			return res, fmt.Errorf("unknown profile %q (want minimal, standard or strict)", in.Profile)
		}
		res.Profile, res.ProfileSource = in.Profile, "flag"
	case in.Profile != "":
		if !validProfile(in.Profile) {
			return res, fmt.Errorf("unknown profile %q (want minimal, standard or strict)", in.Profile)
		}
		res.Profile, res.ProfileSource = in.Profile, "flag"
	case cfg != nil && cfg.Profile != nil:
		res.Profile, res.ProfileSource = *cfg.Profile, "project"
	default:
		res.Profile, res.ProfileSource = "standard", "default"
	}

	switch {
	case in.Set.MultiModule:
		if strings.TrimSpace(in.MultiModule) == "" {
			return res, errors.New("explicit --multi-module must not be empty")
		}
		if !validMulti(in.MultiModule) {
			return res, fmt.Errorf("invalid --multi-module %q (want auto, on or off)", in.MultiModule)
		}
		res.MultiModule, res.MultiSource = in.MultiModule, "flag"
	case in.MultiModule != "":
		if !validMulti(in.MultiModule) {
			return res, fmt.Errorf("invalid --multi-module %q (want auto, on or off)", in.MultiModule)
		}
		res.MultiModule, res.MultiSource = in.MultiModule, "flag"
	case cfg != nil && cfg.MultiModule != nil:
		res.MultiModule, res.MultiSource = *cfg.MultiModule, "project"
	default:
		res.MultiModule, res.MultiSource = "auto", "default"
	}

	resolveTags(cfg, in, &res)

	switch {
	case in.Set.SeverityConfig:
		res.SeverityConfig, res.SeveritySource = in.SeverityConfig, "flag"
	case in.SeverityConfig != "":
		res.SeverityConfig, res.SeveritySource = in.SeverityConfig, "flag"
	case cfg != nil && cfg.SeverityConfig != nil && *cfg.SeverityConfig != "":
		resolved := *cfg.SeverityConfig
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(sel.Dir, resolved)
		}
		if fi, err := os.Stat(resolved); err != nil || fi.IsDir() {
			return res, fmt.Errorf("project severity_config not found: %s", *cfg.SeverityConfig)
		}
		res.SeverityConfig, res.SeveritySource = resolved, "project"
	case cfg != nil && cfg.SeverityConfig != nil:
		// Explicit empty project key: cleared, but presence stays project.
		res.SeverityConfig, res.SeveritySource = "", "project"
	default:
		res.SeverityConfig, res.SeveritySource = "", "default"
	}

	switch {
	case in.Set.FailOnAdvisory:
		res.FailOnAdvisory, res.AdvisorySource = in.FailOnAdvisory, "flag"
	case in.FailOnAdvisory:
		res.FailOnAdvisory, res.AdvisorySource = true, "flag"
	case cfg != nil && cfg.FailOnAdvisory != nil:
		res.FailOnAdvisory, res.AdvisorySource = *cfg.FailOnAdvisory, "project"
	default:
		res.AdvisorySource = "default"
	}

	switch {
	case in.Set.FailOnGate:
		res.FailOnGate, res.GateSource = in.FailOnGate, "flag"
	case in.FailOnGate:
		res.FailOnGate, res.GateSource = true, "flag"
	case cfg != nil && cfg.FailOnGate != nil:
		res.FailOnGate, res.GateSource = *cfg.FailOnGate, "project"
	default:
		res.GateSource = "default"
	}

	if err := applyCleanPackages(cfg, &res); err != nil {
		return res, err
	}
	return res, nil
}

// applyCleanPackages resolves the clean_packages list: "project" when the key
// is present (including an empty list), "default" when omitted.
func applyCleanPackages(cfg *Config, res *Result) error {
	if cfg == nil || cfg.CleanPackages == nil {
		res.CleanPackagesSource = "default"
		return nil
	}
	norm, err := normalizeCleanPackages(*cfg.CleanPackages)
	if err != nil {
		return err
	}
	res.CleanPackages, res.CleanPackagesSource = norm, "project"
	return nil
}

// normalizeCleanPackages validates and normalizes every pattern (Parse
// already validated the document, but Resolve also accepts direct Config
// values from callers).
func normalizeCleanPackages(raw []string) ([]string, error) {
	out := make([]string, len(raw))
	for i, pattern := range raw {
		norm, err := ValidateCleanPackagePattern(pattern)
		if err != nil {
			return nil, err
		}
		out[i] = norm
	}
	return out, nil
}

// resolveTags applies the tags precedence chain: flag > project key > env.
func resolveTags(cfg *Config, in Input, res *Result) {
	projectTags := cfg != nil && cfg.Tags != nil
	switch {
	case in.Set.Tags, in.Tags != "":
		res.Tags = ParseTags(in.Tags)
		res.TagSource = "flag"
		res.ClearEnvTags = true
	case projectTags:
		res.Tags = append([]string{}, *cfg.Tags...)
		res.TagSource = "project"
		res.ClearEnvTags = len(res.Tags) == 0
	default:
		res.Tags, res.TagSource = envTags(in.Env)
	}
}

// envTags resolves build tags from KIT_GO_TAGS then GOFLAGS -tags, matching
// the runner's ResolveTags/ResolveTagsSource semantics: a non-empty
// KIT_GO_TAGS that yields no tags does NOT fall through to GOFLAGS.
func envTags(env []string) ([]string, string) {
	lookup := func(key string) string {
		prefix := key + "="
		for i := len(env) - 1; i >= 0; i-- {
			if strings.HasPrefix(env[i], prefix) {
				return env[i][len(prefix):]
			}
		}
		return ""
	}
	if strings.TrimSpace(lookup("KIT_GO_TAGS")) != "" {
		if tags := ParseTags(lookup("KIT_GO_TAGS")); len(tags) > 0 {
			return tags, "KIT_GO_TAGS"
		}
		return nil, "none"
	}
	if tags := ParseTags(extractGOFLAGSTags(lookup("GOFLAGS"))); len(tags) > 0 {
		return tags, "GOFLAGS"
	}
	return nil, "none"
}

// ParseTags splits a comma/space separated tag list, deduplicating.
func ParseTags(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// SplitShellish splits on whitespace while honoring single/double quotes,
// dropping the quote characters (mirrors Go's GOFLAGS tokenization).
func SplitShellish(s string) []string { return splitShellish(s) }

// ExtractGOFLAGSTags collects the -tags/--tags values from a GOFLAGS string
// using shell-quote-aware tokenization, ignoring -ldflags=-tags=… style
// embedded values.
func ExtractGOFLAGSTags(goflags string) string { return extractGOFLAGSTags(goflags) }

// extractGOFLAGSTags collects the -tags/--tags values from a GOFLAGS string
// using shell-quote-aware tokenization (same as the runner's splitShellish),
// ignoring -ldflags=-tags=… style embedded values.
func extractGOFLAGSTags(goflags string) string {
	tokens := splitShellish(goflags)
	var collected []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case strings.HasPrefix(tok, "-tags="):
			collected = append(collected, strings.TrimPrefix(tok, "-tags="))
		case strings.HasPrefix(tok, "--tags="):
			collected = append(collected, strings.TrimPrefix(tok, "--tags="))
		case tok == "-tags" || tok == "--tags":
			if i+1 < len(tokens) {
				i++
				collected = append(collected, tokens[i])
			}
		}
	}
	return strings.Join(collected, " ")
}

// splitShellish splits on whitespace while honoring single/double quotes,
// dropping the quote characters (mirrors the runner's splitShellish).
func splitShellish(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

func mustAbs(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}
