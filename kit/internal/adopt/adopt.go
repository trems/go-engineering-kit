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

	kitassets "go-engineering-kit"
	"go-engineering-kit/kit/internal/diff"
	"go-engineering-kit/kit/internal/modules"
)

// Options configures an adoption run. The default is a dry-run that writes
// nothing; Profile is required.
type Options struct {
	Target  string // default "."
	Profile string // minimal | standard | strict (required)
	Apply   bool   // default false (dry-run)
	Format  string // text | json (default "text")
}

// Plan actions, mirroring the retired scripts/preview-adopt.sh semantics.
const (
	actionCreate             = "create"
	actionIdentical          = "identical"
	actionKitNew             = "kit-new"
	actionKitNewIdentical    = "kit-new-identical"
	actionKitNewPreserve     = "kit-new-preserve"
	actionAltKitNew          = "alt-kit-new"
	actionAltKitNewIdentical = "alt-kit-new-identical"
	actionAltKitNewPreserve  = "alt-kit-new-preserve"
	actionSkip               = "skip"
)

// planned is one adoption entry: the embedded content, its destination
// (slash-separated, relative to target), and the classified action.
type planned struct {
	dest    string
	content []byte
	alt     string // competing auto-discovered config name, "" when none
	action  string
	staging string // dest+".kit-new" when the plan stages, "" otherwise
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
	Target   string        `json:"target"`
	Profile  string        `json:"profile"`
	Apply    bool          `json:"apply"`
	Actions  []actionEntry `json:"actions"`
	Warnings []string      `json:"warnings"`
	Counts   counts        `json:"counts"`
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
	items, err := buildPlan(opts.Profile)
	if err != nil {
		return "", 2, err
	}
	target, err := filepath.Abs(opts.Target)
	if err != nil {
		return "", 2, err
	}
	// Atomic preflight: one bad path anywhere in the plan aborts the whole
	// run before a single byte is written.
	if err := preflight(target, items); err != nil {
		return "", 2, err
	}
	classify(target, items)

	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	warnings := bothSpellings(target, items)
	warnings = append(warnings, gitignoreWarnings(ctx, target, items)...)
	if note, ok := nestedModuleNote(target); ok {
		warnings = append(warnings, note)
	}

	written := 0
	if opts.Apply {
		if err := ctx.Err(); err != nil {
			return "", 2, err
		}
		if written, err = writePlan(target, items); err != nil {
			return "", 2, err
		}
	}
	for i := range items {
		items[i].content = nil // not rendered into any report
	}
	c := summarize(items, written)
	code := 0
	if opts.Apply && c.Preserved > 0 {
		code = 1
	}
	// A dry-run cancelled during the git warnings must not render either.
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	out, err := render(opts, target, items, warnings, c)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

// buildPlan loads the embedded adoption payloads. scripts/*.sh are retired:
// only profiles and templates ship.
func buildPlan(profile string) ([]planned, error) {
	golangci, err := kitassets.ProfileConfig(profile)
	if err != nil {
		return nil, err
	}
	items := []planned{{dest: ".golangci.yml", content: golangci, alt: ".golangci.yaml"}}
	if profile == "strict" {
		archcheck, err := kitassets.StrictArchcheckConfig()
		if err != nil {
			return nil, err
		}
		items = append(items, planned{dest: "archcheck.yaml", content: archcheck, alt: ".archcheck.yaml"})
	}
	for _, name := range []string{"Makefile.kit", "AGENTS.md"} {
		data, err := kitassets.Template(name)
		if err != nil {
			return nil, err
		}
		items = append(items, planned{dest: name, content: data})
	}
	return items, nil
}

// preflight validates the target and every destination/staging ancestor
// before anything is written. A symlinked target — or any symlink component
// strictly inside the target leading to a write — fails closed, so adopt
// never writes through a linked parent directory.
func preflight(target string, items []planned) error {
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
	seen := map[string]bool{}
	for _, it := range items {
		for _, rel := range []string{it.dest, it.staging} {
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
func classify(target string, items []planned) {
	for i := range items {
		it := &items[i]
		dst := filepath.Join(target, filepath.FromSlash(it.dest))
		fi, err := os.Lstat(dst)
		switch {
		case err != nil:
			if it.alt != "" {
				if _, altErr := os.Lstat(filepath.Join(target, it.alt)); altErr == nil {
					it.staging = it.dest + ".kit-new"
					it.action = stagingAction(dst+".kit-new", it.content,
						actionAltKitNew, actionAltKitNewIdentical, actionAltKitNewPreserve)
					continue
				}
			}
			it.action = actionCreate
		case fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular():
			// Never write through a symlink (dangling or not) — it could
			// point outside the target.
			it.action = actionSkip
		case sameBytes(dst, it.content):
			it.action = actionIdentical
		default:
			it.staging = it.dest + ".kit-new"
			it.action = stagingAction(dst+".kit-new", it.content,
				actionKitNew, actionKitNewIdentical, actionKitNewPreserve)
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
func bothSpellings(target string, items []planned) []string {
	var out []string
	for _, it := range items {
		if it.alt == "" {
			continue
		}
		_, dstErr := os.Lstat(filepath.Join(target, filepath.FromSlash(it.dest)))
		_, altErr := os.Lstat(filepath.Join(target, it.alt))
		if dstErr == nil && altErr == nil {
			out = append(out, fmt.Sprintf("both %s and %s exist in the target — duplicate configs; golangci-lint/archcheck pick one, remove the other", it.dest, it.alt))
		}
	}
	return out
}

// gitignoreWarnings is a best-effort preflight: dotfiles ignored by the
// target repo would be created but never committed, so the gate silently
// disappears after adoption.
func gitignoreWarnings(ctx context.Context, target string, items []planned) []string {
	if err := diff.NewReadOnlyGitCmd(ctx, target, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		if err := diff.NewReadOnlyGitCmd(ctx, target, "check-ignore", "--no-index", "-q", it.dest).Run(); err == nil {
			out = append(out, fmt.Sprintf(".gitignore ignores %s — adopted file will not be committed/reviewed; un-ignore it or the gate silently disappears", it.dest))
		}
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
func writePlan(target string, items []planned) (int, error) {
	written := 0
	for _, it := range items {
		var rel string
		switch it.action {
		case actionCreate:
			rel = it.dest
		case actionKitNew, actionAltKitNew:
			rel = it.staging
		default:
			continue
		}
		dst := filepath.Join(target, filepath.FromSlash(rel))
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return written, fmt.Errorf("create %s: %w", rel, err)
		}
		_, err = f.Write(it.content)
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

func summarize(items []planned, written int) counts {
	c := counts{Written: written}
	for _, it := range items {
		switch it.action {
		case actionCreate:
			c.Created++
		case actionKitNew, actionKitNewIdentical, actionKitNewPreserve,
			actionAltKitNew, actionAltKitNewIdentical, actionAltKitNewPreserve, actionSkip:
			c.Conflicts++
		}
		if it.action == actionKitNewPreserve || it.action == actionAltKitNewPreserve {
			c.Preserved++
		}
	}
	return c
}

func render(opts Options, target string, items []planned, warnings []string, c counts) (string, error) {
	if opts.Format == "json" {
		rep := report{
			Target:   target,
			Profile:  opts.Profile,
			Apply:    opts.Apply,
			Actions:  make([]actionEntry, 0, len(items)),
			Warnings: warnings,
			Counts:   c,
		}
		for _, it := range items {
			rep.Actions = append(rep.Actions, actionEntry{File: it.dest, Action: it.action, Staging: it.staging})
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
		switch it.action {
		case actionCreate:
			fmt.Fprintf(&b, "  create        %s\n", it.dest)
		case actionIdentical:
			fmt.Fprintf(&b, "  identical     %s (already up to date, nothing to do)\n", it.dest)
		case actionKitNew:
			fmt.Fprintf(&b, "  CONFLICT      %s exists and differs — NEVER overwritten\n", it.dest)
			if opts.Apply {
				fmt.Fprintf(&b, "                  wrote %s; merge manually, then remove the .kit-new file\n", it.staging)
			} else {
				fmt.Fprintf(&b, "                  (with --apply: written as %s for manual merge)\n", it.staging)
			}
		case actionKitNewIdentical:
			fmt.Fprintf(&b, "  CONFLICT      %s exists and differs; %s already matches kit (preserved)\n", it.dest, it.staging)
		case actionKitNewPreserve:
			fmt.Fprintf(&b, "  PRESERVED     %s already exists with local edits — NEVER overwritten\n", it.staging)
			fmt.Fprintf(&b, "                  finish merging %s into %s and remove the .kit-new file before re-running\n", it.staging, it.dest)
		case actionAltKitNew:
			fmt.Fprintf(&b, "  CONFLICT      %s exists — %s is NOT created (it would shadow %s)\n", it.alt, it.dest, it.alt)
			if opts.Apply {
				fmt.Fprintf(&b, "                  wrote %s; merge manually into %s, then remove the .kit-new file\n", it.staging, it.alt)
			} else {
				fmt.Fprintf(&b, "                  (with --apply: written as %s for manual merge)\n", it.staging)
			}
		case actionAltKitNewIdentical:
			fmt.Fprintf(&b, "  CONFLICT      %s exists — %s is NOT created (it would shadow %s); %s already matches kit (preserved)\n", it.alt, it.dest, it.alt, it.staging)
		case actionAltKitNewPreserve:
			fmt.Fprintf(&b, "  PRESERVED     %s already exists with local edits — NEVER overwritten\n", it.staging)
			fmt.Fprintf(&b, "                  finish merging %s into %s and remove %s before re-running\n", it.staging, it.alt, it.staging)
		case actionSkip:
			fmt.Fprintf(&b, "  skip          %s exists but is not a regular file (directory or symlink); not touched\n", it.dest)
		}
	}
	b.WriteString("\n")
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
