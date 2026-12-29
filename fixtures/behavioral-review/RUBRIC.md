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
  `legitimate-di-wiring` `wiring` variant (explicitly forbidden there);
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

## Honest scope

These are six synthetic cases. They demonstrate the corpus and replay
machinery; they do **not** establish any production accuracy rate for any
model or reviewer, and no such rate may be claimed from them. The corpus
and its replay are deterministic and offline; LLM output is never gated on
in CI — the deterministic checks (`sh tests/test_behavioral_review.sh`)
gate CI, the semantic packets are evaluation material only.
