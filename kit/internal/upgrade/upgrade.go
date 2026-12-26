// Package upgrade implements `gek upgrade`: an offline preview (and optional
// staging apply) of newer embedded kit profiles/templates, reusing the adopt
// planner so local files are never overwritten. No network access.
package upgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go-engineering-kit/kit/internal/adopt"
)

// Options configures an upgrade run. With neither DryRunSet nor Apply set the
// default is a dry-run that writes nothing; Profile is required.
type Options struct {
	Target    string // default "."
	Profile   string // minimal | standard | strict (required)
	DryRun    bool   // default true
	DryRunSet bool   // explicit --dry-run on the command line
	Apply     bool   // false (default dry-run) | true (stage *.kit-new)
	Format    string // text | json (default "text")
}

// rollbackHint is the one-line undo instruction printed on --apply.
const rollbackHint = "delete the generated *.kit-new files; existing local files were not modified"

type actionReport struct {
	Dest             string `json:"dest"`
	Alt              string `json:"alt,omitempty"`
	Action           string `json:"action"`
	Diff             string `json:"diff"`
	StagingPreserved bool   `json:"staging_preserved"`
	Conflict         bool   `json:"conflict"`
	Note             string `json:"note,omitempty"`
}

type counts struct {
	Create    int `json:"create"`
	Identical int `json:"identical"`
	Conflicts int `json:"conflicts"`
	Preserved int `json:"preserved"`
	Skipped   int `json:"skipped"`
}

type report struct {
	Target       string         `json:"target"`
	Profile      string         `json:"profile"`
	Mode         string         `json:"mode"`
	Actions      []actionReport `json:"actions"`
	Warnings     []string       `json:"warnings"`
	Counts       counts         `json:"counts"`
	RollbackHint string         `json:"rollback_hint"`
}

// Run previews (or applies) an upgrade and returns the rendered report, the
// process exit code (0 clean, 1 edited .kit-new preserved on --apply, 2
// invalid input, preflight failure or cancellation), and an error for exit 2.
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
	if opts.DryRunSet && opts.DryRun && opts.Apply {
		return "", 2, fmt.Errorf("--dry-run and --apply are mutually exclusive")
	}
	apply := opts.Apply && (!opts.DryRunSet || !opts.DryRun)

	p, err := adopt.BuildPlan(ctx, opts.Target, opts.Profile)
	if err != nil {
		return "", 2, err
	}
	written := 0
	if apply {
		if err := ctx.Err(); err != nil {
			return "", 2, err
		}
		if written, _, _, err = adopt.ApplyPlan(ctx, p); err != nil {
			return "", 2, err
		}
	}

	actions := make([]actionReport, 0, len(p.Items))
	var c counts
	for _, it := range p.Items {
		ar, err := buildAction(ctx, it)
		if err != nil {
			return "", 2, err
		}
		actions = append(actions, ar)
		switch it.Action {
		case adopt.ActionCreate:
			c.Create++
		case adopt.ActionIdentical:
			c.Identical++
		case adopt.ActionKitNew, adopt.ActionKitNewIdentical, adopt.ActionKitNewPreserve,
			adopt.ActionAltKitNew, adopt.ActionAltKitNewIdentical, adopt.ActionAltKitNewPreserve:
			c.Conflicts++
		case adopt.ActionSkip:
			c.Conflicts++
			c.Skipped++
		}
		if ar.StagingPreserved {
			c.Preserved++
		}
	}
	warnings := make([]string, 0, len(p.Warnings))
	warnings = append(warnings, p.Warnings...)
	for _, it := range p.Items {
		if it.Action == adopt.ActionSkip {
			warnings = append(warnings, fmt.Sprintf("%s exists but is not a regular file (directory or symlink); not touched", it.Dest))
		}
	}
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}

	code := 0
	if apply && c.Preserved > 0 {
		code = 1
	}
	mode := "dry-run"
	hint := ""
	if apply {
		mode = "apply"
		hint = rollbackHint
	}
	rep := report{
		Target:       p.Target,
		Profile:      p.Profile,
		Mode:         mode,
		Actions:      actions,
		Warnings:     warnings,
		Counts:       c,
		RollbackHint: hint,
	}
	out, err := render(opts, rep, written)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

func buildAction(ctx context.Context, it adopt.PlanItem) (actionReport, error) {
	ar := actionReport{Dest: it.Dest, Alt: it.Alt, Action: it.Action}
	var err error
	switch it.Action {
	case adopt.ActionCreate:
		ar.Diff, err = unifiedDiff(ctx, "/dev/null", "b/"+it.Dest, nil, it.Content)
	case adopt.ActionIdentical:
		// Diff stays empty: already up to date.
	case adopt.ActionKitNew, adopt.ActionKitNewIdentical, adopt.ActionKitNewPreserve:
		ar.Conflict = true
		ar.Diff, err = unifiedDiff(ctx, "a/"+it.Dest, "b/"+it.Dest, it.Existing, it.Content)
		switch it.Action {
		case adopt.ActionKitNew:
			ar.Note = fmt.Sprintf("%s exists and differs; NEVER overwritten — on --apply %s is staged for manual merge", it.Dest, it.Staging)
		case adopt.ActionKitNewIdentical:
			ar.Note = fmt.Sprintf("%s exists and differs; %s already matches the embedded asset (preserved)", it.Dest, it.Staging)
		case adopt.ActionKitNewPreserve:
			ar.StagingPreserved = true
			ar.Note = fmt.Sprintf("%s exists with local edits and is NEVER overwritten; finish merging it into %s and remove it before re-running", it.Staging, it.Dest)
		}
	case adopt.ActionAltKitNew, adopt.ActionAltKitNewIdentical, adopt.ActionAltKitNewPreserve:
		ar.Conflict = true
		ar.Diff, err = unifiedDiff(ctx, "a/"+it.Alt, "b/"+it.Dest, it.Existing, it.Content)
		switch it.Action {
		case adopt.ActionAltKitNew:
			ar.Note = fmt.Sprintf("%s exists (alternate spelling); %s will NOT be created because it would shadow %s — on --apply %s is staged for manual merge into %s", it.Alt, it.Dest, it.Alt, it.Staging, it.Alt)
		case adopt.ActionAltKitNewIdentical:
			ar.Note = fmt.Sprintf("%s exists (alternate spelling); %s will NOT be created because it would shadow %s; %s already matches the embedded asset (preserved)", it.Alt, it.Dest, it.Alt, it.Staging)
		case adopt.ActionAltKitNewPreserve:
			ar.StagingPreserved = true
			ar.Note = fmt.Sprintf("%s exists (alternate spelling); %s will NOT be created because it would shadow %s; %s exists with local edits and is NEVER overwritten — finish merging it into %s and remove it before re-running", it.Alt, it.Dest, it.Alt, it.Staging, it.Alt)
		}
	case adopt.ActionSkip:
		ar.Conflict = true
		ar.Note = fmt.Sprintf("%s exists but is not a regular file (directory or symlink); not touched", it.Dest)
	}
	if err != nil {
		return actionReport{}, err
	}
	return ar, nil
}

func render(opts Options, rep report, written int) (string, error) {
	if opts.Format == "json" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	}
	var b strings.Builder
	modeLabel := "DRY-RUN"
	if rep.Mode == "apply" {
		modeLabel = "APPLY"
	}
	fmt.Fprintf(&b, "Upgrade preview for %s (profile: %s, mode: %s)\n\n", rep.Target, rep.Profile, modeLabel)
	for _, a := range rep.Actions {
		label := a.Dest
		if a.Action == adopt.ActionAltKitNew || a.Action == adopt.ActionAltKitNewIdentical || a.Action == adopt.ActionAltKitNewPreserve {
			label = a.Alt + " (alternate spelling of " + a.Dest + ")"
		}
		fmt.Fprintf(&b, "  %-13s %s\n", a.Action, label)
		if a.Note != "" {
			fmt.Fprintf(&b, "                %s\n", a.Note)
		}
		if a.Diff != "" {
			b.WriteString(a.Diff)
			if !strings.HasSuffix(a.Diff, "\n") {
				b.WriteString("\n")
			}
		}
	}
	b.WriteString("\n")
	if rep.Mode == "apply" {
		fmt.Fprintf(&b, "Applied: %d file(s) written for manual merge (%d conflict(s), %d edited .kit-new preserved).\n", written, rep.Counts.Conflicts, rep.Counts.Preserved)
		fmt.Fprintf(&b, "rollback: %s\n", rep.RollbackHint)
	} else {
		b.WriteString("Dry run only: nothing was written. Re-run with --apply to stage updates as *.kit-new files.\n")
	}
	fmt.Fprintf(&b, "Counts: create=%d identical=%d conflicts=%d preserved=%d skipped=%d\n",
		rep.Counts.Create, rep.Counts.Identical, rep.Counts.Conflicts, rep.Counts.Preserved, rep.Counts.Skipped)
	for _, w := range rep.Warnings {
		fmt.Fprintf(&b, "Preflight warning: %s\n", w)
	}
	return b.String(), nil
}
