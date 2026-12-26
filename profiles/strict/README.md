# Strict Profile

`profiles/strict/.golangci.yml` + `profiles/strict/archcheck.yaml` —
golangci-lint v2 schema plus an `archcheck` configuration for mature,
domain-heavy codebases.

## Intended Project Types

- Mature services and libraries where the standard profile is already clean.
- Domain-model-heavy applications enforcing constructor, conversion, and import
  boundaries through `archcheck`.
- Teams that want explicit global-state, context, `(nil, nil)`, wire-tag, and
  output/exit discipline.
- Codebases prepared to triage occasional false positives with
  `//nolint:<linter> // reason`.

## Enabled Checks

Everything in `standard` (see `../standard/README.md`), plus:

- `musttag` — exported struct fields used by common serializers must carry
  matching `json`/`yaml`/`xml`/`db` tags when applicable.
  **Note:** `musttag` checks serialization tags, not privacy semantics alone.
  An exported field with no tag can still serialize (e.g. `encoding/json` uses
  the field name), and an unexported field is not serialized. Use
  `archcheck` `domainfields` for domain-privacy intent.
- `forbidigo` — bans builtin `print`/`println`, `fmt.Print*` in library code,
  `log.Fatal*`/`log.Panic*`, and direct `os.Exit`; excluded under `cmd/` and
  `cli/` (the program output/exit boundary). Note this is separate from
  `errcheck`'s `fmt.Print*` exclusion.
- `gochecknoglobals` — flags package-level mutable globals; constants are fine.
- `noctx` — flags HTTP requests that do not carry a `context.Context`.
- `nilnil` — flags returning both a nil value and a nil error, which hides
  not-found/absent states from callers.
- `revive` — targeted correctness subset (no doc-comment/ceremonial style
  rules; `enable-default-rules: false`, `severity: error`): `blank-imports`,
  `context-as-argument`, `context-keys-type`, `dot-imports`, `error-naming`,
  `error-return`, `error-strings`, `errorf`, `receiver-naming`,
  `redefines-builtin-id`, `time-naming`, `unexported-return`,
  `unreachable-code`, `unused-parameter`, `use-any`, `var-naming`,
  `waitgroup-by-value`.

`profiles/strict/archcheck.yaml` enables the four core `archcheck` analyzers
(`ARCH001`–`ARCH004`; the experimental `ARCH005` `passthrough` stays off by
default) with
`exclude_generated: true`, `require_dto_reason: true`, protected `**/domain`
packages, and example `boundaries` for domain infrastructure isolation. Adapt
the paths/boundaries to your repository layout; non-standard layouts (for
example `pkg/core`, `adapters/pg`, `api/http`) are supported by adding globs.

Additional `_test.go` exclusions beyond standard: `forbidigo`,
`gochecknoglobals`, `musttag`, `revive`, `nilnil`. Exhaustiveness, boundaries,
resource leaks, `noctx`, `thelper`, `tparallel`, and `nolintlint` stay active on
tests. `cmd/` and `cli/` paths are excluded from `forbidigo`.

## Rationale

These rules encode expensive-to-review invariants: no hidden library stdout or
process exit, no accidental enums of globals, explicit context propagation,
no ambiguous `(nil, nil)` returns, stable wire tags, and a small revive set that
catches real correctness/style mistakes without documentation ceremony.
`archcheck` complements golangci-lint with syntax- and type-aware domain
boundaries (constructor bypass, cross-conversion, exported domain fields).

## Known Limitations

- `musttag` cannot prove privacy or domain invariants; pair it with
  `archcheck` `domainfields`.
- `forbidigo` is syntactic/pattern-based and excluded wholesale under `cmd/`
  and `cli/`; a library helper in a different directory needs a `nolint` with
  a reason or moving output to the CLI layer.
- `gochecknoglobals` is intentionally strict; legitimate immutable tables,
  regexps, or default clients need `//nolint:gochecknoglobals // reason`.
- `noctx` can flag test-only requests or helper clients that set timeouts
  without a context; prefer `http.NewRequestWithContext`.
- `nilnil` is heuristic: APIs that return a nil value and nil error without a
  meaningful "found" distinction should return a sentinel error, an `ok` bool,
  or annotate with a reason.
- `revive` is only a targeted subset, not full revive; doc comments, naming
  style variants, and complexity rules are intentionally out of scope.
- **Optional external audits are not enabled by default:** `nilaway`,
  `gosec`, and `govulncheck` are separate tools with their own accuracy/cost
  trade-offs. Run them as non-blocking or scheduled audits, for example
  `govulncheck ./...`, `gosec ./...`, and `nilaway ./...`, and triage findings
  rather than gating every commit on them.
- Generated files are excluded (`generated: strict`); test exclusions listed
  above apply; no `std-error-handling` preset is used.
- `archcheck` itself is a separate Go module/tool; run it via standalone binary
  or `go vet -vettool` (see `archcheck/README.md`).

## Expected Overhead

Highest of the three profiles. `revive`, `musttag`, `gochecknoglobals`,
`forbidigo`, and `noctx` add analysis work beyond standard; cold caches and
large repositories see the biggest difference. Consider a separate CI job or
scheduled run if local feedback latency matters. External audits (`nilaway`,
`gosec`, `govulncheck`) are outside this profile and add their own cost.

## Upgrade Path

1. Bring `standard` to zero findings first.
2. Switch to `profiles/strict/.golangci.yml` and copy
   `profiles/strict/archcheck.yaml` to your module root (edit
   `protected_packages` and `boundaries` for your layout).
3. Fix or annotate the strict additions: JSON/YAML tags (`musttag`), remove
   library printing/exit (`forbidigo`), replace mutable globals
   (`gochecknoglobals`), thread contexts through HTTP calls (`noctx`), replace
   ambiguous `(nil, nil)` returns (`nilnil`), and address the revive subset.
4. Optionally add `nilaway`, `gosec`, and `govulncheck` as separate audits.

## Violations and Legitimate Exceptions

```go
// Violation: forbidigo (library printing)
fmt.Println("debug")             // return values or write to injected io.Writer

// Violation: noctx
resp, err := http.Get(url)       // use http.NewRequestWithContext(ctx, ...)

// Violation: nilnil
return nil, nil                  // return sentinel error or (value, ok)

// Violation: musttag
type Event struct { ID string }  // add `json:"id"` for stable wire format

// Violation: gochecknoglobals
var cache = map[string]int{}     // pass a dependency/struct instead

// Violation: revive (unused parameter)
func handle(ctx context.Context, req *Request, unused int) {} // remove unused or //nolint:revive // ...

// Legitimate exceptions
// cmd/cli paths are exempt from forbidigo: printing and os.Exit are the CLI's job.
//nolint:gochecknoglobals // immutable lookup table initialized once
var httpStatus = map[int]string{200: "OK"}
//nolint:nilnil // nil,nil here means "no override configured", documented on the method
func lookup(key string) (*Config, error) { ... }
// Code generated by tool. DO NOT EDIT.  // excluded by generated: strict
```

In `_test.go`, helpers may use globals, loose error comparisons, unchecked
type assertions, tags without wire concerns, `forbidigo`-style printing, and
`(nil, nil)` fixture returns; `noctx`, exhaustiveness, boundary, resource-leak,
`thelper`, `tparallel`, and `nolintlint` checks remain active.
