package doctor_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/doctor"
)

func TestDoctorGremlinsOptionalNeverFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/doc\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Fake PATH containing stub go and golangci-lint, NO gremlins.
	binDir := t.TempDir()
	for _, item := range []struct{ name, body string }{
		{"go", "#!/bin/sh\necho 'go version go1.27.4 darwin/arm64'\n"},
		{"golangci-lint", "#!/bin/sh\nif [ \"$1\" = version ]; then echo 'golangci-lint has version 2.16.0 built with go1.27.4'; fi\nexit 0\n"},
	} {
		p := filepath.Join(binDir, item.name)
		if err := os.WriteFile(p, []byte(item.body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out, code, err := doctor.Run(context.Background(), doctor.Options{
		Dir:    dir,
		Format: "json",
		Env:    []string{"PATH=" + binDir, "HOME=" + t.TempDir()},
	})
	if err != nil || code != 0 {
		t.Fatalf("doctor without gremlins should exit 0: code=%d err=%v out=%s", code, err, out)
	}
	var rep doctor.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	var found bool
	for _, tl := range rep.Tools {
		if tl.Name == "gremlins" {
			found = true
			if tl.Required {
				t.Fatal("gremlins must have Required: false")
			}
			if tl.Found {
				t.Fatal("gremlins should be Found: false when absent")
			}
		}
	}
	if !found {
		t.Fatal("doctor report missing optional gremlins tool entry")
	}

	// Wrong gremlins version warns but STILL exits 0.
	gPath := filepath.Join(binDir, "gremlins")
	if err := os.WriteFile(gPath, []byte("#!/bin/sh\necho 'gremlins version v0.9.0 darwin/arm64'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code, err = doctor.Run(context.Background(), doctor.Options{
		Dir:    dir,
		Format: "json",
		Env:    []string{"PATH=" + binDir, "HOME=" + t.TempDir()},
	})
	if err != nil || code != 0 {
		t.Fatalf("doctor with unsupported gremlins should still exit 0: code=%d err=%v out=%s", code, err, out)
	}
	rep = doctor.Report{}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	if len(rep.Warnings) == 0 {
		t.Fatal("expected warning explaining unsupported gremlins version")
	}
}
