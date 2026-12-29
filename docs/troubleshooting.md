# Troubleshooting

Practical fixes for common failures when adopting or running the kit.

## golangci-lint v2 Pitfalls

The profiles target golangci-lint v2 (verified with 2.16.0). Configs use
`version: "2"` and the v2 top-level keys (`linters`, `formatters`, `issues`).

### `uniq-by-line` hides findings

`issues.uniq-by-line` defaults to `true`; golangci-lint then reports only the
first diagnostic on a line. `sqlclosecheck` + `rowserrcheck`, or `errcheck` +
`staticcheck`, often fire on the same line, so one silently disappears. The
profiles set:

```yaml
issues:
  uniq-by-line: false
  max-issues-per-linter: 0
  max-same-issues: 0
```

### `gofmt` is a formatter in v2

Do not put `gofmt` under `linters.enable`; v2 rejects it or ignores it. Use the
formatter section:

```yaml
formatters:
  enable:
    - gofmt
  settings:
    gofmt:
      simplify: true
```

`gofmt -l .` remains the zero-config fallback; note it exits 0 when it lists
unformatted files, so the check must fail on non-empty output.

### `depguard` matches prefixes, not globs

In v2, `depguard` `pkg` entries are plain import-path prefixes (a trailing `$`
means exact). `files` patterns match absolute paths, so a domain-path glob needs
a leading `**/`:

```yaml
linters:
  settings:
    depguard:
      rules:
        domain-no-infra:
          files:
            - "$all"
            - "!$test"
          deny:
            - pkg: "database/sql"
              desc: "domain must not depend on database/sql"
```

Consequences:

- `pkg: "**/storage"` does **not** work as a path-segment glob in depguard.
  Use `archcheck` `[ARCH004]` (`domainboundary`) or the dependency test for
  module-agnostic same-module layers, or hardcode your module prefix in
  `depguard` entries (`example.com/app/internal/storage`).
- A prefix like `net/http` also rejects `net/http/httptest`; list exceptions
  explicitly if needed.
- `files: ["**/domain/{**/,}*.go"]` requires the `**/` prefix because paths are
  absolute.

### `std-error-handling` preset neuters `errcheck`

`linters.exclusions.presets: [std-error-handling]` excludes common `Close()`
errors from `errcheck` (in experiments, findings dropped from 15 to 0). Note
that golangci-lint v2 rejects the old v1 location `issues.exclusions.presets` —
the presets live under `linters.exclusions`. `gek doctor` warns about this
preset in every effective config (see below). None of the
kit profiles enables it (Minimal excludes only `fmt.Print*` output calls from
`errcheck`). If an existing brownfield config has it,
remove it or keep it only in a transitional profile and list your own narrow
exclusions instead (for example `fmt.Print*` output calls in `cmd/`/`cli/`).

### Other v2 settings that silently change results

- `revive`: listing explicit rules disables defaults unless
  `enable-default-rules: true`; the strict profile lists rules intentionally.
- `exhaustive`: keep `default-signifies-exhaustive: false`, otherwise a
  `default:` branch hides new enum variants. Disable `typeswitch` to avoid
  pointer/value noise on sealed interfaces (delegated to `gochecksumtype`).
- `errcheck` in v2 has `check-type-assertions` and `check-blank`; setting
  `check-blank: false` means `_ = f()` is accepted as a deliberate ignore.
  The kit profiles set `check-blank: false` on purpose (explicit `_ = err`
  with a comment is the accepted suppression form), but adding it to a config
  that did not have it widens exemptions — that is why
  `gek gate-integrity` (and `gek diff`) reports newly added `check-blank: false`
  lines as `EXEMPTION-WIDEN` for review.
- `nolintlint` settings are **config-relative**: they apply only in the
  config golangci-lint actually loads. If your repo's own `.golangci.yml`
  (not the kit profile) is loaded and it omits `nolintlint` or its
  `require-explanation`/`require-specific` settings, bare `//nolint`
  directives pass silently even though the kit profile would flag them.
  When merging the kit profile into an existing config, copy the
  `nolintlint` settings block too, then verify:
  `golangci-lint config verify -c .golangci.yml`.
- If your config is still v1, run `golangci-lint migrate` and review the diff
  before enabling the kit profiles. `golangci-lint config verify -c <file>` must
  pass before committing config changes.

### `gek doctor` config verification and warnings

`gek doctor` validates every **distinct effective** golangci-lint config
(local `.golangci.yml`, explicit `--config`, kit-root profile, or embedded
profile — deduplicated and attributed to the active modules using them) by
running `golangci-lint config verify` with the resolved binary. It also
strictly parses every effective `archcheck.yaml`. Findings split into:

- **Problems** (exit `1`): unreadable or invalid configs (malformed YAML,
  missing/non-v2 `version`, unknown keys such as `issues.exclusions.presets`,
  failed `config verify`), missing required tools, and coverage gaps. Each
  names the config source and the modules it applies to. Exit `2` is reserved
  for invalid flags/paths or cancellation.
- **Warnings** (exit stays `0`): risky settings that silently suppress
  diagnostics — `linters.exclusions.presets: [std-error-handling]` (neuters
  `errcheck` Close() checks; see above) and `issues.uniq-by-line: true`
  (hides multiple findings on one line) — plus toolchain drift when the
  detected `go` or `golangci-lint` version differs from the verified versions
  reported by `gek version`. Warnings render in a separate `Warnings:`
  section (text), `## Warnings` (Markdown), and a `warnings` array (JSON),
  distinct from `Problems`.

### Parallel `golangci-lint` runs and the lint lock

`golangci-lint` takes a lock file per module; two simultaneous runs (for
example `gek diff` and `gek check --fast` in parallel CI jobs) serialize or
fail waiting for the lock. `gek` passes `--allow-parallel-runners` by default;
pass `--allow-parallel-runners=false` if your golangci-lint build predates the
flag.

### Gate files hidden by `.gitignore`

If an existing untracked gate file matches repository `.gitignore` rules, it
is never committed, so CI and reviewers run without it — the gate silently
disappears. `gek gate-integrity` (and `gek diff`) reports
`GITIGNORE-HIDDEN <file>` for existing untracked **root-level** gate-file
candidates hidden by repository per-directory `.gitignore` files:
`.golangci.yml`, `.golangci.yaml`, `.archcheck.yaml`, `archcheck.yaml`,
`kit-severity.y(a)ml`, `.go-kit-version`, `Makefile.kit`, `AGENTS.md`,
`.gitlab-ci.yml`, `docs/project-specific-rules.md`, and actual hidden child
files under `.github/workflows/` or `ci/`. Tracked files, absent paths
(including hypothetical future directories), and paths ignored only via
`core.excludesFile` or `.git/info/exclude` are not reported; `!` negations
are respected. Nested gate configs outside those CI directories are not
checked. `gek init` and `gek upgrade` warn before adoption when a prospective
destination is ignored by repository `.gitignore`, global `core.excludesFile`,
or `.git/info/exclude`, naming the actual source and skipping tracked
destinations and negated rules.
Fix: remove the pattern from `.gitignore` (or add a `!` negation) and
`git add` the file.

## Shallow Clone and Missing Revision Failures

Symptom: `gek diff` or the MR job exits non-zero (exit `2`) with a message about a
missing base revision, unknown object, or unable to compute merge-base; or
`--new-from-rev` reports "bad object".

Cause: the runner used a shallow clone (`GIT_DEPTH` set, often by default) and
the base/merge-base commit is not present. Diff filtering and `git merge-base`
cannot work without it.

Fixes (choose one, both fail closed):

- Set `GIT_DEPTH: 0` on the incremental job (full clone). Recommended for MR
  pipelines; cache Go modules and lint caches separately.
- Or fetch the explicit base and verify it before checks:

  ```sh
  BASE="${CI_MERGE_REQUEST_DIFF_BASE_SHA:-}"
  if [ -z "$BASE" ] && [ -n "${CI_MERGE_REQUEST_TARGET_BRANCH_NAME:-}" ]; then
    git fetch --no-tags origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    BASE="origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
  fi
  [ -n "$BASE" ] || { echo "no base revision available" >&2; exit 1; }
  git cat-file -e "${BASE}^{commit}" || { echo "base $BASE not fetched" >&2; exit 1; }
  MERGE_BASE="$(git merge-base HEAD "$BASE")" || exit 1
  ```

- Never wrap these commands with `|| true`, never omit the job, and never fall
  back to a full-tree run (that fails on legacy debt) or to "no checks" (that
  silently passes). If `merge-base` fails even after fetching a shallow base,
  deepen (`git fetch --deepen=...`) or use `GIT_DEPTH: 0`.

If `archcheck`/golangci-lint returns zero findings suspiciously fast in CI,
verify the resolved `MERGE_BASE` is non-empty and points to a real commit.

## `gochecksumtype` Marker Rules

`gochecksumtype` requires an explicit declaration marker on sealed interfaces
(`//sumtype:decl`), and only checks switches in the declaring package.

- **Marker format:** own doc-comment line immediately above the interface, no
  space after `//`:

  ```go
  //sumtype:decl
  type State interface {
      isState()
  }
  ```

  A marker on a `type (...)` group does not apply to types listed in the group;
  put the comment on each sealed interface's own doc comment.

- **Distinct marker methods:** if two interfaces share the same unexported
  marker method (e.g. both use `isDomain()`), their variants implement each
  other and every switch is reported non-exhaustive. Use unique markers
  (`isState()`, `isEvent()`).
- **Value vs pointer receivers:** type-switch cases must match the declared
  variant types exactly (`StatePending` vs `*StatePending`). Prefer value
  receivers on small variant structs.
- **Same-package limit:** switches outside the declaring package are not
  checked. Switch on an enum `Kind()` (checked by `exhaustive`) or keep the
  exhaustive switch inside the domain package.
- **`default:` does not suppress the finding** when
  `default-signifies-exhaustive: false`; this is intentional. Add the missing
  case and use a trailing error for nil/impossible values.
- **Nil interface value:** `var s State` is not a variant and can pass into
  functions; check `s == nil` or give the interface a `Valid() bool` and test it.
- If the marker is unrecognized, confirm the linter is enabled in the config and
  that the comment is attached to the interface (not separated by a blank line
  or another comment block).

## `archcheck` Errors

- **Exit 1, no config found:** `archcheck` walks up from the package/CWD to
  `go.mod` looking for `archcheck.yaml` or `.archcheck.yaml`. Create one from
  [`templates/archcheck.yaml`](../templates/archcheck.yaml) or pass
  `-config <path>` / set `ARCHCHECK_CONFIG`. It never silently passes without a
  config.
- **Exit 1, unknown YAML key or invalid YAML:** `KnownFields(true)` rejects
  typos (for example `protected_package` or `boundary`). Compare keys against
  the template/schema and re-run.
- **Exit 3, findings:** diagnostics start with `[ARCH001]`–`[ARCH005]` and
  include remediation. Exit 3 is "findings reported", not a tool crash
  (text mode; with `-json`, findings are reported with exit `0`).
- **`go vet -vettool=$(which archcheck) ./...`:** requires `ARCHCHECK_CONFIG` or
  auto-discovery from the package directory upward; it writes findings through
  the vet protocol. If it behaves differently from direct `archcheck ./...`,
  check that the binary is built from the same source version and the config is
  discoverable from each package.
- **Generated files still flagged:** `archcheck` skips files matching the
  standard `// Code generated ... DO NOT EDIT.` header via `ast.IsGenerated`.
  Generators without that header need the header added or `exclude_paths`.
- **`[ARCH002]` high volume on legacy code:** this is expected during retrofit.
  Turn on `crossconv.allow_to_basic: true` for brownfield (allows `string(id)`
  but still blocks `TaskID(raw)` and cross-ID conversions), add `String()`
  accessors, or burn down per package. Do not disable the analyzer silently.
- **Wrong package protected after renaming:** globs are path-segment aware
  (`*` one segment, `**` zero or more). `**/domain` matches `internal/domain`
  but not `internal/domainx`; check pattern spelling.

## False Positive Triage

1. **Reproduce minimally** — run the single linter/tool on the single package
   (`golangci-lint run --enable-only=<linter> ./pkg/...` or `archcheck -config
   archcheck.yaml ./pkg/...`).
2. **Classify:**
   - *Real bug* → fix the code, add a test.
   - *Intentional design* → use the narrowest explicit form (DTO marker with
     reason, `//nolint:<linter> // reason`, config `ignore_types` with owner).
   - *Tool limitation* → document and add a focused suppression or configuration
     with a link to the limitation; consider a new test or fixture for it.
3. **Check whether the finding is incidental:** for example `musttag` catches
   missing JSON tags but does not prove privacy safety; do not close a privacy
   review because the linter is green.
4. **Do not** exclude whole packages, disable linters globally, or add bare
   suppressions to clear noise. If a rule is too noisy for a legacy directory,
   scope an exclusion rule to that path with a comment and a burn-down issue.

## Suppression Policy

- Accepted line form: `//nolint:<linter1>,<linter2> // <specific reason>`.
  Always name the linter and explain why the finding is acceptable. Bare
  `//nolint` or `//nolint:all` is rejected in review (`nolintlint` also flags
  malformed/unexplained directives in profiles where enabled).
- `// archcheck:dto <reason>` marks a real read model; a bare marker is flagged
  when `require_dto_reason: true`.
- Prefer code-level fixes or narrow config changes over suppressions; track
  suppression counts over time. In the experiments, enforced runs needed at most
  one justified `//nolint` (a spec-mandated crash hook) across implementation and
  maintenance runs.
- Any diff that adds suppressions, markers, exclusions, or edits enforcement
  files should be reviewed via the Independent Review Checklist in
  [Agent Workflow §10](agent-workflow.md#10-anti-gaming-and-independent-review);
  `gek gate-integrity --strict` surfaces them.

## `gek test-race` / `gek verify` Fails Closed When `-race` Is Unavailable

`gek` itself builds with `go build -o bin/gek ./kit/cmd/gek` (and offline with
`CGO_ENABLED=0 GOPROXY=off` once the module cache is warm, e.g. after
`go mod download` for `yaml.v3`). For
`go test -race`, requirements depend on platform and packages: for example, on
Linux with `CGO_ENABLED=0` it fails with `requires cgo`, whereas on Go 1.27.4
`darwin/arm64` `CGO_ENABLED=0 go test -race` succeeded. (Whether `gek check` or
`gek diff` need CGO likewise depends on whether the target packages import C.)

When `go test -race` reports that cgo or a C compiler is unavailable,
`gek test-race` and `gek verify` fail closed with exit `2` and an actionable
message — never silent green. `gek verify` reports `go-test` and `go-test-race`
separately. Run `gek doctor` to see the current `CGO_ENABLED` race note (note
that `doctor` displays `--profile` as the fallback profile label when a local
`.golangci.yml` overrides it), and schedule race tests in a separate CGO-enabled
job on platforms or packages that require it.

## Multi-Module Invocation

- Run `golangci-lint run ./...` **inside each module directory**; from a `go.work`
  root it does not aggregate nested modules. `archcheck` and `go vet` similarly
  run per module (each has its own `go.mod`, optional `archcheck.yaml`).
- `archcheck` is built into `gek` (`gek archcheck`) and runs per module
  automatically (`--archcheck-bin` remains available as an explicit override;
  never CWD or ambient PATH).
- Run `gek diff --base "$MERGE_BASE" --multi-module on` from the repository
  root (or `--multi-module auto`, the default, to check modules containing
  changed files). Run `gek modules --check-coverage` (or `gek doctor`) to
  catch partial `go.work` coverage or orphan `.go` files.
- For a Go module nested inside a non-Go (e.g. Python/JS) repository, pass
  `--dir <subdir>` to `gek doctor`/`check`/`verify`/`diff`.
- `templates/arch_dep_test.go.tmpl` (`gek template arch_dep_test.go.tmpl`)
  finds the nearest `go.mod` by walking upward and checking `internalRoot`
  relative to it; for non-standard layouts edit `internalRoot`/`modulePath`.
- `gek` is a single tool binary outside your application's runtime imports
  (or isolated in `tools.mod` via `go get -tool`), so its dependencies never
  enter application modules.
