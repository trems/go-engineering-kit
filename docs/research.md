# Research Summary: Empirical Findings

This kit is derived from two controlled experiments on Go and TypeScript
implementations of a local task/session CLI, maintained by coding agents from
two model families (GLM-5.3 Flash and DeepSeek-V4.1-Flash). This page summarizes
what was measured, what was later corrected, and what remains unverified. Read
every percentage as an **empirical observation on a specific codebase, toolchain
snapshot, and model pair**, never as a universal guarantee.

## 1. Experiment 1 — Language Comparison (2×2)

Four fresh agents implemented the same frozen spec in Go or TypeScript/Bun, then
performed 16 hidden-test maintenance changes, 18 negative safety probes, quiet
timing benchmarks, and blind cross-family review.

Observed on that vertical slice (n=1 implementation per language×model cell):

- **Runtime:** Go produced 3.8 ms cold startup, ~4.4 MiB startup footprint,
  ~12 MiB idle worker memory, and a ~7 MiB static binary; TypeScript/Bun was
  faster in build/test iteration but larger and had a macOS-only `bun:ffi flock`
  workaround and a piped-stdout truncation bug at 64 KiB in one implementation.
- **Type safety:** strict TypeScript's compiler caught impossible discriminated
  union states that exported-field Go structs silently allowed; Go's named types
  caught swapped IDs/paths natively. Neither language's compiler caught dropped
  return errors.
- **Maintenance:** 7/8 first-attempt hidden-test passes per language; both CR-D
  failures were the same omitted-field privacy bug from the same model family,
  showing model effect can exceed language effect.
- **Noise caveat:** two separate implementations of the same language differed
  substantially from each other (one had 4 silent loopholes, the other 1).

## 2. Experiment 2 — Does Enforcement Close the Gap? (2×2×2)

Eight variants of frozen Experiment 1 snapshots: Go vs TypeScript, two model
families, documented `AGENTS.md` only vs identical `AGENTS.md` plus machine
enforcement (`golangci-lint` + custom analyzer for Go; strict `tsc` + ESLint +
custom plugin for TypeScript). 320 negative probes, 24 maintenance runs
(including a 3-CR sequential degradation chain), 8 blind reviews, and tooling
benchmarks.

As reported in the experiment's own results (before the follow-up caveats in
§4). Each pair of numbers is the two model families in the experiment's table
order (GLM-5.3 Flash, then DeepSeek-V4.1-Flash). The aggregates below were
reported before the corrections; specific cells identified in §4 must not be
credited.

| Metric | Go documented | Go enforced | TS documented | TS enforced |
|---|---:|---:|---:|---:|
| Static prevention, 40 probes (compiler + linters + custom) | 12/40, 10/40 | 26/40, 23/40 | 18/40, 14/40 | 25/40, 20/40 |
| Silently accepted, 40 probes (lower is better) | 14, 12 | 5, 4 | 15, 11 | 10, 6 |
| Post-hoc enforced violations after refactor | 50, 23 | 0, 0 | 50 (+strict `tsc` fail), 31 | 0, 0 |
| Sequential 3-CR violation drift | +4 | 0 | +57 | 0 |
| Blind review mean (1–10) | 6.79, 7.79 | 5.29, 7.14 | 5.50, 7.36 | 5.86, 7.64 |

Main observations that survived review:

- **Prose alone failed every time.** All four documented-only variants ended
  with enforceable violations (23–50) despite an identical rule file.
- **Standard linters provided most of the Go gain.** `errcheck`, `errorlint`,
  `exhaustive`, `gochecksumtype`, `depguard`, `sqlclosecheck`,
  `rowserrcheck`, and `contextcheck` raised Go's static prevention far more than
  the experiment's custom analyzer prototype (~350 LOC at the time), which
  added constructor-bypass, conversion, and boundary rules.
- **Enforcement acted as a mechanical floor.** Sequential maintenance stayed at
  zero new violations under enforcement for both languages. But enforcement did
  not close design-quality differences between models: one model satisfied
  rules with workarounds (for example removing a validated domain type in favor
  of raw maps in a CLI projection, or adding many boundary markers and cast
  wrappers) and scored lower in blind review under enforcement, while the other
  produced genuinely cleaner designs.
- **SQLite attribution corrected.** A large-snapshot slowdown was due to a
  missing index and N+1 queries, not the pure-Go SQLite driver; adding an index
  and batched `GROUP BY` queries gave a ~4.35× speedup, and CGO `mattn/go-sqlite3`
  matched pure-Go `modernc.org/sqlite` once queries were batched.
- **Tooling pitfalls discovered in golangci-lint v2.** `uniq-by-line: true`
  hides second diagnostics on a line; `presets: [std-error-handling]` removes
  `errcheck` findings; `depguard` v2 matches plain prefixes, not path globs;
  `nilaway` produced ≥50% false positives on idiomatic contracts and is kept as
  an optional audit.

## 3. Follow-Up Review Caveats (Important Corrections)

Six independent follow-up review findings qualify the Experiment 2 results. They
are incorporated into the conclusions of this kit rather than buried.

1. **`G2` S39 was misclassified.** The reported "compiler-enforced cancellation
   safety" for `G2`'s S39 probe is invalid: the implementation's CLI did not
   accept a `context.Context`, and the negative test passed an extra argument so
   the compiler rejected the call shape itself. S39 is **not** evidence that
   the Go compiler enforces cancellation propagation; cancellation is caught
   (where caught at all) by `contextcheck`/review/tests.
2. **S18 privacy probes were not equivalent across implementations.** Some
   probes tested exposing an unknown field while others modified serialization
   models that were structured differently. Cross-implementation S18 counts are
   not comparable and should not be cited as evidence that one language or
   model enforced privacy better; privacy requires per-projection tests and
   review in every case.
3. **Some linter findings are incidental to the tested mutation.** For example,
   `musttag` rejects serialized structs missing JSON tags; it does not by
   itself prevent private data exposure through a tagged projection, a raw map,
   or an embedded struct. Counting S18/S33 as "caught" overstates what the
   linter enforces.
4. **Blind reviewer calibration differed by model family.** One reviewer family
   scored more strictly than the other, and blind trees had enforcement configs
   stripped, so reviewers could not see CI guardrails. Cross-model means mix
   real quality differences with reviewer strictness; only within-pair deltas
   (tested by the same reviewer on identical probes) are safely comparable.
5. **`G2` did not fully remove its domain type.** `G2` retained a validated
   `domain.TerminalID` on input while switching an output projection to a raw
   `map[string]any` to satisfy `[ARCH001]`. This is satisficing to a linter, not
   removal of domain types; it should not be generalized as "enforced Go
   abandoned typed domain models." It is a warning about how agents satisfy
   rules.
6. **All 8 variants silently accepted S38.** Converting an infrastructure
   failure into an apparently successful empty result passed every compiler,
   linter, and custom analyzer in every variant. Static enforcement did not
   detect this class at all.

Treat all reported percentages as observations from small samples (n=1
implementation per cell; n=2 core CRs per cell), not as expected rates for your
codebase or model.

## 4. Verified Behavior

Verified in this repository's construction and local toolchains (Go 1.27.4,
golangci-lint 2.16.0):

- The linter profiles parse under `golangci-lint config verify` and lint the
  example/fixture modules with the documented results.
- `archcheck` implements `[ARCH001]`–`[ARCH004]` as specified (plus experimental `[ARCH005]`), with an
  `analysistest` suite covering positive and negative cases, including
  error-path returns, aliases, generics, generated-file skipping, and YAML
  boundary globs.
- `archcheck` fails closed (exit 1) on missing config, unknown YAML keys,
  invalid config, and top-level `-config`/`-min-severity` validation errors;
  multichecker flag parse errors (unknown flag) exit 2; findings are reported
  with
  exit 3 in text mode (with `-json`, findings are reported with exit 0) and
  the `[ARCH00X]` prefix.
- `gek diff` fails closed (exit 2) when the base revision or merge-base
  cannot be resolved (for example shallow history without the base commit);
  `gek gate-integrity`
  flags added suppressions and enforcement-file edits; `gek init`
  is non-destructive and preflights symlinked ancestor paths before writing.
- Experiment 1/2 behaviors cited above as observations (Go named types catching
  swapped IDs, prose-only drift, linter pitfalls, `.golangci.yml` semantics).

## 5. Unverified Compatibility

Not independently verified in this kit or likely to vary by environment:

- Other Go versions, other golangci-lint v2 releases, or non-macOS/Linux
  targets. Configs may need `config verify` and small adjustments on upgrade.
- Corporate GitLab/GitHub runner images, caches, and network restrictions: CI
  YAML examples were YAML/schema-validated but not executed on your infrastructure.
- Go 1.24+ `tool` directive distribution: the mechanics are standard, but the
  kit itself has not been published as a versioned fetchable Go module in this
  release; the recommended adoption path is committed copies.
- Nix flake/devshell integration (optional, deliberately not prescribed).
- Cross-package exhaustiveness for sealed interfaces (`gochecksumtype` checks
  only the declaring package), and `fmt.Sprintf`/`any` escapes from `archcheck`.
- Real-world effect sizes of the recommended profiles on codebases outside the
  experiment's vertical slice.

## 6. Design Recommendations

Derived from the experiments plus the caveats:

- Adopt **machine enforcement at commit one**; do not rely on `AGENTS.md`
  alone. Keep agent instructions short and configs committed.
- Start with the **standard high-ROI linters**, then add custom analyzers only
  where invariants demand them. Most value came from `errcheck` (without the
  `std-error-handling` preset), `exhaustive`, `gochecksumtype`, `depguard`,
  `sqlclosecheck`, `rowserrcheck`, `contextcheck`, and `errorlint`.
- Disable `uniq-by-line`; reject the `std-error-handling` preset in every
  profile; prefer explicit YAML boundaries for module-agnostic layering.
- Use **`nolintlint`** and gate-integrity review so suppressions are reasons
  with linter names; keep `nilaway` as an optional audit, not a CI gate.
- Treat enforcement as a **floor** and keep independent cross-family/human
  review for semantic correctness, privacy projections, error classification,
  and linter satisficing.
- In brownfield repos, use native `--new-from-rev`/`--new-from-patch` with
  merge-base and fail-closed shallow-clone handling; avoid custom line-number
  baselines.
- For critical invariants, back static rules with runtime tests (especially
  error-to-empty-success conversions, corrupt data, cancellation, and privacy
  output paths), because no static layer in any variant caught those.

## 7. Known Limitations

- Small samples, one domain, two model families, one host; no statistical
  significance and limited external validity.
- Static analysis cannot enforce semantic correctness or architectural taste;
  agents can and did satisfice linters.
- Some failure classes (infrastructure error swallowed into empty success,
  projection omissions, validation correctness, transition-table correctness)
  remain test/review responsibilities.
- `gochecksumtype` excludes cross-package switches; `archcheck` does not see
  dynamic dispatch, reflection, `any` boxing, or `fmt` formatting escapes.
- `nilaway` false positives make it unsuitable as a default gate.
- Toolchain drift: configs and analyzer behavior are pinned to the tested
  toolchain snapshot and need re-verification on upgrade.
- The CI examples are validated examples, not guarantees for every runner or
  corporate policy; treat them as a starting point and verify on your platform.
