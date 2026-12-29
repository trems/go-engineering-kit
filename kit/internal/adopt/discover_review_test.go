package adopt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverServiceBoundaryOnlyTargetsTransport(t *testing.T) {
	for _, transport := range []bool{false, true} {
		t.Run(map[bool]string{false: "storage-only", true: "with-transport"}[transport], func(t *testing.T) {
			target := t.TempDir()
			discoverWrite(t, target, "go.mod", "module example.com/service\n\ngo 1.26.0\n")
			for _, dir := range []string{"internal/domain", "internal/service", "internal/storage"} {
				discoverWrite(t, target, dir+"/x.go", "package p\n")
			}
			if transport {
				discoverWrite(t, target, "internal/transport/x.go", "package transport\n")
			}
			_, _, rep := discoverRun(t, target, false)
			_, doc := discoverConfig(t, rep, "archcheck.yaml")
			serviceRules := 0
			for _, b := range doc.Boundaries {
				if !discoverMatches(b.From, "example.com/service/internal/service") {
					continue
				}
				serviceRules++
				if discoverMatches(b.Deny, "example.com/service/internal/storage") {
					t.Fatal("service-no-transport must not silently forbid storage")
				}
				if !discoverMatches(b.Deny, "example.com/service/internal/transport") {
					t.Fatal("service boundary misses recognized transport")
				}
			}
			want := 0
			if transport {
				want = 1
			}
			if serviceRules != want {
				t.Fatalf("service rules=%d want=%d", serviceRules, want)
			}
		})
	}
}

func TestDiscoverRejectsTargetSymlinkBeforeModuleReads(t *testing.T) {
	outside := t.TempDir()
	discoverWrite(t, outside, "go.mod", "not a module directive\n")
	link := filepath.Join(t.TempDir(), "target")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	_, code, err := Run(t.Context(), Options{Target: link, Profile: "strict", Discover: true, Apply: true})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "symlinked target") {
		t.Fatalf("target must be rejected before parsing outside module: code=%d err=%v", code, err)
	}
}

func TestDiscoverNestedDomainCanImportOwnChildren(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/overlap\n\ngo 1.26.0\n")
	for _, dir := range []string{"internal/app", "internal/app/domain", "internal/app/domain/sub", "internal/app/service", "internal/app/http"} {
		discoverWrite(t, target, dir+"/x.go", "package p\n")
	}
	_, _, rep := discoverRun(t, target, false)
	_, doc := discoverConfig(t, rep, "archcheck.yaml")
	domain := "example.com/overlap/internal/app/domain"
	discoverAssertDomain(t, doc, domain, "example.com/overlap/internal/app/service", "example.com/overlap/internal/app/http")
	serviceTransport := false
	for _, b := range doc.Boundaries {
		if discoverMatches(b.From, "example.com/overlap/internal/app/service") && discoverMatches(b.Deny, "example.com/overlap/internal/app/http") {
			serviceTransport = true
		}
		if !discoverMatches(b.From, domain) {
			continue
		}
		for _, own := range []string{domain, domain + "/sub"} {
			if discoverMatches(b.Deny, own) && !discoverMatches(b.Allow, own) {
				t.Fatalf("boundary %s forbids domain's own package tree %s", b.Name, own)
			}
		}
		for _, service := range []string{"example.com/overlap/internal/app", "example.com/overlap/internal/app/service"} {
			if !discoverMatches(b.Deny, service) || discoverMatches(b.Allow, service) {
				t.Fatalf("boundary %s lost recognized service denial %s", b.Name, service)
			}
		}
	}
	if !serviceTransport {
		t.Fatal("ancestor app classification hides nested service/transport roots")
	}
}

func TestDiscoverServiceFromDoesNotIncludeNestedTransport(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/overlap\n\ngo 1.26.0\n")
	for _, dir := range []string{"internal/app", "internal/app/domain", "internal/app/service", "internal/app/http", "internal/app/http/sub"} {
		discoverWrite(t, target, dir+"/x.go", "package p\n")
	}
	_, _, rep := discoverRun(t, target, false)
	_, doc := discoverConfig(t, rep, "archcheck.yaml")
	found := false
	for _, b := range doc.Boundaries {
		if !discoverMatches(b.From, "example.com/overlap/internal/app/service") || !discoverMatches(b.Deny, "net/http") {
			continue
		}
		found = true
		for _, role := range []string{"internal/app/domain", "internal/app/http", "internal/app/http/sub"} {
			if discoverMatches(b.From, "example.com/overlap/"+role) {
				t.Fatalf("service boundary applies to non-service role %s", role)
			}
		}
	}
	if !found {
		t.Fatal("missing service boundary")
	}
}

func TestDiscoverPreservesLayerRootAcrossNestedRoleNames(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/layers\n\ngo 1.26.0\n")
	for _, dir := range []string{"cmd/app", "internal/service", "internal/domain/order", "internal/domain/http", "internal/domain/model", "internal/storage/model", "api/http/model", "internal/http/repo"} {
		discoverWrite(t, target, dir+"/x.go", "package p\n")
	}
	_, _, rep := discoverRun(t, target, false)
	_, doc := discoverConfig(t, rep, "archcheck.yaml")
	discoverAssertDomain(t, doc, "example.com/layers/internal/domain", "example.com/layers/cmd/app", "example.com/layers/internal/storage/model", "example.com/layers/api/http/model", "example.com/layers/internal/http/repo")
	for _, notDomain := range []string{"cmd/app", "internal/storage/model", "api/http/model", "internal/http/repo"} {
		if discoverMatches(doc.Protected, "example.com/layers/"+notDomain) {
			t.Fatalf("outer/entry package falsely protected as domain: %s", notDomain)
		}
	}
	if len(doc.Protected) != 1 {
		t.Fatalf("domain root fragmented: %v", doc.Protected)
	}
	for _, b := range doc.Boundaries {
		if discoverMatches(b.From, "example.com/layers/cmd/app") {
			t.Fatalf("entry point incorrectly subject to layer boundary %s", b.Name)
		}
		if discoverMatches(b.From, "example.com/layers/internal/service") && !discoverMatches(b.Deny, "example.com/layers/internal/http/repo") {
			t.Fatal("nested repo name hides transport root")
		}
	}
}

func TestDiscoverServiceContainerPreservesFirstNestedLayer(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/container\n\ngo 1.26.0\n")
	for _, dir := range []string{"internal/app", "internal/app/service", "internal/app/http", "internal/app/http/model", "internal/app/http/repo", "internal/app/domain/entity", "internal/app/domain/model", "internal/app/domain/http", "internal/app/storage/model"} {
		discoverWrite(t, target, dir+"/x.go", "package p\n")
	}
	_, _, rep := discoverRun(t, target, false)
	_, doc := discoverConfig(t, rep, "archcheck.yaml")
	domain := "example.com/container/internal/app/domain"
	discoverAssertDomain(t, doc, domain, "example.com/container/internal/app/http/model", "example.com/container/internal/app/storage/model")
	if len(doc.Protected) != 1 || doc.Protected[0] != domain {
		t.Fatalf("nested role names fragmented/reclassified domain: %v", doc.Protected)
	}
	for _, b := range doc.Boundaries {
		if !discoverMatches(b.From, domain) {
			continue
		}
		for _, outer := range []string{"internal/app/http", "internal/app/http/model", "internal/app/storage/model"} {
			pkg := "example.com/container/" + outer
			if !discoverMatches(b.Deny, pkg) || discoverMatches(b.Allow, pkg) {
				t.Fatalf("domain boundary loses recognized outer denial %s", pkg)
			}
		}
	}
}

func TestDiscoverServiceFromDoesNotIncludeNestedOuter(t *testing.T) {
	target := t.TempDir()
	discoverWrite(t, target, "go.mod", "module example.com/outer\n\ngo 1.26.0\n")
	for _, dir := range []string{"internal/domain", "internal/app", "internal/app/repo", "internal/app/service", "internal/transport"} {
		discoverWrite(t, target, dir+"/x.go", "package p\n")
	}
	_, _, rep := discoverRun(t, target, false)
	_, doc := discoverConfig(t, rep, "archcheck.yaml")
	for _, b := range doc.Boundaries {
		if discoverMatches(b.Deny, "net/http") && discoverMatches(b.From, "example.com/outer/internal/app/repo") {
			t.Fatalf("service boundary %s applies to recognized outer role", b.Name)
		}
	}
}
