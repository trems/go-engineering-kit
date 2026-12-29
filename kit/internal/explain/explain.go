// Package explain provides offline, human- and machine-readable explanations
// for the archcheck rules (ARCH001–ARCH005), gate-integrity tags, and known
// linter/formatter diagnostics.
package explain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Rule describes a single rule for `gek explain`. Category is empty for the
// legacy ARCH rules so their JSON shape stays unchanged; it is filled in for
// gate/linter/formatter entries and for category list output.
type Rule struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	DefaultSeverity string   `json:"default_severity"`
	Experimental    bool     `json:"experimental,omitempty"`
	Summary         string   `json:"summary"`
	Reason          string   `json:"reason"`
	BadExample      string   `json:"bad_example"`
	GoodExample     string   `json:"good_example"`
	Fix             string   `json:"fix"`
	ConfigOptions   []string `json:"config_options,omitempty"`
	Category        string   `json:"category,omitempty"`
}

func rules() []Rule {
	return []Rule{
		{
			ID:              "ARCH001",
			Name:            "ctorbypass",
			DefaultSeverity: "blocking",
			Summary:         "Reject composite literals (pkg.T{...}, &pkg.T{...}) and new(pkg.T) outside the declaring package when pkg exports a New<T>/Parse<T> constructor.",
			Reason:          "Direct struct literals and new(pkg.T) bypass constructor validation, allowing zero or invariant-breaking domain values to enter the system. Variable declarations (var x pkg.T) and empty zero values in multi-result error returns (return pkg.T{}, err) remain allowed.",
			BadExample: `// package service (outside internal/domain)
task := domain.Task{Title: ""}
ptr := &domain.Task{Title: "draft"}
empty := new(domain.Task)`,
			GoodExample: `// package service (outside internal/domain)
task, err := domain.NewTask("write spec")
if err != nil {
	return domain.Task{}, err // empty zero value in error return is allowed
}`,
			Fix: "Construct the type through its exported New<T> or Parse<T> function (or move construction inside the declaring package). For repository rehydration or staged migration, scope exemptions narrowly with ctorbypass.allow_in_paths, ctorbypass.allow_in_funcs (closures inherit the enclosing function), ctorbypass.allow_in_external_tests, or ctorbypass.ignore_types.",
			ConfigOptions: []string{
				"protected_packages: globs selecting domain packages (e.g. \"**/domain\", \"**/domain/**\")",
				"ctorbypass.enabled: bool (default true)",
				"ctorbypass.severity: blocking | advisory | audit | off (default blocking when enabled)",
				"ctorbypass.ignore_tests: bool (default false) — skip *_test.go for ARCH001 only",
				"ctorbypass.constructor_prefixes: []string (default [\"New\", \"Parse\"])",
				"ctorbypass.allow_in_external_tests: bool (default false) — allow literals in package foo_test",
				"ctorbypass.allow_in_paths: []string — file/base/package globs where bypass is allowed",
				"ctorbypass.allow_in_funcs: []string — function or receiver-qualified method globs (e.g. \"(*Repo).Restore*\")",
				"ctorbypass.ignore_types: []string — type names or pkg/importpath-qualified globs",
				"exclude_generated: bool (default true), exclude_tests: bool (default false), exclude_paths: []string",
			},
		},
		{
			ID:              "ARCH002",
			Name:            "crossconv",
			DefaultSeverity: "blocking",
			Summary:         "Reject direct conversions between a protected named basic type and raw basic types, untyped constants, or other named basic types outside the declaring package.",
			Reason:          "Distinct named types (e.g. TaskID, SessionID, Quantity) prevent mixing unrelated identifiers and manufacturing unvalidated values from raw strings, ints, or constants. Direct conversions like TaskID(raw), SessionID(taskID), or string(taskID) erase that boundary. Conversions inside the declaring package stay allowed so New/Parse helpers work. Note: crossconv does not catch any(id), fmt.Sprintf(\"%s\", id), JSON round-trips, or composite conversions like []byte(id).",
			BadExample: `// package service (outside internal/domain)
id := domain.TaskID(rawID)            // raw string -> protected domain type
sess := domain.SessionID(id)          // domain type -> different domain type
qty := domain.Quantity(3)             // untyped constant -> protected domain type
wire := string(id)                    // strips protected domain type`,
			GoodExample: `// package service (outside internal/domain)
id, err := domain.ParseTaskID(rawID)  // validated constructor inside domain package
if err != nil {
	return err
}
wire := id.String()                   // explicit accessor / formatting method`,
			Fix: "Keep conversions inside the declaring package and call exported New<T>/Parse<T> constructors and formatting methods (String, Int, etc.). For brownfield migration, set crossconv.allow_to_basic: true to permit domain-to-plain-basic conversions (e.g. string(id)) while still blocking raw->domain (TaskID(raw)), domain->domain (SessionID(taskID)), and constant conversions (Quantity(3)). For DTO/generated/proto target types, add their packages to crossconv.allow_target_packages (domain->target only; raw->domain and domain->other-domain stay blocked). Use crossconv.ignore_types only for temporary legacy exceptions with a review note.",
			ConfigOptions: []string{
				"protected_packages: globs selecting domain packages (e.g. \"**/domain\", \"**/domain/**\")",
				"crossconv.enabled: bool (default true)",
				"crossconv.severity: blocking | advisory | audit | off (default blocking when enabled)",
				"crossconv.ignore_tests: bool (default false) — skip *_test.go for ARCH002 only",
				"crossconv.allow_to_basic: bool (default false) — brownfield mode: allow string(id), still block TaskID(raw), SessionID(taskID), and constants",
				"crossconv.allow_target_packages: []string — allow domain -> named basic type in target packages (e.g. \"**/gen/**\", \"**/pb/**\", \"**/dto/**\")",
				"crossconv.ignore_types: []string — type names or pkg/importpath-qualified globs",
				"exclude_generated: bool (default true), exclude_tests: bool (default false), exclude_paths: []string",
			},
		},
		{
			ID:              "ARCH003",
			Name:            "domainfields",
			DefaultSeverity: "blocking",
			Summary:         "Reject exported struct fields on constructor-backed structs in protected packages unless marked with // archcheck:dto <reason>.",
			Reason:          "If a struct has a New<T>/Parse<T> constructor to enforce invariants, exported fields let callers mutate state or construct invalid values directly without calling the constructor. Requiring a reason on the DTO marker keeps read models reviewable and prevents silently bypassing domain encapsulation.",
			BadExample: `// package domain (protected)
type Order struct {
	ID     string // exported field bypasses NewOrder invariants
	Amount int
}

// Bare marker without reason is also flagged when require_dto_reason is true:
// archcheck:dto
type OrderView struct {
	ID string
}

func NewOrder(id string, amount int) (Order, error) { ... }`,
			GoodExample: `// package domain (protected)
type Order struct {
	id     string
	amount int
}

func NewOrder(id string, amount int) (Order, error) { ... }
func (o Order) ID() string     { return o.id }
func (o Order) Amount() int    { return o.amount }

// archcheck:dto read model projection for list endpoint
type OrderView struct {
	ID     string
	Amount int
}`,
			Fix: "Unexport fields on invariant-bearing structs and expose read accessors plus validated mutation methods. If the struct is intentionally a DTO or read model, annotate its doc comment with // archcheck:dto <reason> (a bare marker is flagged when domainfields.require_dto_reason is true). Type aliases are skipped to avoid duplicate reports.",
			ConfigOptions: []string{
				"protected_packages: globs selecting domain packages (e.g. \"**/domain\", \"**/domain/**\")",
				"domainfields.enabled: bool (default true)",
				"domainfields.severity: blocking | advisory | audit | off (default blocking when enabled)",
				"domainfields.ignore_tests: bool (default false) — skip *_test.go for ARCH003 only",
				"domainfields.dto_marker: string (default \"archcheck:dto\") — doc-comment opt-out marker",
				"domainfields.require_dto_reason: bool (default true) — require explanation text after marker",
				"domainfields.ignore_types: []string — type names or pkg/importpath-qualified globs",
				"exclude_generated: bool (default true), exclude_tests: bool (default false), exclude_paths: []string",
			},
		},
		{
			ID:              "ARCH004",
			Name:            "domainboundary",
			DefaultSeverity: "blocking",
			Summary:         "Enforce config-driven package import boundaries declared under boundaries, plus the opt-in package_layout allowlist requiring every package to belong to a declared layer, in archcheck.yaml.",
			Reason:          "Explicit import rules keep core/domain packages independent of databases, HTTP transports, CLIs, and outer layers across any repository layout (internal/domain, pkg/core, etc.). Each boundary states its own reason so diagnostics explain the architectural constraint, and every matching boundary reports independently. Diagnostics carry the raw [ARCH004] wire prefix; severity overrides for the layout allowlist use the qualified ARCH004:unlisted-package rule ID, and unlisted-package is a reserved boundaries[].name whenever a package_layout block is present. The layout check is opt-in: omitting package_layout keeps legacy behavior and never inserts ARCH004:unlisted-package.",
			BadExample: `// package internal/domain (matched by from: ["**/domain", "**/domain/**"])
import (
	"database/sql" // denied by domain-no-infra
	"net/http"     // denied by domain-no-infra
)`,
			GoodExample: `// package internal/domain — depend inward via a consumer-defined interface
type TaskRepository interface {
	Save(ctx context.Context, t Task) error
}

// package internal/storage — implements TaskRepository using database/sql`,
			Fix: "Move infrastructure or outer-layer imports into an adapter/storage/transport package and invert the dependency via a port interface in the allowed package. If an import is genuinely intentional, add a narrow entry to boundaries[].allow_imports (or adjust boundaries[].from / boundaries[].reason) in archcheck.yaml. For an unlisted-package layout finding, move the package into a declared layer or deliberately review and update package_layout.allowed_packages. Diff scope: a newly added package and a pure move into an unlisted package are flagged by gek diff; hunk filtering applies to pre-existing packages (unrelated edits in a pre-existing unlisted package are not flagged unless the package-clause line is in the diff).",
			ConfigOptions: []string{
				"boundaries[].name: string (required, unique) — rule identifier (overridable via ARCH004:<name>)",
				"boundaries[].from: []string (required) — importer package globs",
				"boundaries[].deny_imports: []string (required) — exact, prefix, or glob import patterns",
				"boundaries[].allow_imports: []string — exact, prefix, or glob overrides for deny_imports",
				"boundaries[].severity: blocking | advisory | audit | off (default blocking)",
				"boundaries[].ignore_tests: bool (default false) — skip *_test.go for this boundary only",
				"boundaries[].reason: string — rationale printed in diagnostics",
				"package_layout.enabled: bool (default false) — opt-in allowlist; omitted block or omitted enabled keeps it off",
				"package_layout.severity: blocking | advisory | audit | off (default blocking when enabled; non-off severity when disabled is an error)",
				"package_layout.ignore_tests: bool (default false) — skip *_test.go for the layout check only, independent of boundaries[].ignore_tests",
				"package_layout.allowed_packages: []string (required, non-empty when enabled) — package globs matched via config.MatchAny against the import path; validated even when disabled",
				"package_layout.reason: string — rationale printed in layout diagnostics",
				"exclude_generated: bool (default true), exclude_tests: bool (default false), exclude_paths: []string",
			},
		},
		{
			ID:              "ARCH005",
			Name:            "passthrough",
			DefaultSeverity: "audit",
			Experimental:    true,
			Summary:         "Experimental (disabled by default; defaults to audit when enabled): flag single-statement functions/methods that forward all parameters verbatim to one non-builtin call.",
			Reason:          "Shallow pass-through wrappers add indirection and hide real ownership without adding validation, policy, or error context. Standard Go protocol methods (Close, String, Error, Unwrap, GoString, MarshalJSON, UnmarshalJSON, MarshalText, UnmarshalText), type conversions, builtins, 0-arg top-level helpers, and field getters are excluded. Because valid facade/adapter methods exist, the rule is experimental: omitted config leaves it off, and enabling it without explicit severity defaults to non-blocking audit.",
			BadExample: `func (s *Service) CreateTask(ctx context.Context, title string) (domain.Task, error) {
	return s.repo.CreateTask(ctx, title)
}

func (s *Service) CloseAll() {
	s.worker.CloseAll() // 0-arg same-named field delegation
}`,
			GoodExample: `func (s *Service) CreateTask(ctx context.Context, title string) (domain.Task, error) {
	task, err := domain.NewTask(title)
	if err != nil {
		return domain.Task{}, err
	}
	return s.repo.Save(ctx, task)
}`,
			Fix: "Remove the redundant wrapper so callers use the real implementation directly, or move genuine decisions (validation, normalization, defaults, retries, or error context) into the function. For intentional facade or adapter layers, exempt them with passthrough.allow_in_paths or passthrough.ignore_funcs. To enable in archcheck.yaml, set passthrough.enabled: true (defaults to audit; raise to advisory or blocking explicitly if desired).",
			ConfigOptions: []string{
				"passthrough.enabled: bool (default false) — omitted block disables ARCH005 (severity: off)",
				"passthrough.severity: blocking | advisory | audit | off (default audit when enabled)",
				"passthrough.ignore_tests: bool (default false) — skip *_test.go for ARCH005 only",
				"passthrough.allow_in_paths: []string — file/base/package globs for intentional facades/adapters",
				"passthrough.ignore_funcs: []string — function or receiver-qualified method globs",
				"exclude_generated: bool (default true), exclude_tests: bool (default false), exclude_paths: []string",
			},
		},
	}
}

// List returns all documented archcheck rules in ID order (ARCH001–ARCH005).
func List() []Rule {
	return rules()
}

// Lookup finds a rule by ID across all categories (archcheck, gate, linter,
// formatter), matching case-insensitively and accepting plain ("ARCH002",
// "arch002", "nilerr") or bracketed ("[ARCH002]") forms.
func Lookup(id string) (Rule, bool) {
	s := strings.TrimSpace(id)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	for _, r := range allRules() {
		if strings.EqualFold(r.ID, s) {
			return r, true
		}
	}
	return Rule{}, false
}

func validIDs() []string {
	all := rules()
	ids := make([]string, len(all))
	for i, r := range all {
		ids[i] = r.ID
	}
	return ids
}

func normalizeFormat(format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	switch f {
	case "text", "json", "markdown":
		return f, nil
	default:
		return "", fmt.Errorf("invalid format %q (want text, json, or markdown)", format)
	}
}

// Explain renders one rule explanation (archcheck, gate, linter, or
// formatter) in text, json, or markdown.
func Explain(id, format string) (string, error) {
	rule, ok := Lookup(id)
	if !ok {
		return "", fmt.Errorf("unknown rule %q (archcheck IDs: %s; run `gek explain --list --category all` for every supported ID)", id, strings.Join(validIDs(), ", "))
	}
	f, err := normalizeFormat(format)
	if err != nil {
		return "", err
	}
	switch f {
	case "text":
		return renderRuleText(rule), nil
	case "json":
		return marshalJSON(rule)
	case "markdown":
		return renderRuleMarkdown(rule), nil
	default:
		return "", fmt.Errorf("invalid format %q (want text, json, or markdown)", format)
	}
}

// RenderList renders a summary of all archcheck rules in text, json, or markdown.
func RenderList(format string) (string, error) {
	f, err := normalizeFormat(format)
	if err != nil {
		return "", err
	}
	all := List()
	switch f {
	case "text":
		return renderListText(all), nil
	case "json":
		return marshalJSON(all)
	case "markdown":
		return renderListMarkdown(all), nil
	default:
		return "", fmt.Errorf("invalid format %q (want text, json, or markdown)", format)
	}
}

func marshalJSON(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal explanation json: %w", err)
	}
	return string(data) + "\n", nil
}

func statusLabel(r Rule) string {
	if r.Experimental {
		return fmt.Sprintf("default severity: %s, experimental, disabled by default", r.DefaultSeverity)
	}
	return fmt.Sprintf("default severity: %s", r.DefaultSeverity)
}

func renderRuleText(r Rule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s (%s)\n", r.ID, r.Name, statusLabel(r))
	if r.Category != "" {
		fmt.Fprintf(&b, "Category: %s\n", r.Category)
	}
	fmt.Fprintf(&b, "\nSummary:\n  %s\n", r.Summary)
	fmt.Fprintf(&b, "\nReason:\n  %s\n", r.Reason)
	b.WriteString("\nBad example:\n")
	writeIndented(&b, r.BadExample, "  ")
	b.WriteString("\nGood example:\n")
	writeIndented(&b, r.GoodExample, "  ")
	fmt.Fprintf(&b, "\nFix:\n  %s\n", r.Fix)
	if len(r.ConfigOptions) > 0 {
		b.WriteString("\nConfiguration options (archcheck.yaml):\n")
		for _, opt := range r.ConfigOptions {
			fmt.Fprintf(&b, "  - %s\n", opt)
		}
	}
	return b.String()
}

func writeIndented(b *strings.Builder, text, prefix string) {
	for _, line := range strings.Split(text, "\n") {
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

func renderRuleMarkdown(r Rule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# [%s] %s\n\n", r.ID, r.Name)
	if r.Category != "" {
		fmt.Fprintf(&b, "- **Category:** `%s`\n", r.Category)
	}
	fmt.Fprintf(&b, "- **Default severity:** `%s`\n", r.DefaultSeverity)
	if r.Experimental {
		b.WriteString("- **Status:** experimental (disabled by default; omit `passthrough:` to keep `off`)\n")
	}
	fmt.Fprintf(&b, "\n## Summary\n\n%s\n", r.Summary)
	fmt.Fprintf(&b, "\n## Reason\n\n%s\n", r.Reason)
	lang := "go"
	if r.Category == "gate" {
		lang = "" // gate examples are YAML/shell, not Go
	}
	fmt.Fprintf(&b, "\n## Bad Example\n\n```%s\n%s\n```\n", lang, r.BadExample)
	fmt.Fprintf(&b, "\n## Good Example\n\n```%s\n%s\n```\n", lang, r.GoodExample)
	fmt.Fprintf(&b, "\n## Fix\n\n%s\n", r.Fix)
	if len(r.ConfigOptions) > 0 {
		b.WriteString("\n## Configuration Options (`archcheck.yaml`)\n\n")
		for _, opt := range r.ConfigOptions {
			fmt.Fprintf(&b, "- %s\n", opt)
		}
	}
	return b.String()
}

func renderListText(all []Rule) string {
	var b strings.Builder
	b.WriteString("archcheck rules:\n")
	for _, r := range all {
		sev := r.DefaultSeverity
		if r.Experimental {
			sev += " (experimental, off by default)"
		}
		fmt.Fprintf(&b, "  %s  %-14s  %s\n    %s\n", r.ID, r.Name, sev, r.Summary)
	}
	return b.String()
}

func renderListMarkdown(all []Rule) string {
	var b strings.Builder
	b.WriteString("# archcheck Rules\n\n")
	b.WriteString("| ID | Name | Default Severity | Summary |\n|---|---|---|---|\n")
	for _, r := range all {
		sev := "`" + r.DefaultSeverity + "`"
		if r.Experimental {
			sev += " (experimental, off by default)"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n",
			r.ID, r.Name, sev, mdEscape(r.Summary))
	}
	return b.String()
}

func mdEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}

// ListCategory returns the rules for a category ("all", "archcheck", "gate",
// "linter") in stable order, with category metadata filled in. "formatter" is
// entry metadata (queryable via Lookup), not a selectable list category.
func ListCategory(category string) ([]Rule, error) {
	cat := strings.ToLower(strings.TrimSpace(category))
	switch cat {
	case "all", "archcheck", "gate", "linter":
	default:
		return nil, fmt.Errorf("invalid category %q (want all, archcheck, gate, linter)", category)
	}
	var out []Rule
	for _, r := range allRules() {
		if ruleCategory(r) == cat || (cat == "all") {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("invalid category %q (want all, archcheck, gate, linter)", category)
	}
	return withCategory(out), nil
}

// ruleCategory reports a rule's category; legacy ARCH entries (blank
// Category) are the archcheck category.
func ruleCategory(r Rule) string {
	if r.Category == "" {
		return "archcheck"
	}
	return r.Category
}

func categoryOrder() []string {
	return []string{"archcheck", "gate", "linter", "formatter"}
}

func categoryTitles() map[string]string {
	return map[string]string{
		"archcheck": "archcheck rules",
		"gate":      "gate-integrity tags",
		"linter":    "linter rules",
		"formatter": "formatters",
	}
}

// withCategory returns copies with the category filled in for legacy ARCH
// entries so list output always carries category metadata.
func withCategory(rules []Rule) []Rule {
	out := make([]Rule, len(rules))
	for i, r := range rules {
		r.Category = ruleCategory(r)
		out[i] = r
	}
	return out
}

// RenderCategoryList renders a category listing in text, json, or markdown.
// The "archcheck" category renders the exact legacy list bytes; "all" groups
// text/markdown by category; json is always a flat deterministic array.
func RenderCategoryList(category, format string) (string, error) {
	f, err := normalizeFormat(format)
	if err != nil {
		return "", err
	}
	cat := strings.ToLower(strings.TrimSpace(category))
	if cat == "archcheck" {
		return RenderList(format)
	}
	rules, err := ListCategory(category)
	if err != nil {
		return "", err
	}
	switch f {
	case "json":
		return marshalJSON(rules)
	case "text":
		return renderCategoryText(cat, rules), nil
	default:
		return renderCategoryMarkdown(cat, rules), nil
	}
}

func renderCategoryText(cat string, rules []Rule) string {
	var b strings.Builder
	if cat == "all" {
		b.WriteString("explained rules by category:\n")
		for _, c := range categoryOrder() {
			fmt.Fprintf(&b, "\n%s:\n", categoryTitles()[c])
			for _, r := range rules {
				if r.Category == c {
					writeListEntry(&b, r)
				}
			}
		}
		return b.String()
	}
	fmt.Fprintf(&b, "%s:\n", categoryTitles()[cat])
	for _, r := range rules {
		writeListEntry(&b, r)
	}
	return b.String()
}

func writeListEntry(b *strings.Builder, r Rule) {
	sev := r.DefaultSeverity
	if r.Experimental {
		sev += " (experimental, off by default)"
	}
	fmt.Fprintf(b, "  %s  %-14s  %s\n    %s\n", r.ID, r.Name, sev, r.Summary)
}

func renderCategoryMarkdown(cat string, rules []Rule) string {
	var b strings.Builder
	b.WriteString("# Rule Explanations\n")
	writeGroup := func(title string, group []Rule) {
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		b.WriteString("| ID | Name | Default Severity | Summary |\n|---|---|---|---|\n")
		for _, r := range group {
			sev := "`" + r.DefaultSeverity + "`"
			if r.Experimental {
				sev += " (experimental, off by default)"
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n", r.ID, r.Name, sev, mdEscape(r.Summary))
		}
	}
	if cat == "all" {
		for _, c := range categoryOrder() {
			var group []Rule
			for _, r := range rules {
				if r.Category == c {
					group = append(group, r)
				}
			}
			writeGroup(categoryTitles()[c], group)
		}
		return b.String()
	}
	writeGroup(categoryTitles()[cat], rules)
	return b.String()
}
