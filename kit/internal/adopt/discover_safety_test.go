package adopt

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func discoverModule(t *testing.T, target string) {
	t.Helper()
	discoverWrite(t, target, "nested/go.mod", "module example.com/nested\n\ngo 1.26.0\n")
	discoverWrite(t, target, "nested/pkg/core/x.go", "package core\n")
}

func discoverAction(t *testing.T, rep discoverReport, file string) string {
	t.Helper()
	for _, a := range rep.Actions {
		if a.File == file {
			return a.Action
		}
	}
	t.Fatalf("no action for %s: %+v", file, rep.Actions)
	return ""
}

func TestDiscoverPreservesNestedConfigsAndStaging(t *testing.T) {
	for _, spelling := range []string{"archcheck.yaml", ".archcheck.yaml"} {
		t.Run(spelling, func(t *testing.T) {
			target := t.TempDir()
			discoverModule(t, target)
			rel := "nested/" + spelling
			discoverWrite(t, target, rel, "# local policy\nversion: 1\n")
			_, code, rep := discoverRun(t, target, true)
			if code != 0 {
				t.Fatalf("apply=%d", code)
			}
			wantAction := ActionKitNew
			if strings.HasPrefix(spelling, ".") {
				wantAction = ActionAltKitNew
			}
			if got := discoverAction(t, rep, "nested/archcheck.yaml"); got != wantAction {
				t.Fatalf("action=%s want=%s", got, wantAction)
			}
			content, _ := discoverConfig(t, rep, "nested/archcheck.yaml")
			files := listFiles(t, target)
			if files[rel] != "# local policy\nversion: 1\n" || files["nested/archcheck.yaml.kit-new"] != content {
				t.Fatal("local config lost or tailored bytes not staged")
			}
			if spelling != "archcheck.yaml" {
				if _, err := os.Lstat(filepath.Join(target, "nested/archcheck.yaml")); !os.IsNotExist(err) {
					t.Fatal("alternate config shadowed")
				}
			}
			_, code, repeat := discoverRun(t, target, true)
			if code != 0 || repeat.Counts.Written != 0 {
				t.Fatal("matching staging rewritten")
			}
			discoverWrite(t, target, "nested/archcheck.yaml.kit-new", "# edited staging\n")
			before := listFiles(t, target)
			_, code, preserved := discoverRun(t, target, true)
			if code != 1 || preserved.Counts.Preserved != 1 || !reflect.DeepEqual(before, listFiles(t, target)) {
				t.Fatal("edited staging not preserved")
			}
		})
	}
}

func TestDiscoverSymlinkFilesPreserved(t *testing.T) {
	for _, staging := range []bool{false, true} {
		t.Run(map[bool]string{true: "staging", false: "destination"}[staging], func(t *testing.T) {
			target, outside := t.TempDir(), t.TempDir()
			discoverModule(t, target)
			discoverWrite(t, outside, "policy", "outside unchanged\n")
			rel := "nested/archcheck.yaml"
			if staging {
				discoverWrite(t, target, rel, "local\n")
				rel += ".kit-new"
			}
			if err := os.Symlink(filepath.Join(outside, "policy"), filepath.Join(target, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
			_, code, rep := discoverRun(t, target, true)
			wantCode, wantAction := 0, ActionSkip
			if staging {
				wantCode, wantAction = 1, ActionKitNewPreserve
			}
			if code != wantCode || discoverAction(t, rep, "nested/archcheck.yaml") != wantAction {
				t.Fatalf("code=%d rep=%+v", code, rep)
			}
			if listFiles(t, outside)["policy"] != "outside unchanged\n" {
				t.Fatal("wrote through symlink")
			}
			fi, err := os.Lstat(filepath.Join(target, filepath.FromSlash(rel)))
			if err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Fatal("symlink replaced")
			}
		})
	}
}

func TestDiscoverErrorsAbortWholePlan(t *testing.T) {
	for _, scenario := range []string{"invalid-module", "invalid-generated-pattern", "nested-config-directory", "nested-staging-directory", "symlinked-target", "symlinked-skill-parent", "symlinked-module-file"} {
		t.Run(scenario, func(t *testing.T) {
			target := t.TempDir()
			discoverModule(t, target)
			actual := target
			opts := Options{Target: target, Profile: "strict", Discover: true, Apply: true, Format: "json"}
			switch scenario {
			case "invalid-module":
				discoverWrite(t, target, "nested/go.mod", "go 1.26.0\n")
			case "invalid-generated-pattern":
				discoverWrite(t, target, "nested/go.mod", "module example.com/bad[\n")
			case "nested-config-directory", "nested-staging-directory":
				path := filepath.Join(target, "nested/archcheck.yaml")
				if scenario == "nested-staging-directory" {
					path += ".kit-new"
					discoverWrite(t, target, "nested/archcheck.yaml", "local\n")
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			case "symlinked-target":
				link := filepath.Join(t.TempDir(), "target")
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				opts.Target = link
			case "symlinked-skill-parent":
				outside := t.TempDir()
				if err := os.Symlink(outside, filepath.Join(target, ".agents")); err != nil {
					t.Fatal(err)
				}
				opts.Skills = true
			case "symlinked-module-file":
				outside := t.TempDir()
				discoverWrite(t, outside, "go.mod", "module outside.invalid/domain\n")
				if err := os.Remove(filepath.Join(target, "nested/go.mod")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(outside, "go.mod"), filepath.Join(target, "nested/go.mod")); err != nil {
					t.Fatal(err)
				}
			}
			before := listFiles(t, actual)
			out, code, err := Run(t.Context(), opts)
			if scenario == "nested-config-directory" || scenario == "nested-staging-directory" {
				// Existing non-regular leaves follow adoption's skip/preserve contract.
				if err != nil || code > 1 {
					t.Fatalf("non-regular leaf: code=%d err=%v", code, err)
				}
				return
			}
			if code != 2 || err == nil || out != "" {
				t.Fatalf("must fail before rendering: code=%d err=%v out=%s", code, err, out)
			}
			if !reflect.DeepEqual(before, listFiles(t, actual)) {
				t.Fatal("partial adoption writes on failure")
			}
		})
	}
}

func TestDiscoverNoModuleAndCancelledContext(t *testing.T) {
	target := t.TempDir()
	_, code, rep := discoverRun(t, target, false)
	if code != 0 || len(rep.Configs) != 0 {
		t.Fatalf("no modules: code=%d rep=%+v", code, rep)
	}
	for _, a := range rep.Actions {
		if a.File == "archcheck.yaml" {
			t.Fatal("invented config without module")
		}
	}
	discoverModule(t, target)
	before := listFiles(t, target)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, code, err := Run(ctx, Options{Target: target, Profile: "strict", Discover: true, Apply: true})
	if code != 2 || err == nil || out != "" || !reflect.DeepEqual(before, listFiles(t, target)) {
		t.Fatalf("cancelled discovery: code=%d err=%v", code, err)
	}
}
