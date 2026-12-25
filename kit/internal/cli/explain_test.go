package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestExplainMetricsFlagWorksWithoutRepoOrGoMod(t *testing.T) {
	empty := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(empty); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	for _, sub := range []string{"audit", "check-changes"} {
		var out, errBuf bytes.Buffer
		rc := Run([]string{sub, "--explain-metrics"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("%s --explain-metrics: rc=%d stderr=%s", sub, rc, errBuf.String())
		}
		if !strings.Contains(out.String(), "depth_ratio") || !strings.Contains(out.String(), "shallow-api") {
			t.Errorf("%s --explain-metrics text incomplete:\n%s", sub, out.String())
		}

		out.Reset()
		errBuf.Reset()
		rc = Run([]string{sub, "--explain-metrics", "--format", "json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("%s --explain-metrics json: rc=%d stderr=%s", sub, rc, errBuf.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("%s invalid json: %v\n%s", sub, err, out.String())
		}
		if _, ok := decoded["metrics"]; !ok {
			t.Errorf("%s json missing metrics", sub)
		}

		out.Reset()
		errBuf.Reset()
		rc = Run([]string{sub, "--explain-metrics", "--format", "markdown"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("%s --explain-metrics markdown: rc=%d stderr=%s", sub, rc, errBuf.String())
		}
		if !strings.Contains(out.String(), "# ") {
			t.Errorf("%s markdown incomplete:\n%s", sub, out.String())
		}

		out.Reset()
		errBuf.Reset()
		rc = Run([]string{sub, "--explain-metrics", "--format", "xml"}, &out, &errBuf)
		if rc != 2 {
			t.Errorf("%s invalid format: rc=%d, want 2", sub, rc)
		}
	}
}
