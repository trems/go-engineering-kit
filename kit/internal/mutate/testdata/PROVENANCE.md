# Gremlins v0.10.2 Spike Provenance

Real compatibility spike run on **2026-12-29** before implementing `kit/internal/mutate`.

## Toolchain & Host

- Gremlins module: `github.com/go-gremlins/gremlins`
- Gremlins version: `v0.10.2`
- Go checksum: `h1:zAtHINJYvytW6iewgDJH4lCVSMZQr5zY2j9lkPqphwY=`
- Install command: `GOBIN=/tmp/gek-gremlins-spike go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2`
- Go toolchain: `go1.27.4`
- Platform: `darwin/arm64`
- `gremlins --version` output: `gremlins version dev darwin/arm64`
- `go version -m` output: `mod github.com/go-gremlins/gremlins v0.10.2`

## Captured Sanitized Fixtures

Sanitization removed only machine-specific temp paths (`unleash.output`, `unleash.test-map-dir`) and wall-clock durations (`elapsed_time`, `mutations[].elapsed`). Schema version, module names, counts, verdicts, statuses, and `config` keys were retained verbatim.

| Fixture | Scenario | Exit | Total | Killed | Lived | Not Covered | Skipped | Efficacy | Coverage |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `gremlins_v0.10.2_diff_survivor.json` | Temp git module with `--diff <base>`, hostile `.gremlins.yaml`, isolated `--config empty.yaml` | 0 | 9 | 3 | 2 | 1 | 3 | 60.00% | 83.33% |
| `gremlins_v0.10.2_clean_diff.json` | Same module with `--diff HEAD` (no changed lines) | 0 | 9 | 0 | 0 | 0 | 9 | 0 (0/0) | 0 (0/0) |
| `gremlins_v0.10.2_small_cli.json` | Scratch copy of `fixtures/small-cli` (no `--diff`) | 0 | 27 | 22 | 2 | 3 | 0 | 91.67% | 88.89% |

## Additional Spike Observations

- **Survivor kill rerun**: adding `TestIsPositiveZero` (`IsPositive(0) == false`) killed `calc.go:IsPositive:CONDITIONALS_BOUNDARY#1` on real rerun: Killed `3 -> 4`, Lived `2 -> 1`, efficacy `60.00% -> 80.00%` (exit 0, 3.555s).
- **Config isolation**: passing `--config <empty.yaml>` ignored a hostile module-root `.gremlins.yaml` (`efficacy: 99`, `mutant-coverage: 99`, `fail-on: timed-out,errored,flaky`). However, `GREMLINS_UNLEASH_THRESHOLD_EFFICACY=101` overrode `--config <empty.yaml>` and exited `1` (`ERROR: unleash.threshold.efficacy: 101 is not between 0 and 100`). Both `--config <empty.yaml>` and stripping `GREMLINS_*` env vars are required.
- **Failing baseline**: exit `1`, stderr `ERROR: failed to gather coverage: ...`, no JSON report written.
- **Interruption (`SIGTERM`)**: exit `130`, no JSON report written.
- **Build-tagged file without `--tags`**: `tagged_only.go` was reported as `walked: true` with exit `0` and all 9 existing mutants `SKIPPED` (`not_in_diff`).
- **`fixtures/small-cli` runtime (`darwin/arm64`)**: cold run `10.551s`, warm run `5.644s`.
