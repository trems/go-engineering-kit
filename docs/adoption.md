# Adoption and Distribution

This guide covers the current checkout. The [planned CLI](../ROADMAP.md)
will replace the script-based setup before the first pilot.

Two paths: start a new Go repo with the kit from commit one, or retrofit an
existing repo incrementally ([Brownfield](brownfield.md)). This page covers the
greenfield workflow, how to distribute and version kit files, and why the
recommended approach is committed, versioned copies plus preview-based upgrades.

## Greenfield Adoption Workflow

Prerequisites: Go toolchain, `golangci-lint` v2.16.0 (matching the profiles'
schema; another v2 release works after `config verify`), `git`. Optional:
`archcheck` (built from this kit) for architecture rules, including experimental ARCH005 on master.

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

   **Before applying**, check that the target's `scripts/` directory is not a
   symlink. The current installer follows a linked parent directory and can
   create files outside the target. Use manual copies if it is linked.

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
   | `kit/` | `tools/kit/` | no | optional engine source, own `go.mod` |
   | `ci/<platform>/...` | CI config | no | merge into existing pipelines (see CI README) |

4. **Build the selected tools.** From the consuming repo, after copying
   both source directories as above, run the applicable lines. Use the same
   kit revision for scripts, tools and templates.

   ```sh
   mkdir -p bin
   (cd tools/kit && go build -o ../../bin/kit-engine ./cmd/kit-engine)
   (cd tools/archcheck && go build -o ../../bin/archcheck ./cmd/archcheck)
   bin/archcheck -config archcheck.yaml ./...
   ```

   Skip the last two lines if you have no archcheck config. Standalone
   archcheck reports all enabled severities by default. Use
   `make check-architecture` with the scripts to apply the kit's exit policy.
   For a workspace that excludes the tool modules, build them with
   `GOWORK=off` or install both binaries on PATH separately.

5. **Prove the gate is live.** Run `make check-fast`, `make check`,
   `make check-architecture`, `make test-race`. Then intentionally break a rule
   (remove a switch case, construct a protected type with `domain.Thing{}`) and
   confirm the gate fails before restoring it. Green must mean "checked", not
   "not checked".

6. **Wire CI.** Copy or merge the pipeline example for your platform:
   [GitLab](../ci/gitlab/.gitlab-ci.yml), [GitHub](../ci/github/go-quality.yml).
   Set GitLab's `KIT_DIR` and `ARCHCHECK_DIR` to match your source layout.
   Select `KIT_MODE: "greenfield"` for full verification. The default
   brownfield mode runs race tests and a report-only audit on the default
   branch. GitHub runs full verification on PRs and pushes to `main` when
   it is the default branch. Adjust the push trigger for other branch names.

7. **Enable continuous-agent workflow.** Point your agent at `AGENTS.md` and
   `docs/project-specific-rules.md`; agents run `make check-fast` each loop and
   `make verify` before declaring done ([Agent Workflow](agent-workflow.md)).

## Execution modes

`Makefile.kit` uses the scripts when installed. The last column describes
only its standalone fallback. Keep scripts and binaries consistent across
developer machines and CI.

| Capability | Scripts + kit-engine | Scripts only | Makefile only |
|---|---|---|---|
| `check-changes` | Changed lines for both tools | Changed lint lines, whole touched files for archcheck | Requires scripts |
| Module discovery | Automatic | One module per run | One module per run |
| Rule overrides and structured reports | Engine commands | Text only, no CLI rule overrides | Direct tool output |
| Design metrics on master | `audit` and `check-changes` | Unavailable | Unavailable |
| Tagged archcheck analysis | `--tags` | `--tags` | Set Go's `GOFLAGS` explicitly. `KIT_GO_TAGS` alone misses archcheck. |

Archcheck needs its own binary when configured. Without the engine,
`--multi-module on`, `--rule-severity`, `--severity-config` and metric flags
on incremental checks fail with exit 2. See the [roadmap](../ROADMAP.md)
for the planned `gek` interface.

## Distribution and Reuse Options

| Strategy | How it works | Reproducible versions | Offline local dev | Per-project customization | Upgrade review | Maintenance cost |
|---|---|---|---|---|---|---|
| **1. Committed copies of versioned templates** | Each repo contains `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, `Makefile.kit`, `tools/archcheck/`, tagged with `.go-kit-version` | Yes: release tag/SHA recorded; files are in git | Yes: no network/tool download needed | Full: edit repo files | Explicit via preview script + normal PR diff | **Low** — no shared runtime; upgrades are occasional reviewed PRs |
| **2. Pinned Git dependency or release artifact** | Kit or `archcheck` consumed as module/release archive at a pinned tag; configs fetched at build/CI time from a tagged URL/repo | Yes if pinned by tag + checksum; fragile if `latest`/branch used | Partial: needs VCS/artifact cache; air-gapped CI needs mirror | Low for configs fetched verbatim; high drift risk if you patch local copies | Visible as version bump, but remote may move/delete tags; needs checksum pin | Medium — network, auth, mirror, and artifact retention concerns |
| **3. Standalone `go install` / verify command** | `go install <module>/cmd/archcheck@vX.Y.Z`, or the planned `gek` CLI that scaffolds/verifies | Yes with `@vX.Y.Z` and `GONOSUMDB`/sumdb; binary is reproducible from source | No on first install; module proxy/cache required; vendoring or prebuilt binary needed offline | Scaffolding writes copies; upgrades re-run scaffold | Explicit version in command/CI; review generated diff | Medium — tool distribution and version skew across repos |
| **4. Go `tool` directive (Go 1.24+)** | Add `tool <module>/cmd/archcheck` to your repo's `go.mod`; run `go tool archcheck` | Yes: `go.mod`/`go.sum` pin exact module version + checksum | Yes after module is in module cache or vendored (`go mod vendor`); CI uses `go mod download` or proxy mirror | Configs remain repo files; only the analyzer is shared | `go get`/`go mod tidy` diff is explicit and reviewable | Low–Medium — only works for Go tools (not configs/AGENTS), requires kit to be a fetchable Go module and network/proxy on cold cache |
| **5. Optional Nix integration** | Flake/devshell or `buildGoModule` pins kit binary + golangci-lint in one lockfile | Yes: `flake.lock` hashes everything | Yes within Nix store/cache; no network after fetch | Configs still repo files; environment is shared | `nix flake update` diff pins new revision; reproducible | Medium — only for Nix-using teams; adds flake maintenance |

### Recommendation

Commit reviewed copies of the templates and scripts (strategy 1). Record
the release tag or commit in `.go-kit-version`. Build tools from that revision.
The Go tool and install strategies above require a published module path.

**Concrete upgrade flow:**

```sh
# From the desired kit checkout, inspect the plan and parent directories first.
target=/path/to/your-repo
scripts/preview-adopt.sh --target "$target" --profile standard
# After review, create missing files and stage conflicts as *.kit-new.
scripts/preview-adopt.sh --target "$target" --profile standard --apply
git -C "$target" status --short --untracked-files=all
git -C "$target" diff
```

Inspect new files separately because `git diff` omits untracked files.
Merge conflicts manually, rebuild tools, rerun checks and update
`.go-kit-version` in the same change. Gate integrity flags edits to the
version file. Reviewers must check the actual tool revisions.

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
