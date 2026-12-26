package runner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEnvWithGOFLAGSTagsPreservesQuotedTokens(t *testing.T) {
	env := []string{"PATH=/bin", "GOFLAGS=-mod=readonly -gcflags='all=-N -l'"}
	merged := EnvWithGOFLAGSTags(env, []string{"intg"})
	if got, want := envValue(merged, "GOFLAGS"), "-mod=readonly -gcflags='all=-N -l' -tags=intg"; got != want {
		t.Fatalf("merged GOFLAGS = %q, want %q", got, want)
	}
	// The input env must not be mutated.
	if got := envValue(env, "GOFLAGS"); got != "-mod=readonly -gcflags='all=-N -l'" {
		t.Fatalf("input GOFLAGS mutated: %q", got)
	}
	// No tags: env returned unchanged.
	if got := EnvWithGOFLAGSTags(env, nil); !reflect.DeepEqual(got, env) {
		t.Fatalf("no-tags env changed: %v", got)
	}
}

func TestEnvWithoutGOFLAGSTagsKeepsQuotes(t *testing.T) {
	env := []string{"PATH=/bin", "GOFLAGS=-mod=readonly -tags=intg -gcflags='all=-N -l'"}
	out := EnvWithoutGOFLAGSTags(env)
	if got, want := envValue(out, "GOFLAGS"), "-mod=readonly -gcflags='all=-N -l'"; got != want {
		t.Fatalf("stripped GOFLAGS = %q, want %q", got, want)
	}
	if got := envValue(env, "GOFLAGS"); !strings.Contains(got, "-tags=intg") {
		t.Fatalf("input GOFLAGS mutated: %q", got)
	}
}

func TestTaggedARCH002Blocking(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "domain", "x.go"), "package domain\n")
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "golangci-lint":
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		case "archcheck":
			archJSON := `{"example.com/m/domain":{"crossconv":[{"posn":"domain/x.go:1:1","message":"[ARCH002] crossconv: raw conversion"}]}}`
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", Format: "text", Exec: fe,
		Env: []string{"PATH=/bin", "GOFLAGS=-mod=readonly -gcflags='all=-N -l'"},
	}
	out, code, err := Audit(opts)
	if err != nil || code != 1 {
		t.Fatalf("tagged ARCH002 must block with exit 1: code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "[ARCH002]") || !strings.Contains(out, "BLOCKING") {
		t.Fatalf("ARCH002 must surface as blocking:\n%s", out)
	}
	if !strings.Contains(out, "build tags: integration") {
		t.Fatalf("report must record tags:\n%s", out)
	}
	// archcheck receives -tags via GOFLAGS while unrelated quoted tokens survive.
	ac := fe.last("archcheck")
	if ac == nil {
		t.Fatal("archcheck did not run")
	}
	if got, want := envValue(ac.env, "GOFLAGS"), "-mod=readonly -gcflags='all=-N -l' -tags=integration"; got != want {
		t.Fatalf("archcheck GOFLAGS = %q, want %q", got, want)
	}
	// golangci-lint receives --build-tags without malformed flags.
	gl := fe.last("golangci-lint")
	if gl == nil || !strings.Contains(strings.Join(gl.args, " "), "--build-tags=integration") {
		t.Fatalf("golangci args missing --build-tags: %+v", gl)
	}
}
