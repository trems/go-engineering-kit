# Performance Benchmarks (Issue #35)

Opt-in synthetic benchmarks that **measure** the overhead of `gek diff`,
`gek audit`, and `--design-metrics` on deterministic Go repositories. This is
measurement only — nothing here optimizes gek, and none of the numbers below
are performance claims.

## What is measured

`BenchmarkGEK` (in `tests/benchmarks/benchmark_test.go`) generates synthetic,
deterministically compiled Go modules in a temporary directory, commits a
fixed git baseline, applies a fixed edit set, and times full `gek` CLI
invocations (`--format json`). Shape: an import chain plus a repeated
diamond/fan-in DAG (`i` imports `i-1`; every `i >= 3` divisible by 3 also
imports `i-2` and `i-3`). Each case emits one
`BENCH_META <json>` log line describing the corpus, command, toolchain, host,
and cache policy; `env_overrides` records the exported env (offline trio,
`GOWORK`, `GOMODCACHE`, and the cache-dir trio).

### Fixed matrix (60 cases)

| Corpus       | Scope     | Modules | Pkgs/module | Changes | Cache modes | Variants                                |
|--------------|-----------|---------|-------------|---------|-------------|-----------------------------------------|
| `single10`   | one, pct10| 1       | 10          | 1 / 1   | cold, warm  | diff-off, diff-on, audit-off, audit-on  |
| `single-100` | one       | 1       | 100         | 1       | cold, warm  | all four                                |
| `single-100` | pct10     | 1       | 100         | 10      | cold, warm  | all four                                |
| `single-100` | none      | 1       | 100         | 0       | cold, warm  | diff-off, diff-on only (no-change control) |
| `single-1k`  | one, pct10| 1       | 1000        | 1 / 100 | cold, warm  | all four                                |
| `multi100`   | two-mod   | 2 (`moda`, `modb`) | 50 | 2 (1 per module) | cold, warm | all four, `--multi-module on` |

Variants: `diff-off` = `gek diff --base <sha>`, `diff-on` = same with
`--design-metrics`, `audit-off` = `gek audit`, `audit-on` = same with
`--design-metrics`. All use `--profile minimal --format json`; `multi100`
adds `--multi-module on`.

### Cache modes

- **cold**: a fresh, isolated `GOCACHE`, `GOLANGCI_LINT_CACHE`, and
  `XDG_CACHE_HOME` per timed iteration, created outside the timed region,
  under a cache base directory that is itself fresh per benchmark invocation
  (so `-count=5` yields 5 genuinely cold samples, never reused caches).
- **warm**: one dedicated cache directory per `(corpus, scope, variant,
  count)`, so variants and repeats never warm each other; one identical,
  unmeasured, validated prewarm run happens before the timed loop.

Limits of the cold definition: cold means cold *tool caches* only. It does
**not** claim a cold OS page cache, cold hardware, or a cold `GOMODCACHE`:
the module cache is a prewarmed local directory and every run sets
`GOPROXY=off`, `GOSUMDB=off`, `GOTELEMETRY=off`. The working-tree fingerprint
is verified unchanged after every run; only `cmd.Run()` happens between
`b.StartTimer()` and `b.StopTimer()` — cache creation, command/env setup,
report validation, fingerprinting, and `BENCH_META` logging are all outside
the timed region.

### GOWORK and multi100

For **all** measured runs the child environment exports `GOWORK=off`, including
`multi100`. This is a deliberate workaround: invoking per-module
golangci-lint `./...` with `GOWORK=<go.work>` fails ("directory prefix . does
not contain modules listed in go.work"). `gek` still discovers `moda`/`modb`
from the on-disk `go.work` file via `--multi-module on` (independent of the
env), and fixture setup compiles in workspace mode with
`GOWORK=<abs go.work>` before the measured runs. `BENCH_META.gowork` reports
the env actually exported (`"off"`), so multi100 samples must be read as
"multi-module *discovery* overhead", not workspace-mode tool invocation.

### Repetitions vs `-count`

Each `BENCH_META` line describes one benchmark invocation; `repetitions` is
`b.N` (timed iterations *within* that invocation, 1 with `-benchtime=1x`).
`-count=5` re-invokes every case 5 times and emits 5 `BENCH_META` records;
the median/spread methodology operates across those records. Note that
`make benchmark` does not pass `-benchmem` (docs step 4 does, manually).

### Paired overhead comparison methodology

For a fixed `(corpus, scope, cache mode)` cell:

- `overhead = metrics-on - metrics-off` (same corpus, scope, cache, toolchain,
  host).
- `ratio = on / off`, reported **only when `off > 0`** (undefined otherwise).
- Repeat each case 5 times (`-count=5`); report the **median** and the
  **spread/range** (min..max) of overhead across repeats. Raw per-repeat
  samples (the `ns/op` lines and `BENCH_META` records) are retained.
- Compare only like settings: same cache mode, same corpus, same toolchain
  versions (`gek`, `go`, `golangci-lint`, `git` are pinned in `BENCH_META`),
  same host (`cpu_model` is probed; `"unavailable"` when it cannot be read —
  it is never guessed).
- Label noise: single-machine timings vary with background load; treat small
  deltas as noise.
- A **negative observed overhead is measurement noise**, not a speedup claim.
  `--design-metrics` adds work; if the median difference is ≤ 0, report it as
  "no measurable overhead above noise".

### What `-benchmem` does NOT measure

`-benchmem` reflects only the Go test-harness process (allocations of the
benchmark code itself). It does **not** capture CLI child-process allocations,
golangci-lint/archcheck memory, or child peak RSS. Child process counters and
isolated collector microbenchmarks are out of scope for this issue.

## Reproducing

Prerequisites: Go 1.27.4, golangci-lint **2.16.0** (the version pinned by
`gek version -format=json`), git. The benchmarks fail loudly (never skip) if
`GEK_BENCH_BIN`, `git`, or the pinned golangci-lint is missing.

```sh
# 1. Fast correctness tests (no benchmarks, no gek binary needed)
go test ./tests/benchmarks -run Test -count=1

# 2. Build the CLI under test
go build -o /tmp/gek-benchmark ./kit/cmd/gek

# 3. Smoke run: one corpus/scope slice, one repetition
GEK_BENCH_BIN=/tmp/gek-benchmark \
  go test -v ./tests/benchmarks -run '^$' \
  -bench '^BenchmarkGEK/single10/one/' -benchtime=1x -count=1

# 4. Full matrix, 5 repeats, with memory stats
GEK_BENCH_BIN=/tmp/gek-benchmark \
  go test -v ./tests/benchmarks -run '^$' \
  -bench '^BenchmarkGEK/' -benchmem -benchtime=1x -count=5 \
  | tee /tmp/bench-results.txt

# 5. Makefile equivalent (opt-in target; omits -benchmem)
make benchmark GEK_BENCH_BIN=/tmp/gek-benchmark
# knobs:
#   GEK_BENCH_PATTERN (default '^BenchmarkGEK/')
#   GEK_BENCH_TIME    (default '1x')
#   GEK_BENCH_COUNT   (default '5')
```

`make benchmark` is **not** part of `make verify-all` or CI; it is opt-in
because a full 5-repeat run takes many minutes (the `single-1k` audit cases
alone are minutes each).

## Synthetic-evidence caveats

- The corpora are synthetic (generated packages named `internal/pkgNNNN`).
  Corpus IDs (`single10`, `single-100`, `single-1k`, `multi100`) are kept
  substring-disjoint so Go's unanchored per-segment `-bench` matching (e.g.
  `-bench '^BenchmarkGEK/single10/one/'`) selects only the intended corpus.
  Note that on `single-100`, scope `one` is a substring of `none`, so anchor
  the scope segment explicitly (`-bench '^BenchmarkGEK/single-100/^one$/'`)
  when selecting only `single-100/one`.
  Results describe gek's overhead **on these shapes only**.
- No fabricated baselines: only locally observed numbers from `BENCH_META` /
  benchmark output are meaningful, and they are host- and machine-specific.
- No absolute CI latency thresholds are derived from these numbers.
- No universal performance claims: different repos, module layouts, or
  toolchains can behave differently.

## Future extension: `gek mutate` (Issue #15, contract notes only)

A future opt-in mutation-testing benchmark (`gek mutate`) would need, at
minimum, before it can be measured here: a fixed mutator and version, a
deterministic selection of files to mutate, per-mutant timeouts and cache
policy, and defined mutant counts. Nothing is installed or run for it in this
issue (no gremlins, no simulated timings); this section is a contract note so
the matrix and methodology can be extended without redesign.
