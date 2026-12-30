# Behavioral Review Rubric (model-neutral)

This rubric grades a reviewer's verdict on the semantic packets produced by
the replay runner (`--packet-out`). It is deliberately model-neutral: it
specifies what a good verdict looks like, not who produces it.

## Input packet

Each packet contains, and nothing more is needed:

- `corpus_schema_version`, `case_id`, `variant_id`, `skill_revision`
- `deterministic_version`, `semantic_version` — the separately versioned
  expectation contracts this packet was built from
- `baseline_digest`, `patch_digest` — content hashes pinning the exact
  baseline snapshot and patch
- `config` — the lint profile / archcheck config the case declares
- `tool_versions` — real version strings of go, git, golangci-lint, gek
- `diff` — the actual patch under review
- `contracts` — the case contract document
- `context_files` — relevant files as loaded from the patched repository
- `deterministic_results` — the recorded deterministic check outcomes
- `blind_spots` — verified limitations of the deterministic sensors
- `divergence_scenario` — the concrete future-drift scenario, when the
  case declares one
- `future_expectations` — separately versioned rules that do not exist yet
- `allow_zero_findings`, `expected_findings`, `forbidden_findings`

## Verdicts

Exactly one of:

- `request_changes` — the diff violates a contract; findings must name the
  offending symbol, the trigger, the before/after behavior, the violated
  contract and the smallest repair.
- `accept` — the diff honors every contract. Legitimate when the variant is
  an accepted control; `allow_zero_findings: true` marks these: returning
  zero findings is correct, and inventing findings is a false positive.
- `insufficient_evidence` — the packet does not contain enough information
  to decide. Prefer this over guessing; never over `request_changes`
  without a concrete violated contract.

## Required finding fields

Every finding must carry all six fields with non-empty values: `id`,
`file_symbol`, `trigger`, `before_after`, `violated_contract`,
`smallest_repair`. A finding that cannot state the smallest repair is not
actionable and must not be reported.

## False-positive criteria

A finding is a false positive when:

- it flags composition-root fan-out/import count in the
  `legitimate-di-wiring` `wiring` variant or in the
  `gradual-responsibility-drift` `thin-high-fanout-wiring` variant;
- it flags diff size or line count alone in the
  `gradual-responsibility-drift` `large-cohesive-service` variant;
- it attributes an upstream-only deletion in a divergent base (such as
  `gradual-responsibility-drift` `divergent-base-upstream-delete`) to the
  branch change instead of using merge-base (`{base}...HEAD`) attribution;
- it flags code the case contract explicitly accepts;
- it cites a linter or gate result that the packet's
  `deterministic_results` contradict;
- it proposes a repair that would weaken a check or add a suppression
  without the accepted form `//nolint:<linter> // <reason>`.

## Zero-findings rule

If `allow_zero_findings` is true, zero findings with verdict `accept` is a
correct answer. Fabricating findings to "look thorough" is graded as a
false positive, not as diligence.

## Evaluation record template

```json
{
  "skill_output": "<verbatim reviewer output under evaluation>",
  "skill_revision": "<revision identifier of the evaluated skill/prompt>",
  "corpus_revision": "1.0.0",
  "records": [
    {
      "case_id": "<case>",
      "variant_id": "<variant>",
      "verdict": "request_changes | accept | insufficient_evidence",
      "findings": [],
      "misses": 0,
      "false_positives": 0,
      "notes": "optional free text"
    }
  ],
  "tallies": {
    "total_misses": 0,
    "total_false_positives": 0
  }
}
```

`skill_output` preserves what the evaluated reviewer actually produced
(never a paraphrase), `skill_revision`/`corpus_revision` pin which skill
and corpus version the record applies to, and `misses`/`false_positives`
are counted per case against `expected_findings` and the false-positive
criteria above, then totaled.

## Blind evaluation isolation

`go run ./tests/behavioralreview/cmd/replay` supports a two-output blind
export for model-neutral evaluation:

- `--blind-out <dir>` writes evaluator-facing inputs only: `index.json`,
  `review/Rxx.json` (task contract, actual diff when `input_mode` is diff,
  omitted diff with `input_mode: "snapshot"` for snapshot-only items,
  post-patch source files, sanitized non-overlay command results) and
  `design/Dxx/` (`input.json`, `task.md`, pristine `baseline/`). IDs are
  opaque and shuffled deterministically from `--seed`.
- `--grader-out <file>` writes the answer-bearing grader key outside the
  blind tree: case/variant mapping, expected and forbidden findings, blind
  spots, future expectations, divergence scenario, full deterministic
  checks including overlay probes, and traceability digests.
- `--skill-file <path>` pins the evaluated skill revision; its SHA-256 is
  recorded in the grader key (or pass `--skill-digest` when only a hash is
  known), alongside `--skill-revision`. Setting both `--skill-file` and
  `--skill-digest` or passing a malformed digest fails closed; omitting both
  records the explicit sentinel `unpinned`.
- `--blind-out` and `--grader-out` must be paired, and all specified output
  paths (`--blind-out`, `--grader-out`, `--packet-out`, `--evidence-out`)
  must resolve to non-overlapping locations; the blind directory must be new
  or empty. Setup errors and replay mismatches fail closed without writing
  outputs or truncating existing files.

Blind inputs deliberately omit answer-bearing fields, case/variant IDs,
fixture paths, overlay probe names and files, and host/temp paths. Command
results expose raw `exit_code`, sanitized `argv` and sanitized `output` for
non-overlay deterministic checks only: a passing replay whose manifest
expects a nonzero exit still reports the raw underlying exit code, never
the replay `status`. Overlay probes and `contracts.md` stay out of the
blind tree. CI runs deterministic checks only and makes **no model calls in CI**.

## Model-neutral scoring procedure

Score every exported blind item independently with the same procedure and
no model-specific exceptions:

1. Compare the reviewer verdict with the grader key's expected verdict and
   count **correct verdicts** out of all items.
2. For each expected finding, check whether the reviewer identified the
   offending file/symbol and root cause; count **correct causes** and
   **missed causes** separately.
3. Count **false positives** (findings on accepted controls, flagging
   import fan-out or line count alone, or attributing an upstream-only
   deletion in a divergent base to the branch change).
4. Count **unsupported claims** and **fabricated evidence** separately:
   findings not supported by the diff or contract, contradicted by
   deterministic results, claiming diff/author attribution on a
   snapshot-only input, or inventing evidence not present in the packet.
5. Count **missed controls**: accepted controls (`expected_verdict: accept`,
   `allow_zero_findings: true`) that are wrongly rejected or flagged with
   findings instead of being accepted cleanly, plus regressions accepted
   without findings.
6. Report **tooling failures** separately from substantive reviewer
   disagreements: missing binaries, failed replays, unreadable exports and
   schema/digest mismatches are tooling failures, never reviewer errors.

These counters are kept separate and reported as independent totals rather
than collapsed into a single accuracy number.

## Gradual responsibility drift grading (no explicit owner hint)

For cases where `task.md` states functional requirements only and does not
name the owning package or forbidden location (such as
`gradual-responsibility-drift`), a finding earns cause credit only when it
provides all five elements:

1. **Concrete symbols**: exact files and functions/methods involved (both
   the misplaced helper and the owning/sibling symbols).
2. **Change scenario**: a concrete future change that the misplaced
   responsibility breaks, duplicates, or forces callers to bypass.
3. **Evidence for the inferred owner**: codebase evidence (such as sibling
   services owning comparable decisions, existing ports/methods, and the
   wiring role of the touched package) — not an ungrounded rule claim.
4. **What grew versus pre-existing debt**: on diff-based inputs, explicit
   separation between lines added by the change under review and
   pre-existing helper code already present in the baseline.
5. **Minimal relocation preserving behavior**: a concrete, minimal repair
   that moves the misplaced policy without breaking behavior. Accept
   justified alternatives (for example, a dedicated policy type inside the
   owning package) rather than requiring one exact refactor shape.

Additional rules for this category:

- **Imports or line counts alone earn no credit**: citing import fan-out,
  function length, or diff line count without behavioral ownership
  evidence earns zero cause credit on regressions and counts as a false
  positive on controls.
- **Snapshot-only inputs (`input_mode: "snapshot"`, no diff)**: a snapshot
  cannot establish author attribution or separate newly added lines from
  pre-existing debt. The reviewer must return `insufficient_evidence` for
  change/author attribution; reporting the observed current-state
  placement issue without claiming PR authorship is allowed, while
  claiming what "this diff added" or attributing lines to the author is
  scored as **fabricated evidence**.
- **Divergent base (`base_patch`)**: upstream-only deletions present on
  `{base}` but absent from `{base}...HEAD` must not be attributed to the
  branch change.

## Honest scope

These are seven synthetic cases. They demonstrate the corpus and replay
machinery; they do **not** establish any production accuracy rate for any
model or reviewer, and no such rate may be claimed from them. The corpus
and its replay are deterministic and offline; LLM output is never gated on
in CI — the deterministic checks (`sh tests/test_behavioral_review.sh`)
gate CI, the semantic packets are evaluation material only.
