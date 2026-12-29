package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/runner"
)

type recordingExec struct {
	calls []string
}

func (r *recordingExec) Run(_ context.Context, _ string, _ []string, name string, args ...string) runner.Result {
	r.calls = append(r.calls, name)
	if name == "golangci-lint" {
		for i, a := range args {
			if len(a) > 19 && a[:19] == "--output.json.path=" {
				_ = os.WriteFile(a[19:], []byte(`{"Issues":[]}`), 0o644)
			}
			_ = i
		}
	}
	return runner.Result{}
}

func TestVerifyDoesNotInvokeGremlins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/v\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := &recordingExec{}
	_, _, _ = runner.Verify(runner.Options{Dir: dir, Exec: rec, Format: "json"})
	for _, c := range rec.calls {
		if filepath.Base(c) == "gremlins" {
			t.Fatalf("runner.Verify must never invoke gremlins, saw %q", c)
		}
	}
}
