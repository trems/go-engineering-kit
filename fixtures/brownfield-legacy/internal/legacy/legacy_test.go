package legacy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseTaskID(t *testing.T) {
	id, err := ParseTaskID(" task-42 ")
	if err != nil || id != "task-42" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if _, err := ParseTaskID(""); err == nil {
		t.Fatal("empty id must fail")
	}
	if _, err := ParseTaskID("task-x"); err == nil {
		t.Fatal("non-numeric id must fail")
	}
}

func TestNormalizeTaskID(t *testing.T) {
	// Historical debt on display: the domain type is erased to a string.
	if got := NormalizeTaskID("task-42"); got != "task-42" {
		t.Fatalf("got %q", got)
	}
}

func TestJobStatusName(t *testing.T) {
	cases := map[int]string{
		jobQueued:  "queued",
		jobRunning: "running",
		jobDone:    "done",
		jobFailed:  "queued", // the bug the default: branch causes; locked in by the test
	}
	for status, want := range cases {
		if got := JobStatusName(status); got != want {
			t.Fatalf("status %d: got %q want %q", status, got, want)
		}
	}
}

func TestCacheRoundTrip(t *testing.T) {
	cachePut("k1", "v1")
	if v, ok := cacheGet("k1"); !ok || v != "v1" {
		t.Fatalf("cache miss: %q %v", v, ok)
	}
	if _, ok := cacheGet("missing"); ok {
		t.Fatal("unexpected hit")
	}
}

func TestLookupHandler(t *testing.T) {
	registry := map[string]any{"a": "alpha"}
	if got := LookupHandler(registry, "a"); got != "alpha" {
		t.Fatalf("got %q", got)
	}
}

func TestWriteReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.txt")
	if err := WriteReport(path, "hello"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello\n" {
		t.Fatalf("content = %q", data)
	}
}
