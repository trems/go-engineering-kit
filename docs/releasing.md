# Releasing and Rollback

Manual maintainer runbook for tagging `go-engineering-kit` releases and
installing, upgrading, or rolling back `gek`.

`go-engineering-kit` distributes as a single root Go module
(`github.com/trems/go-engineering-kit`) with one binary (`kit/cmd/gek`) that
embeds all linter profiles, templates, and `gek archcheck` analyzers. Standard
Go tooling (`go install` and Go 1.24+ `go get -tool` / `go tool gek`) handles
version resolution, module checksums (`sum.golang.org`), and build metadata via
`runtime/debug.ReadBuildInfo()` — no manual release tarballs, no `SHA256SUMS`
packager, and no nested `archcheck/vX.Y.Z` tags are required.

Nothing in this repository publishes automatically. Tags and GitHub Releases
remain manual maintainer actions. See [Adoption and Distribution](adoption.md)
for the adopter workflow and [ROADMAP](../ROADMAP.md) for milestone status.

## Maintainer CI vs consumer CI

| File | Runs on | Purpose |
|---|---|---|
| `.github/workflows/ci.yml` | This kit repository (`go-engineering-kit`) | Maintainer CI: verifies profile configs, strict dogfood, unified root module vet + `-race` tests (including `archcheck/`), and `tests/verify_all.sh`. Read-only token; never creates tags or releases. |
| [`ci/github/go-quality.yml`](../ci/github/go-quality.yml) | Consumer (adopter) repository, copied to `.github/workflows/go-quality.yml` | Example workflow that installs pinned `gek` via `go install` (or `go tool gek`) and runs `gek` against the adopter's own Go module. |

## Cut a release (manual)

Prerequisites: a clean checkout of the release commit on `main`, green
maintainer CI, and the verified toolchain (Go 1.27.4, `golangci-lint` 2.16.0).

```sh
# 1. Verify cleanly on the release commit
make verify-profiles
go vet ./... && go test -race -count=1 ./...
make dogfood
sh tests/verify_all.sh

# 2. Confirm clean working tree on main
git status --short
git diff --quiet && git diff --cached --quiet

# 3. Create a single signed annotated tag (use -a if signing is unavailable)
VERSION="v0.6.0"
git tag -s "$VERSION" -m "go-engineering-kit $VERSION"
git push origin "$VERSION"

# 4. Optional: create a GitHub Release with notes from CHANGELOG.md
gh release create "$VERSION" \
  --title "go-engineering-kit $VERSION" \
  --notes-file release-notes.md \
  --verify-tag
```

Never move or recreate a published tag; if a release has a defect, cut a new
patch tag.

### Post-tag verification

```sh
GOBIN=$(mktemp -d)
go install "github.com/trems/go-engineering-kit/kit/cmd/gek@${VERSION}"
"$GOBIN/gek" version --format json
"$GOBIN/gek" archcheck -version
```

Confirm `gek version --format json` reports `"version": "vX.Y.Z"` (populated
automatically from `runtime/debug.ReadBuildInfo()`) and matching
`supported.archcheck`.

## Install, upgrade, and roll back

### Install or upgrade `gek`

```sh
# Recommended (Go 1.24+): pin per repo in go.mod (or a separate tools.mod)
go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
go tool gek version

# Or install globally onto GOBIN / GOPATH/bin:
go install github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
gek version
```

### Roll back `gek`

Pin the previous version tag:

```sh
go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@v<previous>
# or:
go install github.com/trems/go-engineering-kit/kit/cmd/gek@v<previous>
```

### Upgrade or roll back kit-managed files (`gek upgrade`)

`gek upgrade` is offline (embedded assets only) and never overwrites existing
local edits or edited `*.kit-new` files:

```sh
cd /path/to/your-repo
gek upgrade --profile strict --dry-run   # accurate unified diffs; writes nothing
gek upgrade --profile strict --apply     # creates missing files; stages conflicts as *.kit-new
git status --short --untracked-files=all
git diff
```

- `--dry-run` (also the default) prints unified diffs and writes nothing;
  `--dry-run --apply` fails closed with exit `2`.
- `--apply` leaves differing existing files untouched and writes the new
  version as `<file>.kit-new` for manual merge. If a `.kit-new` file was
  already edited locally, it is preserved, the run exits `1`, and reports
  `preserved=1`.
- On a completed run, `--apply` prints an exact rollback hint naming only
  files **this run** created or wrote. Delete exactly those paths (or restore
  tracked files from git) to undo a config upgrade, then re-run `gek doctor`
  and `gek verify`.
