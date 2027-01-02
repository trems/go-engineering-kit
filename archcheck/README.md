# archcheck

`archcheck` is the built-in Go static-analysis engine (`go/analysis`) inside
`gek` (`gek archcheck`) with five architecture rules for disciplined Go
codebases:

| Rule | Analyzer | Checks |
| --- | --- | --- |
| `[ARCH001]` | `ctorbypass` | composite literals / `new(T)` bypassing exported constructors on protected types |
| `[ARCH002]` | `crossconv` | direct conversions laundering protected named basic types |
| `[ARCH003]` | `domainfields` | exported struct fields on constructor-backed protected structs |
| `[ARCH004]` | `domainboundary` | config-driven package import boundaries |
| `[ARCH005]` | `passthrough` (experimental) | simple forwarding functions and methods, [details and exceptions](../docs/rule-catalog.md) |

It lives under `archcheck/` inside the single root Go module
(`github.com/trems/go-engineering-kit`) and is invoked as `gek archcheck` (never
entering an adopting application's runtime dependency graph).

## Build and Run

```sh
# Build the single gek binary (from repo root)
go build -o bin/gek ./kit/cmd/gek

# Direct subcommand, with an explicit config
gek archcheck -config /path/to/archcheck.yaml ./...

# Direct subcommand, auto-discovering archcheck.yaml from each package directory
gek archcheck ./...

# Print version banner (standalone single argument only)
gek archcheck -version
```

Exit codes follow the `go/analysis` multichecker contract:

- `0` — no findings (text mode); with `-json`, also reported when findings
  exist (the multichecker `-json` mode exits `0`; that is what `gek` parses)
- `1` — config error, package load error, or analyzer error, including
  top-level `-config` / `-min-severity` validation errors (missing argument,
  invalid value)
- `2` — multichecker flag parse error (for example an unknown flag, or mixed
  `-version` usage)
- `3` — findings were reported (text mode)

When invoked through `gek` (`check-architecture`, `verify`, `diff`, `audit`),
`gek` executes its built-in `gek archcheck` subcommand by default (explicit
`--archcheck-bin` remains supported as an override; never CWD or ambient PATH),
and always passes `-min-severity=audit` so severity policy applies
consistently.

## Configuration Resolution (Fail Closed)

Resolution order for each analyzed package:

1. Explicit `-config <path>` on the `archcheck` command line (validated before
   package loading; wins over everything else).
2. Per-analyzer flag, e.g. `-ctorbypass.config <path>` (multichecker namespaces
   analyzer flags; useful for experiments/tests).
3. Environment variable `ARCHCHECK_CONFIG`.
4. Auto-discovery: walk upward from the analyzed package directory looking for
   `archcheck.yaml`, then `.archcheck.yaml`, **stopping at the directory that
   contains `go.mod`**. This supports multi-module repositories: each module
   finds its own config and never inherits one from outside its module.

If no config is found, or the explicit/env path is missing, or YAML has unknown
keys / invalid values, `archcheck` fails with exit code `1` and an actionable
message. It never silently passes with zero findings. Decoding is strict
(`yaml.Decoder.KnownFields(true)`), so typos fail fast. `version: 1` is
required. Omitted sections keep safe defaults (`exclude_generated: true`,
analyzers enabled, `constructor_prefixes: ["New", "Parse"]`,
`dto_marker: "archcheck:dto"`, `require_dto_reason: true`).

If you wrap `gek archcheck` in a small shell shim for `go vet -vettool`, note
that `go vet` runs with the working directory set to each analyzed package's
directory, so a **relative** `ARCHCHECK_CONFIG` path resolves per package and
usually fails for multi-package modules. Pass an absolute path
(`ARCHCHECK_CONFIG="$PWD/archcheck.yaml"`) or rely on auto-discovery, which
walks upward from each package and stops at `go.mod`.

## Schema (`archcheck.yaml`)

```yaml
version: 1
exclude_generated: true
exclude_tests: false
exclude_paths: []
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  severity: blocking          # blocking | advisory | audit | off
  ignore_tests: false
  constructor_prefixes: ["New", "Parse"]
  allow_in_external_tests: false
  allow_in_paths: []          # globs: file path, base name, or package path
  allow_in_funcs: []          # globs: function/method names, e.g. ToDomain, (*Repo).ToDomain
  ignore_types: []
crossconv:
  enabled: true
  severity: blocking
  ignore_tests: false
  allow_to_basic: false
  allow_target_packages: []   # globs: target named basic type package import path
  ignore_types: []
domainfields:
  enabled: true
  severity: blocking
  ignore_tests: false
  dto_marker: "archcheck:dto"
  require_dto_reason: true
  ignore_types: []
boundaries:
  - name: "domain-no-infra"
    from:
      - "**/domain"
      - "**/domain/**"
    deny_imports:
      - "database/sql"
      - "net/http"
      - "os/exec"
      - "modernc.org/sqlite"
      - "github.com/mattn/go-sqlite3"
      - "**/storage"
      - "**/storage/**"
      - "**/adapter"
      - "**/adapter/**"
      - "**/adapters/**"
      - "**/cli"
      - "**/cli/**"
      - "**/transport"
      - "**/transport/**"
      - "**/service"
      - "**/service/**"
      - "**/internal/infrastructure"
      - "**/internal/infrastructure/**"
    allow_imports: []
    severity: blocking
    ignore_tests: false
    reason: "domain packages must remain independent of infrastructure and outer layers"
```

### Severity Tiers and `-min-severity`

Rules and boundaries have an independent severity tier:
`blocking`, `advisory`, `audit`, or `off`. Enabled rules and boundaries default to
`blocking` except for experimental ARCH005. Omit `passthrough` to leave it
off, or add `passthrough: {enabled: true}` for audit severity. Disabled
analyzers require `off` if severity is explicit. Standalone archcheck exits 3
for reported findings in text mode, including audit findings (with `-json` it
exits `0` and the findings are in the JSON document). Use
`-min-severity=blocking`
to report only blockers.

Diagnostics keep `[ARCH00X]` and mark non-blocking tiers:

```
[ARCH001] ctorbypass: ...                 # blocking (unchanged)
[ARCH001] [advisory] ctorbypass: ...      # advisory
[ARCH001] [audit] ctorbypass: ...         # audit
```

`gek archcheck -min-severity <blocking|advisory|audit>` (or
`ARCHCHECK_MIN_SEVERITY`, default `audit` = report all non-`off` rules)
filters output: `blocking` reports only blocking rules, `advisory` reports
blocking and advisory, `audit` reports every non-`off` rule. Invalid values
fail closed with exit code 1.

### Exclusions and Allowlists

- `exclude_tests: true` skips `*_test.go` in all analyzers. Per-rule
  `ignore_tests: true` on `ctorbypass`, `crossconv`, `domainfields`, `passthrough`, or a
  `boundaries[i]` entry skips test files for that rule only.
- `ctorbypass.allow_in_paths` skips reported constructor bypasses in files
  matching the slash-normalized file path, base name, or package import path
  (for example `**/repository/**` or `*_allow.go`).
- `ctorbypass.allow_in_funcs` permits constructor bypasses inside matching
  function or method names (`ToDomain`, `*ToDomain`, `Restore*`,
  `(*Repo).ToDomain`), including closures nested inside an allowed function.
- `crossconv.allow_target_packages` permits converting a protected domain basic
  type into a named basic type declared in a matching target package (for
  example `**/gen/**`, `**/pb/**`, `**/dto/**`) while still blocking
  raw-to-domain and domain-to-other-domain conversions.

### Pattern Matching

Patterns are slash-separated globs used for package import paths, import paths,
and file paths:

- `**` matches zero or more whole path segments.
- `*`, `?`, `[...]` match within one segment (`path.Match` syntax).
- A pattern with no glob metacharacters matches exactly or as a segment-aligned
  prefix: `database/sql` matches `database/sql` and `database/sql/driver`, but
  not `database/sqlite`; `example.com/app/domain` matches its subpackages.
  Exception: `boundaries[].from` literal patterns match only that exact package
  import path (use `pkg/**` to include descendants).
- `**/domain` matches `domain` and `x/y/domain`; `**/domain/**` matches
  `x/domain` and `x/domain/sub`; `pkg/core` / `adapters/pg` / `api/http` layouts
  work with `**/pkg/core`, `**/adapters/**`, etc.
- External imports are matched by the same rules (e.g. `**/storage` matches
  another module's `.../storage`); package protection is matched against the
  **declaring package** import path, so random stdlib/third-party types are
  never flagged unless their package matches `protected_packages`.

`exclude_paths` entries are matched against the slash-normalized file path, its
base name, and the package import path (useful patterns:
`"**/generated/**"`, `"**/mocks/**"`, `"*_gen.go"`).
`ignore_types` entries are matched against the type name (`Task`),
`pkg.Type` (`domain.Task`), and full `importpath.Type`, using the same glob
rules. Generated files are detected with `ast.IsGenerated` when
`exclude_generated: true`.

## Rules

Every diagnostic begins with `[ARCH00X] <rule name>:` (or
`[ARCH00X] [advisory|audit] <rule name>:` for non-blocking tiers) and contains
an explanation and concrete remediation. Example:

```
[ARCH001] ctorbypass: composite literal of domain.Task bypasses constructor domain.NewTask; call domain.NewTask(...) instead to preserve validation
[ARCH002] crossconv: conversion from string to protected type domain.TaskID bypasses its constructor; call domain.ParseTaskID(...) instead
[ARCH003] domainfields: exported field domain.Order.Total on constructor-backed type domain.Order lets callers bypass validation in domain.NewOrder; make the field unexported and expose an accessor, or mark the type // archcheck:dto <reason>
[ARCH004] domainboundary (domain-no-infra): package example.com/app/domain must not import "net/http": domain packages must remain independent of infrastructure and outer layers; move the dependency to an outer layer, define a port interface in an allowed package, or update boundaries in archcheck.yaml if intentional
```

### `[ARCH001]` ctorbypass

Flags `pkg.T{...}`, `&pkg.T{...}`, and `new(pkg.T)` outside `T`'s declaring
package only when `T` is declared in a `protected_packages` match and `pkg`
exports `<prefix><T>` (configured `constructor_prefixes`) returning `T` or
`*T`. Handles generics via `Named.Origin()` (so `NewBox[T]` matches
`Box[int]{}`), type aliases via `types.Unalias`, and pointer receivers.
Allowed by design: `var x pkg.T`, and empty `T{}` / `&T{}` returned directly in
a multi-result return that also returns a non-nil error value (`return pkg.T{},
err`; `return pkg.T{}, nil` is still flagged). External test packages are
exempt when `allow_in_external_tests: true`; white-box `_test.go` files in the
same package remain checked. `ignore_tests`, `allow_in_paths`, and
`allow_in_funcs` add per-rule test exclusion and allowlists as described above.

### `[ARCH002]` crossconv

Flags conversions between a named basic type declared in a
`protected_packages` match and a basic type, untyped constant, or another named
basic type outside the declaring package. Resolves aliases. Conversions inside
the declaring package are allowed (where `Parse`/`New` helpers live).
`allow_to_basic: true` permits converting a protected type to a **plain** basic
type (`string(id)`) during brownfield migration while still flagging
`TaskID(raw)`, `SessionID(taskID)`, `Quantity(3)`, constant constructions, and
conversions to named non-protected types. `allow_target_packages` permits
domain-to-named-basic conversions into matching target packages while keeping
raw-to-domain and domain-to-other-domain conversions blocked. Same-type
non-constant conversions (`TaskID(taskID)`) are left to `unconvert`.

### `[ARCH003]` domainfields

Flags exported fields on structs in protected packages that have a constructor
returning `T` or `*T`. Opt out with a struct doc comment containing
`dto_marker` (default `archcheck:dto`). The marker is recognized only at the
start of a comment line (after optional whitespace), so prose mentioning
`archcheck:dto` does not opt a type out. With `require_dto_reason: true`, a bare
`// archcheck:dto` with no trailing reason is still flagged with a message
asking for a brief reason; `// archcheck:dto wire response projection` is
accepted. Handles generic structs and skips duplicate alias declarations.

### `[ARCH004]` domainboundary

Fully config-driven import boundary check. For every file in a package matching
a rule's `from`, each import matching `deny_imports` is reported unless it also
matches `allow_imports` (override). No hard-coded layer names — works for any
directory layout (`domain`, `pkg/core`, `adapters/pg`, `api/http`, ...).

All analyzers skip generated files when `exclude_generated: true`, test files
when `exclude_tests: true` (or per-rule `ignore_tests: true`), and files
matching `exclude_paths`.

### Read-only Go API

External tools can reuse the exact `[ARCH004]` direct-import decision logic
without running the analyzer. The evaluator is read-only, deterministic, needs
no filesystem access after loading, and returns fresh slices per call:

```go
eval, err := archcheck.LoadBoundaryEvaluator("archcheck.yaml") // or archcheck.ParseBoundaryEvaluator(data)
if err != nil {
    return err
}
decision := eval.EvaluateImport(archcheck.BoundaryImportInput{
    FromPackage:  "example.com/app/internal/domain",
    Filename:     "/repo/internal/domain/order.go",
    Generated:    false,
    TargetImport: "database/sql",
})
// decision.Status: BoundaryStatusSkipped | BoundaryStatusNoApplicable |
//                  BoundaryStatusAllowed | BoundaryStatusDenied
// decision.ApplicableBoundaries, decision.ExemptedBy, decision.Violations
```

Violations carry the boundary `Name`, effective configured `Severity`, and
`Reason`; `allow_imports` exempts only its own boundary. The API does not expose
the internal config cache or `Config` type.

## golangci-lint Compatibility

- **Built-in `gek archcheck` subcommand** — verified (`gek archcheck [-config <path>] ./...`, and automatically invoked by `gek check-architecture`, `gek diff`, `gek verify`, and `gek audit`).
- **golangci-lint linters** — these analyzers are **not built into**
  golangci-lint. Running `golangci-lint run` does not invoke `archcheck`. Use
  `gek` (or `gek archcheck`) alongside the golangci-lint profiles in
  `../profiles/`.
- **golangci-lint `custom` module plugins** — golangci-lint v2 can build a
  custom binary (`golangci-lint custom`) from `.custom-gcl.yml` and a Go module
  plugin using `github.com/golangci/plugin-module-register/register` to wrap
  `go/analysis` analyzers. That path is **optional and unverified in this kit**:
  it requires extra plugin-module dependencies outside the kit's minimal
  dependency set, is not covered by the kit's tests, and may need version
  alignment with golangci-lint. If you need it, verify it against your pinned
  golangci-lint release before relying on it in CI; otherwise use `gek` /
  `gek archcheck`.

## Development

```sh
# From repository root (single Go module)
go test -v -race ./archcheck/...
go vet ./archcheck/...
go build ./kit/cmd/gek
```

Tests cover all five analyzers (positive/negative fixtures, generated files,
aliases, generics, pointer constructors, external dependencies, white-box vs
external tests, build tags, non-standard layouts, `allow_to_basic`, DTO
markers, missing/invalid configs) plus config resolution and `gek archcheck`
CLI integration. See `analyzers/testdata/`, `internal/config/config_test.go`,
and `run_test.go`.
