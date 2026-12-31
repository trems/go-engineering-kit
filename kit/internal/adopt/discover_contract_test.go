package adopt

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/internal/pathmatch"
	"gopkg.in/yaml.v3"
)

type discoverProposal struct {
	Destination string `json:"destination"`
	Content     string `json:"content"`
}

type discoverReport struct {
	Actions  []actionEntry      `json:"actions"`
	Warnings []string           `json:"warnings"`
	Counts   counts             `json:"counts"`
	Configs  []discoverProposal `json:"discovered_configs"`
}

type discoverBoundary struct {
	Name   string   `yaml:"name"`
	From   []string `yaml:"from"`
	Deny   []string `yaml:"deny_imports"`
	Allow  []string `yaml:"allow_imports"`
	Reason string   `yaml:"reason"`
}

type discoverDoc struct {
	Protected  []string           `yaml:"protected_packages"`
	Boundaries []discoverBoundary `yaml:"boundaries"`
}

func discoverWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func discoverRun(t *testing.T, target string, apply bool) (string, int, discoverReport) {
	t.Helper()
	out, code, err := Run(t.Context(), Options{Target: target, Profile: "strict", Discover: true, Apply: apply, Format: "json"})
	if err != nil {
		t.Fatalf("discover: code=%d err=%v", code, err)
	}
	var rep discoverReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return out, code, rep
}

func discoverConfig(t *testing.T, rep discoverReport, dest string) (string, discoverDoc) {
	t.Helper()
	for _, proposal := range rep.Configs {
		if proposal.Destination != dest {
			continue
		}
		if err := archcheck.ValidateConfig([]byte(proposal.Content)); err != nil {
			t.Fatalf("%s: %v\n%s", dest, err, proposal.Content)
		}
		var doc discoverDoc
		if err := yaml.Unmarshal([]byte(proposal.Content), &doc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(proposal.Content, "#") || !strings.Contains(strings.ToLower(proposal.Content), "review") {
			t.Fatalf("missing review comments: %s", proposal.Content)
		}
		var got, strict map[string]any
		if err := yaml.Unmarshal([]byte(proposal.Content), &got); err != nil {
			t.Fatal(err)
		}
		base, err := kitassets.StrictArchcheckConfig()
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(base, &strict); err != nil {
			t.Fatal(err)
		}
		for key, want := range strict {
			if key == "protected_packages" || key == "boundaries" {
				continue
			}
			if !reflect.DeepEqual(got[key], want) {
				t.Fatalf("strict default %s changed: got=%v want=%v", key, got[key], want)
			}
		}
		if _, ok := got["package_layout"]; ok {
			t.Fatal("discovery must not enable package_layout")
		}
		return proposal.Content, doc
	}
	t.Fatalf("no proposal %s in %+v", dest, rep.Configs)
	return "", discoverDoc{}
}

func discoverMatches(patterns []string, pkg string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return pathmatch.Match(p, pkg) })
}

func discoverAssertDomain(t *testing.T, doc discoverDoc, domain string, denied ...string) {
	t.Helper()
	for _, pkg := range []string{domain, domain + "/child"} {
		if !discoverMatches(doc.Protected, pkg) {
			t.Fatalf("domain %s not protected: %v", pkg, doc.Protected)
		}
	}
	seen := map[string]bool{}
	var domainDenials []string
	for _, b := range doc.Boundaries {
		if b.Name == "" || b.Reason == "" || len(b.From) == 0 || len(b.Deny) == 0 || seen[b.Name] {
			t.Fatalf("invalid boundary: %+v", b)
		}
		seen[b.Name] = true
		if discoverMatches(b.From, domain) {
			if !discoverMatches(b.From, domain+"/child") {
				t.Fatalf("boundary misses domain descendants: %+v", b)
			}
			domainDenials = append(domainDenials, b.Deny...)
		}
	}
	for _, pkg := range append([]string{"database/sql", "net/http", "os/exec"}, denied...) {
		if !discoverMatches(domainDenials, pkg) {
			t.Fatalf("domain %s does not deny %s: %v", domain, pkg, domainDenials)
		}
	}
}

func TestDiscoverFixturePreviews(t *testing.T) {
	for _, tc := range []struct {
		fixture, domain string
		denied          []string
	}{
		{"layered-service", "internal/domain", []string{"internal/service", "internal/storage", "internal/transport", "cmd"}},
		{"nonstandard-layout", "pkg/core", []string{"adapters/pg", "api/http", "cmd"}},
		{"small-cli", "", nil},
		{"brownfield-legacy", "", nil},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			target := t.TempDir()
			if err := os.CopyFS(target, os.DirFS(filepath.Join("..", "..", "..", "fixtures", tc.fixture))); err != nil {
				t.Fatal(err)
			}
			before := listFiles(t, target)
			out, code, rep := discoverRun(t, target, false)
			if code != 0 || rep.Counts.Written != 0 || len(rep.Configs) != 1 {
				t.Fatalf("code=%d rep=%+v", code, rep)
			}
			content, doc := discoverConfig(t, rep, "archcheck.yaml")
			if tc.domain == "" {
				if doc.Protected == nil || doc.Boundaries == nil || len(doc.Protected) != 0 || len(doc.Boundaries) != 0 {
					t.Fatalf("no-domain fallback: %+v", doc)
				}
				if !strings.Contains(strings.ToLower(strings.Join(rep.Warnings, " ")), "domain") {
					t.Fatal("missing no-domain warning")
				}
			} else {
				prefix := "example.com/fixtures/" + tc.fixture + "/"
				var denied []string
				for _, d := range tc.denied {
					denied = append(denied, prefix+d, prefix+d+"/child")
				}
				discoverAssertDomain(t, doc, prefix+tc.domain, denied...)
			}
			text, textCode, err := Run(t.Context(), Options{Target: target, Profile: "strict", Discover: true})
			if err != nil || textCode != 0 || !strings.Contains(text, "archcheck.yaml") || !strings.Contains(text, content) {
				t.Fatalf("incomplete text preview: %d %v\n%s", textCode, err, text)
			}
			again, _, _ := discoverRun(t, target, false)
			if out != again {
				t.Fatal("same tree produced different JSON")
			}
			if !reflect.DeepEqual(before, listFiles(t, target)) {
				t.Fatal("preview changed target")
			}
		})
	}
}

func TestDiscoverModuleOwnershipAndServiceBoundary(t *testing.T) {
	for _, container := range []bool{false, true} {
		t.Run(map[bool]string{true: "container", false: "root-module"}[container], func(t *testing.T) {
			target := t.TempDir()
			if !container {
				discoverWrite(t, target, "go.mod", "module example.com/parent\n\ngo 1.26.0\n")
				for _, dir := range []string{"internal/domain", "internal/service", "internal/transport"} {
					discoverWrite(t, target, dir+"/x.go", "package p\n")
				}
			}
			discoverWrite(t, target, "nested/go.mod", "module example.org/child\n\ngo 1.26.0\n")
			for _, dir := range []string{"pkg/model", "usecase", "http", "score", "application", "repository"} {
				discoverWrite(t, target, "nested/"+dir+"/x.go", "package p\n")
			}
			_, _, rep := discoverRun(t, target, false)
			wantConfigs := 2
			if container {
				wantConfigs = 1
			}
			if len(rep.Configs) != wantConfigs {
				t.Fatalf("configs=%+v", rep.Configs)
			}
			_, child := discoverConfig(t, rep, "nested/archcheck.yaml")
			discoverAssertDomain(t, child, "example.org/child/pkg/model", "example.org/child/usecase", "example.org/child/http")
			foundService := false
			for _, b := range child.Boundaries {
				if discoverMatches(b.From, "example.org/child/usecase") && discoverMatches(b.Deny, "example.org/child/http") {
					foundService = true
				}
			}
			if !foundService {
				t.Fatal("no service-no-transport boundary")
			}
			for _, b := range child.Boundaries {
				for _, path := range append(append([]string{}, b.From...), b.Deny...) {
					if strings.Contains(path, "parent") || strings.Contains(path, "score") || strings.Contains(path, "application") || strings.Contains(path, "repository") {
						t.Fatalf("wrong ownership/segment: %s", path)
					}
				}
			}
			if !container {
				content, parent := discoverConfig(t, rep, "archcheck.yaml")
				discoverAssertDomain(t, parent, "example.com/parent/internal/domain", "example.com/parent/internal/service", "example.com/parent/internal/transport")
				if strings.Contains(content, "example.org/child") || strings.Contains(content, "parent/nested") {
					t.Fatal("nested packages attributed to parent")
				}
			} else {
				for _, a := range rep.Actions {
					if a.File == "archcheck.yaml" {
						t.Fatal("fabricated container-root config")
					}
				}
			}
			_, code, applied := discoverRun(t, target, true)
			if code != 0 {
				t.Fatalf("apply=%d", code)
			}
			for _, cfg := range applied.Configs {
				data, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(cfg.Destination)))
				if err != nil || string(data) != cfg.Content {
					t.Fatalf("applied config differs: %s %v", cfg.Destination, err)
				}
			}
			if _, err := os.Stat(filepath.Join(target, "nested", "AGENTS.md")); !os.IsNotExist(err) {
				t.Fatal("non-config assets copied into module")
			}
			before := listFiles(t, target)
			_, code, repeat := discoverRun(t, target, true)
			if code != 0 || repeat.Counts.Written != 0 || !reflect.DeepEqual(before, listFiles(t, target)) {
				t.Fatal("repeat apply not idempotent")
			}
		})
	}
}

func TestDiscoverSegmentsSkipsAndStableOrdering(t *testing.T) {
	build := func(reverse bool) string {
		t.Helper()
		target := t.TempDir()
		discoverWrite(t, target, "go.mod", "module example.com/layout\n\ngo 1.26.0\n")
		dirs := []string{"z/domain", "a/core", "model", "service", "transport", "vendor/domain", "testdata/core", "node_modules/model", ".git/domain", "score", "models", "domainish", "empty/domain"}
		if reverse {
			slices.Reverse(dirs)
		}
		for _, dir := range dirs {
			if dir == "empty/domain" {
				if err := os.MkdirAll(filepath.Join(target, dir), 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			discoverWrite(t, target, dir+"/x.go", "package p\n")
		}
		outside := t.TempDir()
		discoverWrite(t, outside, "domain/x.go", "package p\n")
		discoverWrite(t, outside, "go.mod", "module outside.invalid/domain\n")
		if err := os.Symlink(outside, filepath.Join(target, "linked")); err != nil {
			t.Fatal(err)
		}
		_, _, rep := discoverRun(t, target, false)
		if len(rep.Configs) != 1 {
			t.Fatalf("symlinked module followed: %+v", rep.Configs)
		}
		content, doc := discoverConfig(t, rep, "archcheck.yaml")
		for _, d := range []string{"z/domain", "a/core", "model"} {
			discoverAssertDomain(t, doc, "example.com/layout/"+d, "example.com/layout/service", "example.com/layout/transport")
		}
		for _, d := range []string{"vendor/domain", "testdata/core", "node_modules/model", ".git/domain", "score", "models", "domainish", "empty/domain", "linked/domain"} {
			if discoverMatches(doc.Protected, "example.com/layout/"+d) {
				t.Fatalf("unexpected protection: %s", d)
			}
		}
		if strings.Contains(content, target) || strings.Contains(content, outside) || strings.Contains(content, "outside.invalid") {
			t.Fatal("machine/external paths in YAML")
		}
		if !slices.IsSorted(doc.Protected) {
			t.Fatal("protected roots not sorted")
		}
		for _, b := range doc.Boundaries {
			if !slices.IsSorted(b.From) || !slices.IsSorted(b.Deny) {
				t.Fatalf("patterns not sorted: %+v", b)
			}
		}
		return content
	}
	if a, b := build(false), build(true); a != b {
		t.Fatalf("traversal order changed YAML\n%s\n%s", a, b)
	}
}

func TestDiscoverStrictOnlyAndNormalInitCompatibility(t *testing.T) {
	for _, profile := range []string{"minimal", "standard", ""} {
		target := t.TempDir()
		before := listFiles(t, target)
		_, code, err := Run(context.Background(), Options{Target: target, Profile: profile, Discover: true, Apply: true})
		if code != 2 || err == nil || !reflect.DeepEqual(before, listFiles(t, target)) {
			t.Fatalf("profile=%q code=%d err=%v", profile, code, err)
		}
	}
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/core\n")
	discoverWrite(t, target, "pkg/core/x.go", "package core\n")
	out, code, err := Run(t.Context(), Options{Target: target, Profile: "strict", Apply: true, Format: "json"})
	if err != nil || code != 0 {
		t.Fatalf("normal init: %d %v", code, err)
	}
	if strings.Contains(out, "discovered_configs") {
		t.Fatal("normal init JSON changed")
	}
	data, err := os.ReadFile(filepath.Join(target, "archcheck.yaml"))
	if err != nil || string(data) != embedded(t, "strict", "archcheck.yaml") {
		t.Fatal("normal init payload changed")
	}
}

func TestDiscoverOfflineWithOptionalSkills(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/offline\n\ngo 1.26.0\nrequire unreachable.invalid/dependency v1.0.0\n")
	discoverWrite(t, target, "pkg/core/x.go", "package core\nimport _ \"unreachable.invalid/dependency\"\n")
	t.Setenv("PATH", t.TempDir())
	out, code, err := Run(t.Context(), Options{Target: target, Profile: "strict", Discover: true, Skills: true, Apply: true, Format: "json"})
	if err != nil || code != 0 {
		t.Fatalf("offline discover+skills: code=%d err=%v\n%s", code, err, out)
	}
	for _, rel := range []string{".agents/skills/gek-review/SKILL.md", ".agents/skills/gek-design/SKILL.md", ".agents/skills/gek-modularity/SKILL.md"} {
		if data, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(rel))); err != nil || len(data) == 0 {
			t.Fatalf("missing optional skill %s: %v", rel, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(target, "archcheck.yaml"))
	if err != nil || !strings.Contains(string(data), "example.com/offline/pkg/core") {
		t.Fatal("offline skills adoption lost tailored config")
	}
}
