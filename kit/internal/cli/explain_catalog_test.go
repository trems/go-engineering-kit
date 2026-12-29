package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestExplainCatalogCLI(t *testing.T) {
	t.Parallel()
	for _, category := range []string{"all", "archcheck", "gate", "linter"} {
		var out, stderr bytes.Buffer
		args := []string{"explain", "--list", "--category", category, "--format", "json"}
		if code := Run(args, &out, &stderr); code != 0 {
			t.Fatalf("%v: %d %s", args, code, stderr.String())
		}
		var entries []map[string]any
		if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			t.Fatalf("empty %s list", category)
		}
		seen := map[string]bool{}
		for _, entry := range entries {
			id, _ := entry["id"].(string)
			key := strings.ToLower(id)
			if id == "" || seen[key] {
				t.Errorf("empty/duplicate ID %q", id)
			}
			seen[key] = true
			if category != "archcheck" {
				c := entry["category"]
				if c != "archcheck" && c != "gate" && c != "linter" && c != "formatter" {
					t.Errorf("invalid category %v for %s", c, id)
				}
				if category != "all" && c != category {
					t.Errorf("wrong category %v in %s", c, category)
				}
			}
		}
		var again bytes.Buffer
		if code := Run(args, &again, &stderr); code != 0 || again.String() != out.String() {
			t.Fatal("unstable category list")
		}
		if category == "archcheck" {
			var legacy bytes.Buffer
			if code := Run([]string{"explain", "--format=json"}, &legacy, &stderr); code != 0 || legacy.String() != out.String() {
				t.Fatal("archcheck category must preserve legacy list")
			}
		}
		for _, format := range []string{"text", "markdown"} {
			out.Reset()
			if code := Run([]string{"explain", "--category=" + category, "--list", "--format=" + format}, &out, &stderr); code != 0 {
				t.Fatalf("category %s/%s: %s", category, format, stderr.String())
			}
			if category == "all" {
				for _, c := range []string{"archcheck", "gate", "linter"} {
					if !strings.Contains(strings.ToLower(out.String()), c) {
						t.Errorf("group %s missing", c)
					}
				}
			}
		}
	}
	for _, id := range []string{"build-tag-added", "NILERR", "[ARCH004]"} {
		for _, format := range []string{"text", "json", "markdown"} {
			for _, args := range [][]string{{"explain", id, "--format", format}, {"explain", "--format=" + format, id}} {
				var out, stderr bytes.Buffer
				if code := Run(args, &out, &stderr); code != 0 || out.Len() == 0 {
					t.Errorf("%v: %d %s", args, code, stderr.String())
				}
			}
		}
	}
	for _, args := range [][]string{
		{"--category", "gate"}, {"nilerr", "--category", "linter"}, {"--list", "--category", "bogus"},
		{"--list", "--category", "formatter"},
		{"--list", "nilerr"}, {"nilerr", "extra"}, {"unknown"}, {"nilerr", "--format", "xml"},
		{"--list", "--format", "xml"}, {"--list", "--category="},
	} {
		var out, stderr bytes.Buffer
		if code := Run(append([]string{"explain"}, args...), &out, &stderr); code != 2 || stderr.Len() == 0 || out.Len() != 0 {
			t.Errorf("%v: code %d stdout %s stderr %s", args, code, out.String(), stderr.String())
		}
	}
	var noArg, list, stderr bytes.Buffer
	Run([]string{"explain"}, &noArg, &stderr)
	Run([]string{"explain", "--list"}, &list, &stderr)
	if !reflect.DeepEqual(noArg.Bytes(), list.Bytes()) {
		t.Fatal("no-argument listing differs")
	}
}
