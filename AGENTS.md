# Maintainer Instructions for `go-engineering-kit`

These are the rules for editing **this kit**. They are not the instructions for
repositories that adopt the kit — that template lives at
[`templates/AGENTS.md`](templates/AGENTS.md) and must stay short and generic.
Do not copy this file into a consuming repository.

## What This Repo Is

A standalone toolkit: linter profiles, the `archcheck` analyzers, the unified
`gek` CLI (with embedded profiles, templates, and built-in `gek archcheck`),
templates, CI examples, docs, examples, fixtures, and tests. It must remain
independent of any personal machine path, corporate service, agent runtime, or
specific LLM. No file or script may hardcode absolute home-directory paths,
internal hostnames, or tool-specific state.

Distribution uses the single root Go module `github.com/trems/go-engineering-kit`
via standard Go tooling (`go install github.com/trems/go-engineering-kit/kit/cmd/gek@<version>`
or Go 1.24+ `go get -tool` / `go tool gek`); releases remain manual git tag
actions (see `docs/releasing.md`).

## Layout and Ownership Boundaries

- `go.mod`, `go.sum`, `assets.go` — single root Go module
  (`github.com/trems/go-engineering-kit`, `golang.org/x/tools` and
  `gopkg.in/yaml.v3` only). `assets.go` uses `//go:embed all:profiles all:templates`
  as the single source of truth for embedded assets (stdlib only, no cycle).
- `archcheck/` — built-in `go/analysis` package under the root module (no
  separate `archcheck/go.mod`): passes `ctorbypass`, `crossconv`,
  `domainfields`, `domainboundary`, `passthrough`, and subcommand runner
  `archcheck/run.go` invoked by `gek archcheck`.
- `kit/` — `gek` implementation under the root module (no separate
  `kit/go.mod`): single entry point `kit/cmd/gek/main.go` built to `bin/gek`,
  and internal packages `adopt`, `cli`, `diff`, `doctor`, `explain`, `gate`,
  `metrics`, `modules`, `report`, `runner`, `severity`, `upgrade`, `version`.
- `profiles/` — `minimal`, `standard`, `strict` golangci-lint v2 configs
  (`version: "2"`), each verified with `golangci-lint config verify`;
  `profiles/strict/archcheck.yaml`.
- `templates/` — canonical files embedded into `gek` and written by `gek init`
  or printed by `gek template` (`AGENTS.md`, `project-specific-rules.md`,
  `archcheck.yaml`, `Makefile.kit`, `arch_dep_test.go.tmpl`).
- `ci/` — GitLab pipeline example + notes, optional GitHub Actions workflow.
- `docs/` — user-facing documentation; keep it concise and accurate to the
  actual tools/configs.
- `examples/` — compiling modeling examples + build-tagged (`antipattern`)
  antipattern examples.
- `fixtures/` — `small-cli`, `layered-service`, `brownfield-legacy`,
  `nonstandard-layout` modules.
- `tests/` — verification suites.
- `Makefile` — kit development/test entry points.

Note: the v0.2.0 shell wrappers (`scripts/*.sh`) and `kit-engine` are retired
in v0.3.0 (M6); do not reintroduce duplicate shell implementations or legacy
compatibility aliases.

Keep public contracts stable unless the change explicitly updates docs and
consumers:

- Rule IDs and diagnostic prefix `[ARCH001]`–`[ARCH005]`.
- `gek archcheck` exit codes: `0` clean (or `-json`), `1` config/load/analysis
  error, `2` multichecker flag parse error, `3` findings in text mode; fail
  closed when no config is found or YAML is invalid/unknown-key.
- `archcheck.yaml` schema keys exactly as documented in
  `templates/archcheck.yaml` and `docs/rule-catalog.md`.
- Severity levels (`blocking`/`advisory`/`audit`/`off`) and the `gek` CLI
  subcommands/flags (`init`, `doctor`, `template`, `upgrade`, `explain`,
  `version`, `diff`, `check`, `verify`, `audit`, `check-architecture`,
  `archcheck`, `gate-integrity`, `modules`, `test`, `test-race`, `compare`) as
  documented in `docs/rule-catalog.md`. `diff`, `audit`, `check`, `verify`,
  `check-architecture` (and `test`/`test-race`) additionally accept
  `--format gitlab|sarif|summary` (gate exit codes unchanged across
  formats); `gek compare` renders `comparable: false` with concrete reasons
  (exit `0`) for any input that is not a complete, comparable audit report
  instead of fabricated counts, and exits `2` only on unreadable/unparseable
  JSON or invalid flags. Build metadata (`version`/`commit`/`date`) supports
  link-time `-ldflags -X` overrides and falls back to
  `runtime/debug.ReadBuildInfo()` (`go install`/`go tool`), never shelling out
  to git at runtime. `gek upgrade` is offline (embedded assets, no network
  updater) and never overwrites existing local edits.
- Fail-closed behavior: never trust implicit CWD `profiles/` or
  `bin/archcheck`; fail closed (exit `2`) on missing base revision, shallow
  clone, missing config, symlinked adoption ancestors, or unavailable race
  detector.

## Editing Rules

- Keep the kit small and removable. Prefer standard Go tooling and existing
  linters over new custom code or dependencies. Do not add a dependency without
  a concrete need; the unified root module may depend only on
  `golang.org/x/tools` and `gopkg.in/yaml.v3` (already declared).
- No shell-injection-prone paths: quote variables, avoid eval, keep
  `set -euo pipefail` semantics in test scripts.
- New non-trivial logic (an analyzer branch, parser, CLI behavior) gets a test
  or self-check. Analyzer changes need positive and negative `analysistest`
  cases. Config changes need `golangci-lint config verify`.
- Preserve error handling and validation when moving/merging code.
- Comment only the why the code cannot show, in one line.
- Docs: high signal, idiomatic Go examples, no fluff, no unverified claims.
  Treat research percentages as empirical observations with caveats; never as
  universal guarantees. Keep the six follow-up corrections in
  `docs/research.md` and `docs/rule-catalog.md` honest.
- Future work lives in GitHub Issues and Milestones; repository docs describe
  current behavior and dated shipped history (see `ROADMAP.md`).
- Templates for consuming repos must not mention this kit's maintainer layout or
  paths unless explicitly referencing a copy step; `templates/AGENTS.md` stays
  under ~110 lines and delegates project specifics to
  `docs/project-specific-rules.md`.
- Match existing naming, structure, and formatting.

## Verification

Use the locally installed pinned toolchain where available: Go 1.27.4,
golangci-lint 2.16.0 (v2 schema), `gek` built from `./kit/cmd/gek`.

```sh
# Config parse checks
golangci-lint config verify -c profiles/minimal/.golangci.yml
golangci-lint config verify -c profiles/standard/.golangci.yml
golangci-lint config verify -c profiles/strict/.golangci.yml

# Unified root module (gek + built-in archcheck + embedded assets)
go vet ./... && go test -race -count=1 ./...
go build -o /tmp/gek ./kit/cmd/gek
# Offline variant (warm module cache after `go mod download`):
CGO_ENABLED=0 GOPROXY=off go build -o /tmp/gek ./kit/cmd/gek

# Strict dogfood
golangci-lint run -c profiles/strict/.golangci.yml ./...

# Kit verification suites
make verify-all
sh tests/verify_all.sh
```

Before finishing any change:

- Run the smallest relevant checks for touched files, then the broader suite
  when feasible. Do not claim a check passed without running it.
- For docs/templates/CI edits: verify internal relative Markdown links exist,
  `templates/AGENTS.md` line count, and YAML validity of
  `ci/gitlab/.gitlab-ci.yml`, `ci/github/go-quality.yml`, and
  `templates/archcheck.yaml`.
- For CLI/test edits: exercise both success and fail-closed paths (missing base
  rev, shallow clone, missing config, symlinked target, unavailable race
  detector where applicable).
- Do not commit or push unless the task explicitly asks; leave the worktree
  ready for review.
- Do not edit files outside the task's stated scope or touch external repos.
