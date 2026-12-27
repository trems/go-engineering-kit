# Releasing and Rollback

Manual maintainer runbook for building and verifying reproducible `gek` +
`archcheck` release candidates, publishing a tag and GitHub Release by hand,
and installing, upgrading, or rolling back an installed kit.

Nothing in this repository publishes automatically. **`v0.5.1` is published**
(2026-12-27) at
[`github.com/trems/go-engineering-kit/releases/tag/v0.5.1`](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
with checksummed archives and the canonical Go module paths (enabling
`go install`; `v0.5.0` remains available with the previous module path),
verified by a real adopter pilot (`#6`) and live
hosted consumer CI (`#7`). This runbook remains the manual procedure for
future releases (`v0.6.0`, ...).
See [Adoption and Distribution](adoption.md) for the adopter workflow and
[ROADMAP](../ROADMAP.md) for what each version contains.

## Maintainer CI vs consumer CI

These two GitHub Actions files have different audiences and do not replace
each other:

| File | Runs on | Purpose |
|---|---|---|
| `.github/workflows/ci.yml` | This kit repository (`go-engineering-kit`) | Maintainer CI: verifies profile configs, strict dogfood, `archcheck` race tests, and `tests/verify_all.sh`; a second job builds a **non-publishing** release candidate, checks cross-directory reproducibility, rejects tampered archives, smoke-tests a fresh install in a scratch fixture, and uploads a non-publishing workflow artifact (7-day retention). Read-only token; never creates tags, releases, or published binaries. See GitHub Actions runs for actual status. |
| [`ci/github/go-quality.yml`](../ci/github/go-quality.yml) | Consumer (adopter) repository, copied to `.github/workflows/go-quality.yml` | Example workflow that runs `gek` against the adopter's own Go module. Syntax-validated only; **not executed on live remote runners**. |

The maintainer workflow's release-candidate artifact is a non-publishing
workflow artifact (7-day retention), not a GitHub Release. Publishing is
always a manual maintainer action.

## Release status and gates

- **Latest release:** `v0.5.1`, published 2026-12-27 at
  [`github.com/trems/go-engineering-kit/releases/tag/v0.5.1`](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
  with checksummed darwin/linux archives plus `SHA256SUMS`; it ships the
  canonical Go module paths (enabling `go install ...@v0.5.1` and
  `.../archcheck/cmd/archcheck@v0.5.1` via the nested tag `archcheck/v0.5.1`)
  and preserves `v0.5.0` (previous module path).
- **Tags and GitHub Releases are created manually by the maintainer.** No
  workflow tags, drafts, or publishes releases.
- **Gate `#6` — real pilot evidence (closed for v0.5.0).** Satisfied by the
  real pilot in a private adopter repository: initial pilot, repeat-pilot,
  and the `v0.5.0` upgrade/rollback flow (4/4 exit 0, 0 findings, 16
  justified inline `//nolint:`, 0 false blocks; details private). Future signals still require
  fresh pilot evidence before promotion.
- **Gate `#7` — published release and live CI evidence (closed for v0.5.0).**
  Satisfied by the published GitHub Release with checksummed binaries, a clean
  install from the published download, and live CI evidence (maintainer CI
  plus live hosted consumer CI green with `gek 0.5.0` `01a9160` `linux/amd64`:
  `doctor`/`check-architecture`/`verify`, 0 findings; details private). Each
  future release must re-satisfy this gate.

These gates are independent: publishing a release addresses part of `#7` and
never substitutes for `#6`. M8 and v1.0 contract stabilization remain future
work.

## Build a release candidate (manual)

Prerequisites: a clean checkout of the release commit, Go 1.27.4 (pinned via
`GOTOOLCHAIN=local`), `make`, `tar`, and `shasum`/`sha256sum`. Strict lint and
smoke tests also need `golangci-lint` 2.16.0. The packager (`kit/cmd/release`)
reads no git metadata and makes no network calls; every stamp is explicit.

```sh
# Run from the repository root. Use a version WITHOUT the leading "v":
# archive names, the VERSION file, and `gek version` stamp it verbatim; the
# git tags get the leading "v" (v${RELEASE_VERSION}, plus the nested
# archcheck/v${RELEASE_VERSION}) below. The published v0.5.1 release used
# RELEASE_VERSION=0.5.1. Allowed characters: [A-Za-z0-9._+-].
RELEASE_VERSION=0.5.1
RELEASE_COMMIT=$(git rev-parse HEAD)       # full 40-hex SHA of the release commit
RELEASE_DATE=1970-01-01T00:00:00Z          # fixed RFC3339 timestamp (default; keep fixed for reproducibility)
RELEASE_OUT=dist                           # dedicated output dir (not the repo root, not "..", not a symlink)

# Trust boundary: stamp the commit you actually checked out.
test "$RELEASE_COMMIT" = "$(git rev-parse HEAD)"
printf '%s\n' "$RELEASE_COMMIT" | grep -Eq '^[0-9a-f]{40}$'

make release-artifacts \
  RELEASE_VERSION="$RELEASE_VERSION" \
  RELEASE_COMMIT="$RELEASE_COMMIT" \
  RELEASE_DATE="$RELEASE_DATE" \
  RELEASE_OUT="$RELEASE_OUT"
```

`make release-artifacts` runs `go run ./kit/cmd/release ... --verify` (direct
equivalent: `go run ./kit/cmd/release --version "$RELEASE_VERSION" --commit
"$RELEASE_COMMIT" --date "$RELEASE_DATE" --out "$RELEASE_OUT" --verify`). It
builds four archives (`darwin/amd64`, `darwin/arm64`, `linux/amd64`,
`linux/arm64`), each containing `gek`, `archcheck`, and `VERSION`, plus
`SHA256SUMS`:

```
go-engineering-kit_0.5.1_darwin_amd64.tar.gz
go-engineering-kit_0.5.1_darwin_arm64.tar.gz
go-engineering-kit_0.5.1_linux_amd64.tar.gz
go-engineering-kit_0.5.1_linux_arm64.tar.gz
SHA256SUMS
```

`--verify` re-reads the on-disk `SHA256SUMS` and archives and fails closed
(packager exit `2`; `go run`/`make` surface a non-zero exit) on a mismatched or
truncated `SHA256SUMS`, or on any stale/unexpected `go-engineering-kit_*.tar.gz`
in `RELEASE_OUT`. Unrelated files in `RELEASE_OUT` are left untouched and
ignored. Use a fresh `RELEASE_OUT` per version; do not mix versions in one
directory.

## Verify the candidate

### Reproducibility across directories

Identical inputs must produce byte-identical archives from a different build
path **on the same host OS/arch compiler** (the v0.5.0 release archives were
built on a `darwin/arm64` Go 1.27.4 host). Cross-host rebuilds (e.g. a Linux
host compiler vs the macOS one) may differ byte-for-byte; verify published
downloads against the published `SHA256SUMS`, not a locally rebuilt one from
a different host. Copy the sources (without `.git` or built binaries) to a
longer path and rebuild:

```sh
WORK=$(mktemp -d)
COPY="$WORK/repo-copy-with-a-longer-directory-name"
mkdir -p "$COPY"
tar -C . --exclude=./.git --exclude=./bin --exclude=./dist -cf - . | tar -C "$COPY" -xf -

(cd "$COPY" && make release-artifacts \
  RELEASE_VERSION="$RELEASE_VERSION" \
  RELEASE_COMMIT="$RELEASE_COMMIT" \
  RELEASE_DATE="$RELEASE_DATE" \
  RELEASE_OUT="$WORK/dist-repro")

diff -u "$RELEASE_OUT/SHA256SUMS" "$WORK/dist-repro/SHA256SUMS"
for archive in "$RELEASE_OUT"/go-engineering-kit_*.tar.gz; do
  cmp "$archive" "$WORK/dist-repro/$(basename "$archive")"
done
```

No output from `diff`/`cmp` means the two directories produced identical
`SHA256SUMS` and archives.

### Checksums and corrupted-artifact rejection

```sh
(cd "$RELEASE_OUT" && shasum -a 256 -c SHA256SUMS)   # macOS / BSD
(cd "$RELEASE_OUT" && sha256sum -c SHA256SUMS)       # Linux / GNU
```

Expect four `OK` lines. Then prove tampering is rejected:

```sh
TAMPER=$(mktemp -d)
LINUX_ARCHIVE="go-engineering-kit_${RELEASE_VERSION}_linux_amd64.tar.gz"
cp "$RELEASE_OUT/$LINUX_ARCHIVE" "$RELEASE_OUT/SHA256SUMS" "$TAMPER/"
printf 'X' >> "$TAMPER/$LINUX_ARCHIVE"
if (cd "$TAMPER" && shasum -a 256 -c SHA256SUMS); then
  echo "ERROR: tampered archive passed checksum verification" >&2
else
  echo "tamper check: rejected as expected"
fi
```

`shasum`/`sha256sum` must report `FAILED` and exit non-zero. A checksum file
only proves consistency with itself: if someone replaces an archive **and**
rewrites its line in `SHA256SUMS`, plain `shasum -c` passes. Always obtain
`SHA256SUMS` from the same trusted release page as the archives (and prefer
comparing it against your locally rebuilt `dist/SHA256SUMS`).

### Archive contents and provenance

```sh
ARCHIVE="go-engineering-kit_${RELEASE_VERSION}_darwin_arm64.tar.gz"   # substitute your target
TARGET="go-engineering-kit_${RELEASE_VERSION}_darwin_arm64"

tar -tvzf "$RELEASE_OUT/$ARCHIVE"
tar -tzf "$RELEASE_OUT/$ARCHIVE" | grep -E '(^/|(^|/)\.\.(/|$))' && echo "ERROR: unsafe path" >&2   # must print nothing
tar -xOzf "$RELEASE_OUT/$ARCHIVE" "$TARGET/VERSION"

INSTALL=$(mktemp -d)
mkdir -p "$INSTALL/$RELEASE_VERSION"
tar -xzf "$RELEASE_OUT/$ARCHIVE" -C "$INSTALL/$RELEASE_VERSION" --strip-components=1

"$INSTALL/$RELEASE_VERSION/gek" version --format json
"$INSTALL/$RELEASE_VERSION/archcheck" -version
go version -m "$INSTALL/$RELEASE_VERSION/gek"
go version -m "$INSTALL/$RELEASE_VERSION/archcheck"
```

Check that:

- `tar -tvzf` lists exactly 4 entries under `$TARGET/`: directory `0755`,
  `VERSION` `0644`, `archcheck` `0755`, `gek` `0755`; uid/gid `0`, fixed
  mtime (`Jan 1 1970` for the default `RELEASE_DATE`), no symlinks, no
  absolute paths or `..`.
- `VERSION` has `version=$RELEASE_VERSION`, `commit=$RELEASE_COMMIT`,
  `target=<os>/<arch>`, `supported_go=1.27.4`,
  `supported_golangci_lint=2.16.0`, `supported_archcheck=$RELEASE_VERSION`.
- `gek version --format json` reports matching `version`, `commit`, and
  `supported.archcheck`; `archcheck -version` reports the same version and
  commit.
- `go version -m` shows `-trimpath=true` and `CGO_ENABLED=0`, and **no**
  `vcs.*` build lines (metadata is injected only via `-ldflags -X`). Local
  path leaks should be absent:
  `strings "$INSTALL/$RELEASE_VERSION/gek" | grep -E '/(Users|home|private/tmp|var/folders)/'`.

### Fresh-install smoke test

Run strictly outside the kit checkout, using only the unpacked release
binaries. On Linux, `gek test-race` / `gek verify` may need `CGO_ENABLED=1`
and a C compiler; when the race detector is unavailable, `gek` fails closed
with exit `2`.

```sh
ln -sfn "$INSTALL/$RELEASE_VERSION" "$INSTALL/current"
export PATH="$INSTALL/current:$PATH"

SCRATCH=$(mktemp -d)
mkdir -p "$SCRATCH/cmd/demo"
(cd "$SCRATCH" && go mod init example.com/gek-smoke)
cat > "$SCRATCH/cmd/demo/main.go" <<'EOF'
package main

import "fmt"

func main() {
	fmt.Println("hello")
}
EOF

(cd "$SCRATCH" && gek init --profile strict --apply)
(cd "$SCRATCH" && gek doctor)
(cd "$SCRATCH" && make -f Makefile.kit check-fast)
(cd "$SCRATCH" && make -f Makefile.kit verify)
```

`gek doctor` should resolve `archcheck` as a `[sibling]` of the unpacked `gek`
(no kit checkout referenced); `check-fast` and `verify` should report
`blocking=0`. `verify` reports `go-test` and `go-test-race` separately.

Also exercise the upgrade and rollback paths before publishing:

```sh
printf '\n# local customization\n' >> "$SCRATCH/.golangci.yml"
(cd "$SCRATCH" && gek upgrade --profile strict --dry-run)   # prints diff, writes nothing
(cd "$SCRATCH" && gek upgrade --profile strict --apply)     # preserves local edit, stages .golangci.yml.kit-new
test -f "$SCRATCH/.golangci.yml.kit-new"
grep -q '# local customization' "$SCRATCH/.golangci.yml"
```

For symlink rollback, extract a previous stamped build into
`$INSTALL/<previous-version>`, flip `$INSTALL/current` to it, confirm `gek
version`, and flip it back (see [Roll back the installed tool](#roll-back-the-installed-tool)).

## Publish a tag and GitHub Release (manual maintainer action — NOT automated by CI)

No workflow in this repository creates tags, drafts, or GitHub Releases. Run
this only after the candidate above is verified, the tree at the release
commit is clean, `gh` is authenticated with repository write access, and the
release notes file (for example `release-notes.md`, written from
`CHANGELOG.md` plus known limitations — no unverified claims) is ready.

```sh
# 1. Confirm you are on the exact release commit with no tracked changes
#    (RELEASE_OUT is local build output and is never committed).
test "$(git rev-parse HEAD)" = "$RELEASE_COMMIT"
git diff --quiet && git diff --cached --quiet

# 2. Create signed annotated tags (preferred). If signing is unavailable, use
#    -a instead of -s. Tag the SAME commit twice: the nested module tag
#    `archcheck/v${RELEASE_VERSION}` is required so that
#    `go install github.com/trems/go-engineering-kit/archcheck/cmd/archcheck@v${RELEASE_VERSION}`
#    resolves via the nested `archcheck` module.
git tag -s "v${RELEASE_VERSION}" -m "go-engineering-kit v${RELEASE_VERSION}"
git tag -s "archcheck/v${RELEASE_VERSION}" -m "archcheck v${RELEASE_VERSION}"
#    Fallback: git tag -a "<tag>" -m "<message>" for both tags.
#    Verify:   git tag -v "v${RELEASE_VERSION}" && git tag -v "archcheck/v${RELEASE_VERSION}"
#              (annotated tag: git cat-file -p "v${RELEASE_VERSION}")

# 3. Push both tags only (does not push branches or other tags).
git push origin "v${RELEASE_VERSION}" "archcheck/v${RELEASE_VERSION}"

# 4. Create the GitHub Release from the exact verified local files.
gh release create "v${RELEASE_VERSION}" \
  "$RELEASE_OUT"/go-engineering-kit_"${RELEASE_VERSION}"_*.tar.gz \
  "$RELEASE_OUT"/SHA256SUMS \
  --title "go-engineering-kit v${RELEASE_VERSION}" \
  --notes-file release-notes.md \
  --verify-tag
```

Never move or recreate a published tag; if a published candidate is wrong,
publish a new patch version. Publishing a release alone does not satisfy the
gates above — run the post-publish verification before declaring the release
done.

### Verify the published download

This post-publish check was performed for `v0.5.0` (clean install from the
published download verified). Repeat it for every future release. After
`gh release create` succeeds:

```sh
PUB=$(mktemp -d)
gh release download "v${RELEASE_VERSION}" --repo trems/go-engineering-kit --dir "$PUB"
(cd "$PUB" && shasum -a 256 -c SHA256SUMS)      # or sha256sum -c SHA256SUMS
diff -u "$RELEASE_OUT/SHA256SUMS" "$PUB/SHA256SUMS"   # reproducible build matches published sums
mkdir -p "$PUB/opt/$RELEASE_VERSION"
tar -xzf "$PUB/go-engineering-kit_${RELEASE_VERSION}_<os>_<arch>.tar.gz" \
  -C "$PUB/opt/$RELEASE_VERSION" --strip-components=1
"$PUB/opt/$RELEASE_VERSION/gek" version --format json
"$PUB/opt/$RELEASE_VERSION/archcheck" -version
```

## Install, upgrade, and roll back

### Install a verified archive

Use a verified local candidate or the files from the GitHub
Release (`dist/` below is the directory holding the candidate archives or the
downloaded release assets). Keep every version in its own directory and point
a single `current` symlink at the active one.

```sh
(cd dist && shasum -a 256 -c SHA256SUMS)   # or sha256sum -c SHA256SUMS

mkdir -p ~/opt/go-kit/v0.5.1              # use a fresh directory per version
tar -xzf dist/go-engineering-kit_0.5.1_<os>_<arch>.tar.gz \
  -C ~/opt/go-kit/v0.5.1 --strip-components=1
ln -sfn ~/opt/go-kit/v0.5.1 ~/opt/go-kit/current
# Add ~/opt/go-kit/current to PATH.
gek version --format json
archcheck -version
```

Alternatively, from `v0.5.1` onward the tools install via the canonical
module paths (`go install github.com/trems/go-engineering-kit/kit/cmd/gek@v0.5.1`
and `.../archcheck/cmd/archcheck@v0.5.1`, resolving via the nested tag
`archcheck/v0.5.1`).

`archcheck` is resolved as a sibling next to the canonicalized `gek` (also on
PATH or explicit `--archcheck-bin`). Do not extract a new version over an
existing versioned directory.

### Upgrade kit-managed files without losing local edits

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
  files **this run** created or wrote, for example:
  `rollback: remove newly written file(s): .golangci.yml.kit-new, archcheck.yaml (existing local and preserved files were not modified)`.
  Delete exactly those newly written paths to undo the upgrade's file changes.
- Merge `*.kit-new` content manually, remove the `.kit-new` file, update
  `.go-kit-version` in the same change, and re-run `gek doctor` and
  `gek verify`.
- To undo a config upgrade, remove only the paths named by the rollback hint
  (or restore the files from git), then re-run `gek doctor` and `gek verify`.

### Roll back the installed tool

The previous versioned directory stays installed, so rollback is one symlink
switch:

```sh
ls ~/opt/go-kit/                          # previous versioned directories
ln -sfn ~/opt/go-kit/v0.4.0 ~/opt/go-kit/current
readlink ~/opt/go-kit/current
gek version --format json                 # confirm expected version and commit
archcheck -version                        # sibling version moves with the symlink
```

If `gek upgrade` changed configuration, combine the tool rollback with the
`gek upgrade` rollback hint (or `git checkout` of the affected config files),
then run `gek doctor` and `gek verify`. `gek` has no daemon, network updater,
or hidden state; uninstalling means removing the `current` symlink from PATH
and deleting the versioned directories.

## Remaining barriers before release stability

- **Releases remain manual** — `v0.5.1` is published, but every future
  release (`v0.6.0`, ...) must repeat the manual candidate build,
  verification, and publish procedure above. CI does not publish.
- **Clean install from the published download** — verified for `v0.5.0`;
  repeat per release.
- **Live CI execution** — `.github/workflows/ci.yml` runs as maintainer CI;
  its pass/fail status is recorded only in GitHub Actions runs. The
  consumer examples `ci/github/go-quality.yml` and
  `ci/gitlab/.gitlab-ci.yml` are syntax-validated only and have not run on
  live remote GitLab runners (GitLab runner execution in particular is
  unexercised); the adopter pilot's live consumer CI runs on GitHub Actions.
- **M8 audit-signal experiments and v1.0 contract stabilization** — not
  started. The first real adopter pilot (`#6`) and the repeat-pilot plus
  `v0.5.0` upgrade/rollback round are complete, but promoting any audit
  signal to blocking and freezing the v1.0 contract still require further
  pilot evidence and adopter feedback.
