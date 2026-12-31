// Package adopt implements `gek init`: non-destructive adoption of kit
// profiles and templates into a target repository, read strictly from the
// assets embedded in the gek binary (no kit checkout, no shell scripts).
package adopt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

// Options configures an adoption run. The default is a dry-run that writes
// nothing; Profile is required.
type Options struct {
	Target   string // default "."
	Profile  string // minimal | standard | strict (required)
	Apply    bool   // default false (dry-run)
	Format   string // text | json (default "text")
	Skills   bool   // also adopt .agents/skills/* SKILL.md files (default false)
	Discover bool   // strict-only: propose a tailored archcheck.yaml per discovered module
}

// Plan actions, mirroring the retired scripts/preview-adopt.sh semantics.
const (
	ActionCreate             = "create"
	ActionIdentical          = "identical"
	ActionKitNew             = "kit-new"
	ActionKitNewIdentical    = "kit-new-identical"
	ActionKitNewPreserve     = "kit-new-preserve"
	ActionAltKitNew          = "alt-kit-new"
	ActionAltKitNewIdentical = "alt-kit-new-identical"
	ActionAltKitNewPreserve  = "alt-kit-new-preserve"
	ActionSkip               = "skip"
)

// PlanItem is one adoption entry: the embedded content, its destination
// (slash-separated, relative to target), and the classified action. Existing
// holds the current bytes of ExistingPath (never through a symlink), for
// callers that need to show local-vs-embedded diffs. Staging is dest+".kit-new"
// when the plan stages, "" otherwise.
type PlanItem struct {
	Dest         string
	Alt          string // competing auto-discovered config name, "" when none
	Action       string
	Content      []byte
	ExistingPath string // target-relative existing file, "" when none
	Existing     []byte
	Staging      string
}

// Plan is the classified, preflighted set of changes for one target.
type Plan struct {
	Target      string
	Profile     string
	Items       []PlanItem
	Warnings    []string
	MultiModule bool
	Discovered  []DiscoveredConfig // tailored per-module archcheck proposals (Discover mode only)
}

type actionEntry struct {
	File    string `json:"file"`
	Action  string `json:"action"`
	Staging string `json:"staging,omitempty"`
}

type counts struct {
	Created   int `json:"created"`
	Written   int `json:"written"`
	Conflicts int `json:"conflicts"`
	Preserved int `json:"preserved"`
}

type report struct {
	Target            string             `json:"target"`
	Profile           string             `json:"profile"`
	Apply             bool               `json:"apply"`
	Actions           []actionEntry      `json:"actions"`
	Warnings          []string           `json:"warnings"`
	Counts            counts             `json:"counts"`
	DiscoveredConfigs []DiscoveredConfig `json:"discovered_configs,omitempty"`
}

// Run performs the adoption and returns the rendered report, the process
// exit code (0 clean, 1 preserved local edits on --apply, 2 invalid input or
// preflight failure), and an error for the exit-2 cases.
func Run(ctx context.Context, opts Options) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	if opts.Target == "" {
		opts.Target = "."
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	switch opts.Format {
	case "text", "json":
	default:
		return "", 2, fmt.Errorf("invalid --format %q (want text or json)", opts.Format)
	}
	switch opts.Profile {
	case "minimal", "standard", "strict":
	default:
		return "", 2, fmt.Errorf("unknown --profile %q (want minimal, standard or strict)", opts.Profile)
	}
	if opts.Discover && opts.Profile != "strict" {
		return "", 2, fmt.Errorf("--discover requires --profile strict (minimal/standard adoption has no archcheck config)")
	}
	p, err := buildPlanWithOptions(ctx, opts.Target, opts.Profile, opts.Skills, opts.Discover)
	if err != nil {
		return "", 2, err
	}

	written := 0
	if opts.Apply {
		if err := ctx.Err(); err != nil {
			return "", 2, err
		}
		if written, _, _, err = ApplyPlan(ctx, p); err != nil {
			return "", 2, err
		}
	}
	c := summarize(p.Items, written)
	code := 0
	if opts.Apply && c.Preserved > 0 {
		code = 1
	}
	// A dry-run cancelled during the git warnings must not render either.
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	out, err := render(opts, p, c)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

// BuildPlan loads the embedded assets, validates the target, runs the atomic
// symlink-ancestor preflight, classifies every destination and collects
// preflight warnings. It never writes to disk.
func BuildPlan(ctx context.Context, target, profile string) (*Plan, error) {
	return BuildPlanWithOptions(ctx, target, profile, false)
}

// BuildPlanWithOptions is BuildPlan with an explicit opt-in for the optional
// .agents/skills SKILL.md adoption items (skills=false matches BuildPlan).
func BuildPlanWithOptions(ctx context.Context, target, profile string, skills bool) (*Plan, error) {
	return buildPlanWithOptions(ctx, target, profile, skills, false)
}

func buildPlanWithOptions(ctx context.Context, target, profile string, skills, discover bool) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if target == "" {
		target = "."
	}
	switch profile {
	case "minimal", "standard", "strict":
	default:
		return nil, fmt.Errorf("unknown --profile %q (want minimal, standard or strict)", profile)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	// Reject a symlinked/non-directory target before any discovery read:
	// discovery must never inspect paths outside the target.
	if err := checkTargetDir(abs); err != nil {
		return nil, err
	}
	items, discovered, discWarnings, err := buildPlan(abs, profile, skills, discover)
	if err != nil {
		return nil, err
	}
	// Atomic preflight: one bad path anywhere in the plan aborts the whole
	// run before a single byte is written.
	if err := preflight(abs, items); err != nil {
		return nil, err
	}
	classify(abs, items)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	warnings := bothSpellings(abs, items)
	warnings = append(warnings, discWarnings...)
	warnings = append(warnings, gitignoreWarnings(ctx, abs, items)...)
	multiModule := false
	if note, ok := nestedModuleNote(abs); ok {
		warnings = append(warnings, note)
		multiModule = true
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Plan{Target: abs, Profile: profile, Items: items, Warnings: warnings, MultiModule: multiModule, Discovered: discovered}, nil
}

// ApplyPlan writes the creates and .kit-new staging files of a plan with
// O_EXCL, never overwriting existing files. It returns the number of files
// written, the conflict count and how many edited .kit-new files were
// preserved.
func ApplyPlan(ctx context.Context, p *Plan) (created, conflicts, preserved int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, 0, err
	}
	if p == nil {
		return 0, 0, 0, errors.New("nil plan")
	}
	written, err := writePlan(p.Target, p.Items)
	c := summarize(p.Items, written)
	if err != nil {
		return 0, 0, 0, err
	}
	return c.Written, c.Conflicts, c.Preserved, nil
}

// buildPlan loads the embedded adoption payloads. scripts/*.sh are retired:
// only profiles and templates ship. In Discover mode the strict archcheck
// config is replaced by one tailored, validated config per discovered module.
func buildPlan(target, profile string, skills, discover bool) ([]PlanItem, []DiscoveredConfig, []string, error) {
	golangci, err := kitassets.ProfileConfig(profile)
	if err != nil {
		return nil, nil, nil, err
	}
	items := []PlanItem{{Dest: ".golangci.yml", Content: golangci, Alt: ".golangci.yaml"}}
	var discovered []DiscoveredConfig
	var planDiscWarnings []string
	if profile == "strict" {
		var err error
		if discover {
			var modItems []PlanItem
			modItems, discovered, planDiscWarnings, err = discoverArchcheckItems(target)
			if err != nil {
				return nil, nil, nil, err
			}
			items = append(items, modItems...)
		} else if items, err = appendStrictArchcheck(items); err != nil {
			return nil, nil, nil, err
		}
	}
	for _, name := range []string{"Makefile.kit", "AGENTS.md"} {
		data, err := kitassets.Template(name)
		if err != nil {
			return nil, nil, nil, err
		}
		items = append(items, PlanItem{Dest: name, Content: data})
	}
	if skills {
		for _, name := range []string{
			"skills/gek-review/SKILL.md",
			"skills/gek-design/SKILL.md",
			"skills/gek-modularity/SKILL.md",
		} {
			data, err := kitassets.Template(name)
			if err != nil {
				return nil, nil, nil, err
			}
			items = append(items, PlanItem{Dest: ".agents/" + name, Content: data})
		}
	}
	return items, discovered, planDiscWarnings, nil
}

// appendStrictArchcheck appends the embedded strict archcheck payload,
// propagating asset-load errors like every other buildPlan load.
func appendStrictArchcheck(items []PlanItem) ([]PlanItem, error) {
	data, err := kitassets.StrictArchcheckConfig()
	if err != nil {
		return nil, err
	}
	return append(items, PlanItem{Dest: "archcheck.yaml", Content: data, Alt: ".archcheck.yaml"}), nil
}

// checkTargetDir is the preflight target validation, runnable before any
// target read (discovery) so a symlinked target is rejected without inspecting
// its destination.
func checkTargetDir(target string) error {
	fi, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("target directory not found: %s", target)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write through symlinked target: %s (pass the real directory)", target)
	}
	if !fi.IsDir() {
		return fmt.Errorf("target is not a directory: %s", target)
	}
	return nil
}

// preflight validates the target and every destination/staging ancestor
// before anything is written. A symlinked target — or any symlink component
// strictly inside the target leading to a write — fails closed, so adopt
// never writes through a linked parent directory.
// Staging is currently always Dest+".kit-new" (same directory, so its
// ancestors are validated via Dest); the Staging loop guards direct
// preflight callers that may set an arbitrary Staging path.
func preflight(target string, items []PlanItem) error {
	if err := checkTargetDir(target); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, it := range items {
		for _, rel := range []string{it.Dest, it.Staging} {
			if rel == "" || seen[rel] {
				continue
			}
			seen[rel] = true
			if err := checkRelPath(target, rel); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkRelPath(target, rel string) error {
	if filepath.IsAbs(rel) || rel != filepath.ToSlash(filepath.Clean(rel)) || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("unsafe adoption path: %s", rel)
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." {
		return nil
	}
	cur := ""
	for _, seg := range strings.Split(dir, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(filepath.Join(target, filepath.FromSlash(cur)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // created by adopt itself, never followed
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write through linked parent directory: %s", cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("adoption parent is not a directory: %s", cur)
		}
	}
	return nil
}

// classify assigns the action per entry using Lstat semantics, so dangling
// symlinks are detected and never written through.
func classify(target string, items []PlanItem) {
	for i := range items {
		it := &items[i]
		dst := filepath.Join(target, filepath.FromSlash(it.Dest))
		fi, err := os.Lstat(dst)
		switch {
		case err != nil:
			if it.Alt != "" {
				altPath := filepath.Join(target, it.Alt)
				if afi, altErr := os.Lstat(altPath); altErr == nil {
					it.Staging = it.Dest + ".kit-new"
					it.Action = stagingAction(dst+".kit-new", it.Content,
						ActionAltKitNew, ActionAltKitNewIdentical, ActionAltKitNewPreserve)
					it.ExistingPath = it.Alt
					if afi.Mode().IsRegular() {
						it.Existing, _ = os.ReadFile(altPath)
					}
					continue
				}
			}
			it.Action = ActionCreate
		case fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular():
			// Never write through a symlink (dangling or not) — it could
			// point outside the target.
			it.Action = ActionSkip
		case sameBytes(dst, it.Content):
			it.Action = ActionIdentical
			it.ExistingPath = it.Dest
			it.Existing, _ = os.ReadFile(dst)
		default:
			it.Staging = it.Dest + ".kit-new"
			it.Action = stagingAction(dst+".kit-new", it.Content,
				ActionKitNew, ActionKitNewIdentical, ActionKitNewPreserve)
			it.ExistingPath = it.Dest
			it.Existing, _ = os.ReadFile(dst)
		}
	}
}

func stagingAction(staging string, content []byte, fresh, identical, preserve string) string {
	fi, err := os.Lstat(staging)
	switch {
	case err != nil:
		return fresh
	case fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular():
		return preserve // includes non-regular .kit-new entries: never overwritten
	case sameBytes(staging, content):
		return identical
	default:
		return preserve
	}
}

func sameBytes(path string, want []byte) bool {
	data, err := os.ReadFile(path)
	return err == nil && bytes.Equal(data, want)
}

// bothSpellings warns loudly when duplicate auto-discovered config names
// exist: golangci-lint/archcheck pick one and the configs can silently
// disagree.
func bothSpellings(target string, items []PlanItem) []string {
	var out []string
	for _, it := range items {
		if it.Alt == "" {
			continue
		}
		_, dstErr := os.Lstat(filepath.Join(target, filepath.FromSlash(it.Dest)))
		_, altErr := os.Lstat(filepath.Join(target, it.Alt))
		if dstErr == nil && altErr == nil {
			out = append(out, fmt.Sprintf("both %s and %s exist in the target — duplicate configs; golangci-lint/archcheck pick one, remove the other", it.Dest, it.Alt))
		}
	}
	return out
}

// gitignoreWarnings is a best-effort preflight: dotfiles ignored by the
// target repo would be created but never committed, so the gate silently
// disappears after adoption. check-ignore without --no-index skips tracked
// destinations; -v -z names the actual source, including negated matches
// (exit 0 with a leading "!") which must not be reported as ignored.
func gitignoreWarnings(ctx context.Context, target string, items []PlanItem) []string {
	if err := diff.NewReadOnlyGitCmd(ctx, target, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		cmd := diff.NewReadOnlyGitCmd(ctx, target, "check-ignore", "-v", "-z", "--stdin")
		cmd.Stdin = strings.NewReader(it.Dest + "\x00")
		raw, err := cmd.Output()
		if err != nil {
			continue
		}
		fields := strings.Split(string(raw), "\x00")
		if len(fields) < 4 || strings.HasPrefix(fields[2], "!") {
			continue
		}
		out = append(out, fmt.Sprintf("%s ignores %s — adopted file will not be committed/reviewed; un-ignore it or the gate silently disappears", fields[0], fields[3]))
	}
	return out
}

// nestedModuleNote flags nested go.mod files: multi-module gates need the
// kit tooling binaries, which adopt never copies into the target.
func nestedModuleNote(target string) (string, bool) {
	nested := false
	err := filepath.WalkDir(target, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr // the caller treats any walk error as "no note"
		}
		if d.IsDir() {
			if path != target && modules.IsSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "go.mod" && path != filepath.Join(target, "go.mod") {
			nested = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil || !nested {
		return "", false
	}
	return "nested Go modules detected — build the kit tooling and pass --kit-root/--archcheck-bin for --multi-module checks", true
}

// writePlan creates the planned files. O_EXCL fails closed if a race
// created the path after the preflight.
func writePlan(target string, items []PlanItem) (int, error) {
	written := 0
	for _, it := range items {
		var rel string
		switch it.Action {
		case ActionCreate:
			rel = it.Dest
		case ActionKitNew, ActionAltKitNew:
			rel = it.Staging
		default:
			continue
		}
		dst := filepath.Join(target, filepath.FromSlash(rel))
		// Preflight validated existing ancestors only; create the rest (e.g. .agents/skills/gek-review).
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return written, fmt.Errorf("create %s: %w", rel, err)
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return written, fmt.Errorf("create %s: %w", rel, err)
		}
		_, err = f.Write(it.Content)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return written, fmt.Errorf("write %s: %w", rel, err)
		}
		written++
	}
	return written, nil
}

func summarize(items []PlanItem, written int) counts {
	c := counts{Written: written}
	for _, it := range items {
		switch it.Action {
		case ActionCreate:
			c.Created++
		case ActionKitNew, ActionKitNewIdentical, ActionKitNewPreserve,
			ActionAltKitNew, ActionAltKitNewIdentical, ActionAltKitNewPreserve, ActionSkip:
			c.Conflicts++
		}
		if it.Action == ActionKitNewPreserve || it.Action == ActionAltKitNewPreserve {
			c.Preserved++
		}
	}
	return c
}

func render(opts Options, p *Plan, c counts) (string, error) {
	items, warnings, target := p.Items, p.Warnings, p.Target
	if opts.Format == "json" {
		rep := report{
			Target:   target,
			Profile:  opts.Profile,
			Apply:    opts.Apply,
			Actions:  make([]actionEntry, 0, len(items)),
			Warnings: warnings,
			Counts:   c,
		}
		if opts.Discover {
			rep.DiscoveredConfigs = p.Discovered
		}
		for _, it := range items {
			rep.Actions = append(rep.Actions, actionEntry{File: it.Dest, Action: it.Action, Staging: it.Staging})
		}
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	}

	var b strings.Builder
	mode := "DRY-RUN"
	if opts.Apply {
		mode = "APPLY"
	}
	fmt.Fprintf(&b, "Adoption preview for %s (profile: %s, mode: %s)\n\n", target, opts.Profile, mode)
	for _, it := range items {
		switch it.Action {
		case ActionCreate:
			fmt.Fprintf(&b, "  create        %s\n", it.Dest)
		case ActionIdentical:
			fmt.Fprintf(&b, "  identical     %s (already up to date, nothing to do)\n", it.Dest)
		case ActionKitNew:
			fmt.Fprintf(&b, "  CONFLICT      %s exists and differs — NEVER overwritten\n", it.Dest)
			if opts.Apply {
				fmt.Fprintf(&b, "                  wrote %s; merge manually, then remove the .kit-new file\n", it.Staging)
			} else {
				fmt.Fprintf(&b, "                  (with --apply: written as %s for manual merge)\n", it.Staging)
			}
		case ActionKitNewIdentical:
			fmt.Fprintf(&b, "  CONFLICT      %s exists and differs; %s already matches kit (preserved)\n", it.Dest, it.Staging)
		case ActionKitNewPreserve:
			fmt.Fprintf(&b, "  PRESERVED     %s already exists with local edits — NEVER overwritten\n", it.Staging)
			fmt.Fprintf(&b, "                  finish merging %s into %s and remove the .kit-new file before re-running\n", it.Staging, it.Dest)
		case ActionAltKitNew:
			fmt.Fprintf(&b, "  CONFLICT      %s exists — %s is NOT created (it would shadow %s)\n", it.Alt, it.Dest, it.Alt)
			if opts.Apply {
				fmt.Fprintf(&b, "                  wrote %s; merge manually into %s, then remove the .kit-new file\n", it.Staging, it.Alt)
			} else {
				fmt.Fprintf(&b, "                  (with --apply: written as %s for manual merge)\n", it.Staging)
			}
		case ActionAltKitNewIdentical:
			fmt.Fprintf(&b, "  CONFLICT      %s exists — %s is NOT created (it would shadow %s); %s already matches kit (preserved)\n", it.Alt, it.Dest, it.Alt, it.Staging)
		case ActionAltKitNewPreserve:
			fmt.Fprintf(&b, "  PRESERVED     %s already exists with local edits — NEVER overwritten\n", it.Staging)
			fmt.Fprintf(&b, "                  finish merging %s into %s and remove %s before re-running\n", it.Staging, it.Alt, it.Staging)
		case ActionSkip:
			fmt.Fprintf(&b, "  skip          %s exists but is not a regular file (directory or symlink); not touched\n", it.Dest)
		}
	}
	b.WriteString("\n")
	if opts.Discover && len(p.Discovered) > 0 {
		b.WriteString("Discovered archcheck configs (heuristics — review every inferred root before applying):\n")
		for _, dc := range p.Discovered {
			fmt.Fprintf(&b, "\n--- %s ---\n%s\n", dc.Destination, dc.Content)
		}
		b.WriteString("\n")
	}
	if opts.Apply {
		fmt.Fprintf(&b, "Applied: %d file(s) created, %d conflict(s) left for manual merge (%d edited .kit-new preserved).\n", c.Written, c.Conflicts, c.Preserved)
	} else {
		b.WriteString("Dry run only: nothing was written. Re-run with --apply to create the files above.\n")
	}
	for _, w := range warnings {
		fmt.Fprintf(&b, "Preflight warning: %s\n", w)
	}
	return b.String(), nil
}
