package metrics

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

func TestCollectGenericReceivers(t *testing.T) {
	root := t.TempDir()
	writeModFile(t, root, "go.mod", "module example.com/gen\n\ngo 1.26.0\n")
	writeModFile(t, root, "gen.go", `package gen

type Box[T any] struct{ v T }

func (b *Box[T]) Get() T {
	x := b.v
	_ = x
	return x
}

type Pair[K comparable, V any] struct {
	k K
	v V
}

func (p Pair[K, V]) Key() K {
	return p.k
}
`)
	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/gen",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	dm, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	names := map[string]bool{}
	for _, fn := range dm.TopFunctions {
		names[fn.Name] = true
	}
	for _, want := range []string{"(*Box[T]).Get", "(Pair[K, V]).Key"} {
		if !names[want] {
			t.Errorf("missing generic method %q in TopFunctions: %+v", want, dm.TopFunctions)
		}
	}
}

func TestCollectEmptyTopFunctionsNonNil(t *testing.T) {
	// Empty module slice.
	dm, err := Collect(nil, nil)
	if err != nil {
		t.Fatalf("Collect(nil): %v", err)
	}
	if dm.Packages == nil || dm.TopFunctions == nil {
		t.Fatalf("expected non-nil empty slices, got packages=%v top_functions=%v", dm.Packages, dm.TopFunctions)
	}

	// Module with types only (no functions).
	root := t.TempDir()
	writeModFile(t, root, "go.mod", "module example.com/typesonly\n\ngo 1.26.0\n")
	writeModFile(t, root, "types.go", "package typesonly\n\ntype ID string\n")
	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/typesonly",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	dm2, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect(typesonly): %v", err)
	}
	if dm2.TopFunctions == nil {
		t.Fatalf("TopFunctions must be non-nil empty slice, got nil")
	}
	raw, err := json.Marshal(dm2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"top_functions":null`) {
		t.Fatalf("expected JSON empty array for top_functions, got %s", raw)
	}
}

func TestCollectPropagatesMatchFileError(t *testing.T) {
	root := t.TempDir()
	writeModFile(t, root, "go.mod", "module example.com/badtag\n\ngo 1.26.0\n")
	writeModFile(t, root, "bad.go", "//go:build (\n\npackage badtag\nfunc F() {}\n")
	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/badtag",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	if _, err := Collect(mods, nil); err == nil {
		t.Fatalf("expected error on malformed //go:build directive, got nil")
	}
}
