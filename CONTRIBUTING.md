# Contributing to go-engineering-kit

Thanks for helping improve `go-engineering-kit` (`gek` and `archcheck`).
Keep changes small, tested, and consistent with the existing layout.

## Prerequisites

- Go `1.27.4` (the pinned toolchain; `go.mod` declares a `1.26.0` minimum)
- `golangci-lint` `2.16.0` (v2 config schema)
- `git`, `make`, and a POSIX `sh`

## Repository Layout

- Root module (`go.mod`): the `gek` CLI in `kit/`, embedded assets in
  `assets.go`, and `kit/cmd/release` for release packaging.
- `archcheck/`: standalone Go module with the `archcheck` analyzer and
  `cmd/archcheck`.
- `profiles/`: `minimal`, `standard`, `strict` golangci-lint v2 configs.
- `templates/`: files embedded into `gek` and written by `gek init`
  (`AGENTS.md`, `project-specific-rules.md`, `archcheck.yaml`,
  `Makefile.kit`, `arch_dep_test.go.tmpl`).
- `ci/`: GitLab and GitHub CI examples.
- `docs/`: user-facing documentation.
- `examples/`: compiling modeling examples and `antipattern`-tagged examples.
- `fixtures/`: sample consumer modules.
- `tests/`: verification suites.

## Build and Verify

Run the smallest relevant checks for the files you touched, then the broader
suite when feasible. Do not claim a check passed without running it.

```sh
# Root module (gek and embedded assets)
go vet ./... && go test -race -count=1 ./...

# archcheck module
(cd archcheck && go vet ./... && go test -race -count=1 ./...)

# Linter profiles
make verify-profiles

# Strict dogfood lint (root + kit + archcheck)
make dogfood

# Full verification suite
sh tests/verify_all.sh   # or: make verify-all
```

Build the CLI with:

```sh
go build -o bin/gek ./kit/cmd/gek
```

After `go mod download` has warmed the module cache, verify the offline build:

```sh
CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek
```

## Contribution Rules

- Keep dependencies minimal: the root `go.mod` requires only
  `gopkg.in/yaml.v3`; `archcheck/go.mod` requires only `golang.org/x/tools`
  and `gopkg.in/yaml.v3`.
- New non-trivial logic gets a test or self-check. Analyzer changes need
  positive and negative `analysistest` cases. Config changes need
  `golangci-lint config verify`.
- Keep public contracts stable unless the change updates docs and tests:
  rule IDs `[ARCH001]`–`[ARCH005]`, `archcheck` exit codes (`0` clean,
  `1` config/load/analysis error, `3` findings), the `archcheck.yaml` schema,
  severity levels, and `gek` subcommands and flags. Fail-closed behavior must
  not be weakened.
- Do not commit personal paths, secrets, internal hostnames, or tool-specific
  state. The kit must remain independent of any personal machine or service.
- Quote shell variables in scripts; keep `set -euo pipefail` semantics in test
  scripts.
- Match existing naming, structure, and formatting.

## Pull Request Process

1. Fork the repository and create a branch from `main`.
2. Make your change with tests/docs updated alongside it.
3. Run the smallest relevant checks above, then `make verify-all` when
   feasible.
4. Open a pull request against `main` with a clear summary and the test output
   you ran. Explain what changed and why, and call out any behavior or contract
   changes.

## License

By contributing, you agree that your contributions are licensed under the
Apache License, Version 2.0 (see `LICENSE`), consistent with the license's
"inbound = outbound" submission terms.
