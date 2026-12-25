# Maintainer Instructions for `go-engineering-kit`

These are the rules for editing **this kit**. They are not the instructions for
repositories that adopt the kit — that template lives at
[`templates/AGENTS.md`](templates/AGENTS.md) and must stay short and generic.
Do not copy this file into a consuming repository.

## What This Repo Is

A standalone toolkit: linter profiles, the `archcheck` analyzer, the
`kit-engine` Go core, thin shell wrappers, templates, CI examples, docs,
examples, fixtures, and tests. It must remain independent of any personal
machine path, corporate service, agent runtime, or specific LLM. No file or
script may hardcode absolute home-directory paths, internal hostnames, or
tool-specific state.

## Layout and Ownership Boundaries

- `archcheck/` — standalone Go module (`go-engineering-kit/archcheck`, own
  `go.mod`); `go/analysis` passes `ctorbypass`, `crossconv`, `domainfields`,
  `domainboundary`; entry point `cmd/archcheck/main.go`.
- `kit/` — the `kit-engine` Go core (own `go.mod`, stdlib + `yaml.v3` only):
  hunk-level diff filtering, multi-module discovery, build-tag propagation,
  severity tiers, JSON/Markdown reporting; entry point `cmd/kit-engine`,
  built to `bin/kit-engine`. Shell scripts delegate to it when present and
  fall back to plain POSIX shell when absent.
- `profiles/` — `minimal`, `standard`, `strict` golangci-lint v2 configs
  (`version: "2"`), each verified with `golangci-lint config verify`;
  `profiles/strict/archcheck.yaml`.
- `scripts/` — `kit-check.sh` (subcommands `check-fast`, `check`,
  `check-architecture`, `check-changes`, `audit`, `test`, `test-race`,
  `verify`), `check-changes.sh`, `check-gate-integrity.sh`, `preview-adopt.sh`.
- `templates/` — files copied into consuming repos (`AGENTS.md`,
  `project-specific-rules.md`, `archcheck.yaml`, `Makefile.kit`,
  `arch_dep_test.go.tmpl`).
- `ci/` — GitLab pipeline example + notes, optional GitHub Actions workflow.
- `docs/` — user-facing documentation; keep it concise and accurate to the
  actual tools/configs.
- `examples/` — compiling modeling examples + build-tagged (`antipattern`)
  antipattern examples.
- `fixtures/` — `small-cli`, `layered-service`, `brownfield-legacy`,
  `nonstandard-layout` modules.
- `tests/` — verification shell suites.
- `Makefile` — kit development/test entry points.

Keep public contracts stable unless the change explicitly updates docs and
consumers:

- Rule IDs and diagnostic prefix `[ARCH001]`–`[ARCH004]`.
- `archcheck` exit codes: `0` clean, `1` config/load/analysis error, `3`
  findings; fail closed when no config is found or YAML is invalid/unknown-key.
- `archcheck.yaml` schema keys exactly as documented in
  `templates/archcheck.yaml` and `docs/rule-catalog.md`.
- Script subcommand names and fail-closed behavior for `check-changes`.
- Severity levels (`blocking`/`advisory`/`audit`/`off`) and the `kit-engine`
  CLI subcommands/flags (`check-changes`, `audit`, `check-architecture`,
  `gate-integrity`, `modules`) as documented in `docs/rule-catalog.md`.

## Editing Rules

- Keep the kit small and removable. Prefer standard Go tooling and existing
  linters over new custom code or dependencies. Do not add a dependency without
  a concrete need; `archcheck` may depend only on `golang.org/x/tools` and
  `gopkg.in/yaml.v3` (already declared).
- No shell-injection-prone paths: quote variables, avoid eval, keep
  `set -euo pipefail` semantics in new scripts.
- New non-trivial logic (an analyzer branch, parser, script behavior) gets a
  test or self-check. Analyzer changes need positive and negative
  `analysistest` cases. Config changes need `golangci-lint config verify`.
- Preserve error handling and validation when moving/merging code.
- Comment only the why the code cannot show, in one line.
- Docs: high signal, idiomatic Go examples, no fluff, no unverified claims.
  Treat research percentages as empirical observations with caveats; never as
  universal guarantees. Keep the six follow-up corrections in
  `docs/research.md` and `docs/rule-catalog.md` honest.
- Templates for consuming repos must not mention this kit's maintainer layout or
  paths unless explicitly referencing a copy step; `templates/AGENTS.md` stays
  under ~110 lines and delegates project specifics to
  `docs/project-specific-rules.md`.
- Match existing naming, structure, and formatting.

## Verification

Use the locally installed pinned toolchain where available: Go 1.27.4,
golangci-lint 2.16.0 (v2 schema), `archcheck` built from `archcheck/`.

```sh
# Config parse checks
golangci-lint config verify -c profiles/minimal/.golangci.yml
golangci-lint config verify -c profiles/standard/.golangci.yml
golangci-lint config verify -c profiles/strict/.golangci.yml

# archcheck module
(cd archcheck && go test ./... && go vet ./... && go build -o /tmp/archcheck ./cmd/archcheck)

# Kit verification suites (if present)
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
- For script edits: exercise both success and fail-closed paths (missing base
  rev, shallow clone, missing config).
- Do not commit or push unless the task explicitly asks; leave the worktree
  ready for review.
- Do not edit files outside the task's stated scope or touch external repos.
