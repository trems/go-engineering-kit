# Incremental Mutation Testing (`gek mutate`)

`gek mutate` is an opt-in wrapper around **Gremlins `v0.10.2`**. It shows
which changed production-code mutants survived a green test suite.

A surviving mutant is evidence to inspect, not proof of a defect. Equivalent
mutants, scope, platform, build tags, and flaky tests limit conclusions.
Mutation testing is intentionally kept out of `gek verify` and out of offline
CI suites.

## Install Pinned Gremlins

`gek` does not import Gremlins into its Go module and never auto-installs or
fetches binaries at runtime. Install the exact pinned version manually:

```sh
go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2
```

Verify with `gek doctor` (Gremlins is reported as optional and never makes
`gek doctor` fail on its own).

## Usage

```sh
# Incremental audit on changes vs merge-base (exit 0 even with survivors)
gek mutate --base origin/main

# Enforce a minimum efficacy threshold (exit 1 if defined efficacy < 70%)
gek mutate --base origin/main --min-efficacy 70

# Full-module run (skips base resolution; cannot be combined with --base)
gek mutate --all

# Output formats
gek mutate --base origin/main --format json
gek mutate --base origin/main --format markdown
gek mutate --base origin/main --format summary
gek mutate --base origin/main --format agent
```

Flags and defaults:

- `--dir <path>`: target directory (default `.`)
- `--base <rev>`: base git revision for merge-base resolution (incremental mode)
- `--all`: mutate all active modules without base resolution (incompatible with explicit `--base`)
- `--tags <tags>`: build tags forwarded to Gremlins (fallback: `KIT_GO_TAGS`, `GOFLAGS -tags`)
- `--multi-module auto|on|off`: module discovery mode (default `auto`)
- `--format text|json|markdown|summary|agent`: output format (default `text`)
- `--min-efficacy <0..100>`: threshold percentage; `0` is audit-only (default `0`)
- `--gremlins-bin <path>`: explicit Gremlins binary path (default: lookup `gremlins` on `PATH`)
- `--timeout <Go duration>`: whole-invocation timeout (default `10m`)

## Contract & Exit Codes

- **Exact version verification**: `gek mutate` verifies Gremlins `v0.10.2`.
  Source installs via `go install ...@v0.10.2` print `dev` from `--version`,
  so `gek` reads Go build metadata (`debug/buildinfo`) to confirm
  `github.com/go-gremlins/gremlins v0.10.2`.
- **Snapshot isolation**: runs against a disposable clone/copy preserving Git
  history for the merge-base and overlaying staged, unstaged, and untracked
  changes. Never modifies the caller's working tree, index, or worktree
  registrations. Rejects symlinks, `go.mod` `replace`, and `go.work` entries
  that escape the repository root before execution.
- **Config isolation**: passes an isolated empty `--config` file, a unique
  external `--output`, and an external `--test-map-dir`, and strips all
  `GREMLINS_*` environment variables so ambient settings cannot alter results.
- **Efficacy**: `100 * killed / (killed + lived)`. Excluded, timed-out,
  errored, flaky, and skipped mutants never count as kills. Multi-module totals
  sum numerators and denominators (never average percentages). Zero denominator
  renders as `null` / `not measured`.

GEK exit codes:

- `0`: completed audit, `nothing-to-mutate` clean diff, `not-measured` in audit
  mode, or completed run meeting `--min-efficacy > 0`.
- `1`: completed, verified run with defined efficacy below explicit
  `--min-efficacy > 0`.
- `2`: invalid flags, missing/unresolvable base, shallow clone, missing or
  wrong-version binary, orphan changed `.go` files, unsupported external
  inputs, timeout/cancellation/interruption, upstream error/unmatched scope
  (`20`)/no judged verdict (`19`)/unexpected policy codes (`10`, `11`, `12`)/
  single-mutant codes (`13`-`18`, `21`)/unknown exits, invalid or inconsistent
  JSON, or `not-measured` when `--min-efficacy > 0`.

Compact formats (`text`, `markdown`, `summary`, `agent`) cap `LIVED` /
`NOT COVERED` hotspots at `10` and state the omitted count; `json` retains all
hotspots and per-file summaries.

## Real Compatibility Spike Findings (2026-12-29)

Spike executed with `go1.27.4` on `darwin/arm64` against
`github.com/go-gremlins/gremlins@v0.10.2`
(`h1:zAtHINJYvytW6iewgDJH4lCVSMZQr5zY2j9lkPqphwY=`). Captured sanitized
fixtures and the reproducer live in
[`kit/internal/mutate/testdata/`](../kit/internal/mutate/testdata/PROVENANCE.md).

Measured results:

- **`go install ...@v0.10.2` reports `dev`**: `gremlins --version` printed
  `gremlins version dev darwin/arm64`, while `go version -m` reported
  `mod github.com/go-gremlins/gremlins v0.10.2`.
- **Changed-line diff + survivor kill rerun**: temporary module `spikemod`
  yielded `9` total (`3` killed, `2` lived, `1` not covered, `3` skipped
  `not_in_diff`), efficacy `60.00%` (`3/5`), coverage `83.33%` (`5/6`), exit
  `0` in `5.2s`. Adding `TestIsPositiveZero` killed
  `calc.go:IsPositive:CONDITIONALS_BOUNDARY#1` on rerun (`4` killed, `1` lived,
  efficacy `80.00%`, exit `0`, `3.555s`).
- **Clean diff (`--diff HEAD`)**: exit `0` in `0.535s`, `baseline_verified: true`,
  `verdict: {pass: true, tested: 0, matched_files: 0}`, `9` skipped
  (`not_in_diff`).
- **Config and env isolation**: `--config <empty.yaml>` bypassed a hostile
  module-root `.gremlins.yaml` (`efficacy: 99`, `mutant-coverage: 99`,
  `fail-on: timed-out,errored,flaky`). However,
  `GREMLINS_UNLEASH_THRESHOLD_EFFICACY=101` still overrode `--config`, exiting
  `1`. Both `--config` and stripping `GREMLINS_*` env vars are required.
- **Failing baseline**: exit `1`, no JSON report written.
- **Interruption (`SIGTERM`)**: exit `130`, no JSON report written.
- **Measured `fixtures/small-cli` runtime (`darwin/arm64`)**: cold run
  `10.551s`, warm run `5.644s` (`27` total, `22` killed, `2` lived, `3` not
  covered, efficacy `91.67%`, coverage `88.89%`).
