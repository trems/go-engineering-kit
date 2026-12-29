package explain

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"
)

func TestLookup(t *testing.T) {
	t.Parallel()

	accepted := []string{"ARCH002", "arch002", "[ARCH002]", "[arch002]", "  arch002  ", "[ ARCH002 ]"}
	for _, in := range accepted {
		r, ok := Lookup(in)
		if !ok {
			t.Errorf("Lookup(%q) = false, want true", in)
			continue
		}
		if r.ID != "ARCH002" || r.Name != "crossconv" {
			t.Errorf("Lookup(%q) = (%s, %s), want (ARCH002, crossconv)", in, r.ID, r.Name)
		}
	}

	rejected := []string{"ARCH999", "", "   ", "[ARCH002", "ARCH002]", "[]", "crossconv", "ARCH000"}
	for _, in := range rejected {
		if r, ok := Lookup(in); ok {
			t.Errorf("Lookup(%q) = (%+v, true), want false", in, r)
		}
	}
}

func TestList(t *testing.T) {
	t.Parallel()

	all := List()
	wantIDs := []string{"ARCH001", "ARCH002", "ARCH003", "ARCH004", "ARCH005"}
	if len(all) != len(wantIDs) {
		t.Fatalf("len(List()) = %d, want %d", len(all), len(wantIDs))
	}
	for i, want := range wantIDs {
		r := all[i]
		if r.ID != want {
			t.Errorf("List()[%d].ID = %q, want %q", i, r.ID, want)
		}
		if r.Name == "" || r.DefaultSeverity == "" || r.Summary == "" || r.Reason == "" ||
			r.BadExample == "" || r.GoodExample == "" || r.Fix == "" || len(r.ConfigOptions) == 0 {
			t.Errorf("rule %s has empty required field: %+v", r.ID, r)
		}
	}
	arch005 := all[4]
	if !arch005.Experimental || arch005.DefaultSeverity != "audit" {
		t.Errorf("ARCH005 = (experimental=%v, default_severity=%q), want (true, audit)",
			arch005.Experimental, arch005.DefaultSeverity)
	}

	// Mutating returned slice must not affect subsequent calls.
	all[0].ConfigOptions[0] = "mutated"
	if List()[0].ConfigOptions[0] == "mutated" {
		t.Fatal("List() returned shared backing slice")
	}
}

func TestExplainARCH002Formats(t *testing.T) {
	t.Parallel()

	wantSnippets := []string{
		"ARCH002",
		"crossconv",
		"domain.TaskID(rawID)",
		"domain.ParseTaskID(rawID)",
		"crossconv.allow_to_basic",
		"crossconv.allow_target_packages",
		"crossconv.ignore_tests",
		"crossconv.ignore_types",
		"brownfield",
	}

	for _, format := range []string{"text", "json", "markdown"} {
		out, err := Explain("ARCH002", format)
		if err != nil {
			t.Fatalf("Explain(ARCH002, %q) unexpected error: %v", format, err)
		}
		for _, want := range wantSnippets {
			if !strings.Contains(out, want) {
				t.Errorf("Explain(ARCH002, %q) missing %q", format, want)
			}
		}
		if format == "json" {
			var got Rule
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("Explain(ARCH002, json) invalid JSON: %v\n%s", err, out)
			}
			if got.ID != "ARCH002" || got.Name != "crossconv" || got.DefaultSeverity != "blocking" {
				t.Errorf("unexpected decoded rule: %+v", got)
			}
			if got.Reason == "" || got.BadExample == "" || got.GoodExample == "" || got.Fix == "" {
				t.Errorf("decoded ARCH002 missing detail fields: %+v", got)
			}
		}
	}
}

func TestExplainAllRulesAllFormats(t *testing.T) {
	t.Parallel()

	for _, r := range List() {
		for _, format := range []string{"text", "json", "markdown"} {
			out, err := Explain(r.ID, format)
			if err != nil {
				t.Errorf("Explain(%s, %q) error: %v", r.ID, format, err)
				continue
			}
			if !strings.Contains(out, r.ID) || !strings.Contains(out, r.Name) {
				t.Errorf("Explain(%s, %q) missing ID or name", r.ID, format)
			}
			if format == "json" {
				var got Rule
				if err := json.Unmarshal([]byte(out), &got); err != nil {
					t.Errorf("Explain(%s, json) invalid JSON: %v", r.ID, err)
					continue
				}
				if got.ID != r.ID {
					t.Errorf("Explain(%s, json) decoded ID %q", r.ID, got.ID)
				}
			}
			if format == "markdown" && !strings.Contains(out, "```go") {
				t.Errorf("Explain(%s, markdown) missing fenced go code block", r.ID)
			}
		}
	}
}

func TestRenderListAllFormats(t *testing.T) {
	t.Parallel()

	ids := []string{"ARCH001", "ARCH002", "ARCH003", "ARCH004", "ARCH005"}
	for _, format := range []string{"text", "json", "markdown"} {
		out, err := RenderList(format)
		if err != nil {
			t.Fatalf("RenderList(%q) unexpected error: %v", format, err)
		}
		for _, id := range ids {
			if !strings.Contains(out, id) {
				t.Errorf("RenderList(%q) missing %s", format, id)
			}
		}
		if format == "json" {
			var got []Rule
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("RenderList(json) invalid JSON: %v", err)
			}
			if len(got) != len(ids) {
				t.Errorf("RenderList(json) decoded %d rules, want %d", len(got), len(ids))
			}
		}
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()

	_, err := Explain("ARCH999", "text")
	if err == nil {
		t.Fatal("Explain(ARCH999) expected error, got nil")
	}
	for _, id := range []string{"ARCH001", "ARCH002", "ARCH003", "ARCH004", "ARCH005"} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("unknown-rule error %q missing valid ID %s", err.Error(), id)
		}
	}

	for _, badFmt := range []string{"", "xml", "yaml"} {
		if _, err := Explain("ARCH002", badFmt); err == nil {
			t.Errorf("Explain(ARCH002, %q) expected error, got nil", badFmt)
		} else if !strings.Contains(err.Error(), "text") || !strings.Contains(err.Error(), "json") || !strings.Contains(err.Error(), "markdown") {
			t.Errorf("format error %q should list text, json, markdown", err.Error())
		}
		if _, err := RenderList(badFmt); err == nil {
			t.Errorf("RenderList(%q) expected error, got nil", badFmt)
		}
	}
}

func TestConfigOptionsMatchArchcheckSchema(t *testing.T) {
	t.Parallel()

	yamlKeys := parseArchcheckYAMLKeys(t, "../../../archcheck/internal/config/config.go")
	if len(yamlKeys) == 0 {
		t.Fatal("parsed zero YAML keys from archcheck config.go")
	}

	for _, r := range List() {
		for _, opt := range r.ConfigOptions {
			// Verify every dotted or bare key token before ":" (or comma-separated top-level keys).
			head, _, _ := strings.Cut(opt, ":")
			if strings.Contains(opt, "exclude_generated:") {
				for _, part := range strings.Split(opt, ",") {
					key, _, ok := strings.Cut(strings.TrimSpace(part), ":")
					if !ok {
						continue
					}
					if !yamlKeys[key] {
						t.Errorf("%s references unknown top-level YAML key %q in %q", r.ID, key, opt)
					}
				}
				continue
			}
			key := strings.TrimSpace(head)
			if !yamlKeys[key] {
				t.Errorf("%s references unknown YAML key %q in %q", r.ID, key, opt)
			}
		}
	}
}

func parseArchcheckYAMLKeys(t *testing.T, path string) map[string]bool {
	t.Helper()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	structs := map[string]*ast.StructType{}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			if st, ok := ts.Type.(*ast.StructType); ok {
				structs[ts.Name.Name] = st
			}
		}
	}

	keys := map[string]bool{}
	collectTags(keys, "", structs["Config"], structs)
	return keys
}

func collectTags(out map[string]bool, prefix string, st *ast.StructType, all map[string]*ast.StructType) {
	if st == nil || st.Fields == nil {
		return
	}
	for _, field := range st.Fields.List {
		if field.Tag == nil {
			continue
		}
		tag := strings.Trim(field.Tag.Value, "`")
		yamlTag := reflect.StructTag(tag).Get("yaml")
		name, _, _ := strings.Cut(yamlTag, ",")
		if name == "" || name == "-" {
			continue
		}
		full := name
		if prefix != "" {
			full = prefix + "." + name
		}
		out[full] = true

		switch ft := field.Type.(type) {
		case *ast.Ident:
			if sub, ok := all[ft.Name]; ok {
				collectTags(out, full, sub, all)
			}
		case *ast.StarExpr:
			if id, ok := ft.X.(*ast.Ident); ok {
				if sub, ok := all[id.Name]; ok {
					collectTags(out, full, sub, all)
				}
			}
		case *ast.ArrayType:
			if id, ok := ft.Elt.(*ast.Ident); ok {
				if sub, ok := all[id.Name]; ok {
					collectTags(out, full+"[]", sub, all)
				}
			}
		}
	}
}
