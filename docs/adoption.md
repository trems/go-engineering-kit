# Adoption and Distribution

Two paths: start a new Go repo with the kit from commit one, or retrofit an
existing repo incrementally ([Brownfield](brownfield.md)). This page covers the
greenfield workflow, how to distribute and version kit files, and why the
recommended approach is committed, versioned copies plus preview-based upgrades.

## Greenfield Adoption Workflow

Prerequisites: Go toolchain, `golangci-lint` v2.16.0 (matching the profiles'
schema; another v2 release works after `config verify`), `git`. Optional:
`archcheck` (built from this kit) for `[ARCH001]`–`[ARCH004]`.

1. **Create the module and choose a layout.** Minimum viable layout:

   ```
   cmd/<app>/main.go
   internal/domain/        # protected by archcheck; stdlib imports only
   internal/service/       # use cases; depends on domain + storage ports
   internal/storage/       # adapters/DB/files; implements service ports
   ```

   Small CLIs can start with `cmd/` + one or two packages and skip `archcheck`
   until a real invariant appears. Do not create layers you cannot justify.

2. **Preview adoption (non-destructive).** From the kit checkout:

   ```sh
   scripts/preview-adopt.sh --target /path/to/your-repo --profile standard
   ```

   By default this is a dry run: it prints what would be copied and shows
   conflicts. It **never overwrites** existing files: same-content files are
   reported identical; existing differing `.golangci.yml`, `AGENTS.md`, or
   `Makefile.kit` are left untouched and (with `--apply`) the new version is
   written as `<file>.kit-new` for manual merge. Add `--apply` after reviewing
   the preview. The preview handles `.golangci.yml`, `archcheck.yaml` (strict
   profile only), `Makefile.kit`, `AGENTS.md`, and the gate scripts
   (`scripts/kit-check.sh`, `scripts/check-changes.sh`,
   `scripts/check-gate-integrity.sh`); the remaining files in the
   table are copied manually or adapted from the kit. Re-run with a new kit
   version to upgrade; existing customized files stay intact and new versions
   arrive as `*.kit-new` for manual review.

   The preview also runs a **`.gitignore` preflight**: if the target repo
   ignores any adopted file (`.golangci.yml`, `archcheck.yaml`,
   `Makefile.kit`, `AGENTS.md`, `scripts/kit-check.sh`, ...), it prints
   `WARNING: .gitignore ignores <file>`. An ignored gate file is created but
   never committed or reviewed — un-ignore it before relying on the gate.

3. **Copy or adapt the files.**

   | Kit file | Target in your repo | Preview copies it? | Notes |
   |---|---|---|---|
   | `profiles/<profile>/.golangci.yml` | `.golangci.yml` | yes | edit `depguard` files glob if your domain path differs |
   | `profiles/strict/archcheck.yaml` / `templates/archcheck.yaml` | `archcheck.yaml` | strict only | for minimal/standard copy `templates/archcheck.yaml` if using `archcheck`; adjust `protected_packages` / `boundaries` |
   | `templates/AGENTS.md` | `AGENTS.md` | yes | keep short; merge with existing rules |
   | `templates/Makefile.kit` | `Makefile.kit` (then `include Makefile.kit` from `Makefile`) or `Makefile` | yes | include fragment avoids clobbering an existing `Makefile`; it does not touch your `SHELL`. If your Makefile already defines `test:`, the alias adds `kit-test` as an extra prerequisite (your recipe still runs, after the kit tests); set `KIT_NO_TEST_ALIAS := 1` to skip the aliases entirely — canonical `kit-test`/`kit-test-race` targets always exist |
   | `scripts/kit-check.sh`, `scripts/check-changes.sh`, `scripts/check-gate-integrity.sh` | `scripts/` | yes | executable gate scripts used by `Makefile.kit` (`check-changes`, `check-fast`, `audit`, `verify`) and CI |
   | `templates/project-specific-rules.md` | `docs/project-specific-rules.md` | no | copy manually; fill in layering, invariants, commands |
   | `templates/arch_dep_test.go.tmpl` | `arch_dep_test.go` | no | copy manually; replace module path, layer table, denied imports |
   | `archcheck/` | `tools/archcheck/` | no | optional; own `go.mod`, never enters app dependency graph |
   | `ci/<platform>/...` | CI config | no | merge into existing pipelines (see CI README) |

4. **Build `archcheck` — and optionally the kit-engine core (if used).**

   ```sh
   (cd tools/archcheck && go build -o ../../bin/archcheck ./cmd/archcheck)
   archcheck -config archcheck.yaml ./...
   ```

   The gate scripts work without any Go core: they fall back to POSIX shell.
   Building the kit's Go core upgrades them to hunk-level `archcheck` diff
   filtering, multi-module discovery, severity tiers, and JSON/Markdown
   reports:

   ```sh
   # from a kit checkout: builds bin/kit-engine (kit/ module)
   make build-kit-engine && make test-kit-engine
   # in a consuming repo, vendor the kit's kit/ module or install the binary
   scripts/kit-check.sh check-changes --base origin/main   # uses it when found
   ```

   Pin the binaries in CI by building from committed source with the same Go
   toolchain, or install a tagged release of this kit. Record the kit version
   in `.go-kit-version` (for example `v0.2.0` or a commit SHA) so upgrades are
   explicit.

5. **Prove the gate is live.** Run `make check-fast`, `make check`,
   `make check-architecture`, `make test-race`. Then intentionally break a rule
   (remove a switch case, call `domain.NewThing()` without constructor) and
   confirm the gate fails before restoring it. Green must mean "checked", not
   "not checked".

6. **Wire CI.** Copy or merge the pipeline example for your platform:
   [GitLab](../ci/gitlab/.gitlab-ci.yml), [GitHub](../ci/github/go-quality.yml).
   Keep `check-changes` on MRs and full `verify` on the default branch.

7. **Enable continuous-agent workflow.** Point your agent at `AGENTS.md` and
   `docs/project-specific-rules.md`; agents run `make check-fast` each loop and
   `make verify` before declaring done ([Agent Workflow](agent-workflow.md)).

## Distribution and Reuse Options

| Strategy | How it works | Reproducible versions | Offline local dev | Per-project customization | Upgrade review | Maintenance cost |
|---|---|---|---|---|---|---|
| **1. Committed copies of versioned templates** | Each repo contains `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, `Makefile.kit`, `tools/archcheck/`, tagged with `.go-kit-version` | Yes: release tag/SHA recorded; files are in git | Yes: no network/tool download needed | Full: edit repo files | Explicit via preview script + normal PR diff | **Low** — no shared runtime; upgrades are occasional reviewed PRs |
| **2. Pinned Git dependency or release artifact** | Kit or `archcheck` consumed as module/release archive at a pinned tag; configs fetched at build/CI time from a tagged URL/repo | Yes if pinned by tag + checksum; fragile if `latest`/branch used | Partial: needs VCS/artifact cache; air-gapped CI needs mirror | Low for configs fetched verbatim; high drift risk if you patch local copies | Visible as version bump, but remote may move/delete tags; needs checksum pin | Medium — network, auth, mirror, and artifact retention concerns |
| **3. Standalone `go install` / verify command** | `go install <module>/cmd/archcheck@vX.Y.Z`, or a `kit` CLI that scaffolds/verifies | Yes with `@vX.Y.Z` and `GONOSUMDB`/sumdb; binary is reproducible from source | No on first install; module proxy/cache required; vendoring or prebuilt binary needed offline | Scaffolding writes copies; upgrades re-run scaffold | Explicit version in command/CI; review generated diff | Medium — tool distribution and version skew across repos |
| **4. Go `tool` directive (Go 1.24+)** | Add `tool <module>/cmd/archcheck` to your repo's `go.mod`; run `go tool archcheck` | Yes: `go.mod`/`go.sum` pin exact module version + checksum | Yes after module is in module cache or vendored (`go mod vendor`); CI uses `go mod download` or proxy mirror | Configs remain repo files; only the analyzer is shared | `go get`/`go mod tidy` diff is explicit and reviewable | Low–Medium — only works for Go tools (not configs/AGENTS), requires kit to be a fetchable Go module and network/proxy on cold cache |
| **5. Optional Nix integration** | Flake/devshell or `buildGoModule` pins kit binary + golangci-lint in one lockfile | Yes: `flake.lock` hashes everything | Yes within Nix store/cache; no network after fetch | Configs still repo files; environment is shared | `nix flake update` diff pins new revision; reproducible | Medium — only for Nix-using teams; adds flake maintenance |

### Recommendation

**Use strategy 1 (committed copies of versioned templates) as the primary
distribution model, optionally combined with strategy 4 for `archcheck` in
teams that want a single Go tool version pinned through `go.mod`.** Reasons:

- It is the only strategy that satisfies all six operational goals at once:
  reproducible versions (git commit + `.go-kit-version`), fully offline local
  dev (no proxy/tool download; standard Go + committed files), full project
  customization (rename profiles, extra boundaries, project rules), explicit
  upgrades (preview script + reviewed diff), reviewable changes (every
  enforcement change is in the same PR as code or its own PR), and zero
  personal paths/infra assumptions.
- It keeps the kit **removable**: no hidden runtime dependency, no lock-in to a
  module proxy or artifact host.
- It ships the configs and agent rules, which a Go `tool` directive or binary
  install cannot distribute. Those strategies only solve the `archcheck` binary.

**Concrete upgrade flow:**

```sh
# Kit checkout at the desired release tag, e.g. v0.2.0
scripts/preview-adopt.sh --target /path/to/your-repo --profile standard
# review printed diffs and *.kit-new files; apply selectively
git -C /path/to/your-repo diff
# update .go-kit-version to v0.2.0 in the same commit
```

If using strategy 4 for `archcheck` only, the upgrade is:

```sh
go get -tool <kit-module>/cmd/archcheck@v0.2.0
go mod tidy
go tool archcheck -config archcheck.yaml ./...
```

Record the chosen kit version in `.go-kit-version` and enforce that
`tools/archcheck` matches the pinned version during gate-integrity review.

### Anti-patterns to avoid

- Fetching kit configs from a moving branch or unpinned URL in CI.
- Running a kit scaffolder that overwrites project-customized `AGENTS.md` or
  `.golangci.yml` without showing a diff.
- Installing `archcheck` with `@latest` in CI; pin a tag or commit and build
  from the committed source.
- Copying the kit's own `AGENTS.md` (maintainer rules) into a product repo;
  use `templates/AGENTS.md` and `templates/project-specific-rules.md`.

## Nix (Optional)

If your team already uses Nix, pin `golangci-lint` and a built `archcheck` in a
devshell or flake input; examples are intentionally omitted because Nix setups
vary and are not required by the kit. The only requirement is that the pinned
`golangci-lint` is v2-compatible and `archcheck` is built from the same version
recorded in `.go-kit-version`.
