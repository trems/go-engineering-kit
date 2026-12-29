package gate

import (
	"path/filepath"
	"strings"
	"testing"
)

func hasTag(findings []Finding, tag string) bool {
	for _, f := range findings {
		if f.Tag == tag {
			return true
		}
	}
	return false
}

func TestPackageLayoutAllowlistGateIntegrity(t *testing.T) {
	t.Run("multiline block-list addition with unchanged key emits EXEMPTION-WIDEN", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "**/internal/domain/**"
    - "**/internal/service/**"
`)
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "add layout")

		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "**/internal/domain/**"
    - "**/internal/service/**"
    - "**/internal/helpers/**"
`)
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if !hasTag(findings, "GATE-CONFIG") {
			t.Errorf("expected GATE-CONFIG, got %+v", findings)
		}
		if !hasTag(findings, "EXEMPTION-WIDEN") {
			t.Errorf("expected EXEMPTION-WIDEN for block-list addition with unchanged key, got %+v", findings)
		}
	})

	t.Run("inline-list addition and wildcard addition emit EXEMPTION-WIDEN", func(t *testing.T) {
		for name, after := range map[string]string{
			"inline-add":   "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/internal/domain/**\", \"**/internal/helpers/**\"]\n",
			"wildcard-add": "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**\"]\n",
		} {
			t.Run(name, func(t *testing.T) {
				repo := initRepo(t)
				write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/internal/domain/**\"]\n")
				gitRun(t, repo, "add", "archcheck.yaml")
				gitRun(t, repo, "commit", "-qm", "base layout")

				write(t, filepath.Join(repo, "archcheck.yaml"), after)
				findings, err := Collect(t.Context(), Options{Repo: repo})
				if err != nil {
					t.Fatal(err)
				}
				if !hasTag(findings, "GATE-CONFIG") || !hasTag(findings, "EXEMPTION-WIDEN") {
					t.Errorf("expected GATE-CONFIG and EXEMPTION-WIDEN, got %+v", findings)
				}
			})
		}
	})

	t.Run("disabling layout and lowering severity remain visible", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "**/internal/domain/**"
`)
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "base layout")

		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
package_layout:
  enabled: false
  severity: off
  allowed_packages:
    - "**/internal/domain/**"
`)
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"GATE-CONFIG", "ANALYZER-DISABLED", "SEVERITY-DOWNGRADE"} {
			if !hasTag(findings, want) {
				t.Errorf("expected %s, got %+v", want, findings)
			}
		}

		revert(t, repo)
		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
package_layout:
  enabled: true
  severity: advisory
  allowed_packages:
    - "**/internal/domain/**"
`)
		findings, err = Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if !hasTag(findings, "GATE-CONFIG") || !hasTag(findings, "SEVERITY-DOWNGRADE") {
			t.Errorf("expected GATE-CONFIG and SEVERITY-DOWNGRADE, got %+v", findings)
		}
	})

	t.Run("pure block-list and inline-list removals do not emit EXEMPTION-WIDEN", func(t *testing.T) {
		for _, tc := range []struct {
			name, before, after string
		}{
			{
				name: "block removal",
				before: `version: 1
package_layout:
  enabled: true
  allowed_packages:
    - "**/internal/domain/**"
    - "**/internal/helpers/**"
`,
				after: `version: 1
package_layout:
  enabled: true
  allowed_packages:
    - "**/internal/domain/**"
`,
			},
			{
				name:   "inline removal",
				before: "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/internal/domain/**\", \"**/internal/helpers/**\"]\n",
				after:  "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/internal/domain/**\"]\n",
			},
			{
				name:   "quote style change only",
				before: "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: ['**/internal/domain/**']\n",
				after:  "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/internal/domain/**\"]\n",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := initRepo(t)
				write(t, filepath.Join(repo, "archcheck.yaml"), tc.before)
				gitRun(t, repo, "add", "archcheck.yaml")
				gitRun(t, repo, "commit", "-qm", "base layout")

				write(t, filepath.Join(repo, "archcheck.yaml"), tc.after)
				findings, err := Collect(t.Context(), Options{Repo: repo})
				if err != nil {
					t.Fatal(err)
				}
				if !hasTag(findings, "GATE-CONFIG") {
					t.Errorf("expected GATE-CONFIG, got %+v", findings)
				}
				if hasTag(findings, "EXEMPTION-WIDEN") {
					t.Errorf("unexpected EXEMPTION-WIDEN for %s: %+v", tc.name, findings)
				}
			})
		}
	})

	t.Run("unrelated YAML lists do not emit EXEMPTION-WIDEN", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
boundaries:
  - name: domain-no-infra
    from:
      - "**/domain"
    deny_imports:
      - "database/sql"
`)
		write(t, filepath.Join(repo, "other.yaml"), "other:\n  allowed_packages:\n    - \"a\"\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "base")

		write(t, filepath.Join(repo, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
  - "**/core"
boundaries:
  - name: domain-no-infra
    from:
      - "**/domain"
      - "**/core"
    deny_imports:
      - "database/sql"
`)
		write(t, filepath.Join(repo, "other.yaml"), "other:\n  allowed_packages:\n    - \"a\"\n    - \"b\"\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if hasTag(findings, "EXEMPTION-WIDEN") {
			t.Errorf("unrelated YAML list edit must not trigger EXEMPTION-WIDEN: %+v", findings)
		}
		if !hasTag(findings, "GATE-CONFIG") {
			t.Errorf("archcheck.yaml edit must still emit GATE-CONFIG: %+v", findings)
		}
	})

	t.Run("adding package_layout block with allowlist in archcheck.yaml emits EXEMPTION-WIDEN", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\n")
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "base")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n")
		out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
		if err != nil || code != 1 {
			t.Fatalf("code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, "EXEMPTION-WIDEN") || !strings.Contains(out, "GATE-CONFIG") {
			t.Fatalf("expected EXEMPTION-WIDEN and GATE-CONFIG in:\n%s", out)
		}
	})

	t.Run("multi-pattern inline addition points at allowlist line without line 0 or bogus lines", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\n")
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "base")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/a/**\", \"**/b/**\", \"**/c/**\"]\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var widen []Finding
		for _, f := range findings {
			if f.Tag == "EXEMPTION-WIDEN" {
				widen = append(widen, f)
			}
		}
		if len(widen) != 1 || widen[0].Line != 4 {
			t.Fatalf("expected 1 EXEMPTION-WIDEN at line 4, got %+v", widen)
		}
	})

	t.Run("brand-new staged archcheck config emits EXEMPTION-WIDEN in default worktree mode", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, ".archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n")
		gitRun(t, repo, "add", ".archcheck.yaml")

		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if !hasTag(findings, "GATE-CONFIG") || !hasTag(findings, "EXEMPTION-WIDEN") {
			t.Fatalf("expected GATE-CONFIG and EXEMPTION-WIDEN for newly staged .archcheck.yaml, got %+v", findings)
		}
	})

	t.Run("duplicate identical pattern does not emit EXEMPTION-WIDEN", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n")
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "base")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n    - \"**/domain/**\"\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if hasTag(findings, "EXEMPTION-WIDEN") {
			t.Fatalf("duplicate identical pattern must not trigger EXEMPTION-WIDEN: %+v", findings)
		}
	})

	t.Run("line attribution picks sequence item line over comment or reason mentioning pattern", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n")
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "base")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  reason: \"allow **/helpers/** temporarily\"\n  allowed_packages:\n    - \"**/domain/**\"\n    - \"**/helpers/**\"\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var widen []Finding
		for _, f := range findings {
			if f.Tag == "EXEMPTION-WIDEN" {
				widen = append(widen, f)
			}
		}
		if len(widen) != 1 || widen[0].Line != 7 {
			t.Fatalf("expected EXEMPTION-WIDEN at sequence item line 7, got %+v", widen)
		}
	})

	t.Run("base plus working tree compares branch-added config against mergeBase not HEAD", func(t *testing.T) {
		repo := initRepo(t)
		base := gitRun(t, repo, "rev-parse", "HEAD")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/committed/**\"\n")
		gitRun(t, repo, "add", "archcheck.yaml")
		gitRun(t, repo, "commit", "-qm", "branch adds config")

		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/committed/**\"\n    - \"**/wt/**\"\n")
		findings, err := Collect(t.Context(), Options{
			Repo:                  repo,
			Base:                  base,
			IncludeWorkingTree:    true,
			IncludeWorkingTreeSet: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, f := range findings {
			if f.Tag == "EXEMPTION-WIDEN" {
				texts = append(texts, f.Text)
			}
		}
		joined := strings.Join(texts, "\n")
		if !strings.Contains(joined, "**/committed/**") || !strings.Contains(joined, "**/wt/**") {
			t.Fatalf("expected both committed and WT patterns flagged against mergeBase, got %+v", findings)
		}
	})

	t.Run("base plus working tree staged-new config emits EXEMPTION-WIDEN", func(t *testing.T) {
		repo := initRepo(t)
		base := gitRun(t, repo, "rev-parse", "HEAD")

		write(t, filepath.Join(repo, ".archcheck.yaml"), "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages:\n    - \"**/domain/**\"\n")
		gitRun(t, repo, "add", ".archcheck.yaml")

		findings, err := Collect(t.Context(), Options{
			Repo:                  repo,
			Base:                  base,
			IncludeWorkingTree:    true,
			IncludeWorkingTreeSet: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !hasTag(findings, "GATE-CONFIG") || !hasTag(findings, "EXEMPTION-WIDEN") {
			t.Fatalf("expected GATE-CONFIG and EXEMPTION-WIDEN for staged-new .archcheck.yaml under --base+WT, got %+v", findings)
		}
	})
}
