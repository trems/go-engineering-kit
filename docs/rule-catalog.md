# Rule Catalog

Reference for every enforcement rule in the kit: golangci-lint profiles,
`archcheck` rules, what each one catches, how to remediate a finding, and why
the rule set changed from the research prototype. For profile selection and
rollout, see [Adoption](adoption.md) and [Brownfield](brownfield.md).

## Profiles at a Glance

| Profile | Path | Intent | Blocking use |
|---|---|---|---|
| `minimal` | `profiles/minimal/.golangci.yml` | standard linter floor + `errorlint` + `nolintlint`; low noise | brownfield MRs, agent inner loop, small CLIs |
| `standard` | `profiles/standard/.golangci.yml` | recommended default for active Go services | default CI gate for new and maintained repos |
| `strict` | `profiles/strict/.golangci.yml` + `profiles/strict/archcheck.yaml` | full floor for invariant-critical services and mature repos | release/default-branch gate, enterprise services |

All profiles use the golangci-lint **v2 schema** (`version: "2"`), verified
with golangci-lint 2.16.0. Every profile sets `issues.uniq-by-line: false`,
`max-issues-per-linter: 0`, `max-same-issues: 0` so diagnostics are never
silently deduplicated. Standard and Strict configure `gofmt` under
`formatters`, never under `linters`; Minimal relies on the separate `gofmt`
check (see `check-fast`). No profile enables the `std-error-handling` preset.

`archcheck` is independent of the golangci-lint profile: run it in CI via
`gek check-architecture` (or `go vet -vettool`). A project may
use `minimal` linters with `archcheck` enabled, or skip `archcheck` and keep the
package dependency test.

## Linter Matrix

Legend: `✓` enabled; `—` not enabled in that profile; `opt` optional external
tool (not in any profile). Test exclusions are per profile as noted.

| Linter / formatter | Minimal | Standard | Strict | Catches / remediation |
|---|---|---|---|---|
| `gofmt` (formatter) | via `check-fast` only (no profile formatter) | ✓ (`simplify: true`) | ✓ (`simplify: true`) | Formatting drift. Run `gofmt -w` on reported files; never hand-format to bypass. |
| `govet` (`go vet`) | ✓ (standard set) | ✓ (+ `nilness`, `unusedwrite`) | ✓ (+ `nilness`, `unusedwrite`) | Printf verbs, struct tags, copylocks, lost cancel, unreachable code, nilness, unused writes. Fix code; do not exclude. |
| `errcheck` | ✓ | ✓ | ✓ | Ignored error returns from calls, `Close`, `Sync`, `Rollback`, `Flock`, type assertions (`check-type-assertions: true`, `check-blank: false`). `fmt.Print*`/`Fprint*` output calls are explicitly excluded; `_test.go` excluded. Fix: handle/propagate error with `%w`; deliberate ignores use `_ = err` plus a one-line comment. |
| `errorlint` | ✓ (`_test.go` excluded) | ✓ (`_test.go` excluded) | ✓ (`_test.go` excluded) | `err == sentinel` instead of `errors.Is`, `%v` instead of `%w`, direct type assertions breaking on wrapping. Fix: `errors.Is`/`errors.As` and `%w`. |
| `ineffassign`, `unused` | ✓ | ✓ | ✓ | Ineffectual assignments and unused code/identifiers. Delete dead code rather than exporting it to silence `unused`. |
| `staticcheck` | ✓ (`ST1000`, `ST1020`–`ST1022` disabled) | ✓ (same) | ✓ (same) | Broad correctness/bug checks (bundled 2026.2.2). Fix findings; only documented false positives with narrow suppression. Doc-comment checks are off by design. |
| `nolintlint` | ✓ | ✓ | ✓ | Malformed, unexplained, or unnecessary `//nolint` directives (`require-explanation: true`, `require-specific: true`). Fix: use `//nolint:<linter> // <reason>`; remove unused suppressions. Also active on tests. |
| `nilerr` | — | ✓ | ✓ | Returning `nil` after a non-nil `err` check (masking failures). Fix: return/wrap the error unless the contract explicitly treats it as non-error; add a test for the branch. |
| `exhaustive` | — | ✓ | ✓ | Switch/map literals missing enum variants; `default-signifies-exhaustive: false` so `default:` does not hide gaps; `check: [switch, mapliteral]`; `typeswitch` disabled for sealed interfaces (owned by `gochecksumtype`). Fix: add the missing case, return a trailing error for invalid values. |
| `gochecksumtype` | — | ✓ | ✓ | Non-exhaustive type switches over `//sumtype:decl` sealed interfaces, same package only (`default-signifies-exhaustive: false`, `include-shared-interfaces: false`). Fix: add the missing variant case; ensure unique marker methods; handle nil interface via `Valid()`/nil check. See [Troubleshooting](troubleshooting.md#gochecksumtype-marker-rules). |
| `contextcheck` | — | ✓ (`_test.go` excluded) | ✓ (`_test.go` excluded) | Dropped or replaced `context.Context` in call chains (`context.Background()` mid-call). Fix: pass caller context first parameter; propagate cancellation. |
| `bodyclose` | — | ✓ | ✓ | Unclosed HTTP response bodies. Fix: `defer resp.Body.Close()` after error check; check close error if a write path depends on it. |
| `sqlclosecheck` | — | ✓ | ✓ | `sql.Rows`/`Stmt` not closed on all paths. Fix: `defer rows.Close()` immediately after successful query + explicit close error check where data loss matters. |
| `rowserrcheck` | — | ✓ | ✓ | `rows.Err()` not checked after iteration. Fix: check `rows.Err()` after loop and return wrapped error. |
| `fatcontext` | — | ✓ | ✓ | `context.With*` calls accumulated in loops/fields leading to leaks. Fix: create context/cancel at the right scope and call `cancel()`. |
| `forcetypeassert` | — | ✓ (`_test.go` excluded) | ✓ (`_test.go` excluded) | Unchecked `x.(T)` type assertions. Fix: comma-ok form with error/fallback; avoid `any` payloads at boundaries. |
| `unconvert` | — | ✓ | ✓ | Redundant conversions. Fix: remove conversion; do not add `any` laundering. |
| `depguard` | — | ✓ | ✓ | Forbidden imports in `**/domain/**` (`database/sql`, `modernc.org/sqlite`, `github.com/mattn/go-sqlite3`, `os/exec`, `net/http`) using v2 prefix syntax (`list-mode: lax`). Fix: move infra usage to adapter/storage/transport; for same-module layer paths or non-standard layouts use `archcheck` `[ARCH004]` or module-prefixed entries. |
| `thelper` | — | ✓ | ✓ | Test helper functions missing `t.Helper()`. Fix: add `t.Helper()` at top of helper. |
| `tparallel` | — | ✓ (`ignore-missing: false`) | ✓ (`ignore-missing: false`) | Misused `t.Parallel()` (for example missing in subtests or unsafe shared state). Fix per guidance or remove parallel where tests share state. |
| `musttag` | — | — | ✓ (`_test.go` excluded) | Structs marshaled/unmarshaled without explicit `json`/`yaml`/`db`/etc. tags. Fix: add explicit tags; for privacy boundaries **also** review projection fields — `musttag` checks tags, not privacy semantics. |
| `forbidigo` | — | — | ✓ (`cmd`/`cli` and `_test.go` excluded) | Builtin `print`/`println`, direct `fmt.Print*`, `log.Fatal*`/`log.Panic*`, and `os.Exit` in library code. Fix: return errors to the boundary; allow output/exit patterns under `cmd`/`cli`. |
| `gochecknoglobals` | — | — | ✓ (`_test.go` excluded) | Mutable package-level state (lookup maps, regexp caches). Fix: move into constructor-built values or compile regexps in functions; `const` and error sentinels tolerated. |
| `noctx` | — | — | ✓ | HTTP requests without context (`http.NewRequest`/`Get`). Fix: `http.NewRequestWithContext` and pass caller context. |
| `nilnil` | — | — | ✓ (`_test.go` excluded) | Returning `(nil, nil)` where callers dereference without checking. Fix: return explicit `(zero, ErrNotFound)` or documented `(value, ok)`. Triage optional-result APIs carefully. |
| `revive` | — | — | ✓ (17 explicit rules; `_test.go` excluded) | Enforces named correctness rules (`blank-imports`, `context-as-argument`, `context-keys-type`, `dot-imports`, `error-naming`, `error-return`, `error-strings`, `errorf`, `receiver-naming`, `redefines-builtin-id`, `time-naming`, `unexported-return`, `unreachable-code`, `unused-parameter`, `use-any`, `var-naming`, `waitgroup-by-value`); documentation/style rules excluded. Fix accordingly. |
| `interfacebloat` | — | — | ✓ (`max: 10`, `_test.go` excluded) | Interfaces with more than 10 methods. Fix: define narrow consumer-side interfaces (1–3 methods where they are consumed) or split by responsibility; do not stub the extra methods. The high ceiling leaves legitimately wide driver/producer interfaces alone and fires on real interface sprawl. |
| `nestif` | — | — | ✓ (`min-complexity: 6`, `_test.go` excluded) | Deeply nested `if` statements (nesting complexity ≥ 6). Fix: flatten with guard clauses and early returns, or extract the nested decision into a named helper. A ceiling of 6 leaves flat guard-clause code untouched. |
| `gocognit` | — | — | ✓ (`min-complexity: 30`, `_test.go` excluded) | One function with accumulated cognitive complexity ≥ 30. Fix: extract cohesive branches into deep helpers. The ceiling is deliberately high: low limits push agents to split working logic into shallow pass-through wrappers (metric gaming) instead of simplifying real hotspots. |
| `nilaway` | opt | opt | opt | Nil-safety audit (separate binary, not in golangci-lint). ~50% false positives on `(value, ok)` and `**T` out-params; run as periodic non-blocking audit only (`nilaway -include-errors-in-files="$PWD" ./...`). |

Notes:

- All profiles set `issues.uniq-by-line: false`, `max-issues-per-linter: 0`,
  `max-same-issues: 0`, `run.tests: true`, and exclude generated files
  (`exclusions.generated: strict`). `relative-path-mode` is `gomod` in Minimal
  and Standard; Strict uses `cfg` so an adopted root config keeps its
  `cmd`/`cli` exclusions aligned across nested modules. None enables
  `linters.exclusions.presets` (in particular, **not** `std-error-handling`).
- Minimal is intentionally narrower than Standard: `default: standard`
  (`errcheck`, `govet`, `ineffassign`, `staticcheck`, `unused`) plus
  `errorlint` and `nolintlint`. Architecture linters (`depguard`,
  `exhaustive`, `gochecksumtype`, resource/context checks) start in Standard.
- Strict = Standard plus `musttag`, `forbidigo`, `gochecknoglobals`, `noctx`,
  `nilnil`, `revive`, and the design-sprawl linters `interfacebloat`,
  `nestif`, `gocognit` at high ceilings (`max: 10`, `min-complexity: 6`,
  `min-complexity: 30`).
- Test-file exclusions: Minimal excludes `errcheck`, `errorlint`; Standard adds
  `forcetypeassert`, `contextcheck`; Strict adds `forbidigo`,
  `gochecknoglobals`, `musttag`, `revive`, `nilnil`, and the design linters
  `interfacebloat`, `nestif`, `gocognit` (table tests legitimately nest and
  build wide setup structs). Exhaustiveness, resource
  leaks, `nolintlint`, `thelper`, `tparallel`, boundaries, and `noctx` stay
  active on tests.
- Rule IDs for golangci-lint findings come from the linter name in brackets
  (`(errcheck)`, `(exhaustive)`); `archcheck` findings always begin with
  `[ARCH00X]` and include remediation.
- Exact enablement is defined by the committed profile files. If you customize
  a profile, update this table and your project rules in the same change.

## `archcheck` Rules (`ARCH001`–`ARCH005`)

`archcheck` is built into `gek` as the `gek archcheck` subcommand (package
`archcheck/` inside the single root Go module). Run directly as:

```sh
gek archcheck [-config archcheck.yaml] ./...
```

Config discovery walks upward from the package/CWD to `go.mod` looking for
`archcheck.yaml` or `.archcheck.yaml`; missing config, invalid YAML, or unknown
keys fail with exit `1`, as do top-level `-config`/`-min-severity` validation
errors (missing argument, invalid value). Multichecker flag parse errors (an
unknown flag, mixed `-version` usage) exit `2`. Findings report exit `3` in
text mode and clean exits `0`; with `-json`, findings are reported in the JSON
document with exit `0` (the mode `gek` parses). All rules
skip generated files (`ast.IsGenerated` / standard generated header) and handle
type aliases and generics; the config schema is in
[`templates/archcheck.yaml`](../templates/archcheck.yaml).

### Rule explanations and version (`gek explain`, `gek archcheck -version`)

```sh
gek explain --list                                  # legacy archcheck rule list (unchanged)
gek explain --list --category gate                  # categories: all, archcheck, gate, linter
gek explain --format json nilerr                    # CLI also accepts flags after the ID
gek archcheck -version                              # standalone single argument only
```

`gek explain` gives an offline explanation of each supported ID: category,
what triggers it, why it matters, a concrete bad example, a good example, the
smallest corrective action, and a narrow valid exception where relevant. The
catalog covers the archcheck rules (`ARCH001`–`ARCH005`, with verified
`archcheck.yaml` config keys; `ARCH005` experimental and disabled by
default), every gate-integrity tag emitted by `gek gate-integrity`
(`GATE-CONFIG`, `GATE-FILE`, `BARE-NOLINT`, `DTO-MARKER`, `TEST-SKIP`,
`MAP-ANY-DOMAIN`, `EXCLUSION-RULE`, `CROSSCONV-WEAKEN`, `ANALYZER-DISABLED`,
`EXEMPTION-WIDEN`, `SEVERITY-DOWNGRADE`, `GITIGNORE-HIDDEN`,
`BUILD-TAG-ADDED`, `TEST-FILE-DELETED`, `SUPPRESSION-ADDED`), and every
linter enabled by the shipped minimal/standard/strict profiles plus common
optional golangci-lint diagnostics. Lookups are case-insensitive; unknown IDs
exit `2`. The unfiltered `--list` (and no-argument listing) stays the legacy
five-item archcheck list; `--list --category archcheck` selects the same
output, `all` groups text/Markdown by category and returns a flat JSON array
with category metadata. A coverage test derives the expected gate tags from
the gate emitter source and the linter set from the embedded profile YAML, so
a new tag or enabled linter without an explanation fails the build.
`gek archcheck -version` prints version,
commit (default `unknown` for source builds), build date, and Go runtime
version; mixed arguments fall through to normal analysis and fail closed.

### v0.2.0 config options (backward compatible)

- Top-level `architecture_summary: "<one line>"` (optional) — a short
  description of the intended architecture. When set, every `[ARCH004]`
  domainboundary diagnostic ends with
  ` [Architecture: <summary>]` (whitespace collapsed to one line) so agents
  and reviewers see the intended layering next to each violation. Must be a
  YAML string (or `null`/omitted); sequences, mappings, numbers, and
  booleans are config errors, including values arriving via YAML aliases or
  merge keys (`<<`).
- Top-level `exclude_tests: true` — skip `*_test.go` in all analyzers
  (default `false`).
- On `ctorbypass`, `crossconv`, `domainfields`: `severity:` and
  `ignore_tests: true` (skip `*_test.go` for this analyzer only).
- On `ctorbypass`: `allow_in_paths` (glob patterns against file path, base
  name, or package path, e.g. `**/repository/**`) and `allow_in_funcs`
  (globs against the enclosing function/method name, e.g. `ToDomain`,
  `(*Repo).Restore*`) where constructor bypass is permitted, closures
  included.
- On `crossconv`: `allow_target_packages` (globs against the target named
  basic type's import path, e.g. `**/gen/**`, `**/pb/**`) — allows
  domain → generated-DTO conversions while still blocking raw → domain and
  domain → other-domain.
- On each `boundaries[i]`: `severity:` and `ignore_tests: true`.
- Optional `passthrough` block (`[ARCH005]`, experimental): disabled (`off`)
  when omitted; defaults to `audit` (non-blocking) when `enabled: true`
  without an explicit `severity`. Supports `ignore_tests`, `allow_in_paths`,
  and `ignore_funcs`.
- Invalid values fail closed (exit 1); v0.1.0 configs without these keys
  behave exactly as before.

## Three-Tier Severity Model

Every rule resolves to one of four levels (default `blocking` for enabled
rules except ARCH005, which defaults to `audit` when enabled, and `off` for disabled rules):

| Level | Gate behavior | Output |
|---|---|---|
| `blocking` | fails (`gek diff`/`gek audit` exit 1) | `[ARCH001] ctorbypass: ...` (unchanged) |
| `advisory` | exit 0; exit 1 with `--fail-on-advisory` | `[ARCH001] [advisory] ...` in the `ADVISORY` section |
| `audit` | never blocks; counted in summaries | `[ARCH001] [audit] ...` in the `AUDIT` section |
| `off` | analyzer/rule skipped entirely | nothing |

Overrides, lowest precedence first: `severity:` in `archcheck.yaml`, a
`--severity-config <file>` YAML (`version: 1` plus
`rules: { <id>: <level> }`; the version key is required and validated
fail-closed),
`--rule-severity <rule>=<level>` (repeatable; rule can be a linter name like
`errcheck`, an `ARCH001`–`ARCH005` ID, or `ARCH004:<boundary-name>`).
`archcheck` itself accepts `-min-severity <blocking|advisory|audit>`
(env `ARCHCHECK_MIN_SEVERITY`, default `audit` = emit all non-`off` rules);
`Makefile.kit` delegates directly to `gek`.

`gek` always invokes `archcheck -json` with `-min-severity=audit`, so a
caller's `ARCHCHECK_MIN_SEVERITY=blocking` can never suppress advisory/audit
findings before the severity policy applies. The same policy is shared by
`diff`, `audit`, `check-architecture`, and `verify`: `blocking` exits 1;
`advisory` exits 1 only with `--fail-on-advisory` (`audit --report-only` always
exits 0); `audit` never affects the exit code. In JSON reports each
`golangci-lint` finding carries
`tool_severity`: golangci-lint's native severity, preserved verbatim when
golangci-lint assigns one (via `severity.default`/`severity.rules` in its
config) and omitted when it does not; findings from other tools never carry
it. The kit's own `severity` field is unaffected. Treat the
non-blocking tiers as human-review
queues, not as proof of correctness: an `advisory` finding is still a real
finding.

| Rule ID | Analyzer | What triggers it | Remediation | Known limits / notes |
|---|---|---|---|---|
| `[ARCH001]` | `ctorbypass` | Composite literal `pkg.T{...}`, `&pkg.T{...}`, or `new(pkg.T)` outside the declaring package when `pkg` exports `NewT`/`ParseT` returning `T`/`*T`, and `pkg.T` is declared in a `protected_packages` match | Use `pkg.NewT(...)` / `pkg.ParseT(...)`; keep construction inside the declaring package. Tests in external `package foo_test` are subject to the rule unless `allow_in_external_tests: true`. | Allows `var x pkg.T` and the empty zero value in a multi-result error return (`return pkg.T{}, err`). Does not detect zero-value `var` misuse or construction via reflection/`any`. Constructor must reject zero values itself. |
| `[ARCH002]` | `crossconv` | Direct conversion between a named basic type declared in `protected_packages` and its raw underlying basic type, another named basic type, or an untyped constant outside the declaring package; aliases resolved | Keep conversions inside the declaring package; expose `String()`, `Int()`, `ParseT(...)` and use them. In brownfield mode set `crossconv.allow_to_basic: true` (allows `string(id)` while still blocking `TaskID(raw)` and `SessionID(taskID)`). Use `ignore_types` sparingly for legacy identifiers with a review note. | Does not catch `any(id)`, `fmt.Sprintf("%s", id)`, JSON round-trips, or composite conversions like `[]byte(id)`. |
| `[ARCH003]` | `domainfields` | Exported struct fields on a struct in `protected_packages` that has a `NewT`/`ParseT` constructor returning `T`/`*T`, unless the struct is annotated with `archcheck:dto` | Unexport fields and add read accessors; mutation via validated methods returning new values. If the struct is genuinely a read model/projection, annotate it: `// archcheck:dto <reason>`. With `require_dto_reason: true`, a bare `// archcheck:dto` without explanation is flagged. | Only applies to constructor-backed structs in protected packages. Justification of a DTO marker is a review concern; a marker does not prove privacy safety. |
| `[ARCH004]` | `domainboundary` | An importer package matched by a boundary rule's `from` globs imports a path matched by `deny_imports` (exact, prefix, or glob with `*`/`**`) and not matched by `allow_imports`; or, with an enabled `package_layout` block, an analyzed package whose import path matches no `package_layout.allowed_packages` pattern via `config.MatchAny` | Move infrastructure/outer-layer code out of the protected package; depend inward via domain types or consumer-defined interfaces/ports. For an unlisted-package finding, move the package into a declared layer or deliberately review and update `package_layout.allowed_packages`. Update rule config only deliberately: narrow `from`, add an explicit `allow_imports` entry, or amend `reason`. | Explicit YAML config replaces the prototype's hardcoded layer heuristic; globs are path-segment aware; keep boundaries aligned with `templates/arch_dep_test.go.tmpl` and `depguard`. |
| `[ARCH005]` | `passthrough` (experimental) | Single-statement function/method forwarding all parameters verbatim in order to a non-builtin, non-type-conversion callee; or 0-arg method forwarding to a same-named method on a receiver field (`r.dep.Foo()`), excluding Go protocol methods (`Close`, `String`, `Error`, `Unwrap`, `GoString`, `MarshalJSON`, `UnmarshalJSON`, `MarshalText`, `UnmarshalText`) | Remove shallow forwarding layers or pull real decisions (validation, normalization, retries, defaults) into the callee. Use `allow_in_paths` / `ignore_funcs` for intentional facade/adapter packages. | Disabled (`off`) when `passthrough:` is omitted from `archcheck.yaml`. Defaults to `audit` (non-blocking) when `enabled: true` without explicit `severity`; promote with `severity: advisory\|blocking` or `--rule-severity ARCH005=blocking`. 0-arg top-level helpers and field getters are never flagged. |

### `package_layout` allowlist (opt-in `[ARCH004]` unlisted-package)

`package_layout` in `archcheck.yaml` is an opt-in allowlist: every analyzed
package must match one of `package_layout.allowed_packages` (globs matched via
`config.MatchAny` against the package import path; no substring matching).
Diagnostics carry the raw `[ARCH004]` wire prefix with the qualified
`domainboundary (unlisted-package)` body — severity overrides use the
qualified rule ID `ARCH004:unlisted-package`, never a literal
`[ARCH004:unlisted-package]` wire prefix.

- Schema: `package_layout.enabled` (bool, default `false`; omitted block or
  omitted `enabled` keeps it off), `package_layout.severity` (`blocking` |
  `advisory` | `audit` | `off`; default `blocking` when enabled; non-off
  severity with a disabled block is a config error), `package_layout.ignore_tests`
  (bool, default `false`; independent of `boundaries[].ignore_tests`),
  `package_layout.allowed_packages` (`[]string`, required non-empty when
  enabled, validated even when disabled), `package_layout.reason` (string).
- Exclusions: `exclude_generated`, `exclude_tests`, and `exclude_paths` apply;
  the anchor is the package clause of the lexicographically first eligible
  file (slash-normalized filename, independent of analyzer file order); a
  package with no eligible files (e.g. generated-only) is not reported.
- Severity precedence: CLI `--rule-severity` > `kit-severity.yaml` rules >
  `archcheck.yaml` (`package_layout` resolves to `ARCH004:unlisted-package`;
  plain `ARCH004` and other boundaries are untouched). A legacy boundary named
  `unlisted-package` keeps working only while the `package_layout` block is
  omitted; with the block present that name is reserved and rejected, even
  when the block is disabled.
- Diff scope: a newly added package and a pure move into an unlisted package
  are flagged by `gek diff`; hunk filtering applies to pre-existing packages
  (unrelated edits in a pre-existing unlisted package are not flagged unless
  the package-clause line is in the diff).
- `gek gate-integrity` emits `EXEMPTION-WIDEN` when a touched YAML file's
  top-level `package_layout.allowed_packages` gains patterns (block-list or
  inline-list additions, wildcards, or a newly added block with an allowlist)
  compared against the pre-image; pure removals, quote/comment-only edits, and
  unrelated YAML lists do not trigger it.

### Pre-Edit Policy Queries (`gek arch-query`)

`gek arch-query` answers pre-edit policy questions about one Go source file
against the resolved `archcheck.yaml` contract — read-only text, no writes,
no builds, no network, no git history or base-revision dependency (the only
external command ever run is an optional `git rev-parse --show-toplevel`
boundary probe during project-config discovery; with git absent, discovery
falls back to the nearest `go.mod` ancestor). Flags must come before
positionals (flags after positionals exit 2); `-h`/`--help` exits 0 with
usage on stderr. Shared flags: `--dir`, `--gek-config`, `--archcheck-config`
(an explicitly empty value exits 2), `--multi-module`, `--severity-config`,
repeatable `--rule-severity` (projectcfg `ApplyArch()` semantics; an
explicit `--gek-config` must exist, an auto-discovered one is optional; an
absent or invalid `archcheck` policy exits 2).

Resolution and skip semantics mirror the analyzers: the owning module is the
nearest discovered module for the source file (files under a module that is
not active under the resolved `--multi-module` fail closed, e.g. a nested
module under `--multi-module off`); traversal, absolute/drive/backslash/NUL
paths, non-`.go` targets, Go-ignored base names (empty stem or a base
starting with `.`/`_` — files the Go toolchain never analyzes), skipped
directories (`.git`, `vendor`, `testdata`, `node_modules`), symlinked path
components (including missing descendants under a symlinked directory), and
unowned paths exit 2. Existing files respect `exclude_generated`
(`ast.IsGenerated`), `exclude_tests`, and `exclude_paths` in the analyzer's
skip order — `exclude_paths` are matched against the module-relative
filename the analyzer sees (module root as cwd), so nested-module patterns
are module-relative — and a skipped file exits 2 with a `skipped` reason
instead of a verdict. Existing `_test.go` files use their real package
identity (internal tests count toward the directory's import path, external
`package foo_test` files as `<import path>_test`, matching the doctor
selector inventory; a `*_test` name matching one of several non-test
package names in a build-tag-split directory is ambiguous and exits 2).
Prospective (non-existent) non-test `.go` files are evaluated as ordinary
non-generated source; a prospective `*_test.go` has no package clause, so
its internal/external identity is indeterminate and exits 2.

- `gek arch-query explain <source.go>` renders the owning module, the
  package import path, config provenance (`archcheck.yaml` + `gek.yaml` if
  present), `protected_packages` status (an unprotected package is not
  itself subject to `domainfields`; `ctorbypass`/`crossconv` still apply to
  types declared in protected packages), `architecture_summary`,
  `package_layout` membership separately — with the rule's
  severity-policy-effective severity, no claimed finding when the rule is
  effectively `off`, and the caveat that layout membership alone cannot
  predict a package finding (exclusions, `ignore_tests`, and the
  eligible-file anchor decide) — every boundary whose `from` patterns match
  the package with reason, `allow_imports` exemptions, and configured vs
  severity-policy-effective severity (configured `off` boundaries are marked
  unenforceable), and the build-selection limits: build tags, GOOS/GOARCH/
  CGO_ENABLED selection, and `//go:build` constraints are not evaluated —
  use `gek doctor` for build-selection warnings and `gek archcheck` for the
  actual verdict. Exit 0; the fail-closed cases above exit 2.
- `gek arch-query propose <source.go> <import-path>` evaluates one import
  edge with the same `archcheck.BoundaryEvaluator` the `[ARCH004]` analyzer
  uses, then applies the severity engine (`CLI --rule-severity` >
  `--severity-config` file > `archcheck.yaml`, qualified before base inside
  each layer). Any effective non-off denial (`blocking`/`advisory`/`audit`)
  exits 1; an evaluated edge with zero effective denials exits 0 and labels
  `no_applicable_boundary` explicitly; excluded/indeterminate edges and
  validation/config errors exit 2. A boundary configured `off` in
  `archcheck.yaml` can never be reactivated by overrides; override-disabled
  denials are reported as effective `off`, distinct from configured `off`,
  alongside any still-active denials. An allowed verdict — including
  `no_applicable_boundary` — never implies build or CI success.

## Gate-Integrity Tags (`gek gate-integrity`)

`gek gate-integrity` (also embedded in `gek diff`) scans read-only git diffs
for enforcement weakening. By default findings print as advisory warnings with
exit `0`; with `--strict` (alias for `--fail-on-findings`) or
`gek diff --fail-on-gate`, **any** emitted finding (both `High: true` and
`High: false`) exits `1`. Invalid flags, missing/option-like `--base`, or git
errors exit `2`.

| Tag | `High` | Trigger | Notes |
|---|---|---|---|
| `GATE-CONFIG` | `true` | Modified, added, renamed-into, or deleted linter/policy config (`.golangci.yml`/`.yaml`, `.archcheck.yml`/`.yaml`, `archcheck.yaml`, `kit-severity.yml`/`.yaml`, `gek.yaml`/`.gek.yaml`) | High-risk enforcement file change |
| `GATE-FILE` | `true` | Touched enforcement/CI/governance path (`AGENTS.md`, `.gitlab-ci*.yml`, `.github/workflows/`, `ci/`, `docs/project-specific-rules.md`, `templates/`, `Makefile.kit`, `.go-kit-version`, `*_dep_test.go`, `archcheck/`, `kit/`) | High-risk gate file change |
| `BUILD-TAG-ADDED` | `true` | Added `//go:build` or `// +build` (including `//+build` and optional leading spaces/tabs) directive in a non-generated `.go` file (including `*_test.go`) | Generated status uses stdlib `go/ast.IsGenerated`. Modified and renamed files are excluded only when both pre-change (merge-base/`HEAD`/index, following rename chains) and post-change headers are generated; adding or removing `// Code generated ... DO NOT EDIT.` does not bypass the check. Brand-new generated files are excluded |
| `TEST-FILE-DELETED` | `true` | Deleted `*_test.go` file in `git diff -M`, or a runnable `*_test.go` renamed to a non-test or Go-ignored (`_`, `.`, `testdata`) path | Pure runnable test-to-test renames detected by `git diff -M` are not flagged; deleted `*_dep_test.go` emits both `GATE-FILE` and `TEST-FILE-DELETED` |
| `SUPPRESSION-ADDED` | `false` | Burst threshold: `>= 3` unique newly added lines in non-generated `.go` files matching `//nolint:<linter>` or `archcheck:dto` across the diff | One summary finding reporting total count and threshold `3`. Each line counts at most once. Modified and renamed files are excluded only when both pre-change and post-change `go/ast.IsGenerated` headers are generated. 1–2 justified `//nolint:<linter> // reason` additions stay clean on `--strict`; bare `//nolint` is tracked separately by `BARE-NOLINT` |
| `BARE-NOLINT` | `false` | Added bare `//nolint` (without `:<linter>`) in a `.go` file | Named `//nolint:<linter>` is not `BARE-NOLINT` |
| `DTO-MARKER` | `false` | Added `archcheck:dto` marker in a `.go` file | Also counts toward `SUPPRESSION-ADDED` burst threshold in non-generated `.go` files |
| `TEST-SKIP` | `false` | Added `t.Skip(` or `t.Skipf(` in a `.go` file | Weakening assertions inside existing tests remains review-only |
| `MAP-ANY-DOMAIN` | `false` | Added `map[string]any` or `map[string]interface{}` in a path containing `domain` or `core` | Flags untyped-map fallbacks |
| `EXCLUSION-RULE` | `false` | Added `exclude-dirs:` or `exclusions:` in YAML | Review scope carefully |
| `CROSSCONV-WEAKEN` | `false` | Added `allow_to_basic: true` in YAML | Review brownfield justification |
| `ANALYZER-DISABLED` | `false` | Added `enabled: false` in YAML | Confirm not silencing a failing check |
| `EXEMPTION-WIDEN` | `false` | Added `ignore-package-globs:`, `ignore-pkg-globs:`, `exclude-rules:`, `check-blank: false`, `check-type-assertions: false`, `exclude_tests: true`, `ignore_tests: true`, `allow_in_paths:`, `allow_in_funcs:`, or `allow_target_packages:` in YAML; or a top-level `package_layout.allowed_packages` list in a touched YAML file gaining patterns vs the pre-image (block-list with unchanged key, inline-list, wildcard, or newly added block with allowlist) | Review exemption width; pure removals and quote/comment-only edits are not flagged |
| `SEVERITY-DOWNGRADE` | `false` | Added `severity: advisory|audit|off` in YAML | Review downgrade reason |
| `GITIGNORE-HIDDEN` | `false` | Existing untracked gate candidate matched by per-directory `.gitignore` | Ignores tracked, absent, global excludesFile, and `.git/info/exclude` |

## Project Defaults (`gek.yaml` / `.gek.yaml`)

`gek mutate` intentionally reads no project defaults and is never wired into
`verify` or CI gates: it is an opt-in wrapper around pinned Gremlins v0.10.2
(see [mutation-testing.md](mutation-testing.md)). Every other command that
runs tools (`diff`, `check`, `verify`, `audit`,
`check-architecture`, `test`, `test-race`, `doctor`) reads optional project
defaults from `gek.yaml` or `.gek.yaml`. Schema (strict, single YAML document,
`version: 1` required, unknown keys rejected):

| Key | Type / enum | Default | Applies to |
|---|---|---|---|
| `profile` | `minimal` \| `standard` \| `strict` | `standard` | `diff`, `check`, `verify`, `audit`, `doctor` |
| `tags` | list of non-empty strings (or `[]`) | env fallback | all tool commands (never `archcheck`) |
| `multi_module` | `auto` \| `on` \| `off` | `auto` | all tool commands (never `archcheck`) |
| `severity_config` | path, relative to the config file's directory | none | `diff`, `verify`, `audit`, `check-architecture` (`doctor`: report-only) |
| `fail_on_advisory` | bool | `false` | `diff`, `verify`, `audit`, `check-architecture` (`doctor`: report-only) |
| `fail_on_gate` | bool | `false` | `diff` (exit code); `audit` (digest only, never the exit code); `doctor` (report-only) |
| `clean_packages` | list of path glob patterns (or `[]`) | none | `diff` (touched-file ratchet); `audit` (digest only); `doctor` (report-only) |

`clean_packages` pattern rules: relative to the config file's directory, `/`-separated (never
`\`), no absolute or drive-qualified paths, no `.`/`..`/empty segments, at
most one leading `./` and one trailing `/` (stripped), standalone `**`
segments allowed (embedded `**` like `a**b` rejected), and `*`/`?`/`[...]`
per segment (validated as `path.Match` globs). A literal pattern matches
itself and segment-aligned descendants; `**` matches zero or more whole
segments.

Ratchet semantics and limits: on `gek diff`, a finding in a file under a
matching pattern is reported regardless of which line changed (whole-file for
that file), while unchanged lines in existing unmatched files stay hunk-scoped
(new/untracked files and cross-directory renames remain whole-file). This is a touched-file
ratchet, NOT full-package enforcement: unchanged sibling files and untouched
matching packages are outside the diff run entirely — use `gek audit` or
`gek verify` for full-repo enforcement. Patterns are relative to the config
file's directory: a root `gek.yaml` in a monorepo needs module prefixes
(`services/payments/internal/core/**`), a module-local `gek.yaml` does not
(`internal/core/**`); matching never widens `--dir`. Removing or narrowing
the list weakens the ratchet and needs policy review (semantic weakening
detection is tracked in
[issue #32](https://github.com/trems/go-engineering-kit/issues/32)).

Discovery walks ancestors from `--dir` inclusive up to the Git worktree root
(outside Git: up to the nearest ancestor containing `go.mod`, inclusive; with
neither, only `--dir` itself). The nearest file wins; there is no merge or
inheritance. Both names in one directory, a directory or broken symlink named
like a config, or any invalid document fails closed with exit 2 before tools
run. Explicit `--gek-config <file>` (CWD-relative, symlinks resolved) bypasses
discovery and is accepted only by the wired commands above.

Precedence per field, highest first: explicit CLI flag (including explicit
zero values — `--tags=""`, `--severity-config=""`, `--fail-on-gate=false`) →
internal caller value → project config key → `KIT_GO_TAGS` then `GOFLAGS
-tags` → default. A missing non-empty project `severity_config` fails
`Resolve` itself, so even commands that ignore the severity layer exit 2
until the file exists. `gek doctor` reports every resolved value and its
source (`project_config.path`, per-field effective `values`, and a per-field
`sources` map; path `"none"` when absent — report-only, unenforced). An
explicit `tags: []` or `--tags=""` also strips `-tags`/`--tags` tokens from
inherited `GOFLAGS` so every tool agrees on one tag set.

Comparability: `gek audit` records the project config's raw-file SHA-256 in
`config_digests["project:gek"]` (never an absolute path) and folds its
presence, raw digest, resolved `fail_on_gate`, and the resolved
`clean_packages` list into `policy_digest`; a comment-only edit or a changed
`clean_packages` list therefore makes two audit reports non-comparable for
`gek compare`. Gate-integrity protects both file names as `GATE-CONFIG` and
flags them when hidden by `.gitignore`.

### Selector Warnings (`gek doctor`)

`gek doctor` reads the effective selectors of every archcheck config
(`protected_packages` and the `from` list of every boundary whose severity is
not `off`) and of the discovered project config (`clean_packages`), then
inventories the working tree structurally: each selected module is walked
independently with a pure filesystem walk (no Git requirement, untracked
files included, no `go list`), covering regular `.go` files including
`*_test.go` and build-tag-guarded variants, skipping `.git`, `vendor`,
`testdata`, and `node_modules` plus symlinked directories and non-regular
files, and stopping at any subdirectory that holds a `go.mod` manifest so
nested-module files belong only to their own module's inventory
(`import path = module path + "/" + relative package directory`). Every
regular file is counted exactly once. A `*_test.go` file contributes its real
package identity, read from the package clause alone (stdlib
`go/parser` with `PackageClauseOnly` — still no `go list` or import parsing):
an external test file is inventoried as import path `<import path>_test` only
when its `*_test` package name differs from the directory's non-test package
name (a same-name `package foo_test` non-test package plus `package foo_test`
test file, or `package _test`, is an internal test), while an internal test
file (`package foo`) counts toward `<import path>`; a directory whose
non-test files span multiple package names (build-tag split) and has a
matching `*_test` package is ambiguous and marks the inventory incomplete. A selector that matches
no inventoried import path (archcheck) or scanned file (`clean_packages`,
matched with the same config-relative semantics as the diff ratchet)
produces a warning of the form: `… selector "<pattern>" has no match in
scanned files (scanned N Go files under modules <module path> (<module
dir>), …; …)` where N counts only the files under the modules that resolve
to that config; a `clean_packages` warning omits the module scope and instead
reads `(scanned N Go files; the diff ratchet never engages for it — …)`. One
warning per config, key, and pattern, sorted and deduplicated in
`Report.Warnings`. Warnings never recommend deleting a rule: a
matching-nothing selector can also describe a package that was renamed,
moved, or is planned; review it manually.

A structural absence is only provable when the scan scope equals the
configured scope, and unreadable directories fail at different stages. A
directory that cannot be read during module discovery (`modules.Discover`)
fails closed with exit 2 before any selector scanning. Later, during the
structural inventory, unreadable entries, a module without a known path, or a
`*_test.go` file whose package clause cannot be read or parsed mark only the
affected module's inventory incomplete: doctor suppresses the dead-selector
conclusions for the configs covering that module and emits an
incomplete-scope warning instead (`selector warnings suppressed for <config>:
scan scope is incomplete — <reasons> …`). The same suppression applies
whenever the scope is otherwise incomplete — a parent or external config
whose directory lies outside `--dir`, `--multi-module off` with additional
discovered modules under `--dir`, no active module at all, or an archcheck
config with no active module; selector-less archcheck configs are skipped
entirely. `clean_packages` also suppresses dead-selector conclusions with a
path-spelling warning when the config path spelling differs from the scanned
tree on a case-insensitive filesystem (or another same-directory spelling
such as a symlinked prefix), because `clean_packages`/`gek diff` matching is
path-spelling sensitive. Selector warnings are advisory: they never change the exit code
(warnings alone exit 0; existing problems still exit 1 and cancellation still
exits 2).

## Informational Design Telemetry (`--design-metrics`, `--explain-metrics`)

`gek` provides opt-in, **informational-only** structural telemetry
and a built-in Review Radar:

- `gek audit --design-metrics`: full-module package metrics, top functions,
  Review Radar `signals`, plus the M8 audit-only signals:
  - `layer-cycle` (`design_metrics.layer_cycles`): directed cycles between
    distinct logical layers (`internal/<layer>`, `pkg/<layer>`, `cmd/<layer>`,
    or first non-root directory segment) with sample concrete package edges.
  - `temporal-coupling` (`design_metrics.temporal_coupling`): package pairs
    frequently modified together in bounded read-only git history (last 200
    non-merge commits, ignoring bulk commits touching >20 packages; gracefully
    skipped outside git or in shallow/single-commit repos, never mutating
    `.git/index`).
  - `suppression-inventory` (`design_metrics.suppressions`): per-package counts
    of non-generated `//nolint`, `// archcheck:dto`, and testing
    `Skip`/`Skipf`/`SkipNow` directives (Review Radar signal fires at >= 3).
  - `dependencies` (`design_metrics.dependencies`): direct, indirect, and
    `replace` counts parsed from each active `go.mod` using stdlib only.
- `gek diff --base <rev> --design-metrics`: read-only PR diff delta
  (`design_metrics_delta`) computed in-memory from merge-base for touched
  packages only (`added`/`modified`/`deleted` + regression cues and signals),
  plus the M8 diff cues:
  - `exported-api-growth`: meaningful exported symbol growth on modified or
    added packages even when `depth_ratio` does not drop.
  - `new-suppressions` (`design_metrics_delta.suppression_deltas`): newly added
    non-generated `//nolint`, `// archcheck:dto`, or testing
    `Skip`/`Skipf`/`SkipNow` calls in touched packages (including test-only
    changes).
  - `dependency-drift` (`design_metrics_delta.dependency_drift`): added,
    removed, or version-changed direct module requirements in `go.mod` vs
    merge-base.
  - `high-impact-radius` (`design_metrics_delta.packages[].impact_radius`):
    PR impact radius for touched packages. Per snapshot side, direct
    importers = unique immediate reverse neighbors over the intra-module
    package import graph (count equals `internal_fan_in`, displayed as up to
    10 lexicographically sorted paths with `direct_importers_truncated`);
    transitive importers = all unique reverse-reachable packages excluding
    self (visited set terminates cycles). Added packages measure only the
    working tree (`before: null`), deleted only the baseline (`after: null`);
    measured zero is a non-null object with an empty importer list. Only
    folded, same-module packages form edges — never cross-module, workspace,
    replace, stdlib, vendor, or generated/test-only files. `modified` packages
    measure both the baseline and the working tree; `direct_importers_truncated`
    is true exactly when the direct importer count exceeds the 10 displayed
    paths. `impact_radius` (and the whole delta block) is omitted when
    telemetry is unavailable — no `--design-metrics` flag or collector
    failure — and is never fabricated as zeros. Selection parity with the rest
    of the design metrics holds: build tags (`--tags` and `GOFLAGS`/project
    config), GOOS/GOARCH constraints, generated-file exclusion, and
    nested/deleted module ownership under multi-module off/on behave exactly
    as for `internal_fan_in`. The audit-only
    `high-impact-radius` cue fires only for `modified` packages with
    `transitive_importers >= 5`: a widely used stable API is legitimate, and
    moving imports behind a facade does not remove the coupling.
  Packages with zero selected files on both sides are skipped for structural
  deltas, and `go.mod` boundary changes (dissolution and inverse split) track
  both baseline and working-tree ownership without double-counting.
- `gek audit --explain-metrics` (or `gek diff --explain-metrics`, with
  `--format text|json|markdown`): prints every metric definition, formula,
  threshold, legitimate exception, and anti-gaming note straight from the Go
  SSOT (`kit/internal/metrics/spec.go`) and exits `0` without needing a Go
  module or git repo.

`design_metrics` and `design_metrics_delta` (and all M8 sub-blocks) are omitted
when empty or when `--design-metrics` is not passed, render cleanly across
`text`, `json`, `markdown`, and `summary`, and **never** affect `DecideExit` or
exit codes. Treat them as a human-review radar, not a pass/fail gate.

## Report Formats (`--format`) and Cross-Revision Comparison (`gek compare`)

### `--format gitlab|sarif|summary|agent`

`gek diff`, `audit`, `check`, `verify`, and `check-architecture` render their
findings in all of:

| Format | Output | Notes |
|---|---|---|
| `gitlab` | GitLab Code Quality JSON array | severity map `critical`/`minor`/`info`; SHA-256 fingerprints stable under line shifts; paths repo-relative even under `--dir`; pathless findings are omitted, not fabricated; a finding with a path but no line is clamped to line 1 |
| `sarif` | GitHub SARIF 2.1.0 log | severity map `error`/`warning`/`note`; deduplicated rules; URI-escaped relative paths; `locations` omitted for locationless findings; `region` omitted when line < 1; `partialFingerprints["gek/v1"]` stable under line shifts |
| `summary` | concise Markdown review summary | counts, gate status/findings, top 10 findings, and a note when a comparison is unavailable. Includes an `Exceptions & Suppressions` section before the top findings whenever gate findings or positive suppression deltas exist |
| `agent` | compact plain-text agent report | `STATUS: PASS/FAIL` header with counts, an anti-gaming rule line, run errors, `EXCEPTIONS & SUPPRESSIONS` (gate findings + positive suppression deltas) before `FINDINGS`, and deduplicated single-line `HINTS` per fired rule — hints for every known ID (`ARCH001`–`ARCH005`, gate tags, linters) derive from the shared `gek explain` catalog fix text; hints appear only for rules that actually fired. `STATUS` mirrors the effective process verdict: `PASS` iff the exit code is 0, `FAIL` on exit 1 or 2 — so `--report-only` keeps `PASS` (counts and details retained), `--fail-on-gate`/`--fail-on-advisory` flip `STATUS` to `FAIL` when they fire, and any emitted agent report for exit 2 is `FAIL` (early setup errors may print only stderr) |

Identical duplicate findings get distinct fingerprints (multiset-safe), and
fingerprint assignment does not depend on report ordering. **Gate exit codes
are strictly identical across all formats** — the format only changes
rendering, never `0`/`1`/`2`.

### `gek compare`

```sh
gek compare --baseline before.json --current after.json [--rename old/path=new/path] [--format text|json|markdown|summary]
```

Compares two audit JSON reports. Exit `2` is reserved for unreadable or
unparseable JSON and missing/invalid flags. Valid JSON that is not a complete
audit report (e.g. `diff`/`check`/`verify` output, or an audit with
`complete: false`) loads fine and renders `comparable: false` with concrete
reasons at exit `0` — never fabricated `0 new` / `0 fixed` counts.
Comparability is verified before any counts are produced:

- `complete: true` on both reports;
- `config_digests` — digests of the effective `.golangci.yml`/`archcheck.yaml`
  bytes (including embedded defaults) must match;
- `policy_digest` — profile, multi-module setting, tags, fail-on-advisory,
  fail-on-gate, severity config bytes, sorted rule overrides, and the project
  config's presence and raw SHA-256 must match;
- `config_digests["project:gek"]` — when a `gek.yaml`/`.gek.yaml` was
  selected, its raw-file SHA-256 (e.g. a comment-only edit) must match;
- `versions` — `gek`, `gek_commit`, `go`, `go_platform` (effective target
  `GOOS/GOARCH` from `go env`), `cgo_enabled` (effective `CGO_ENABLED` from
  `go env`), and `golangci-lint` (plus `archcheck` when configured) must
  match. Audit reports produced by `gek` builds without these keys fail
  closed as not comparable;
- `findings` array must be present and non-null, with non-negative counts
  matching `summary.total`, `summary.blocking + summary.advisory + summary.audit`,
  and the sum of `tool_stats[].findings` across tools that ran;
- `module_plan.discovered`/modules must match, and both reports must carry
  `tool_stats` with the same set of tools having run.

Any missing evidence or mismatch → `comparable: false` with concrete reasons.

When comparable, findings are matched as multisets (duplicate counts are
order-independent); line shifts stay `existing`; `--rename old=new` (repeatable)
maps a baseline path to its new path so findings survive file renames —
without it, a renamed file's findings show as `fixed` + `new`.

## Review Pack (`gek review-pack`)

```sh
gek review-pack --base <rev> [--dir <path>] [--profile <p>] [--tags <t>] \
    [--multi-module auto|on|off] [--format markdown|json]
```

`gek review-pack` assembles a deterministic reviewer evidence bundle from ONE
diff collection — the exact `gek diff --design-metrics` collection
(changed-line lint, changed-line archcheck, integrated gate integrity,
design-metrics delta), never run twice and never re-parsed from text.

Flags reuse the diff defaults and validation: `--base` resolves through
`diff.ResolveBaseline` (missing base → exit 2), `--format` is `markdown`
(default) or `json`. There is no output-file, `--apply`, or
`--no-gate-integrity` flag; the gate check always runs.

**Exit semantics (source gate vs pack):**

| Situation | Exit code |
|---|---|
| Pack produced (regardless of source findings) | `0` — the source verdict is carried as `source_exit_code` (`0`/`1`) and severity counts |
| Invalid flags/format, missing base, shallow clone, invalid `archcheck.yaml`, tool error, cancellation | `2`, empty output, no pack |

The embedded `report` is the typed diff report with `complete` never forced
to `true` — a diff report is never comparable to an audit snapshot.

**Scope:** changed files follow the active module selection (`--multi-module
off` drops inactive nested modules) plus module-less repo files, so gate-only
and non-Go changes (e.g. `.golangci.yml`) stay in the manifest. Status values
are `added`, `modified`, `deleted`, `renamed`, `copied`, `untracked`; `old_path`
is set for renames/copies and a `binary` flag marks binary files.

**Architecture contracts:** one record per active module — `not_configured`
when no `archcheck.yaml` exists (still a complete pack), or the projected
contract (`config_path`, `architecture_summary`, `protected_packages`,
boundaries with `from`/`deny_imports`/`allow_imports`/`ignore_tests`/`reason`)
with the effective boundary severity: `--rule-severity` and severity-config
overrides win over the configured boundary severity; a configured `"off"`
stays `off`. An invalid/unreadable discovered config fails closed (exit 2).

**Checklist triggers (MVP, each at most once, sorted unique evidence):**
`gate-changes` (any gate finding), `suppressions` (positive per-kind
suppression delta or a `BARE-NOLINT`/`DTO-MARKER`/`TEST-SKIP`/
`SUPPRESSION-ADDED` gate finding), `api-impact` (positive exported-symbol
delta or a `high-impact-radius`/`exported-api-growth` signal), `boundary-flow`
(changed `.go` file plus a contract declaring boundaries). No trigger → no
entry; no directory-name guesses.

**Unavailable sections:** a failed (advisory) design-metrics collection keeps
`complete: false` and emits `design_metrics_delta: unavailable` with the
reason plus `impact_radius: not_available` — never zero values. When metrics
succeed but a touched package has no measured impact radius (optional `#17`),
an `impact_radius: not_available` entry is emitted while the pack stays
`complete: true`; the radius is never inferred from fan-in.

**Trust boundary:** trusted content is kit-produced section names, field
names, checklist IDs, and fixed questions. Every repository-supplied string
(file paths, finding messages, gate text, config summaries/reasons,
dependency fields, notes, and the baseline revision) is escaped in the
Markdown rendering — control characters and newlines collapse so nothing can
start a line, `<`, `>`, backslash, `` ` ``, and `|` are neutralized (so no
raw blockquotes/HTML, no fence spoofing, and no `\|` table-delimiter
splitting), and `STATUS:`-style labels are defanged — so untrusted data can
never spoof a heading, code fence, HTML, or a status/exit-code line. The JSON
pack keeps normal encoding. Pack-generated fields (manifest, contracts,
checklist, unavailable entries) are byte-stable for equal source evidence
(sorted slices; no timestamps or temp paths); the embedded source
`report.context` intentionally preserves the invocation environment as the
gate reported it, which may include absolute `dir`/`git_root`/`go_work`
paths.

## Rule Lifecycle Audit: Retained, Modified, and Rejected

Comparison against the Experiment 2 prototype configuration (kept for honest
traceability; see [Research](research.md) and its caveats).

### Retained

| Rule / linter | Why retained | Evidence / justification |
|---|---|---|
| `errcheck` (without `std-error-handling` preset) | Catches dropped errors and unchecked cleanup; highest-ROI linter in experiments | Dropped errors (S14) and ignored writes (S36/S37) were silent without it; preset removed 15/15 findings |
| `errorlint` | Enforces `errors.Is`/`errors.As` and `%w` wrapping across package boundaries | Static catches appear in Go enforced variants; prevents broken sentinel comparisons after wrapping |
| `exhaustive` (`default-signifies-exhaustive: false`) | Makes added enum variants fail at every switch/map literal | Closed S12/S13/S27/S28 switches that Go compiler cannot check |
| `gochecksumtype` | Sealed-interface same-package exhaustiveness | Closed session-state switch gaps; complements `exhaustive` (no pointer noise with `typeswitch` disabled) |
| `depguard` v2 prefix syntax | Cheap stdlib/driver import bans in domain packages | Caught direct `database/sql` imports (S31) |
| `sqlclosecheck`, `rowserrcheck` | Resource ownership and iteration error checks | `sqlclosecheck` caught real unclosed `PRAGMA table_info` rows in maintenance runs (S40 class) |
| `contextcheck` | Context propagation through call chains | Catches dropped contexts where Go CLI accepts context (caution: see S39 caveat in Research — not evidence of compiler enforcement) |
| `musttag` (Strict) | Requires explicit serialization tags on marshaled structs | Prevents accidental untagged serialization and supports explicit projections; does **not** enforce privacy semantics by itself |
| `staticcheck`, `govet`, `ineffassign`, `unused` | Standard correctness baseline; bundled staticcheck catches real bugs | Retained as standard linter floor |
| `gofmt` as formatter | Zero-config formatting | Must be under `formatters` in v2; kept out of `linters.enable` |
| `bodyclose`, `forcetypeassert` | Resource/assertion safety with low false-positive rate | Added in standard/strict; catches unclosed HTTP bodies and unchecked assertions |
| `nilaway` (optional/external, not CI gate) | Useful one-shot nil audit | Kept external because ≥50% false positives on idiomatic Go; not default in any profile |

### Modified (prototype → kit)

| Rule | Prototype behavior | Kit change | Reason |
|---|---|---|---|
| `ctorbypass` (`[ARCH001]`) | Fired broadly on domain-like packages and literals, including `return domain.Order{}, err` error paths; generated/aliases/generics edge handling incomplete | Scoped to `protected_packages`; skips generated files; resolves generics (`Named.Origin()`), aliases (`types.Unalias`), pointer receivers/constructors; allows error-path zero returns and `var x T`; `allow_in_external_tests` opt-in | Eliminated false positives (4 FPs on fixture → 0) and supports non-standard layouts and modern Go syntax |
| `crossconv` (`[ARCH002]`) | Fired on all domain-to-basic conversions with no retrofit escape; 126–183 findings on legacy baselines | Added brownfield `crossconv.allow_to_basic: true` (allows `string(id)` while blocking `TaskID(raw)` and `SessionID(taskID)`); alias resolution; generated skip; `ignore_types` | Lets brownfield teams gate new conversions before mass-rewriting existing `.String()`/formatting sites; new code defaults to `false` |
| `domainfields` (`[ARCH003]`) | Accepted any `// archcheck:dto` marker (including bare) | Requires a reason when `require_dto_reason: true` (`// archcheck:dto <reason>`); bare marker flagged; configurable `dto_marker`; constructor-backed structs only | Prevents using the marker to silence the rule on invariant-bearing entities; makes DTO intent reviewable |
| `domainboundary` (`[ARCH004]`) | Hardcoded heuristic: import path containing `domain`, hardcoded stdlib/infra and same-module `storage`/`adapter`/`cli`/`service` segments via module-root heuristic | Redesigned as explicit YAML `boundaries` entries (`name`, `from`, `deny_imports`, optional `allow_imports`, `reason`) with exact/prefix/`**` glob matching; generated skip; supports non-standard layouts (`pkg/core`, adapters) | Removes magic path assumptions, supports multi-layer projects and explicit allow lists, and makes every boundary reviewable in config |
| `depguard` files/pkg patterns | Some prototype configs assumed glob support for `pkg` entries | Documented v2 prefix/exact (`$`) semantics; files globs require `**/`; module-agnostic layers delegated to `[ARCH004]`/dependency test | Prevents misleading config that appears to enforce layers but does not |
| `exhaustive` | Enabled with default `default-signifies-exhaustive: true`; typeswitch sometimes noisy | `default-signifies-exhaustive: false`, `typeswitch` disabled; `gochecksumtype` owns sealed interfaces | A `default:` branch must not mask a new variant; avoids pointer/value duplication noise |

### Rejected / Not Enabled

| Rule, preset, or approach | Decision | Reason |
|---|---|---|
| `std-error-handling` exclusion preset | **Rejected** in all profiles, including Standard/Strict (existing brownfield configs must remove it) | Silently removed all `errcheck` findings (15 → 0 on a reference baseline), directly defeating error safety; replace with narrow, explicit exclusions (the profiles exclude only `fmt.Print*`/`Fprint*` output calls) |
| `nilaway` as default/CI gate | **Rejected** as gate; kept optional/external | Fast but ≥50% false positives on idiomatic `(value, ok)` returns and `**T` out-params; use periodic audit with triage |
| `exhaustruct` | Rejected | Conflicts with zero-value DTOs; useful subset covered by `[ARCH001]`/`[ARCH003]` |
| `wrapcheck` | Rejected | Conflicts with typed domain errors that must remain inspectable via `errors.As`; noisy across intentional boundary mapping |
| `err113` | Rejected | Conflicts with typed error codes plus `%w` wrapping; produces churn for agents |
| `gosec` | Rejected from default profiles | Security scan is a separate concern with different noise/ownership; run separately if required |
| `funlen`, `cyclop`, `lll`, `varnamelen` | Rejected | Complexity/length limits with low thresholds; under agent iteration they encourage shallow gaming — splitting cohesive logic into pass-through wrappers, renaming variables, or reordering lines to satisfy the metric instead of simplifying real hotspots. The Strict profile instead enables `gocognit`/`nestif`/`interfacebloat` at high ceilings that fire only on genuine sprawl (see the Linter Matrix). |
| `nlreturn`, `wsl_v5`, `no-confusing-void-expression`, `flag-parameter` (a `revive` rule, not a standalone linter) | Rejected | Subjective style/whitespace preferences with high churn and false positives on idiomatic code (blank-line-before-return policing, flagging legitimate `if ok { return }` shapes or boolean parameters that carry real meaning); none encodes an architectural invariant. |
| `gocritic` | Rejected from default profiles | Broad opinionated checks; overlaps existing correctness linters and adds noise without covering a missing invariant class |
| `modernize`, `intrange`, `copyloopvar`, `perfsprint` | Optional later | Useful autofixes, not part of the enforcement floor; layer on when stable |
| Custom line-number findings baselines | Rejected | Stale on renames/moves/line shifts; silently hide new code. Use native `--new-from-rev`/`--new-from-patch` + `--whole-files` and fail-closed merge-base |
| `// archcheck:ignore` inline escape hatch | Not provided | Silent per-line analyzer ignores are hard to review; use narrow config (`ignore_types`, `allow_imports`) or explicit DTO marker with reason, and fix the code |
| Counting `musttag`/linter findings as privacy enforcement | Rejected claim | `musttag` catches missing tags, not sensitive-field exposure; privacy requires explicit projections + tests + review (see [Research](research.md) caveat 3) |

### Brownfield Demotion of the Design Linters

`interfacebloat`, `nestif`, and `gocognit` are `blocking` in `strict` by
default. Legacy codebases can demote them to `advisory` or `audit` per run or
per repo — either with a severity config file (mandatory `version: 1`;
`gek` rejects the file fail-closed without it):

```yaml
# kit-severity.yaml
version: 1
rules:
  interfacebloat: advisory
  nestif: audit
```

passed via `--severity-config kit-severity.yaml`, or inline with repeatable
`--rule-severity interfacebloat=advisory --rule-severity nestif=advisory`
flags (see [Three-Tier Severity Model](#three-tier-severity-model)). Demotion
is a reviewable, scoped decision — burn the debt down over time; do not
disable the linters wholesale to make one failing file pass.

### Rules Added Where Justified

| Linter | Where | Justification |
|---|---|---|
| `nolintlint` | Minimal, Standard, Strict | Suppressions accumulate under agent iteration; require well-formed, explained directives and flag unused ones. `//nolint:<linter> // reason` is the only accepted form. |
| `nilerr` | Standard, Strict | Catches returning `nil` immediately after checking a non-nil error, a mechanical approximation of the S38-class "infra error → empty success" bug (still not a complete defense; tests/review required). |
| `thelper` | Standard, Strict | Test helpers without `t.Helper()` obscure failure locations; low-noise test quality baseline. |
| `tparallel` | Standard, Strict | Prevents misuse of `t.Parallel()` and shared test state bugs in test suites with concurrency. |
| `fatcontext` | Standard, Strict | Catches context accumulation in loops/structs that leaks cancellations and timers. |
| `noctx` | Strict | Outbound HTTP must carry the caller's context; aligns with the context-propagation rule. |
| `nilnil` | Strict | Flags ambiguous `(nil, nil)` returns that invite caller nil dereferences; complements typed errors. Some optional APIs may need narrow review/exception. |
| `unconvert` | Standard, Strict | Catches redundant conversions and discourages conversion laundering; low noise. |
| `interfacebloat`, `nestif`, `gocognit` | Strict only | Design-sprawl detectors at deliberately high ceilings (`max: 10`, `min-complexity: 6`, `min-complexity: 30`) so they catch genuine sprawl without training agents to game metrics with shallow wrappers; `_test.go` excluded. Brownfield repos can demote them to `advisory`/`audit` (see above). |
