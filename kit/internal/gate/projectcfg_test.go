package gate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestGateProtectsGekConfigFilesAndIgnoresUnrelated(t *testing.T) {
	ctx := context.Background()
	cases := []string{
		"gek.yaml",
		".gek.yaml",
		"services/api/gek.yaml",
		"services/api/.gek.yaml",
	}

	for _, rel := range cases {
		t.Run("add_edit_delete_"+rel, func(t *testing.T) {
			repo := initRepo(t)
			// Addition (untracked).
			write(t, filepath.Join(repo, filepath.FromSlash(rel)), "version: 1\n")
			findings, err := Collect(ctx, Options{Repo: repo})
			if err != nil {
				t.Fatalf("collect add: %v", err)
			}
			if !hasGekTag(findings, "GATE-CONFIG", rel) {
				t.Fatalf("expected GATE-CONFIG for added %s, got %+v", rel, findings)
			}

			// Commit baseline, then edit.
			gitRun(t, repo, "add", rel)
			gitRun(t, repo, "commit", "-q", "-m", "add config")
			base := gitRun(t, repo, "rev-parse", "HEAD")

			write(t, filepath.Join(repo, filepath.FromSlash(rel)), "version: 1\nprofile: minimal\n")
			findings, err = Collect(ctx, Options{Repo: repo})
			if err != nil {
				t.Fatalf("collect edit: %v", err)
			}
			if !hasGekTag(findings, "GATE-CONFIG", rel) {
				t.Fatalf("expected GATE-CONFIG for edited %s, got %+v", rel, findings)
			}

			// Deletion.
			if err := os.Remove(filepath.Join(repo, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
			findings, err = Collect(ctx, Options{Repo: repo, Base: base, IncludeWorkingTree: true, IncludeWorkingTreeSet: true})
			if err != nil {
				t.Fatalf("collect delete: %v", err)
			}
			if !hasGekTag(findings, "GATE-CONFIG", rel) {
				t.Fatalf("expected GATE-CONFIG for deleted %s, got %+v", rel, findings)
			}
		})
	}

	// Rename into and out of gek.yaml.
	t.Run("rename_into_and_out", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "notes.yaml"), "version: 1\n")
		gitRun(t, repo, "add", "notes.yaml")
		gitRun(t, repo, "commit", "-q", "-m", "add notes")
		base := gitRun(t, repo, "rev-parse", "HEAD")

		if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "mv", "notes.yaml", "sub/gek.yaml")
		gitRun(t, repo, "commit", "-q", "-m", "rename into gek.yaml")
		findings, err := Collect(ctx, Options{Repo: repo, Base: base})
		if err != nil {
			t.Fatal(err)
		}
		if !hasGekTag(findings, "GATE-CONFIG", "sub/gek.yaml") {
			t.Fatalf("expected GATE-CONFIG for rename into sub/gek.yaml, got %+v", findings)
		}

		base2 := gitRun(t, repo, "rev-parse", "HEAD")
		gitRun(t, repo, "mv", "sub/gek.yaml", "sub/old.yaml")
		gitRun(t, repo, "commit", "-q", "-m", "rename out of gek.yaml")
		findings, err = Collect(ctx, Options{Repo: repo, Base: base2})
		if err != nil {
			t.Fatal(err)
		}
		if !hasGekTag(findings, "GATE-CONFIG", "sub/gek.yaml") {
			t.Fatalf("expected GATE-CONFIG for rename out of sub/gek.yaml, got %+v", findings)
		}
	})

	// Ordinary unrelated files must NOT become protected.
	t.Run("unrelated_files_not_protected", func(t *testing.T) {
		repo := initRepo(t)
		for _, rel := range []string{"ordinary.yaml", "my-gek.yaml", "gek.yaml.bak", "docs/gek.yml"} {
			write(t, filepath.Join(repo, filepath.FromSlash(rel)), "hello: world\n")
		}
		findings, err := Collect(ctx, Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range findings {
			if f.Tag == "GATE-CONFIG" || f.Tag == "GATE-FILE" {
				t.Fatalf("unrelated file became protected: %+v", f)
			}
		}
	})

	// Ignored root and nested gek.yaml / .gek.yaml trigger GITIGNORE-HIDDEN.
	t.Run("gitignore_hidden", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, ".gitignore"), "gek.yaml\n.gek.yaml\n")
		gitRun(t, repo, "add", ".gitignore")
		gitRun(t, repo, "commit", "-q", "-m", "ignore gek configs")

		for _, rel := range []string{"gek.yaml", ".gek.yaml", "nested/gek.yaml", "nested/.gek.yaml"} {
			write(t, filepath.Join(repo, filepath.FromSlash(rel)), "version: 1\n")
		}
		findings, err := Collect(ctx, Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		for _, rel := range []string{"gek.yaml", ".gek.yaml", "nested/gek.yaml", "nested/.gek.yaml"} {
			if !hasGekTag(findings, "GITIGNORE-HIDDEN", rel) {
				t.Fatalf("expected GITIGNORE-HIDDEN for %s, got %+v", rel, findings)
			}
		}
	})

	// Standalone gate works even when gek.yaml is malformed YAML.
	t.Run("standalone_gate_with_malformed_gek_yaml", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "gek.yaml"), "version: [broken\n")
		_, code, err := Run(ctx, Options{Repo: repo, FailOnFindings: true})
		if err != nil {
			t.Fatalf("standalone gate errored on malformed gek.yaml: %v", err)
		}
		if code != 1 {
			t.Fatalf("expected exit 1 (GATE-CONFIG finding), got %d", code)
		}
	})
}

func hasGekTag(findings []Finding, tag, file string) bool {
	for _, f := range findings {
		if f.Tag == tag && f.File == file {
			return true
		}
	}
	return false
}
