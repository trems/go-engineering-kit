package kitassets_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/archcheck"
	"gopkg.in/yaml.v3"
)

func TestPublicContractModuleAndLegacyBoundaries(t *testing.T) {
	raw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var modulePath string
	direct := map[string]bool{}
	inRequire := false
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if idx := strings.Index(line, "//"); idx >= 0 {
			if strings.Contains(line[idx:], "indirect") {
				continue
			}
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "module "):
			modulePath = strings.TrimSpace(strings.TrimPrefix(line, "module "))
		case line == "require (":
			inRequire = true
		case line == ")":
			inRequire = false
		case inRequire:
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				direct[fields[0]] = true
			}
		case strings.HasPrefix(line, "require "):
			fields := strings.Fields(strings.TrimPrefix(line, "require "))
			if len(fields) >= 2 {
				direct[fields[0]] = true
			}
		}
	}
	const wantModule = "github.com/trems/go-engineering-kit"
	if modulePath != wantModule {
		t.Fatalf("go.mod module = %q, want %q", modulePath, wantModule)
	}
	if len(direct) != 2 || !direct["golang.org/x/tools"] || !direct["gopkg.in/yaml.v3"] {
		t.Fatalf("go.mod direct requires = %v, want strictly golang.org/x/tools and gopkg.in/yaml.v3", direct)
	}

	retiredPaths := []string{
		"scripts",
		"kit-engine",
		"bin/kit-engine",
		"bin/archcheck",
		"kit/go.mod",
		"kit/cmd/release",
		"archcheck/go.mod",
		"archcheck/cmd/archcheck",
	}
	for _, rel := range retiredPaths {
		if _, err := os.Lstat(rel); !os.IsNotExist(err) {
			t.Errorf("retired legacy path %q must remain absent (lstat err=%v)", rel, err)
		}
	}
	matches, err := filepath.Glob("scripts/*.sh")
	if err != nil {
		t.Fatalf("glob scripts/*.sh: %v", err)
	}
	if len(matches) > 0 {
		t.Errorf("retired shell wrappers present: %v", matches)
	}
}

func TestPublicContractEmbeddedSchemasAndTemplates(t *testing.T) {
	for _, profile := range []string{"minimal", "standard", "strict"} {
		t.Run("profile/"+profile, func(t *testing.T) {
			data, err := kitassets.ProfileConfig(profile)
			if err != nil {
				t.Fatalf("ProfileConfig(%s): %v", profile, err)
			}
			var doc struct {
				Version any `yaml:"version"`
			}
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatalf("unmarshal profile %s: %v", profile, err)
			}
			ver, ok := doc.Version.(string)
			if !ok || ver != "2" {
				t.Fatalf("profile %s version = %#v (%T), want string \"2\"", profile, doc.Version, doc.Version)
			}
		})
	}

	for _, rel := range []string{"templates/archcheck.yaml", "profiles/strict/archcheck.yaml"} {
		t.Run("archcheck/"+rel, func(t *testing.T) {
			data, err := kitassets.Assets.ReadFile(rel)
			if err != nil {
				t.Fatalf("read embedded %s: %v", rel, err)
			}
			if err := archcheck.ValidateConfig(data); err != nil {
				t.Fatalf("ValidateConfig(%s): %v", rel, err)
			}
			var doc struct {
				Version any `yaml:"version"`
			}
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatalf("unmarshal %s: %v", rel, err)
			}
			ver, ok := doc.Version.(int)
			if !ok || ver != 1 {
				t.Fatalf("%s version = %#v (%T), want int 1", rel, doc.Version, doc.Version)
			}
		})
	}

	agentsData, err := kitassets.Template("AGENTS.md")
	if err != nil {
		t.Fatalf("Template(AGENTS.md): %v", err)
	}
	lines := bytes.Count(agentsData, []byte{'\n'})
	if len(agentsData) > 0 && agentsData[len(agentsData)-1] != '\n' {
		lines++
	}
	if lines > 110 {
		t.Fatalf("templates/AGENTS.md has %d lines, want <= 110", lines)
	}

	for _, rel := range []string{"ci/gitlab/.gitlab-ci.yml", "ci/github/go-quality.yml"} {
		t.Run("ci-yaml/"+rel, func(t *testing.T) {
			data, err := os.ReadFile(rel)
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			var doc any
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatalf("invalid YAML in %s: %v", rel, err)
			}
			if doc == nil {
				t.Fatalf("%s parsed as empty YAML", rel)
			}
		})
	}
}

func TestPublicContractInventoryDoc(t *testing.T) {
	const docPath = "docs/public-contract.md"
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("missing contract inventory %s: %v", docPath, err)
	}
	text := string(raw)

	requiredTokens := []string{
		// All 19 CLI subcommands on main.
		"`init`", "`doctor`", "`template`", "`diff`", "`review-pack`",
		"`check`", "`verify`", "`audit`", "`compare`", "`check-architecture`",
		"`archcheck`", "`gate-integrity`", "`modules`", "`test`", "`test-race`",
		"`mutate`", "`upgrade`", "`explain`", "`version`",
		// Rule IDs and severities.
		"ARCH001", "ARCH002", "ARCH003", "ARCH004", "ARCH005",
		"unlisted-package",
		"`blocking`", "`advisory`", "`audit`", "`off`",
		// archcheck.yaml keys.
		"exclude_generated", "exclude_tests", "exclude_paths", "protected_packages",
		"ctorbypass", "crossconv", "domainfields", "passthrough", "boundaries",
		"package_layout", "architecture_summary",
		// gek.yaml keys.
		"gek.yaml", "multi_module", "severity_config", "fail_on_advisory",
		"fail_on_gate", "clean_packages",
		// Report formats and compare guarantees.
		"gitlab", "sarif", "summary", "agent", "gek/v1", "comparable: false",
		"schema_version",
		// Retired surfaces and historical boundaries.
		"kit-engine", "check-changes", "scripts/*.sh", "kit/cmd/release",
		"archcheck/go.mod", "kit/go.mod",
		"#6", "#7", "#28", "#29", "#30", "#31",
		// Deliberate update/migration policy.
		"v1.0", "breaking",
		// Linked contract test files owned by Issue #33.
		"kit/internal/cli/contract_test.go",
		"kit/internal/report/contract_test.go",
		"archcheck/public_contract_test.go",
		"kit/internal/projectcfg/contract_test.go",
		"kit/internal/mutate/contract_test.go",
		"kit/internal/reviewpack/contract_test.go",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(text, tok) {
			t.Errorf("%s missing required contract token %q", docPath, tok)
		}
	}

	verifyMarkdownLinksAndAnchors(t, docPath, text)
	verifyCitedTestFunctions(t, docPath, text)
}

func verifyMarkdownLinksAndAnchors(t *testing.T, docPath, text string) {
	t.Helper()
	linkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+)\)`)
	baseDir := filepath.Dir(docPath)
	for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
		target := m[1]
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
			continue
		}
		pathPart, anchor, hasAnchor := strings.Cut(target, "#")
		resolved := docPath
		if pathPart != "" {
			resolved = filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(pathPart)))
		}
		info, err := os.Stat(resolved)
		if err != nil {
			t.Errorf("%s: broken relative link %q (resolved %q): %v", docPath, target, resolved, err)
			continue
		}
		if hasAnchor && anchor != "" && !info.IsDir() && strings.HasSuffix(resolved, ".md") {
			targetRaw, err := os.ReadFile(resolved)
			if err != nil {
				t.Errorf("%s: read anchor target %q: %v", docPath, resolved, err)
				continue
			}
			anchors := markdownHeadingAnchors(string(targetRaw))
			if !anchors[anchor] {
				t.Errorf("%s: missing markdown anchor #%s in %s", docPath, anchor, resolved)
			}
		}
	}
}

func markdownHeadingAnchors(md string) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	inFence := false
	for _, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(trim, "#") {
			continue
		}
		heading := strings.TrimLeft(trim, "#")
		if heading == "" || heading[0] != ' ' {
			continue
		}
		slug := slugifyHeading(strings.TrimSpace(heading))
		if slug == "" {
			continue
		}
		if n := seen[slug]; n > 0 {
			anchors[slug+"-"+strconv.Itoa(n)] = true
		}
		seen[slug]++
		anchors[slug] = true
	}
	return anchors
}

func slugifyHeading(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	var b strings.Builder
	prevDash := false
	for _, r := range h {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '-' || r == '_':
			if r == '_' {
				b.WriteRune('_')
				prevDash = false
			} else if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func verifyCitedTestFunctions(t *testing.T, docPath, text string) {
	t.Helper()
	testRe := regexp.MustCompile(`\b(Test[A-Z][A-Za-z0-9_]*)\b`)
	goLinkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+\.go)(?:#[^)\s]*)?\)`)
	cited := map[string]bool{}
	for _, m := range testRe.FindAllStringSubmatch(text, -1) {
		cited[m[1]] = true
	}
	if len(cited) == 0 {
		t.Fatalf("%s must cite at least one executable Test* function name", docPath)
	}

	byFile, defined := collectRepoTestFunctions(t)
	for name := range cited {
		if !defined[name] {
			t.Errorf("%s cites unknown test function %q", docPath, name)
		}
	}

	// Within each markdown paragraph (separated by blank lines or list items),
	// if exactly one *_test.go file is linked, every cited Test* name in that
	// paragraph must live in that linked file (catches wrapped mis-citations).
	baseDir := filepath.Dir(docPath)
	var paraLines []string
	var paraStart int
	flushPara := func() {
		if len(paraLines) == 0 {
			return
		}
		block := strings.Join(paraLines, "\n")
		goLinks := goLinkRe.FindAllStringSubmatch(block, -1)
		if len(goLinks) == 1 {
			target := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(goLinks[0][1])))
			if strings.HasSuffix(target, "_test.go") {
				funcsInFile := byFile[filepath.ToSlash(target)]
				for _, m := range testRe.FindAllStringSubmatch(block, -1) {
					if !funcsInFile[m[1]] {
						t.Errorf("%s:%d cites %s alongside %s, but %s is not defined in that file", docPath, paraStart, m[1], target, m[1])
					}
				}
			}
		}
		paraLines = paraLines[:0]
	}
	for i, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") || strings.HasPrefix(trim, "|") {
			flushPara()
			if trim == "" {
				continue
			}
		}
		if len(paraLines) == 0 {
			paraStart = i + 1
		}
		paraLines = append(paraLines, line)
	}
	flushPara()
}

func collectRepoTestFunctions(t *testing.T) (map[string]map[string]bool, map[string]bool) {
	t.Helper()
	byFile := map[string]map[string]bool{}
	defined := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		norm := filepath.ToSlash(filepath.Clean(path))
		if byFile[norm] == nil {
			byFile[norm] = map[string]bool{}
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if strings.HasPrefix(fn.Name.Name, "Test") {
				defined[fn.Name.Name] = true
				byFile[norm][fn.Name.Name] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan repo test functions: %v", err)
	}
	return byFile, defined
}
