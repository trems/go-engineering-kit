package explain

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
	"gopkg.in/yaml.v3"
)

func TestCatalogCoversEmittersAndEmbeddedProfiles(t *testing.T) {
	t.Parallel()
	f, err := parser.ParseFile(token.NewFileSet(), "../gate/gate.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	tags := map[string]bool{}
	pattern := regexp.MustCompile(`^[A-Z]+(-[A-Z]+)+$`)
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err == nil && pattern.MatchString(s) {
			tags[s] = true
		}
		return true
	})
	if len(tags) < 15 {
		t.Fatalf("emitter guard discovered only %d tags", len(tags))
	}
	for id := range tags {
		checkCatalogEntry(t, id, "gate")
	}
	for _, profile := range []string{"minimal", "standard", "strict"} {
		data, err := kitassets.ProfileConfig(profile)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Linters struct {
				Default string   `yaml:"default"`
				Enable  []string `yaml:"enable"`
			} `yaml:"linters"`
		}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			t.Fatal(err)
		}
		ids := cfg.Linters.Enable
		if cfg.Linters.Default == "standard" {
			// golangci-lint 2.16.0 standard defaults, pinned with the profiles.
			ids = append(ids, "errcheck", "govet", "ineffassign", "staticcheck", "unused")
		} else if cfg.Linters.Default != "none" {
			t.Fatalf("unhandled defaults %q", cfg.Linters.Default)
		}
		for _, id := range ids {
			checkCatalogEntry(t, id, "linter")
		}
	}
	for _, id := range strings.Fields("wrapcheck gosec misspell gofmt gocritic dupl gocyclo cyclop funlen unparam dogsled testpackage gochecknoinits godot lll tagliatelle containedctx err113 mnd perfsprint intrange modernize") {
		checkCatalogEntry(t, id, "")
	}
}

func checkCatalogEntry(t *testing.T, id, category string) {
	t.Helper()
	r, ok := Lookup(strings.ToLower(id))
	if !ok {
		t.Errorf("missing catalog entry %s", id)
		return
	}
	for name, value := range map[string]string{"name": r.Name, "summary": r.Summary, "reason": r.Reason, "bad": r.BadExample, "good": r.GoodExample, "fix": r.Fix} {
		if strings.TrimSpace(value) == "" {
			t.Errorf("%s missing %s", id, name)
		}
	}
	if r.BadExample == r.GoodExample {
		t.Errorf("%s examples identical", id)
	}
	if category != "" {
		out, err := Explain(id, "json")
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(out), &obj); err != nil {
			t.Fatal(err)
		}
		if obj["category"] != category {
			t.Errorf("%s category=%v, want %s", id, obj["category"], category)
		}
	}
	for _, format := range []string{"text", "json", "markdown"} {
		out, err := Explain(strings.ToLower(id), format)
		if err != nil || !strings.Contains(out, r.ID) {
			t.Errorf("%s/%s: %v %s", id, format, err, out)
		}
	}
}

func TestCatalogPreservesLegacyOutput(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"text", "json", "markdown"} {
		got, err := RenderList(format)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/legacy-list." + format)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("legacy %s list changed", format)
		}
	}
	for _, r := range List() {
		out, err := Explain("["+r.ID+"]", "json")
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &obj); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"id", "name", "default_severity", "summary", "reason", "bad_example", "good_example", "fix", "config_options"} {
			if _, ok := obj[key]; !ok {
				t.Errorf("%s missing legacy key %s", r.ID, key)
			}
		}
		if _, ok := obj["experimental"]; ok != r.Experimental {
			t.Errorf("%s experimental omission changed", r.ID)
		}
	}
}

func TestGateExplanationCaveats(t *testing.T) {
	t.Parallel()
	for id, fragments := range map[string][]string{
		"BUILD-TAG-ADDED":   {"generated", "header", "platform", "integration"},
		"TEST-FILE-DELETED": {"rename", "runnable"},
		"SUPPRESSION-ADDED": {"3", "unique", "1", "2", "DTO-MARKER", "High", "--strict", "--fail-on-gate"},
	} {
		out, err := Explain(id, "text")
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range fragments {
			if !strings.Contains(strings.ToLower(out), strings.ToLower(fragment)) {
				t.Errorf("%s lacks caveat %q", id, fragment)
			}
		}
	}
	for _, id := range []string{"dupl", "gocyclo", "cyclop", "funlen", "gocognit", "interfacebloat"} {
		r, ok := Lookup(id)
		if !ok {
			t.Errorf("missing %s", id)
			continue
		}
		text := strings.ToLower(r.Reason + " " + r.Fix)
		if !strings.Contains(text, "caller") || !strings.Contains(text, "cohes") {
			t.Errorf("%s must ground advice in cohesion and callers", id)
		}
	}
}

func TestCategorySelectionIncludesLegacyRules(t *testing.T) {
	t.Parallel()
	got, err := ListCategory("ARCHCHECK")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("archcheck category returned %d entries, want 5", len(got))
	}
	for i, r := range got {
		if r.ID != List()[i].ID || r.Category != "archcheck" {
			t.Errorf("category entry %d: %+v", i, r)
		}
	}
}

func TestReviewRegressionCatalogGuidance(t *testing.T) {
	t.Parallel()
	all, err := ListCategory("all")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if (r.Category == "linter" || r.Category == "formatter") && r.DefaultSeverity != "blocking" {
			t.Errorf("%s default severity %s disagrees with runtime blocking default", r.ID, r.DefaultSeverity)
		}
	}
	for _, id := range []string{"nilerr", "BUILD-TAG-ADDED"} {
		r, _ := Lookup(id)
		for _, format := range []string{"text", "markdown"} {
			out, err := Explain(id, format)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.ToLower(out), "category") || !strings.Contains(out, r.Category) {
				t.Errorf("%s/%s omits category", id, format)
			}
			if r.Category == "gate" && format == "markdown" && strings.Contains(out, "```go") {
				t.Errorf("gate examples mislabeled Go")
			}
		}
	}
	for _, id := range []string{"exhaustive", "gochecksumtype"} {
		r, _ := Lookup(id)
		if strings.Contains(r.Fix, "or add") || !strings.Contains(r.Fix, "default") {
			t.Errorf("%s must explain that default does not satisfy shipped profiles: %s", id, r.Fix)
		}
	}
	r, _ := Lookup("gochecknoglobals")
	if strings.Contains(r.Fix, "//nolint:gochecknoglobals") && !strings.Contains(r.Fix, "//nolint:gochecknoglobals //") {
		t.Error("suppression advice lacks required explanation")
	}
	for _, id := range []string{"staticcheck", "gosec", "BARE-NOLINT", "thelper", "bodyclose", "interfacebloat", "tparallel", "dupl", "cyclop", "unused"} {
		r, _ := Lookup(id)
		for _, example := range []string{r.BadExample, r.GoodExample} {
			if strings.Contains(example, "? actually") || strings.Contains(example, "...") {
				t.Errorf("%s unresolved example: %s", id, example)
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "example.go", "package example\n"+example, 0); err == nil {
				continue
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "example.go", "package example\nfunc example() {\n"+example+"\n}", 0); err != nil {
				t.Errorf("%s invalid Go syntax: %v", id, err)
			}
		}
	}
}

func TestReviewExamplesTypeCheck(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"thelper", "BARE-NOLINT", "errcheck", "dupl", "nolintlint", "unused"} {
		r, _ := Lookup(id)
		examples := []string{r.GoodExample}
		if id == "thelper" {
			examples = append(examples, r.BadExample)
		}
		for i, example := range examples {
			prefix := "package example\nimport \"testing\"\nvar _ = testing.Short\ntype User struct {Name string}\n"
			if id == "BARE-NOLINT" || id == "nolintlint" {
				prefix = "package example\nimport \"os\"\nvar _ = os.ErrNotExist\nvar path string\nfunc example() {\n"
				example += "\n}\n"
			}
			if id == "errcheck" {
				prefix = "package example\nimport (\"fmt\"; \"os\")\nvar file *os.File\nvar data string\nfunc example() error {\n"
				example += "\nreturn nil\n}\n"
			}
			if id == "dupl" {
				prefix = "package example\ntype User struct {Name string}\ntype Admin struct {Name string}\nvar ErrEmpty error\nvar db struct {Insert func(string, string) error}\n"
			}
			if id == "unused" {
				prefix = "package example\n"
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "example.go", prefix+example, 0)
			if err != nil {
				t.Errorf("%s example %d parse: %v", id, i, err)
				continue
			}
			cfg := types.Config{Importer: importer.Default()}
			if _, err := cfg.Check("example", fset, []*ast.File{f}, nil); err != nil {
				t.Errorf("%s example %d does not compile: %v", id, i, err)
			}
			if id == "BARE-NOLINT" || id == "nolintlint" {
				fn := f.Decls[len(f.Decls)-1].(*ast.FuncDecl)
				if len(fn.Body.List) != 1 {
					t.Errorf("%s suppression example needs one real unchecked call", id)
					continue
				}
				if _, ok := fn.Body.List[0].(*ast.ExprStmt); !ok {
					t.Errorf("%s directive must suppress the actual unchecked call, not an assignment", id)
				}
				if !strings.Contains(example, "//nolint:errcheck //") {
					t.Errorf("%s suppression lacks linter or reason", id)
				}
			}
		}
	}
}

func TestReviewGateCatalogTracksCurrentPolicy(t *testing.T) {
	t.Parallel()
	for id, fragments := range map[string][]string{
		"GATE-CONFIG":     {"gek.yaml", ".archcheck", ".archcheck.yml", "kit-severity.yml"},
		"EXEMPTION-WIDEN": {"package_layout.allowed_packages"},
	} {
		r, _ := Lookup(id)
		for _, fragment := range fragments {
			if !strings.Contains(r.Summary+" "+r.Fix, fragment) {
				t.Errorf("%s omits policy %s", id, fragment)
			}
		}
	}
	r, _ := Lookup("testpackage")
	for _, example := range []string{r.BadExample, r.GoodExample} {
		if strings.Contains(example, `\n`) || !strings.Contains(example, "\n") {
			t.Errorf("testpackage example needs real newlines: %q", example)
		}
	}
}

func TestReviewExamplesPreserveBehavior(t *testing.T) {
	t.Parallel()
	var source strings.Builder
	source.WriteString("package main\n")
	for _, id := range []string{"staticcheck", "cyclop"} {
		r, _ := Lookup(id)
		for i, example := range []string{r.BadExample, r.GoodExample} {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "example.go", "package example\n"+example, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Decls) != 1 {
				t.Fatalf("%s example needs one function", id)
			}
			fn, ok := f.Decls[0].(*ast.FuncDecl)
			if !ok {
				t.Fatalf("%s example must demonstrate a function repair", id)
			}
			fn.Name.Name = id + strconv.Itoa(i)
			var b bytes.Buffer
			if err := printer.Fprint(&b, fset, fn); err != nil {
				t.Fatal(err)
			}
			source.WriteString(b.String() + "\n")
		}
	}
	source.WriteString(`func main() {
 for _, xs := range [][]int{nil, {}, {1}, {-1, 2}} {
  if staticcheck0(xs) != staticcheck1(xs) { panic("staticcheck repair changed behavior") }
 }
 for n := -1; n <= 101; n++ {
  if cyclop0(n) != cyclop1(n) { panic("cyclop repair changed behavior") }
 }
}`)
	file := filepath.Join(t.TempDir(), "examples.go")
	if err := os.WriteFile(file, []byte(source.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "run", file)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("example repairs must preserve behavior: %v\n%s", err, out)
	}
}
