# Adoption and Distribution

Two paths: start a new Go repo with the kit from commit one, or retrofit an
existing repo incrementally ([Brownfield](brownfield.md)). This page covers the
greenfield workflow using the unified `gek` CLI (implemented in v0.3.0 / M6,
shipped in v0.5.0; see
[changelog](../CHANGELOG.md)), mixed-tree adoption, and how to distribute and
version kit files.

## Greenfield Adoption Workflow

Prerequisites: Go toolchain, `golangci-lint` v2.16.0 (matching the profiles'
schema; another v2 release works after `config verify`), `git`, and the single
`gek` binary (installed via `go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@<version>`,
`go install github.com/trems/go-engineering-kit/kit/cmd/gek@<version>`, or
built from source with `go build -o bin/gek ./kit/cmd/gek`; offline variant
with a warm module cache: `CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek`).
`gek` embeds `archcheck` (`gek archcheck`), linter profiles, and templates — no
separate `archcheck` binary is required.

> **Version pin warning:** the published tag `v0.6.0` — and `@latest`, until a
> post-#11 tag is released — predates the single-binary embedded `archcheck`
> (#11) and would require a standalone `archcheck` install. Until the next
> post-#11 release tag is cut, install the verified interim commit pin
> `83a95ba81a35209a0d26eb8896b7c986350a3706` (resolved Go pseudo-version
> `v0.6.1-0.20261229111318-83a95ba81a35`), or a post-#11 release tag once
> published. Never pin `@latest` in CI.

Run `gek version` to print the
version, commit, build date, Go runtime version, and the supported toolchain
matrix (Go 1.27.4, golangci-lint 2.16.0, built-in `archcheck` matching `gek`;
`gek archcheck -version` works as a standalone single argument only).
Race tests (`gek test-race` and `gek verify`) may require `CGO_ENABLED=1` and a
C compiler depending on platform and packages (e.g. on Linux with
`CGO_ENABLED=0` `go test -race` fails with `requires cgo`, whereas on Go 1.27.4
`darwin/arm64` it ran cleanly). `gek` fails closed with exit `2` when the race
detector is unavailable.

1. **Create the module and choose a layout.** Minimum viable layout:

   ```
   cmd/<app>/main.go
   internal/domain/        # protected by archcheck; stdlib imports only
   internal/service/       # use cases; depends on domain + storage ports
   internal/storage/       # adapters/DB/files; implements service ports
   ```

   Small CLIs can start with `cmd/` + one or two packages and skip `archcheck`
   until a real invariant appears. Do not create layers you cannot justify.

2. **Preview adoption (non-destructive).** Run from anywhere once `gek` is on
   `PATH` (no kit source checkout required):

   ```sh
   gek init --target /path/to/your-repo --profile standard
   ```

   By default this is a dry run: it prints what would be written (or emits JSON
   with `--format json`) and shows conflicts. It **never overwrites** existing
   files: same-content files are reported `identical`; existing differing
   `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, or `Makefile.kit` are left
   untouched and (with `--apply`) the new version is written as
   `<file>.kit-new` for manual merge. Existing `.golangci.yaml` /
   `.archcheck.yaml` alternative spellings are not shadowed — `gek init`
   stages `<file>.kit-new` instead and warns if both exist.

   `gek init` runs an **atomic symlink-ancestor preflight**: a symlinked
   target directory or any symlink component inside the target along a write
   path aborts the entire run with exit `2` before a single byte is written. It
   also runs a **Git ignore preflight** warning when a prospective adopted file
   would be ignored by Git (created locally, never committed or reviewed). The
   warning names the actual source — repository `.gitignore`, global
   `core.excludesFile`, or `.git/info/exclude` — skips tracked destinations,
   and respects `!` negations.

   Add `--apply` after reviewing the preview:

   ```sh
   gek init --target /path/to/your-repo --profile standard --apply
   ```

   `gek init` writes only embedded configs (`.golangci.yml`, `Makefile.kit`,
   `AGENTS.md`, plus `archcheck.yaml` for `strict`). It never writes shell
   scripts or auto-generated placeholder Go code. Re-run with a newer `gek`
   version to upgrade; existing customized files stay intact and new versions
   arrive as `*.kit-new` for manual review.

   **Strict + brownfield: `--discover`.** With `--profile strict`, add
   `--discover` to propose a tailored `archcheck.yaml` per discovered Go
   module instead of the generic embedded one:

   ```sh
   gek init --profile strict --discover            # preview (dry-run)
   gek init --profile strict --discover --apply
   ```

   Discovery inspects package directory names by complete segments
   (`domain`/`model`/`core` → domain, `service`/`usecase`/`app` → service,
   `transport`/`http`/`grpc` → transport, `adapter`/`adapters`/`storage`/
   `repo`/`infra` → other outer layers, `cmd`/`cli` → entry points), never
   follows symlinked directories or
   `go.mod` files outside the target, and attributes packages to their nearest
   module. Each proposed config keeps the strict defaults, protects the
   inferred domain roots, and adds named boundaries: the domain boundary
   denies the service, outer, transport and entry-point roots plus direct I/O
   imports (`database/sql`, `net/http`, `os/exec`); a service boundary denies
   transport/entry-point roots and `net/http` (never persistence layers). Every proposal is validated with the shared archcheck
   validator before preview or apply; a module where no domain is inferred
   gets `protected_packages: []` with empty boundaries plus a warning that
   manual configuration is required — nothing is fabricated. The output is a
   reviewable heuristic, not proof of a dependency direction: review every
   inferred root (the full content is shown in the text preview and exposed
   as `discovered_configs` in `--format json`) and keep
   `crossconv.allow_to_basic: false`; the brownfield escape hatch remains a
   manual, reviewed config edit.

3. **Add optional starter files with `gek template`.** Print verbatim embedded
   templates or profile configs to stdout (read-only, no kit checkout needed):

   | Embedded asset | Target in your repo | Written by `gek init`? | Notes |
   |---|---|---|---|
   | `profiles/<profile>/.golangci.yml` | `.golangci.yml` | yes | edit `depguard` files glob if your domain path differs |
   | `profiles/strict/archcheck.yaml` / `archcheck.yaml` | `archcheck.yaml` | `strict` only | for `minimal`/`standard`, from project root run `(set -C; gek template archcheck.yaml > archcheck.yaml)`; adjust `protected_packages` / `boundaries` |
   | `AGENTS.md` | `AGENTS.md` | yes | keep short; merge with existing rules |
   | `Makefile.kit` | `Makefile.kit` (then `include Makefile.kit` from `Makefile`) | yes | thin targets delegating only to `gek` (`check-fast` → `gek check --fast`, `verify` → `gek verify`, etc.); no shell fallback |
   | `project-specific-rules.md` | `docs/project-specific-rules.md` | no | `(set -C; mkdir -p docs && gek template project-specific-rules.md > docs/project-specific-rules.md)`; fill in layering, invariants, commands |
   | `arch_dep_test.go.tmpl` | `arch_dep_test.go` | no | `(set -C; gek template arch_dep_test.go.tmpl > arch_dep_test.go)`; replace module path, layer table, denied imports |
   | `ci/<platform>/...` | CI config | no | copy/merge from kit CI examples (`ci/gitlab/.gitlab-ci.yml`, `ci/github/go-quality.yml`) |

   Run `gek template --list` to see every embedded asset name. Run redirects
   from your consuming project root under `set -C` (noclobber) — or stage to
   a temp file — so existing customized files are never clobbered.

4. **Verify config and tool resolution.** Run:

   ```sh
   gek doctor
   ```

   `gek doctor` reports effective config source (`flag`, `local`, `kit-root`,
   or `embedded`; `--profile` is shown as the fallback profile label when a
   local `.golangci.yml` overrides it), tool paths and versions (with
   `archcheck` reported as `built-in`), discovered/active modules,
   `go.work`/orphan coverage, build tags, and a CGO race note. Every distinct
   effective golangci config is verified with `golangci-lint config verify`
   and every effective `archcheck.yaml` is strictly parsed: invalid configs
   are problems (exit `1`), while risky settings (`std-error-handling`
   preset, `issues.uniq-by-line: true`) and `go`/`golangci-lint` version
   drift from the verified versions are warnings (exit stays `0`). Config
   resolution order: explicit `--config` → local `.golangci.yml`/`.yaml` →
   explicit `--kit-root/profiles/<profile>/.golangci.yml` → embedded default.
   `archcheck` runs via the built-in `gek archcheck` subcommand by default
   (`--archcheck-bin` remains an explicit override). Neither command ever
   trusts implicit CWD `profiles/` or `bin/archcheck`.

   To run `archcheck` directly, invoke `gek archcheck [-config archcheck.yaml] ./...`.
   `gek check-architecture` and `gek verify` automatically apply the kit's
   severity policy.

5. **Prove the gate is live.** Run `gek check --fast`, `gek check`,
   `gek check-architecture`, and `gek test-race` (or `make check-fast`,
   `make verify`). Then intentionally break a rule (remove a switch case,
   construct a protected type with `domain.Thing{}`) and confirm the gate fails
   before restoring it. Green must mean "checked", not "not checked".

6. **Wire CI.** Copy or merge the pipeline example for your platform:
   [GitLab](../ci/gitlab/.gitlab-ci.yml), [GitHub](../ci/github/go-quality.yml).
   Both CI examples are syntax-validated only and have **not** been executed on
   live remote runners.
   If your main build uses `CGO_ENABLED=0`, run `gek test-race` / `gek verify`
   in a separate `CGO_ENABLED=1` job with a C compiler when your platform or
   packages require it (e.g. Linux with `CGO_ENABLED=0`). When the race detector
   is unavailable, `gek` fails closed with exit `2` — never silent green.
   `gek verify` reports `go-test` and `go-test-race` separately.

7. **Enable continuous-agent workflow.** Point your agent at `AGENTS.md` and
   `docs/project-specific-rules.md`; agents run `make check-fast` (`gek check --fast`)
   each loop and `make verify` (`gek verify`) before declaring done
   ([Agent Workflow](agent-workflow.md)).

## Mixed-Tree Adoption (Go Module in a Non-Go Repo)

When adding a Go module under an existing Python, JS, or polyglot repository:

```sh
# Adopt strictly inside the Go subdirectory; parent tree is untouched
gek init --target services/billing --profile standard --apply

# Run diagnostics and gates scoped to that subdirectory
gek doctor --dir services/billing
gek check --dir services/billing
gek diff --dir services/billing --base origin/main
gek verify --dir services/billing
```

`gek init` writes only embedded configs inside `--target`. `gek` itself builds
with `go build -o bin/gek ./kit/cmd/gek` (and offline with
`CGO_ENABLED=0 GOPROXY=off` given a warm module cache after `go mod download`).
For `gek check` / `gek diff`,
CGO requirements depend on whether your packages import C. For `gek test-race`
and `gek verify`, `-race` may require `CGO_ENABLED=1` and a C compiler depending
on platform and packages (e.g. Linux with `CGO_ENABLED=0` fails with
`requires cgo`, while Go 1.27.4 `darwin/arm64` ran `-race` with
`CGO_ENABLED=0`); `gek` fails closed with exit `2` when unavailable.

## Distribution and Reuse Options

`go-engineering-kit` distributes as a single root Go module
(`github.com/trems/go-engineering-kit`) with one binary (`kit/cmd/gek`) that
embeds profiles, templates, and `gek archcheck`. Install with standard Go
tooling (`go get -tool` / `go tool gek` on Go 1.24+, `go install`, or
`go build` from source).

| Strategy | How it works | Reproducible versions | Offline local dev | Per-project customization | Upgrade review | Maintenance cost |
|---|---|---|---|---|---|---|
| **1. Go `tool` directive (Go 1.24+) + committed configs** | `go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z` (in `go.mod` or a separate `tools.mod`); run `go tool gek ...`; configs committed via `gek init` | Yes: `go.mod`/`go.sum` pin exact tag + sumdb checksum | Yes after cache or vendoring | Full: edit repo files | `go.mod` bump + `gek upgrade` diff | **Low** — zero custom installer, one binary |
| **2. Pinned `go install` + committed configs** | `go install github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z`; configs materialized via `gek init` | Yes with `@vX.Y.Z` and sumdb; reproducible from source | Yes once installed/cached | Full: edit repo files | Explicit tag in CI + `gek upgrade` diff | **Low** — works on every Go version |
| **3. Preinstalled runner image / internal mirror** | Build `gek` once into CI base image or internal Go proxy mirror (`GOPROXY`) | Yes when image/tag is pinned | Yes (air-gapped friendly) | Full: edit repo files | Image or proxy version bump | Medium — requires image maintenance |
| **4. Optional Nix integration** | Flake/devshell or `buildGoModule` pins `gek` and `golangci-lint` in one lockfile | Yes: `flake.lock` hashes everything | Yes within Nix store/cache; no network after fetch | Configs still repo files; environment is shared | `nix flake update` diff pins new revision; reproducible | Medium — only for Nix-using teams; adds flake maintenance |

### Recommendation

Commit reviewed configs generated by `gek init` and record the kit revision in
`.go-kit-version`. Pin `gek` per repository with Go 1.24+ `go get -tool` (or a
separate `tools.mod`) or install a pinned version via `go install`.

### Install via `go tool` (Go 1.24+, recommended)

```sh
# Pin in go.mod:
go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
go tool gek version

# Or isolate tool dependencies in tools.mod:
go mod init -modfile=tools.mod example.com/myrepo/tools
go get -modfile=tools.mod -tool github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
go tool -modfile=tools.mod gek doctor
```

### Install via `go install`

```sh
go install github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
gek version
```

`gek version` populates version and commit metadata automatically from
`runtime/debug.ReadBuildInfo()`. Pin an exact `@vX.Y.Z` tag in CI — never
`@latest`. To roll back, pin the previous version tag (`go get -tool ...@v<prev>`
or `go install ...@v<prev>`). See [Releasing and Rollback](releasing.md).

### Upgrading kit-managed files (`gek upgrade`)

`gek upgrade` is the offline update path for kit-managed files (embedded
assets, no network updater). It reuses the `gek init` planner, so all
preflights (symlink ancestors, Git ignore warnings, alternate-config
shadowing) and conflict staging behave identically:

```sh
target=/path/to/your-repo
# Dry-run (default): accurate unified diffs, nothing written
gek upgrade --profile standard --target "$target"
# Apply: create missing files, stage conflicts as *.kit-new
gek upgrade --profile standard --target "$target" --apply
git -C "$target" status --short --untracked-files=all
git -C "$target" diff
```

`--apply` never overwrites existing local edits or edited `*.kit-new` files
(exit `1` when preserved) and on a completed run prints an exact rollback hint
listing only the paths it created or wrote in that run — existing and
preserved files are never advised for deletion. Inspect new files separately
because `git diff` omits untracked files. Merge `*.kit-new` conflicts manually, rerun `gek doctor`
and `gek verify`, and update `.go-kit-version` in the same change.
`gek gate-integrity` flags edits to `.go-kit-version` and gate files so
reviewers check actual tool revisions. The equivalent older flow
(`gek init --target "$target" --profile standard --apply`) still works for
creating missing files.

### Anti-patterns to avoid

- Fetching kit configs from a moving branch or unpinned URL in CI.
- Running a scaffolder that overwrites project-customized `AGENTS.md` or
  `.golangci.yml` without showing a diff.
- Installing `gek` with `@latest` in CI; pin an exact tag or commit.
- Copying the kit's own `AGENTS.md` (maintainer rules) into a product repo;
  use `gek template AGENTS.md` (or `gek init`) and
  `gek template project-specific-rules.md`.

## Nix (Optional)

If your team already uses Nix, pin `golangci-lint` and `gek` in a
devshell or flake input; examples are intentionally omitted because Nix setups
vary and are not required by the kit. The only requirement is that the pinned
`golangci-lint` is v2-compatible and `gek` is built from the same
version recorded in `.go-kit-version`.
