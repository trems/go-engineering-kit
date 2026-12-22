# Standard Profile (Recommended)

`profiles/standard/.golangci.yml` — golangci-lint v2 schema. The recommended
default for new and existing Go services and libraries.

## Intended Project Types

- Most Go services, libraries, and CLIs that want real bug-finding and
  architectural guardrails without a large cleanup project.
- Teams adopting the kit's `archcheck` rules alongside golangci-lint.
- Brownfield repositories ready to move beyond the minimal baseline.

## Enabled Checks

Correctness and error handling:

- `errcheck` (`check-type-assertions: true`; only `fmt.Print*`/`fmt.Fprint*`
  excluded — **no** `std-error-handling` preset, so `Close`/`Remove`/`Sync` and
  friends are checked).
- `govet` with `nilness` and `unusedwrite`.
- `ineffassign`, `staticcheck` (all except doc-comment `ST1000`, `ST1020`,
  `ST1021`, `ST1022`), `unused`.
- `errorlint` (`errorf`, `errorf-multi`, `asserts`, `comparison`) and `nilerr`.

Exhaustiveness:

- `exhaustive` for `switch` and map literals with
  `default-signifies-exhaustive: false` — a `default:` does not hide missing
  enum cases.
- `gochecksumtype` with `default-signifies-exhaustive: false` for sealed sum
  types marked `//sumtype:decl`.

Context and resources:

- `contextcheck`, `bodyclose`, `sqlclosecheck`, `rowserrcheck`, `fatcontext`.

Type and domain discipline:

- `forcetypeassert`, `unconvert`.
- `depguard` with a documented example rule: `**/domain/**` may not import
  `database/sql`, `net/http`, `os/exec`, or SQLite drivers. Adapt `files` to
  non-standard layouts (`**/pkg/core/{**/,}*.go`, `**/adapters/pg/{**/,}*.go`,
  `**/api/http/{**/,}*.go`). Use `archcheck:domainboundary` for glob-based
  same-module layering that depguard's prefix matching cannot express.

Tests and suppressions:

- `thelper` (test/benchmark/fuzz helper detection), `tparallel`.
- `nolintlint` (`require-explanation: true`, `require-specific: true`).

Formatting and hygiene:

- `formatters.enable: gofmt` with `simplify: true` and generated-file
  exclusion.
- Generated files excluded (`generated: strict`); no exclusion presets.
- `uniq-by-line: false`, no issue limits.

`_test.go` exclusions: only `errcheck`, `errorlint`, `forcetypeassert`, and
`contextcheck`. Exhaustiveness, `depguard` boundaries, resource leaks
(`bodyclose`, `sqlclosecheck`, `rowserrcheck`, `fatcontext`), `thelper`,
`tparallel`, and `nolintlint` stay active on tests.

## Rationale

`standard` targets defects that survive review and cost little to fix:
unchecked cleanup errors, wrong error wrapping, missed enum cases, leaked HTTP
bodies/SQL rows/contexts, unchecked type assertions, and accidental
infrastructure imports in domain code. Test hygiene and `nolintlint` keep the
suite trustworthy. It deliberately stops short of opinionated global-state,
printing, and tag-style rules, which live in `strict`.

## Known Limitations

- `depguard` matches literal package prefixes/exact suffixes, not `*`/`**`
  globs; non-standard same-module layouts need custom rules or
  `archcheck:domainboundary`.
- `exhaustive` does not check `typeswitch`; `gochecksumtype` covers sealed sum
  types only when marked `//sumtype:decl`.
- `contextcheck` can produce false positives when a context is intentionally
  injected/derived in a wrapper; annotate with a specific reason.
- `nilerr` is narrow and will not prove every error-propagation path.
- `errcheck` ignores `fmt.Print*`/`fmt.Fprint*` by design; `forbidigo` (strict)
  is the tool for library printing discipline.
- Tests skip four linters listed above, and no `musttag`, `noctx`, `nilnil`,
  `gochecknoglobals`, `forbidigo`, or `revive` rules run here.
- The included `archcheck` analyzers are a separate tool and are not invoked by
  this YAML.

## Expected Overhead

Moderate: higher than minimal due to extra analyzers and SQL/HTTP/context
checks, but still comfortable for everyday local runs on warm golangci-lint
caches. Cold runs and very large repositories are dominated by package loading
and type-checking.

## Upgrade Path

- **From minimal:** replace the config with `standard`; fix findings from the
  new linters (especially `exhaustive`, resource checks, `depguard`,
  `thelper`/`tparallel`, and checked `Close()` errors) or annotate them with
  `//nolint:<linter> // reason`.
- **To strict:** adopt `profiles/strict/.golangci.yml` and
  `profiles/strict/archcheck.yaml`, then clean up `musttag`, `forbidigo`,
  `gochecknoglobals`, `noctx`, `nilnil`, and the targeted `revive` subset.

## Violations and Legitimate Exceptions

```go
// Violation: depguard (domain importing infrastructure)
package domain
import "database/sql" // move the interface to domain, implement in storage

// Violation: bodyclose
resp, err := http.Get(url) // add defer resp.Body.Close() after err check

// Violation: exhaustive (default hides missing case)
switch kind {
case KindA:
default: // flagged: default-signifies-exhaustive is false
}

// Violation: forcetypeassert
v := x.(string) // use v, ok := x.(string)

// Violation: thelper
func setup(t *testing.T) {} // add t.Helper()

// Violation: nolintlint
//nolint:errcheck
_ = rows.Close() // add reason: //nolint:errcheck // cleanup error is non-actionable

// Legitimate exceptions
fmt.Println("usage")                       // excluded by errcheck.exclude-functions
//nolint:contextcheck // pure wrapper preserves caller-supplied context
func wrap(ctx context.Context, f func(context.Context)) { ... }
// Code generated by tool. DO NOT EDIT.      // excluded by generated: strict
```

Tests keep exhaustiveness, boundary, resource-leak, `thelper`, `tparallel`, and
`nolintlint` checks; they may ignore cleanup errors, compare errors loosely,
use unchecked type assertions in failure paths, and use background contexts.
