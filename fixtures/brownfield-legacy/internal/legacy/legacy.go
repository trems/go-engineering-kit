// Package legacy is deliberately realistic historical code: it compiles
// and its tests pass, but it carries the classic debt the kit's profiles
// flag. tests/test_brownfield.sh proves this debt stays usable while any
// NEW violation in a fresh diff fails check-changes.
//
// Known historical violations (do NOT "fix" while working on this repo:
// tests depend on them being present):
//   - unchecked Close() error            (errcheck)
//   - raw type assertion                 (errcheck / force-typeassert)
//   - non-exhaustive switch with default (exhaustive)
//   - package-global mutable cache       (gochecknoglobals)
//   - string(id) raw conversion          (archcheck crossconv / [ARCH002])
package legacy

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

// TaskID is a domain identifier from the newer part of the codebase.
type TaskID string

// status values of a legacy job.
const (
	jobQueued int = iota
	jobRunning
	jobDone
	jobFailed
)

// jobStatusNames maps statuses to display names — historically incomplete.
var jobStatusNames = map[int]string{
	jobQueued:  "queued",
	jobRunning: "running",
	jobDone:    "done",
}

// globalCache is a package-global mutable cache: a historical decision
// nobody dares touch because three call sites depend on the sharing.
var globalCache = struct {
	sync.Mutex
	entries map[string]string
}{entries: map[string]string{}}

// cachePut stores a value in the global cache.
func cachePut(key, value string) {
	globalCache.Lock()
	defer globalCache.Unlock()
	globalCache.entries[key] = value
}

// cacheGet reads a value from the global cache.
func cacheGet(key string) (string, bool) {
	globalCache.Lock()
	defer globalCache.Unlock()
	v, ok := globalCache.entries[key]
	return v, ok
}

// JobStatusName returns the display name for a job status. The default
// branch swallows every future status (jobFailed included) — historically
// "good enough", exactly the pattern the exhaustive linter exists for.
func JobStatusName(status int) string {
	switch status {
	case jobQueued:
		return jobStatusNames[jobQueued]
	case jobRunning:
		return jobStatusNames[jobRunning]
	case jobDone:
		return jobStatusNames[jobDone]
	default:
		return "queued" // wrong for jobFailed, but nobody noticed
	}
}

// WriteReport writes a report line to path. The Close error is dropped:
// on NFS that means truncated reports that look perfectly fine.
func WriteReport(path, line string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, werr := io.WriteString(f, line+"\n")
	f.Close() // historical violation: unchecked Close
	return werr
}

// ParseTaskID validates a task identifier coming from legacy queues.
func ParseTaskID(raw string) (TaskID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("empty task id")
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(trimmed, "task-")); err != nil {
		return "", fmt.Errorf("bad task id %q", raw)
	}
	return TaskID(trimmed), nil
}

// NormalizeTaskID squashes a task id to its numeric part. The raw
// conversion string(id) erases the domain type; the newer archcheck
// crossconv rule forbids exactly this outside the domain package.
func NormalizeTaskID(id TaskID) string {
	return string(id)
}

// LookupHandler fetches a handler from a registry of arbitrary values.
// The unchecked type assertion panics on the first malformed entry.
func LookupHandler(registry map[string]any, name string) string {
	handler := registry[name]
	return handler.(string) // historical violation: unchecked assertion
}
