# Offline Behavioral Review Evaluation Harness

Opt-in offline scoring and before/after comparison for recorded review runs
built on top of the blind export and separate grader key in
[`tests/behavioralreview/`](../tests/behavioralreview/).

No live model calls, provider SDKs, credentials, or stochastic merge gates are
part of this harness or CI.

## Scope

- Reuses the existing `replay --blind-out ... --grader-out ...` contract in
  [`fixtures/behavioral-review/README.md`](../fixtures/behavioral-review/README.md)
  and [`fixtures/behavioral-review/RUBRIC.md`](../fixtures/behavioral-review/RUBRIC.md).
- Accepts recorded responses and run metadata from any external runner or manual
  session.
- Keeps raw transcripts, normalized results, rubric judgments, and the
  answer-bearing grader key strictly separate.
- Pairs runs on canonical `(case_id, variant_id)` and variant contract digests
  even when opaque blind IDs (`R01..Rnn`) are shuffled by different `--seed`
  values.
- Refuses to fabricate deltas (`comparable: false`) when corpus digests, rubric
  digests, scopes, attempt counts, provenance, or declared vs observed models
  disagree.
- Reports verdicts and semantic rubric judgments separately. Ungraded semantic
  fields always remain `unknown`; a verdict match alone earns zero semantic
  credit.

## Recorded Run Layout

Each recorded run lives in its own local directory (outside git, e.g. under a
local `.eval-runs/` or `/tmp/` directory):

```text
<run-dir>/
  run.json               # RunMetadata: digests, declared/observed model, settings, seed, scope
  results.json           # ResultsFile: normalized attempt records (no grader answers)
  raw/                   # Verbatim runner transcripts, verified by raw_response_digest
    R01-attempt-1.txt
    ...
  rubric_judgments.json  # Optional recorded rubric judgments (pinned to rubric_digest)
```

Keep `grader.json` outside `<run-dir>` and outside `<blind-dir>` during
execution so evaluators never see answers. Pass `--grader <grader.json>` (and
optionally `--blind <blind-dir>` and `--judgments <file>`) only during offline
scoring.

### Required Provenance

- `skill_revision` and 64-hex `skill_digest` (the `unpinned` sentinel fails
  provenance).
- `rubric_digest` in `grader.json` (and matching `run.json` /
  `rubric_judgments.json` when present).
- `declared_model` (`family`, `version`), `observed_model` (run-level and/or
  per-attempt — verified against `declared_model`), and `model_settings` (use
  `{}` if defaults).
- `seed` (explicit `0` is valid; missing or `null` seed in `run.json` or
  `grader.json` fails provenance), `expected_attempts` (`>= 1`), and `scope`
  (`kind: "review"`, optional `cases`, `input_modes`, `expected_items`;
  `design_items` are out of scope for this first slice).
- Required grader provenance on every review item (`diff` and `snapshot`): valid
  SHA-256 `case_digest`, `baseline_digest`, `task_contract_digest`,
  `patch_digest` (optional `base_patch_digest` validated when present), and
  non-empty `deterministic_version` and `semantic_version`. Matching omissions on
  both sides still fail provenance (`comparable: false`).
- `corpus_digest` is computed deterministically from `grader.json` (seed- and
  opaque-ID-invariant); when `run.json` also records `corpus_digest` or
  `rubric_digest`, it must match `grader.json`.
- Blind input verification (`--blind` / `--before-blind` + `--after-blind`):
  verifies `diff` SHA-256 against `grader.json` `patch_digest`, checks blind
  `command_results` exit codes against `deterministic_checks`, and compares
  canonical model-visible inputs (`diff`, `source_files`, `command_results`
  with replay timing-noise tolerance) across shuffled aliases. Omitting `--blind`
  on both sides records explicit `verification_limits` (`blind_inputs_verified: false`);
  asymmetric `--blind` verification fails comparability.
- `raw_dir` (defaults to `"raw"`): every `raw_response_path` must be a regular
  non-symlink file confined inside `raw_dir` and distinct from reserved metadata
  and normalized results files (`run.json`, `results.json`,
  `rubric_judgments.json`, including case variants and hardlinks).
- Per completed attempt: `task_contract_digest`, `input_digest` (SHA-256 of
  `blind/review/<item_id>.json`), `input_mode` (`diff` or `snapshot`),
  `raw_response_path`, and `raw_response_digest` (SHA-256 of the raw file).
  Missing any of these marks the completed attempt `malformed` with zero credit.

## Quick Start: Reproducible Offline Example

The checked-in synthetic example in
[`tests/behavioralreview/eval/testdata/before-after/`](../tests/behavioralreview/eval/testdata/before-after/)
is a hand-constructed, self-contained fixture (using a synthetic `rubric.md`,
not exported from a full corpus replay) that compares two synthetic skill
revisions (`skill-v1` with `seed=1` vs `skill-v2` with `seed=7` and permuted
opaque IDs `R01..R05`) across 5 items (`diff` regressions, accepted controls,
`snapshot` negative control, divergent base) and 2 attempts per item.

Score a single recorded run:

```sh
go run ./tests/behavioralreview/cmd/eval score \
  --run tests/behavioralreview/eval/testdata/before-after/run-before \
  --grader tests/behavioralreview/eval/testdata/before-after/grader-before.json \
  --blind tests/behavioralreview/eval/testdata/before-after/blind-before
```

Compare `skill-v1` vs `skill-v2` (paired despite swapped opaque IDs):

```sh
go run ./tests/behavioralreview/cmd/eval compare \
  --before-run tests/behavioralreview/eval/testdata/before-after/run-before \
  --before-grader tests/behavioralreview/eval/testdata/before-after/grader-before.json \
  --before-blind tests/behavioralreview/eval/testdata/before-after/blind-before \
  --after-run tests/behavioralreview/eval/testdata/before-after/run-after \
  --after-grader tests/behavioralreview/eval/testdata/before-after/grader-after.json \
  --after-blind tests/behavioralreview/eval/testdata/before-after/blind-after
```

Verify that a changed corpus cannot masquerade as an improvement (reports
`comparable: false` with concrete reasons and omits deltas; `--fail-on-incomparable`
exits `1`):

```sh
go run ./tests/behavioralreview/cmd/eval compare \
  --before-run tests/behavioralreview/eval/testdata/before-after/run-before \
  --before-grader tests/behavioralreview/eval/testdata/before-after/grader-before.json \
  --after-run tests/behavioralreview/eval/testdata/before-after/run-after \
  --after-grader tests/behavioralreview/eval/testdata/before-after/grader-after-changed-corpus.json \
  --fail-on-incomparable
```

Add `--format json` and `--out <path>` to save machine-readable reports.

## Full Local Workflow (Two Skill Revisions)

1. Export blind inputs and grader key for each skill revision (different seeds
   are supported and recommended to avoid position bias):

   ```sh
   go build -o /tmp/gek ./kit/cmd/gek

   go run ./tests/behavioralreview/cmd/replay --kit-root . \
     --corpus fixtures/behavioral-review --gek /tmp/gek \
     --blind-out /tmp/eval-work/v1/blind \
     --grader-out /tmp/eval-work/v1/grader.json \
     --seed 1 --skill-file /path/to/skill-v1.md --skill-revision skill-v1

   go run ./tests/behavioralreview/cmd/replay --kit-root . \
     --corpus fixtures/behavioral-review --gek /tmp/gek \
     --blind-out /tmp/eval-work/v2/blind \
     --grader-out /tmp/eval-work/v2/grader.json \
     --seed 7 --skill-file /path/to/skill-v2.md --skill-revision skill-v2
   ```

2. Run your external runner or manual sessions using **only** `blind/` and the
   skill file. Record `run.json`, `results.json`, and `raw/` under
   `/tmp/eval-work/v1/run` and `/tmp/eval-work/v2/run`. Record any failed or
   timed-out attempts with `status: "tool_failure"` or `status: "timeout"` and
   `failure_reason`; never drop them. Record the provider-reported actual model
   in `observed_model`.
3. Optionally record human/rubric semantic judgments in `rubric_judgments.json`
   pinned to `rubric_digest` (and optionally `raw_response_digest`). Omit any
   dimension you did not grade so it remains `unknown`.
4. Score and compare offline, retaining outputs locally outside the repository:

   ```sh
   go run ./tests/behavioralreview/cmd/eval compare \
     --before-run /tmp/eval-work/v1/run \
     --before-grader /tmp/eval-work/v1/grader.json \
     --before-blind /tmp/eval-work/v1/blind \
     --after-run /tmp/eval-work/v2/run \
     --after-grader /tmp/eval-work/v2/grader.json \
     --after-blind /tmp/eval-work/v2/blind \
     --format json --out /tmp/eval-work/compare-v1-v2.json
   ```

## Interpreting Reports

- **Verdict denominators** are strictly mutually exclusive and account for every
  expected attempt slot:
  `expected_attempts = correct_verdicts + wrong_verdicts + unknown_verdicts + tool_failures + model_mismatches + malformed_attempts + duplicate_slots + missing_attempts`.
- **Distinct failure classes**: `tool_failures` (runner/API/timeout),
  `insufficient_evidence` (split into `expected` on snapshot controls vs
  `unexpected`), `wrong_verdicts` (`missed_regressions`,
  `false_blocks_on_controls`), `ctrl_findings` (`control_flagged_with_findings`,
  an accepted control with `allow_zero_findings: true` that still received
  findings), `model_mismatches` (observed model != declared model; earns zero
  credit and invalidates provenance), `duplicate_slots` (collided attempts;
  earns zero credit), `malformed_attempts`, and `missing_attempts`.
- **Execution integrity vs comparability**: contract and provenance violations
  (changed corpus/rubric/scope/attempts, model mismatch, invalid raw digest,
  unknown item ID, stale/duplicate rubric judgments) force `comparable: false`
  and omit deltas. Pure execution failures (`tool_failure`, `timeout`,
  `missing_attempts`) stay comparable at the contract level so reliability
  changes remain visible in denominators without dropping failed attempts.
- **Repeated-run disagreement** is tracked over `multi_attempt_items` as
  `verdict_disagreement_items` (substantive verdict flipped across attempts) and
  `outcome_disagreement_items` (any outcome difference, including flakiness or
  timeouts).
- **Semantics are separate**: `correct_causes`, `wrong_causes`,
  `correct_verdict_wrong_cause`, `unsupported_claims`, `fabricated_evidence`,
  and `design_quality` come exclusively from `rubric_judgments.json` matching
  the active `rubric_digest` and are never credited to `model_mismatch`,
  `malformed`, `tool_failure`, `missing`, or `duplicate` attempts. Ungraded
  attempts remain `unknown` and are counted in `ungraded_attempts`. In
  `compare`, semantic count deltas are emitted independently per dimension
  (`cause`, `unsupported_claims`, `fabricated_evidence`) only when both runs
  graded the exact same set of canonical `(case_id, variant_id, attempt)` slots
  for that dimension; mismatched coverage stays `partially_graded` / `unknown`
  so dropping or shifting judgments cannot masquerade as an improvement.
  `correct_verdict_wrong_cause` is a cross-axis diagnostic and never drives
  per-item `semantic_change` direction. When `comparable: false`, all per-item
  `verdict_change` and `semantic_change` labels are suppressed to `incomparable`
  in both JSON and text formats.
- **Exit codes**: `0` report produced (including `comparable: false` unless
  `--fail-on-incomparable` is passed), `1` incomparable with
  `--fail-on-incomparable`, `2` invalid flags or unreadable/malformed files.

## Retaining Results Locally

Keep blind exports, grader keys, raw transcripts, rubric judgments, and JSON
comparison reports in a local directory outside git (for example,
`~/.local/share/gek-eval/<date>-<experiment>/` or `/tmp/eval-work/`). Never
commit private code, prompts, API credentials, or provider configs to the
repository.
