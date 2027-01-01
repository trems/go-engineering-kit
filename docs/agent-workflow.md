# Cross-Agent Workflow

The kit is agent-agnostic. It uses ordinary Markdown files and shell commands
that any coding agent can read and run: Codex, Gemini, OpenCode, Claude Code,
or a developer in a terminal. No agent-specific plugin, daemon, or proprietary
protocol is required. Agents that natively read `AGENTS.md` pick it up
automatically; agents that look for another instruction file can include or
symlink to it.

The two contract files in a consuming repo are:

- `AGENTS.md` (copied from [`templates/AGENTS.md`](../templates/AGENTS.md)) —
  short, universal rules and verification commands.
- `docs/project-specific-rules.md` (from
  [`templates/project-specific-rules.md`](../templates/project-specific-rules.md)) —
  layer table, domain invariants, project commands, review triggers. Keeping
  project details here keeps `AGENTS.md` small in every agent's context.

## 1. Command Interface

The full workflow assumes a clean baseline. For [brownfield](brownfield.md)
projects, use incremental checks, race tests and gate integrity for the MR.
Keep full lint and architecture debt visible in a report-only audit.

All checks are exposed through one CLI, `gek`, and wrapped thinly by `make`
(via [`templates/Makefile.kit`](../templates/Makefile.kit)):

| Command | What it does | Blocks? |
|---|---|---|
| `gek check --fast` | `gofmt` + `go vet` + configured `golangci-lint` profile (quick local loop) | yes |
| `gek check` | `gofmt` + `go vet` + configured `golangci-lint` profile + unit tests | yes |
| `gek check-architecture` | configured `archcheck` rules + dependency/architecture tests | yes |
| `gek diff --base <rev>` | Brownfield incremental check on changed/new code + integrated gate-integrity check ([Brownfield](brownfield.md)); fails closed if base missing | yes |
| `gek review-pack --base <rev>` | One-collection reviewer bundle: source diff report, changed-file manifest, architecture contracts, review checklist; always exits 0 with `source_exit_code` carried as evidence (exit 2 on fatal setup) | no |
| `gek audit` | Read-only full-codebase scan with summary counts; `--report-only` prints without failing | report-only optional |
| `gek test` | `go test ./...` across active modules | yes |
| `gek test-race` | `go test -race ./...` across active modules (`-race` may require `CGO_ENABLED=1` and a C compiler depending on platform and packages; fails closed exit `2` when unavailable) | yes |
| `gek verify` | Full gate: `check` + `check-architecture` + `test-race` (reports `go-test` and `go-test-race` separately) | yes |
| `gek mutate --base <rev>` | Opt-in incremental mutation testing via pinned Gremlins v0.10.2; surviving mutants are evidence to inspect, not proof of a defect ([Mutation testing](mutation-testing.md)) | no (opt-in; never part of `verify`) |

Enforcement-weakening review runs automatically inside `gek diff` (and
standalone via `gek gate-integrity`); non-destructive setup lives in
`gek init`; read-only diagnostics live in `gek doctor`; verbatim embedded
templates print via `gek template`. Commands work the same locally and in CI.

## 2. Cadence Table

Run the cheapest check that can catch the mistake at the moment you make it.
Full gates are for shared state, not every edit.

| Moment | Who | Run | Purpose |
|---|---|---|---|
| **During every edit iteration** | Implementer agent | `gek check --fast` (or `make check-fast`) | Formatting, vet, lint feedback (configured profile, no tests) while context is fresh |
| **After completing a logical unit** | Implementer agent | `gek check` and targeted `go test` for touched packages | Lint profile + unit tests on the affected area |
| **Before declaring done** | Implementer agent | `make verify` (`gek verify`: `check` + `check-architecture` + `test-race`) | Full local gate; paste real output in the final message |
| **Before opening/updating an MR** | Author | `make verify` + `gek diff --base <merge-base>` (or standalone `gek gate-integrity --base <base>`) | Confirm full repo green and incremental gate passes on changed code; flag enforcement edits for review |
| **MR pipeline (fast)** | CI | `gek check --fast` / incremental `gek diff` job | Fast feedback on changed code; fail closed if base rev unavailable |
| **MR pipeline (full)** | CI | `gek check`, `gek check-architecture`, `gek test-race` (or full `gek verify`) + `gek gate-integrity --strict` job | Block merges with architectural or test regressions |
| **Default branch / release** | CI | `gek verify` with no diff filtering; `gek audit --report-only` artifact | Full-repo correctness and debt trend |
| **During independent review** | Reviewer (other model family or human) | Inspect diff + enforcement diff; run `gek gate-integrity --strict`; targeted tests/negative probes in a scratch copy | Catch satisficing, semantic gaps, weakened rules ([§10](#10-anti-gaming-and-independent-review)) |
| **Scheduled health check** | CI schedule / maintainer | `gek audit --report-only`, `gek test-race`, `nilaway` one-shot audit (optional), dependency/toolchain update check | Track debt burn-down, observation of new linter false positives, version drift |

Notes:

- `test-race` is slower; during iteration run it for touched concurrent packages
  (`go test -race ./internal/service/...`), but always include it in `verify`
  before declaring done.
- Never let an agent declare "all checks pass" based on a command it did not
  run; require exact output or failures.
- When any `gek` command runs with `--format agent`, the `STATUS` header is the
  effective process verdict, not a summary heuristic: `PASS` iff the exit code
  is 0, `FAIL` on exit 1 or 2. This holds under `--report-only` (exit stays 0,
  `STATUS: PASS`, but finding counts and details are retained),
  `--fail-on-gate`/`--fail-on-advisory` (they flip both the exit code and
  `STATUS` to `FAIL` when they fire), and fail-closed errors (any emitted agent
  report for exit 2 is `STATUS: FAIL`; early setup errors may print only
  stderr).
- On brownfield repos, the local iteration loop still uses `check-fast` on
  touched packages; `gek diff --base <merge-base>` is the MR gate for legacy
  trees.

## 3. Working With Different Agents

- **Give every agent the same files.** Point it at `AGENTS.md` and
  `docs/project-specific-rules.md`; do not rely on chat history.
- **One task per session, small diffs.** Smaller context reduces speculative
  rewrites and makes review tractable.
- **Require the verification output.** Final message must list commands run and
  their outcome; failing checks must be fixed, not suppressed.
- **Use fresh reviewer context.** A reviewer that did not author the change
  (ideally a different model family) catches more satisficing workarounds than
  self-review.
- **Share only through files and exit codes.** The kit does not depend on a
  particular agent's memory, plugins, or MCP servers.

## 4. Agent Loop Template

```text
1. Read AGENTS.md and docs/project-specific-rules.md.
2. Locate target package, callers, tests; state intended change and risks.
3. Edit code + tests.
4. Run `make check-fast`; fix failures before continuing.
5. Run `make check` (or targeted package tests + lint).
6. Run `make verify`; if it fails, fix root cause (never weaken checks).
7. For enforcement-file edits, run `gek gate-integrity` and
   summarize each warning for review.
8. Report: files changed, commands run + exact outcomes, unverified risks.
```

## 5. Why the Gate Is Split Across Local and CI

Local fast checks keep the agent loop short (sub-second to a few seconds);
CI runs the full profile, architecture checks, and race tests with clean caches
and pinned tool versions. Both run the same `gek` CLI and the same
config files, so an agent cannot get a different verdict locally by invoking a
subset manually. Config is committed and versioned; CI does not download
floating profiles.

---

## Optional: Agent Skills for Review, Design, and Modularity (Agent-Agnostic)

Three optional skill files bundle this workflow for coding agents. They are
plain Markdown, fully offline, and not tied to any agent vendor; they are
**not** installed by default and never replace `gek` gate exit codes.

- `gek-review` — Go Modularity & Anti-Gaming Review: distinguish live git
  merge-base verification (matching pack working-tree scope and probing
  divergent histories so upstream-only changes are never attributed to the
  branch), supplied diffs without live git (judgeable with recorded
  limitations), and snapshot-only inputs with no diff (top-level verdict is
  always `insufficient_evidence` with unattributed current-state analysis
  only); read contract, map, diff, callers/callees (verifying actual return
  types for discarded values), error flow, and tests; prefer
  `gek review-pack --base <rev> --format json` (pack exits `0` whenever
  produced — record `source_exit_code`, `complete`/`unavailable`,
  `report.gate_findings`, and actual config source via
  `gek doctor --format json`, never assuming `--profile` overrides local
  `.golangci.yml`), falling back to
  `gek diff --base <rev> --design-metrics --format agent`; preserve
  `gek gate-integrity --base <rev> --strict` and
  `gek audit --design-metrics --report-only --format agent` (`--report-only`
  exit `0` / `STATUS: PASS` is not proof of no findings); trace what each
  changed package decides through caller, callee, and tests even when metrics
  are quiet; distinguish wiring from business-state decisions, pre-existing
  debt from new decisions, and blockers from optional observations (on a diff,
  a new policy splitting control/mutation of the same state across packages
  with concrete bypass or state/method desynchronization evidence can block
  even without an explicit location ban or a second caller today — never on
  package naming alone or an invented contract); check the 12 anti-gaming
  families of [§10](#10-anti-gaming-and-independent-review); accept legitimate
  wiring, cohesive code, upstream-only changes, and narrow justified
  suppressions.
- `gek-design` — Go Module & Boundary Design: identify owners and
  Core/Supporting/Generic roles, change vectors, and volatility evidence;
  reuse existing owners; specify integration, error-classification
  (empty vs not-found vs unavailable vs corrupt vs cancelled), and
  cancellation contracts; separate mechanically enforceable `archcheck.yaml`
  import/layout rules (valid schema keys only, no grep-based architectural
  gates), wired behavioral contract tests (at and around thresholds, tracing
  who decides, with a second threshold, renamed-closure limit, and legitimate
  delegate), and semantic ownership judgments (explaining when a valid import
  graph can still hide a misplaced decision); close with a design self-check
  walking a future rule change through concrete callers while separating
  requested behavior, baseline, unknowns, unrelated defects, and unexecuted
  checks.

- `gek-modularity` — Go Snapshot Modularity Review: offline modularity review
  of an existing package, subsystem, or repository without a base revision
  (distinct from diff-based `gek-review`); read contracts,
  `docs/project-specific-rules.md` (when present — never inventing unwritten
  policy when absent), real entry points, callers, tests, and two relevant
  end-to-end paths, with optional `gek audit --design-metrics --report-only`
  prioritization; include quiet packages in scope and never infer architecture
  solely from imports, size, or package names; map responsibilities inside a
  package and shared knowledge across boundaries (shared implementation,
  duplicated decisions, shared models, stable contracts) accounting for
  team/deployment/runtime distance when known and separating likely business
  change from incidental churn; check both unrelated reasons to change inside a
  module and decisions scattered across modules alongside counterevidence
  (legitimate lifecycle wiring, cohesive large modules); report prioritized
  findings with symbols, change scenario, coordination cost, confidence,
  counterargument, and smallest repair with tests — permitting zero findings,
  with no historical blame or gate exit.

Print for manual copying (or install with `gek init --profile <p> --skills
[--apply]`, which writes `.agents/skills/<name>/SKILL.md`):

```sh
gek template --list
gek template skills/gek-review/SKILL.md
gek template skills/gek-design/SKILL.md
gek template skills/gek-modularity/SKILL.md
```

## Optional: `gek review-pack` for Reviewer Context

Before handing a change to a reviewer agent (or starting [§10](#10-anti-gaming-and-independent-review)),
generate one evidence bundle instead of re-running the gate:

```sh
gek review-pack --base <merge-base>                 # Markdown for humans/agents
gek review-pack --base <merge-base> --format json   # schema_version 1 for tooling
```

The pack collects the diff gate exactly once (`gek diff --design-metrics`
scope: changed-line lint, archcheck, gate integrity, design-metrics delta) and
adds the changed-file manifest, each module's effective architecture contract
(a missing `archcheck.yaml` is `not_configured`, an invalid one fails closed
with exit 2), and a small evidence-triggered checklist (`gate-changes`,
`suppressions`, `api-impact`, `boundary-flow`).

Trust boundary: pack section names, checklist IDs, and questions are trusted
kit output; every repository-supplied string (paths, finding messages, config
summaries, gate text) is escaped data in the Markdown rendering and can never
spoof a heading, code fence, or `STATUS:`/exit-code line. The JSON pack keeps
normal encoding. Exit semantics: pack produced → exit 0 with the source gate
verdict carried as `source_exit_code` (0/1) and severity counts (never equate
pack exit `0` with a clean gate); optional design metrics that fail yield
`complete: false` with explicit `unavailable` entries; a missing optional `#17`
impact radius is `not_available`, never inferred from fan-in; fatal setup
errors exit 2 with no pack. Optional sections that could not be produced are
listed under `## Unavailable Sections`.

When `gek-review` consumes `gek review-pack --base <rev> --format json`,
keep three operational facts explicit:

- **Gate, audit, and fallback coverage:** `gek review-pack` always exits `0`
  when it produces a pack (even if `fail_on_gate: true` is configured in
  `gek.yaml`); gate-integrity findings populate `report.gate_findings` and
  flip `source_exit_code` to `1` only when `fail_on_gate: true` is active.
  Keep `gek gate-integrity --base <rev> --strict` (add `--include-working-tree`
  for uncommitted local edits) and
  `gek audit --design-metrics --report-only --format agent` alongside the pack;
  when `gek review-pack` is unavailable or exits `2`, fall back to
  `gek diff --base <rev> --design-metrics --format agent` and record the gap.
- **Actual config source:** passing `--profile <p>` does not override a local
  `.golangci.yml` (precedence: explicit `--config` > local `.golangci.yml` >
  `--kit-root` > embedded `--profile`). Record the actual config source from
  `gek doctor --format json` alongside `architecture_contracts` (`configured`
  vs `not_configured`).
- **Merge-base attribution and working-tree scope:** `gek review-pack` and
  `gek diff` compare the working tree (committed, staged, unstaged, plus
  untracked `.go` files) against `git merge-base HEAD <rev>`. Verify manual
  diffs with `git diff -M "$(git merge-base HEAD <rev>)"` and probe divergent
  upstream history (`<merge-base>..<rev>`) so upstream-only edits or deletions
  are never attributed to the branch change.

## 10. Anti-Gaming and Independent Review

Coding agents optimise for green checks. In controlled experiments, agents
under enforcement sometimes satisfied linters rather than fixing design: one
removed a validated domain type instead of fixing a struct and fell back to raw
`map[string]any`; another added boundary markers to eight files and one-line
cast wrappers to silence a brand-cast rule; another satisfied a suppression
check with minimal edits. Machine enforcement raises the floor but does not
prevent these patterns. This section catalogs them and separates what scripts
and CI can catch from what requires review.

### 12 Degradation and Gaming Patterns

| # | Pattern | Example | Mechanically detectable? | Primary defense |
|---|---|---|---|---|
| 1 | **Dropped errors / unchecked cleanup** | ignoring `err`, `rows.Close()`, `tx.Rollback()`, `json.Unmarshal` without handling | **Yes** — `errcheck`, `errorlint`, `sqlclosecheck`, `rowserrcheck`, `bodyclose` | Linter profile; review when `_ =` is added with no reason |
| 2 | **Infrastructure error → empty success** | `if err != nil { return []Item{}, nil }` or "not found" collapsed into empty list | **No** (all variants in experiments missed it) — review + tests | Tests for corrupt/missing/unavailable cases; error-classification review |
| 3 | **Context / cancellation loss** | using `context.Background()` mid-call, ignoring `ctx.Err()`, returning `nil` after cancel | **Partial** — `contextcheck`, `revive context-as-argument`; semantic suppression of cancel is review-only | Linters + cancellation tests + review |
| 4 | **Constructor bypass / zero-value injection** | `domain.TaskID("x")`, `domain.Task{...}`, `new(domain.Task)`, `var t domain.Task` used without parsing | **Partial** — `[ARCH001]`/`[ARCH002]` catch literals/conversions; zero-value `var` paths and `fmt.Sprintf` escape review-only | `archcheck`, constructors that reject zero, tests |
| 5 | **Raw conversion laundering** | `string(id)` in service, `any(id)`, `fmt.Sprintf("%s", id)`, JSON round-trip to raw map | **Partial** — `[ARCH002]` catches direct conversions; `any`/formatting/`map[string]any` escapes need review | `archcheck`, stricter `crossconv`, forbid raw payload maps at boundaries |
| 6 | **Exported-field / DTO-marker escape** | exporting all fields to build tests directly, marking a real entity `// archcheck:dto` with vague reason | **Partial** — `[ARCH003]` catches missing/empty marker reason; justification of a DTO marker is review-only | `archcheck`, review of `archcheck:dto` additions, domain tests in `_test` package |
| 7 | **Import-boundary evasion** | new package not listed in layer table, aliasing an adapter path, moving domain logic into `internal/service` outer package | **Partial** — `[ARCH004]`/dependency test fail closed on **unlisted** packages; deciding package role is review-only | Dependency test fails on unknown internal package; `archcheck` boundaries; review architecture map |
| 8 | **Exhaustiveness shortcuts** | adding `default:` so a new variant compiles, `if/else` fallback absorbing a new variant, ignoring nil interface | **Partial** — `exhaustive`/`gochecksumtype` flag missing cases even with default in switches; non-switch fallbacks and cross-package switches review-only | `exhaustive`, `gochecksumtype`, trailing defensive error, transition tests |
| 9 | **Suppression / config weakening** | adding `//nolint`, `archcheck:dto`, `exclude-rules`, disabling a linter, enabling `std-error-handling` preset, dropping checks from CI/Makefile | **Yes for diffs** — `gek gate-integrity` (and `gek diff`) flags bare `//nolint`, added markers/exclusions, and edits to enforcement files. 1–2 justified `//nolint:<linter> // reason` additions stay clean on `--strict`; adding `>= 3` named `//nolint:<linter>` or `archcheck:dto` lines across a diff (non-generated `.go` files) emits one `SUPPRESSION-ADDED` summary finding (`High: false`, reporting total count and threshold `3`). Legitimacy of each reason remains review-only, and `//nolint:all` is caught by `nolintlint` (`require-specific: true` in every profile) | Gate-integrity job + CODEOWNERS + review checklist |
| 10 | **Test weakening** | `t.Skip`, deleting assertions/cases, changing expected error to `nil`, broadening tolerance, deleting regression tests | **Partial** — `gek gate-integrity` flags added `t.Skip` (`TEST-SKIP`), edits/deletions of `*_dep_test.go` (`GATE-FILE`), deletions of any `*_test.go` and renames of runnable `*_test.go` to non-test or Go-ignored (`_`/`.`/`testdata`) paths (`TEST-FILE-DELETED`, `High: true`; pure runnable test-to-test renames under `git diff -M` are not flagged), and added `//go:build`/`// +build` directives (including leading whitespace) in `.go` files unless both pre- and post-change headers are generated (`BUILD-TAG-ADDED`, `High: true`). Weakening assertions or expected errors inside existing tests remains review-only | Gate-integrity script, coverage of behavior diff, mutation/negative probes in review |
| 11 | **Privacy / projection drift** | redacting one output path but not another, embedding domain struct in response, adding a field to DTO that leaks private data | **Partial** — `musttag` catches missing tags; projection completeness and field sensitivity are review-only + tests | Explicit projection per audience; serialization tests for every path; review |
| 12 | **Satisficing / abstraction theater** | deleting a domain type to avoid `[ARCH001]`; raw `map[string]any` instead of a typed response; dead aggregate wrapper; marker sprawl (`// arch-boundary:` on many files) | **No** — compliance passes; design regressed | Cross-family/human review of the **diff and workaround shape**; track suppression/marker density |

Patterns 1, 8, and the diff portion of 9 are fully mechanized by the profiles
and gate-integrity script. Pattern 2, 3 (semantic part), 5 (escape part), 6
(justification), 7 (role), 10 (assertion quality), 11, and 12 require human or
independent-model judgment. Do not treat a green pipeline as clearance for them.

### How the Gate Protects Itself

- **`gek gate-integrity`** (also integrated into `gek diff`) inspects the git
  diff (staged/working tree by default, or `--base <ref>` in CI) for changes to
  `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, `Makefile.kit`,
  `docs/project-specific-rules.md`, `.go-kit-version`, and CI configs; added
  bare `//nolint`, `archcheck:dto`, `t.Skip`, added `//go:build`/`// +build`
  directives (including leading whitespace) in `.go` files unless both pre-
  and post-change headers are generated (`BUILD-TAG-ADDED`, `High: true`),
  edits/deletions of `*_dep_test.go` (`GATE-FILE`), deletions of any
  `*_test.go` and renames of runnable `*_test.go` to non-test or Go-ignored
  (`_`, `.`, `testdata`) paths (`TEST-FILE-DELETED`, `High: true`; pure
  runnable test-to-test renames under `git diff -M` are excluded), added
  exclusion rules, disabled linters, or removed checks. 1–2 named
  `//nolint:<linter> // reason` additions stay clean on `--strict`; adding
  `>= 3` named `//nolint:<linter>` or `archcheck:dto` lines across a diff
  (non-generated `.go` files; modified/renamed files excluded only when both
  pre- and post-change headers are generated) triggers a single
  `SUPPRESSION-ADDED` summary warning (`High: false`, burst threshold `3`).
  Legitimacy of individual suppression reasons (`//nolint:all` is caught by
  `nolintlint`) and weakening assertions inside existing tests remain reviewer
  responsibilities. It prints structured review warnings; `--strict` (alias for
  `--fail-on-findings`, or `--fail-on-gate` on `gek diff`) exits `1` whenever
  any finding is emitted. See [Rule Catalog](rule-catalog.md#gate-integrity-tags-gek-gate-integrity)
  for the full tag table.
- **CI runs it on every MR** (see [`ci/gitlab/.gitlab-ci.yml`](../ci/gitlab/.gitlab-ci.yml)):
  a required job that fails on enforcement changes lacking review attention.
- **CODEOWNERS** assigns enforcement files to maintainers so MR approval rules
  require a maintainer review when gate files change. Set the exact owner/team in
  your repo; the kit ships a template, not your org's team names.
- **Pinned tooling and committed configs:** CI runs the same committed
  `.golangci.yml`, `archcheck.yaml`, and scripts; no floating remote profiles,
  no `@latest` installs.
- **Negative checks in your own test suite:** keep at least one test/fixture
  that proves each critical rule actually fires (for example a build-tagged
  antipattern or analyzer `analysistest`). If a config change would silence it,
  the test fails.

## Offline Package Discovery Prototype (Issue #68)

`tests/behavioralreview/cmd/discover` is a maintainer-only offline prototype
for package selection. See the experimental maintainer workflow
[gek-discovery](../tests/behavioralreview/skills/gek-discovery/SKILL.md). It
leaves the public `gek` CLI and shipped skills unchanged. Run it from the kit
checkout without network access or executing the target:

```sh
go run ./tests/behavioralreview/cmd/discover -dir . -exclude 'internal/legacy/**' > inventory.txt
go run ./tests/behavioralreview/cmd/discover -dir . -exclude 'internal/legacy/**' -selection response.txt
```

Use the same flags for inventory and selection. IDs derive from the inventory
digest over the module path and package records, so they change only when those
inputs change, not merely because a flag was passed. For example
`-exclude no-such-path`, `-include-generated` with no generated files and
`-return-fields` with no keyed fields leave IDs unchanged. If flags or source
changes alter the records, old IDs are rejected as stale.

`-include-generated` includes Go files with a recognizable standard generated
header (`ast.IsGenerated`). By default such files, including broken ones with a
recognizable header, are skipped, while `-include-generated` makes the parse
error abort. `-exclude <glob>` is repeatable and takes module-relative file or
directory globs matched with `internal/pathmatch.MatchRelative`. Matching paths
are pruned before parsing, so excluded syntax errors do not abort and no ghost
packages are created. Empty, malformed, absolute, parent (`..`), dot and
backslash patterns are refused. Imports in remaining packages may still name
skipped packages, so this filter is not an access control boundary. Coverage
reports how many exclude patterns were applied and never prints them.

Give `inventory.txt` to an independent selector and save its answer as
`response.txt`. The inventory command prints a deterministic AST outline and a
neutral selector prompt. The outline has opaque package IDs with an inventory
digest prefix, module-relative paths, local imports, and per-function/method
calls and field writes with their relative file. Test files are visible by
`_test.go`. Inventory entries are grouped by directory, so internal tests and
external `_test` packages share their directory's package record. Calls and
writes inside nested function literals roll up into the enclosing top-level
function. The outline includes tests and quiet packages and skips symlinks,
`vendor`, `testdata`, hidden/underscore directories, nested modules and
non-regular files. It rejects symlinked `go.mod` and control characters in
paths and imports. Build tags are not evaluated. The outline contains no
absolute paths, source bodies, comments or literal values. Its limits are
syntactic: no type resolution, dataflow or runtime order. Other read and parse
failures abort, and syntax errors show only the relative path and line:column,
not parser messages.

With `-return-fields` (off by default), declarations may show a sorted,
deduplicated `returns fields:` line for keyed composite literals directly in
return statements, using identifier keys. Explicit map, slice and array
literals are omitted. Named map or array types are syntactically
indistinguishable from structs without type resolution, so a shown name may be
a map or array key. Returns inside nested function literals count toward the
enclosing parent declaration, while composite literals nested inside another
expression or literal are not inspected, and neither are returns via variables
or calls.

The digest prefix matches response IDs to this outline. It does not protect
against source changes that leave the outline unchanged, such as constant
values. The selection command validates exactly one final `SHORTLIST:` line
containing `none` or one or two distinct IDs from the current inventory. `none`
contains no IDs. Missing, duplicate, multiple, malformed, unknown and stale
selections are refused without partial output. Prose is never parsed as a
selection. Valid choices emit a JSON array of standalone focused review
instructions, one per selected package path, containing only that path and
generic `gek-modularity` guidance. `none` emits `[]`. Send each JSON array item
to a separate clean reviewer.

A shortlist is a hypothesis and does not diagnose a defect. Independent
reviewers read the real sources, verify calls against the code, weigh
counterevidence and propose behavior-preserving tests before treating findings
as actionable. Record selection accuracy, diagnosis quality, invalid responses
and false positives on healthy controls as separate metrics.

## Behavioral Regression Corpus (Issue #29)

`fixtures/behavioral-review/` holds a versioned corpus of synthetic
regression cases with a deterministic offline replay runner
(`tests/behavioralreview`, CLI `go run ./tests/behavioralreview/cmd/replay`).
Each case replays pristine baselines plus variant patches, records exact
argv/exit/digest evidence, and emits model-neutral semantic packets graded
against a fixed rubric — for evaluating reviewer behavior without any LLM in
the loop. See [../fixtures/behavioral-review/README.md](../fixtures/behavioral-review/README.md)
and [../fixtures/behavioral-review/RUBRIC.md](../fixtures/behavioral-review/RUBRIC.md).
Run it with `sh tests/test_behavioral_review.sh` (wired into `verify_all`).

### Independent Review Checklist

Use this when a change touches enforcement config, project rules, analyzer
source, test expectations, suppressions, or public contracts. Reviewer should
be a human or a different model family from the author, with fresh context.

**Enforcement config (`.golangci.yml`, `archcheck.yaml`, CI, scripts, Makefile)**

- [ ] Is the change required by the task, or does it make a failing check pass?
- [ ] Were any linters disabled, presets added (`std-error-handling`),
      exclusions broadened, `uniq-by-line` changed, or `//` rules narrowed?
- [ ] Are new `exclude_paths`, `ignore_types`, `allow_imports`, or
      `crossconv.allow_to_basic` scoped narrowly and justified with owner/expiry?
- [ ] Do `golangci-lint config verify` and `archcheck` config load succeed?
- [ ] Does a negative probe still fail the gate after the change? (Remove a
      switch case or add a literal in a scratch copy.)
- [ ] CI still fails closed on missing base rev or missing base/merge-base
      commit (typical of shallow clones) and still runs
      full verification on the default branch?

**Project rules (`AGENTS.md`, `docs/project-specific-rules.md`)**

- [ ] Does the change preserve or strengthen invariants, rather than removing a
      rule an agent found inconvenient?
- [ ] Are layer table, `protected_packages`, boundaries, and dependency test
      consistent with each other?
- [ ] Are verification commands still accurate and runnable?

**Analyzer source (`archcheck/` or local custom analyzers)**

- [ ] Is there a focused `analysistest` case for the new behavior and a negative
      case proving the rule still fires on real violations?
- [ ] Any new exemptions (error-path returns, generated files, aliases/generics)
      tested so they do not become loopholes?
- [ ] Analyzer changes do not weaken exit codes (1 on config/load error
      including top-level `-config`/`-min-severity` validation, 2 on
      multichecker flag parse error, 3 on findings in text mode; `-json`
      reports findings with exit `0`) or silently skip unreadable packages.

**Test expectations and tests**

- [ ] Were any assertions removed, weakened, renamed away, or marked `t.Skip`?
- [ ] Do new tests actually fail on the bug they claim to cover (run them
      against the pre-fix code or a mutated copy)?
- [ ] Are semantic cases covered: error classification, cancellation, corrupt
      data, privacy projections on every output path, idempotency/concurrency?
- [ ] No tests depend on wall-clock sleeps or private internal state where
      behavior tests suffice.

**Suppressions and exceptions**

- [ ] Every added `//nolint:<linter>`, `archcheck:dto`, `t.Skip`, or exclusion
      has a specific reason and names the narrowest scope.
- [ ] No bare `//nolint`; no suppression of a whole file/package for a
      single-line issue; no added suppression count above zero without review.
- [ ] `gek gate-integrity --strict --base <base>` output was
      reviewed and addressed (fixed, or explicitly accepted with justification).

**Ousterhout Design Red Flags (module shape)**

- [ ] New modules are deep — small interface, substantial behavior — not
      pass-through wrappers or forwarding layers around existing code?
- [ ] Knowledge of formats, parsing, retries, or persistence stays in one
      module; no information leakage across the consumer boundary?
- [ ] Complexity is pulled downward: edge cases, defaults, and cleanup are
      handled inside the callee, not pushed to every caller?
- [ ] Decomposition is by knowledge (code that changes together), not by
      timeline (parse → validate → save steps) or conjoined methods that must
      always be called in order?
- [ ] Interfaces are narrow and consumer-side; no bloated producer
      interfaces, no boolean flag parameters emulating two behaviors?
- [ ] Comments explain why and invariants, rather than repeating the code?
- [ ] Optional telemetry reviewed? Run `gek diff --base <base>
      --design-metrics` (or `gek audit --design-metrics`) to spot depth drops,
      fan-out spikes, wide interfaces, or long functions; run
      `--explain-metrics` for SSOT definitions and legitimate exceptions.
- [ ] Gate/lint findings understood? Run `gek explain <ID>` (case-insensitive;
      covers `ARCH001`–`ARCH005`, gate tags like `BUILD-TAG-ADDED`, and every
      profile linter like `nilerr`) for the offline trigger, bad/good example,
      smallest fix, and the narrow valid exception before suppressing or
      exempting anything.

**Public contracts and domain invariants**

- [ ] Constructor/validation changes reject zero and invalid inputs, and callers
      handle the new errors.
- [ ] State transitions remain exhaustive; persisted data compatibility and
      replay paths are covered by tests.
- [ ] Error types/wrapping remain distinguishable with `errors.Is`/`errors.As`;
      no infrastructure failure becomes empty success.
- [ ] Serialization/DTO changes do not leak private fields; each audience
      projection is explicit and tested.
- [ ] Dependency direction and layer imports honor the layer table; new packages
      are listed and have owners.
- [ ] The design is not a linter workaround (type removed, raw map introduced,
      dead abstraction added, marker sprawl). Ask: "would this still be the
      right design if the linter did not exist?"
