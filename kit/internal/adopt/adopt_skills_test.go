package adopt

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	reviewSkillDest     = ".agents/skills/gek-review/SKILL.md"
	designSkillDest     = ".agents/skills/gek-design/SKILL.md"
	modularitySkillDest = ".agents/skills/gek-modularity/SKILL.md"
)

var allSkillDests = []string{reviewSkillDest, designSkillDest, modularitySkillDest}

func runWithSkills(t *testing.T, target, profile string, skills, apply bool) (string, int, report) {
	t.Helper()
	out, code, err := Run(context.Background(), Options{
		Target:  target,
		Profile: profile,
		Skills:  skills,
		Apply:   apply,
		Format:  "json",
	})
	if err != nil {
		t.Fatalf("Run(profile=%s skills=%v apply=%v): %v\n%s", profile, skills, apply, err, out)
	}
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return out, code, rep
}

func TestSkillsFlagDefaultUnchanged(t *testing.T) {
	target := t.TempDir()
	_, code, rep := runWithSkills(t, target, "strict", false, true)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	got := listFiles(t, target)
	want := []string{".golangci.yml", "archcheck.yaml", "Makefile.kit", "AGENTS.md"}
	if len(got) != len(want) {
		t.Fatalf("default strict with Skills=false wrote %v, want %v", fileNames(got), want)
	}
	if _, err := os.Lstat(filepath.Join(target, ".agents")); !os.IsNotExist(err) {
		t.Fatalf(".agents must not exist when Skills=false, err=%v", err)
	}
	if rep.Counts.Written != len(want) {
		t.Fatalf("written=%d, want %d", rep.Counts.Written, len(want))
	}
}

func TestBuildPlanDefaultExcludesSkills(t *testing.T) {
	target := t.TempDir()
	p, err := BuildPlan(context.Background(), target, "strict")
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(p.Items) != 4 {
		t.Fatalf("BuildPlan strict returned %d items, want 4", len(p.Items))
	}
	for _, it := range p.Items {
		if strings.HasPrefix(it.Dest, ".agents/") {
			t.Fatalf("BuildPlan must not include skill path %s by default", it.Dest)
		}
	}
}

func TestSkillsDryRunApplyAndIdempotent(t *testing.T) {
	for _, tc := range []struct {
		profile string
		base    []string
	}{
		{"minimal", []string{".golangci.yml", "Makefile.kit", "AGENTS.md"}},
		{"standard", []string{".golangci.yml", "Makefile.kit", "AGENTS.md"}},
		{"strict", []string{".golangci.yml", "archcheck.yaml", "Makefile.kit", "AGENTS.md"}},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			target := t.TempDir()
			wantAll := append(append([]string(nil), tc.base...), allSkillDests...)

			// Dry-run previews all skill files without writing anything.
			_, code, rep := runWithSkills(t, target, tc.profile, true, false)
			if code != 0 {
				t.Fatalf("dry-run code=%d", code)
			}
			if got := listFiles(t, target); len(got) != 0 {
				t.Fatalf("dry-run wrote files: %v", fileNames(got))
			}
			if _, err := os.Lstat(filepath.Join(target, ".agents")); !os.IsNotExist(err) {
				t.Fatalf("dry-run must not create .agents directory")
			}
			if rep.Counts.Written != 0 || rep.Counts.Created != len(wantAll) {
				t.Fatalf("dry-run counts=%+v, want written=0 created=%d", rep.Counts, len(wantAll))
			}
			for _, dest := range allSkillDests {
				if got := actionOf(t, rep, dest); got != ActionCreate {
					t.Fatalf("%s dry-run action=%s, want create", dest, got)
				}
			}

			// Text dry-run also mentions all skill paths.
			txtOut, txtCode, txtErr := Run(context.Background(), Options{
				Target:  target,
				Profile: tc.profile,
				Skills:  true,
				Apply:   false,
				Format:  "text",
			})
			if txtErr != nil || txtCode != 0 {
				t.Fatalf("text dry-run code=%d err=%v", txtCode, txtErr)
			}
			for _, dest := range allSkillDests {
				if !strings.Contains(txtOut, dest) {
					t.Fatalf("text dry-run missing %s:\n%s", dest, txtOut)
				}
			}

			// Apply writes all files byte-identical to embedded assets.
			_, code, rep = runWithSkills(t, target, tc.profile, true, true)
			if code != 0 {
				t.Fatalf("apply code=%d", code)
			}
			got := listFiles(t, target)
			if len(got) != len(wantAll) {
				t.Fatalf("apply wrote %v, want %v", fileNames(got), wantAll)
			}
			for _, name := range tc.base {
				if got[name] != embedded(t, tc.profile, name) {
					t.Fatalf("%s content mismatch", name)
				}
			}
			for _, dest := range allSkillDests {
				tmpl := strings.TrimPrefix(dest, ".agents/")
				if got[dest] != embedded(t, tc.profile, tmpl) {
					t.Fatalf("%s content mismatch", dest)
				}
			}
			if rep.Counts.Written != len(wantAll) {
				t.Fatalf("apply written=%d, want %d", rep.Counts.Written, len(wantAll))
			}

			// Repeat apply is idempotent.
			_, code, rep = runWithSkills(t, target, tc.profile, true, true)
			if code != 0 {
				t.Fatalf("repeat apply code=%d", code)
			}
			if rep.Counts.Written != 0 || rep.Counts.Created != 0 {
				t.Fatalf("repeat apply counts=%+v, want written=0 created=0", rep.Counts)
			}
			for _, name := range wantAll {
				if got := actionOf(t, rep, name); got != ActionIdentical {
					t.Fatalf("repeat %s action=%s, want identical", name, got)
				}
			}
		})
	}
}

func TestSkillsConflictAndEditedKitNewPreserved(t *testing.T) {
	target := t.TempDir()
	skillDir := filepath.Join(target, filepath.FromSlash(".agents/skills/gek-review"))
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localSkill := filepath.Join(skillDir, "SKILL.md")
	localBody := "# local custom review skill\n"
	if err := os.WriteFile(localSkill, []byte(localBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// First apply stages .kit-new without overwriting the existing local skill.
	_, code, rep := runWithSkills(t, target, "strict", true, true)
	if code != 0 {
		t.Fatalf("first apply code=%d", code)
	}
	if got := actionOf(t, rep, reviewSkillDest); got != ActionKitNew {
		t.Fatalf("review skill action=%s, want kit-new", got)
	}
	if got := actionOf(t, rep, designSkillDest); got != ActionCreate {
		t.Fatalf("design skill action=%s, want create", got)
	}
	if got := actionOf(t, rep, modularitySkillDest); got != ActionCreate {
		t.Fatalf("modularity skill action=%s, want create", got)
	}
	if data, _ := os.ReadFile(localSkill); string(data) != localBody {
		t.Fatal("existing local skill was overwritten")
	}
	staged := localSkill + ".kit-new"
	if data, _ := os.ReadFile(staged); string(data) != embedded(t, "strict", "skills/gek-review/SKILL.md") {
		t.Fatal("staged .kit-new does not match embedded review skill")
	}

	// Repeat apply with unedited .kit-new is idempotent and exits 0.
	_, code, rep = runWithSkills(t, target, "strict", true, true)
	if code != 0 {
		t.Fatalf("second apply code=%d", code)
	}
	if got := actionOf(t, rep, reviewSkillDest); got != ActionKitNewIdentical {
		t.Fatalf("review skill second action=%s, want kit-new-identical", got)
	}

	// Edit .kit-new: dry-run reports preserve and exits 0; apply exits 1 and preserves both files.
	editedBody := "# manual merge in progress\n"
	if err := os.WriteFile(staged, []byte(editedBody), 0o644); err != nil {
		t.Fatal(err)
	}
	_, code, rep = runWithSkills(t, target, "strict", true, false)
	if code != 0 {
		t.Fatalf("dry-run with edited .kit-new code=%d, want 0", code)
	}
	if got := actionOf(t, rep, reviewSkillDest); got != ActionKitNewPreserve {
		t.Fatalf("dry-run action=%s, want kit-new-preserve", got)
	}
	_, code, rep = runWithSkills(t, target, "strict", true, true)
	if code != 1 {
		t.Fatalf("apply with edited .kit-new code=%d, want 1", code)
	}
	if rep.Counts.Preserved != 1 || rep.Counts.Written != 0 {
		t.Fatalf("counts=%+v, want preserved=1 written=0", rep.Counts)
	}
	if data, _ := os.ReadFile(localSkill); string(data) != localBody {
		t.Fatal("existing local skill was modified during preserve run")
	}
	if data, _ := os.ReadFile(staged); string(data) != editedBody {
		t.Fatal("edited .kit-new was overwritten")
	}
}

func TestSkillsReinitUpgradeAddsModularityAndPreservesLocalEdits(t *testing.T) {
	target := t.TempDir()
	// Simulate an existing repo adopted before gek-modularity existed:
	// base strict files + locally customized gek-review + identical gek-design.
	_, code, _ := runWithSkills(t, target, "strict", false, true)
	if code != 0 {
		t.Fatalf("seed strict init code=%d", code)
	}
	reviewPath := filepath.Join(target, filepath.FromSlash(reviewSkillDest))
	designPath := filepath.Join(target, filepath.FromSlash(designSkillDest))
	modPath := filepath.Join(target, filepath.FromSlash(modularitySkillDest))
	for _, p := range []string{reviewPath, designPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	localReview := "# team custom review skill\n"
	if err := os.WriteFile(reviewPath, []byte(localReview), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(designPath, []byte(embedded(t, "strict", "skills/gek-design/SKILL.md")), 0o644); err != nil {
		t.Fatal(err)
	}

	// Re-running init --skills dry-run previews adding gek-modularity and staging gek-review without writes.
	_, code, rep := runWithSkills(t, target, "strict", true, false)
	if code != 0 {
		t.Fatalf("re-init dry-run code=%d", code)
	}
	if got := actionOf(t, rep, modularitySkillDest); got != ActionCreate {
		t.Fatalf("modularity dry-run action=%s, want create", got)
	}
	if got := actionOf(t, rep, reviewSkillDest); got != ActionKitNew {
		t.Fatalf("review dry-run action=%s, want kit-new", got)
	}
	if got := actionOf(t, rep, designSkillDest); got != ActionIdentical {
		t.Fatalf("design dry-run action=%s, want identical", got)
	}
	if _, err := os.Lstat(modPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write %s", modularitySkillDest)
	}

	// Apply adds gek-modularity, stages gek-review.kit-new, and keeps local gek-review intact.
	_, code, rep = runWithSkills(t, target, "strict", true, true)
	if code != 0 {
		t.Fatalf("re-init apply code=%d", code)
	}
	if rep.Counts.Written != 2 || actionOf(t, rep, modularitySkillDest) != ActionCreate || actionOf(t, rep, reviewSkillDest) != ActionKitNew {
		t.Fatalf("re-init apply unexpected report: counts=%+v actions=%+v", rep.Counts, rep.Actions)
	}
	if data, err := os.ReadFile(modPath); err != nil || string(data) != embedded(t, "strict", "skills/gek-modularity/SKILL.md") {
		t.Fatalf("modularity skill mismatch: err=%v", err)
	}
	if data, _ := os.ReadFile(reviewPath); string(data) != localReview {
		t.Fatal("existing local review skill was overwritten during re-init")
	}
	if data, err := os.ReadFile(reviewPath + ".kit-new"); err != nil || string(data) != embedded(t, "strict", "skills/gek-review/SKILL.md") {
		t.Fatalf("review .kit-new mismatch: err=%v", err)
	}

	// Local edit to gek-modularity stages .kit-new; edited .kit-new is preserved with exit 1.
	localMod := "# team custom modularity skill\n"
	if err := os.WriteFile(modPath, []byte(localMod), 0o644); err != nil {
		t.Fatal(err)
	}
	_, code, rep = runWithSkills(t, target, "strict", true, true)
	if code != 0 || actionOf(t, rep, modularitySkillDest) != ActionKitNew {
		t.Fatalf("local modularity edit: code=%d action=%s, want 0/kit-new", code, actionOf(t, rep, modularitySkillDest))
	}
	editedStage := "# merging modularity skill\n"
	if err := os.WriteFile(modPath+".kit-new", []byte(editedStage), 0o644); err != nil {
		t.Fatal(err)
	}
	_, code, rep = runWithSkills(t, target, "strict", true, true)
	if code != 1 || actionOf(t, rep, modularitySkillDest) != ActionKitNewPreserve {
		t.Fatalf("edited modularity .kit-new: code=%d action=%s, want 1/kit-new-preserve", code, actionOf(t, rep, modularitySkillDest))
	}
	if data, _ := os.ReadFile(modPath); string(data) != localMod {
		t.Fatal("local modularity skill was modified")
	}
	if data, _ := os.ReadFile(modPath + ".kit-new"); string(data) != editedStage {
		t.Fatal("edited modularity .kit-new was overwritten")
	}
}

func TestSkillsSymlinkPreflightAbortsBeforeAnyWrite(t *testing.T) {
	cases := []struct {
		name string
		// setup returns (target, outsideDir)
		setup func(t *testing.T) (string, string)
	}{
		{
			name: "symlinked_target",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				root := t.TempDir()
				outside := filepath.Join(root, "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(root, "target-link")
				if err := os.Symlink(outside, link); err != nil {
					t.Fatal(err)
				}
				return link, outside
			},
		},
		{
			name: "symlinked_dot_agents",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				target := t.TempDir()
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(target, ".agents")); err != nil {
					t.Fatal(err)
				}
				return target, outside
			},
		},
		{
			name: "symlinked_skills_dir",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				target := t.TempDir()
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(target, ".agents"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(target, ".agents", "skills")); err != nil {
					t.Fatal(err)
				}
				return target, outside
			},
		},
		{
			name: "symlinked_review_skill_dir",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				target := t.TempDir()
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(target, ".agents", "skills"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(target, ".agents", "skills", "gek-review")); err != nil {
					t.Fatal(err)
				}
				return target, outside
			},
		},
		{
			name: "symlinked_design_skill_dir",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				target := t.TempDir()
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(target, ".agents", "skills"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(target, ".agents", "skills", "gek-design")); err != nil {
					t.Fatal(err)
				}
				return target, outside
			},
		},
		{
			name: "symlinked_modularity_skill_dir",
			setup: func(t *testing.T) (string, string) {
				t.Helper()
				target := t.TempDir()
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.MkdirAll(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(target, ".agents", "skills"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(target, ".agents", "skills", "gek-modularity")); err != nil {
					t.Fatal(err)
				}
				return target, outside
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target, outside := tc.setup(t)
			out, code, err := Run(context.Background(), Options{
				Target:  target,
				Profile: "strict",
				Skills:  true,
				Apply:   true,
			})
			if err == nil || code != 2 {
				t.Fatalf("want exit 2 + error, got code=%d err=%v\n%s", code, err, out)
			}
			// Nothing written anywhere inside target (atomic abort before earlier items like .golangci.yml).
			if fi, lerr := os.Lstat(target); lerr == nil && fi.IsDir() {
				if files := listFiles(t, target); len(files) != 0 {
					t.Fatalf("target received files despite preflight abort: %v", fileNames(files))
				}
			}
			// Destination outside target untouched.
			if files := listFiles(t, outside); len(files) != 0 {
				t.Fatalf("outside destination received files: %v", fileNames(files))
			}
		})
	}
}

func TestSkillsStagingAncestorSymlinkAbortsPreflight(t *testing.T) {
	target := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, "staging-link")); err != nil {
		t.Fatal(err)
	}
	items := []PlanItem{
		{Dest: ".golangci.yml", Action: ActionCreate},
		{Dest: reviewSkillDest, Staging: "staging-link/SKILL.md.kit-new"},
	}
	if err := preflight(target, items); err == nil || !strings.Contains(err.Error(), "linked parent") {
		t.Fatalf("want linked-parent error for staging ancestor, got %v", err)
	}
	if files := listFiles(t, target); len(files) != 0 {
		t.Fatalf("target modified on staging preflight failure: %v", fileNames(files))
	}
	if files := listFiles(t, outside); len(files) != 0 {
		t.Fatalf("outside dir modified on staging preflight failure: %v", fileNames(files))
	}
}

func TestSkillsSymlinkFileSkippedAndOutsideUntouched(t *testing.T) {
	for _, dest := range []string{reviewSkillDest, modularitySkillDest} {
		t.Run("dest_"+filepath.Base(filepath.Dir(dest)), func(t *testing.T) {
			target := t.TempDir()
			outsideSkill := filepath.Join(t.TempDir(), "SKILL.md")
			skillDir := filepath.Join(target, filepath.FromSlash(filepath.Dir(dest)))
			if err := os.MkdirAll(skillDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outsideSkill, filepath.Join(skillDir, "SKILL.md")); err != nil {
				t.Fatal(err)
			}

			_, code, rep := runWithSkills(t, target, "strict", true, true)
			if code != 0 {
				t.Fatalf("code=%d", code)
			}
			if got := actionOf(t, rep, dest); got != ActionSkip {
				t.Fatalf("symlink skill dest action=%s, want skip", got)
			}
			if _, err := os.Lstat(outsideSkill); !os.IsNotExist(err) {
				t.Fatalf("symlink skill dest was followed outside target: err=%v", err)
			}
		})
	}

	// Dangling symlink at .kit-new must be preserved and never written through.
	for _, dest := range []string{designSkillDest, modularitySkillDest} {
		t.Run("staging_"+filepath.Base(filepath.Dir(dest)), func(t *testing.T) {
			target := t.TempDir()
			outsideStaged := filepath.Join(t.TempDir(), "staged.kit-new")
			skillDir := filepath.Join(target, filepath.FromSlash(filepath.Dir(dest)))
			if err := os.MkdirAll(skillDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# local\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outsideStaged, filepath.Join(skillDir, "SKILL.md.kit-new")); err != nil {
				t.Fatal(err)
			}
			_, code, rep := runWithSkills(t, target, "strict", true, true)
			if code != 1 {
				t.Fatalf("symlink .kit-new apply code=%d, want 1", code)
			}
			if got := actionOf(t, rep, dest); got != ActionKitNewPreserve {
				t.Fatalf("symlink .kit-new action=%s, want kit-new-preserve", got)
			}
			if _, err := os.Lstat(outsideStaged); !os.IsNotExist(err) {
				t.Fatalf("symlink .kit-new was followed outside target: err=%v", err)
			}
		})
	}
}

func TestSkillsNonDirAncestorAbortsBeforeAnyWrite(t *testing.T) {
	for _, blocker := range []string{".agents", ".agents/skills", ".agents/skills/gek-review", ".agents/skills/gek-modularity"} {
		t.Run(blocker, func(t *testing.T) {
			target := t.TempDir()
			full := filepath.Join(target, filepath.FromSlash(blocker))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("not a dir\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, code, err := Run(context.Background(), Options{
				Target:  target,
				Profile: "strict",
				Skills:  true,
				Apply:   true,
			})
			if err == nil || code != 2 {
				t.Fatalf("want exit 2 for non-dir ancestor %s, got code=%d err=%v", blocker, code, err)
			}
			if _, statErr := os.Stat(filepath.Join(target, ".golangci.yml")); !os.IsNotExist(statErr) {
				t.Fatalf(".golangci.yml written despite non-dir ancestor %s", blocker)
			}
		})
	}
}

func TestSkillsDisabledIgnoresSymlinkedDotAgents(t *testing.T) {
	target := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, ".agents")); err != nil {
		t.Fatal(err)
	}
	_, code, rep := runWithSkills(t, target, "strict", false, true)
	if code != 0 {
		t.Fatalf("default adopt with Skills=false should ignore symlinked .agents, got code=%d", code)
	}
	if rep.Counts.Written != 4 {
		t.Fatalf("written=%d, want 4", rep.Counts.Written)
	}
	if files := listFiles(t, outside); len(files) != 0 {
		t.Fatalf("outside dir touched: %v", fileNames(files))
	}
}
