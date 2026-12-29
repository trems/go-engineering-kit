package slug

import "testing"

func TestNormalize(t *testing.T) {
	if got := Normalize("  Go Engineering Kit "); got != "go-engineering-kit" {
		t.Fatalf("got %q", got)
	}
}
