# Adoption and Distribution

Two paths: start a new Go repo with the kit from commit one, or retrofit an
existing repo incrementally ([Brownfield](brownfield.md)). This page covers the
greenfield workflow using the unified `gek` CLI (implemented in v0.3.0 / M6,
shipped in v0.5.0; see
[roadmap](../ROADMAP.md)), mixed-tree adoption, and how to distribute and
version kit files.

## Greenfield Adoption Workflow

Prerequisites: Go toolchain, `golangci-lint` v2.16.0 (matching the profiles'
schema; another v2 release works after `config verify`), `git`, and the `gek`
binary (`go build -o bin/gek ./kit/cmd/gek`; offline variant with a warm
module cache after `go mod download`: `CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek`).
Run `gek version` to print the version, commit, build date, Go runtime
version, and the supported toolchain matrix this release is verified against
(Go 1.27.4, golangci-lint 2.16.0, companion `archcheck` matching the `gek`
version; `archcheck -version` works as a standalone single argument only).
Optional: `archcheck` (built from `archcheck/cmd/archcheck` and placed beside
`gek` or on `PATH`) for architecture rules, including experimental ARCH005.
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
   local `.golangci.yml` overrides it), tool paths and versions,
   discovered/active modules, `go.work`/orphan coverage, build tags, and a CGO
   race note. Config
   resolution order: explicit `--config` → local `.golangci.yml`/`.yaml` →
   explicit `--kit-root/profiles/<profile>/.golangci.yml` → embedded default.
   `archcheck` resolution order: explicit `--archcheck-bin` → explicit
   `--kit-root/bin/archcheck` → sibling next to canonicalized `gek` → `PATH`.
   Neither command ever trusts implicit CWD `profiles/` or `bin/archcheck`.

   For a single standalone `archcheck` check (optional), build it from
   `archcheck/` (`go build -o bin/archcheck ./cmd/archcheck`) and place it
   next to `gek` or on `PATH`. `gek check-architecture` and `gek verify`
   automatically apply the kit's severity policy.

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

[v0.5.1](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
(2026-12-27) is published at `github.com/trems/go-engineering-kit` with
reproducible release archives (`make release-artifacts`, see
[Install, verify, roll back](#install-verify-roll-back) below) for
darwin/{amd64,arm64} and linux/{amd64,arm64}. Install via `go install` or
from the GitHub Release, build from source, or build local artifacts.

| Strategy | How it works | Reproducible versions | Offline local dev | Per-project customization | Upgrade review | Maintenance cost |
|---|---|---|---|---|---|---|
| **1. Prebuilt `gek` + committed configs** | Repo commits `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, `Makefile.kit` (tagged with `.go-kit-version`); `gek` (+ optional `archcheck`) installed via the pinned release archive | Yes: version/SHA recorded; configs in git | Yes once binaries are cached/installed | Full: edit repo files | Explicit via `gek init` preview + normal PR diff | **Low** — no copied scripts, no kit source checkout |
| **2. Pinned Git dependency or release artifact** | `gek`/`archcheck` built from a pinned tag/commit or release archive; configs materialized via `gek init` | Yes if pinned by tag + checksum; fragile if `latest`/branch used | Partial: needs VCS/artifact cache; air-gapped CI needs mirror | Full for initialized copies; high drift if fetched verbatim | Visible as version bump; needs checksum pin | Medium — network, auth, mirror, and artifact retention concerns |
| **3. Standalone `go install`** | `go install <module>/kit/cmd/gek@vX.Y.Z` (available from `v0.5.1`, the first release with the canonical module paths; `v0.5.0` used the old `go-engineering-kit` module path) | Yes with `@vX.Y.Z` and sumdb; reproducible from source | No on first install; module proxy/cache required | Scaffolding writes copies; upgrades re-run `gek init` | Explicit version in command/CI; review generated diff | Medium — tool distribution and version skew across repos |
| **4. Go `tool` directive (Go 1.24+)** | Add `tool <module>/cmd/archcheck` to `go.mod`; run `go tool archcheck` | Yes: `go.mod`/`go.sum` pin exact version + checksum | Yes after cache or vendoring (`go mod vendor`) | Configs remain repo files; only the analyzer is shared | `go get`/`go mod tidy` diff is explicit and reviewable | Low–Medium — requires a published fetchable module and network/proxy on cold cache |
| **5. Optional Nix integration** | Flake/devshell or `buildGoModule` pins `gek`, `archcheck`, and `golangci-lint` in one lockfile | Yes: `flake.lock` hashes everything | Yes within Nix store/cache; no network after fetch | Configs still repo files; environment is shared | `nix flake update` diff pins new revision; reproducible | Medium — only for Nix-using teams; adds flake maintenance |

### Recommendation

Commit reviewed configs generated by `gek init` and record the kit revision in
`.go-kit-version`. Install `gek` via `go install` or from the checksummed
[v0.5.1 release archives](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
or build from the same revision.

### Install via go install

`v0.5.1` is the first release with the canonical module paths, so `go install`
works (`v0.5.0` used the old `go-engineering-kit` module path and cannot be
installed this way):

```sh
go install github.com/trems/go-engineering-kit/kit/cmd/gek@v0.5.1
go install github.com/trems/go-engineering-kit/archcheck/cmd/archcheck@v0.5.1
```

`archcheck@v0.5.1` resolves via the nested module tag `archcheck/v0.5.1`.
Pin the exact version in CI — never `@latest`.

### Install, verify, roll back

The published release provides reproducible archives; locally you can rebuild
them identically (same host OS/arch compiler):

```sh
make release-artifacts RELEASE_VERSION=0.5.1 RELEASE_COMMIT=<sha> RELEASE_OUT=dist
```

This builds `darwin/amd64`, `darwin/arm64`, `linux/amd64`, and `linux/arm64`
archives (each containing `gek`, `archcheck`, and `VERSION`) plus
`SHA256SUMS`. Builds are byte-identical across repeated runs and source
directories on the same host OS/arch compiler (cross-host rebuilds may differ
byte-for-byte). Verify against the published `SHA256SUMS` from
the [release page](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1).
Clean install with checksum verification and symlink rollback:

```sh
(cd dist && shasum -a 256 -c SHA256SUMS)   # or sha256sum -c SHA256SUMS
mkdir -p ~/opt/go-kit/v0.5.1
tar -xzf dist/go-engineering-kit_0.5.1_<os>_<arch>.tar.gz -C ~/opt/go-kit/v0.5.1 --strip-components=1
ln -sfn ~/opt/go-kit/v0.5.1 ~/opt/go-kit/current   # put ~/opt/go-kit/current on PATH
# Roll back by switching the symlink back to the previous versioned directory:
ln -sfn ~/opt/go-kit/<previous-version> ~/opt/go-kit/current
```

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
- Installing `archcheck` or `gek` with `@latest` in CI; pin a tag or commit.
- Copying the kit's own `AGENTS.md` (maintainer rules) into a product repo;
  use `gek template AGENTS.md` (or `gek init`) and
  `gek template project-specific-rules.md`.

## Nix (Optional)

If your team already uses Nix, pin `golangci-lint`, `gek`, and `archcheck` in a
devshell or flake input; examples are intentionally omitted because Nix setups
vary and are not required by the kit. The only requirement is that the pinned
`golangci-lint` is v2-compatible and `gek`/`archcheck` are built from the same
version recorded in `.go-kit-version`.
