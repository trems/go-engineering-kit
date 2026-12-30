# Behavioral Regression Corpus

Versioned, fully synthetic regression cases for coding-agent behavior
(Issue #29). Each case replays offline and deterministically: a pristine
baseline snapshot, a small patch per variant, and a set of exact commands
whose exit codes and output expectations were verified on the pinned local
toolchain before the manifest was frozen.

## Layout

```
fixtures/behavioral-review/
  README.md            this file
  RUBRIC.md            model-neutral semantic grading rubric
  <case-id>/
    manifest.yaml      strict schema, validated by LoadManifest
    contracts.md       the contract the variants argue about
    task.md            task-only contract used for blind evaluation
    baseline/          pristine snapshot (or baseline.source reuse)
    patches/*.patch    one unified diff per variant
    _probes/           optional overlay probes (applied to a scratch copy)
```

Each manifest declares `task_contract_file: "task.md"`; blind export fails
closed when it is missing or symlinked instead of falling back to
`contracts.md`.

Overlay probe sources live in `_probes/` (underscore-prefixed so the Go
tooling of the consuming module never compiles them).

## Running

```sh
sh tests/test_behavioral_review.sh    # full suite incl. negative probes
go run ./tests/behavioralreview/cmd/replay --kit-root . \
  --corpus fixtures/behavioral-review \
  --gek bin/gek \
  --evidence-out /tmp/evidence.json \
  --packet-out /tmp/packets

# Blind evaluation export: evaluator inputs separated from the grader key
go run ./tests/behavioralreview/cmd/replay --kit-root . \
  --corpus fixtures/behavioral-review \
  --gek bin/gek \
  --blind-out /tmp/blind \
  --grader-out /tmp/grader.json \
  --seed 1 \
  --skill-file /tmp/skill.md \
  --skill-revision local-skill
```

`--blind-out` and `--grader-out` must be paired and non-overlapping; the
blind directory must be empty/new and the grader key is never written inside
it. The blind tree contains opaque IDs (`Rxx` review items, `Dxx` design
baselines), `task.md` task-only contracts, post-patch source files and raw
sanitized `exit_code`/`argv`/`output` command results for non-overlay checks
only. Overlay probes, answer-bearing contracts, probe names and host/temp
paths are excluded; replay `status` is never exposed and a passing replay
with a nonzero expected exit keeps its raw exit code. `--seed` makes the
shuffle reproducible, `--skill-file` pins the skill SHA-256 in the grader
key (with `--skill-digest` and `--skill-revision` as alternatives/labels).
No model calls in CI: blind export and replay are deterministic and offline.

`tests/behavioralreview` also contains unit tests and corpus-hygiene
checks that run as part of `go test ./...`.

## Guarantees

- **Offline**: every command is a local `go`/`git`/`golangci-lint`/`gek`
  invocation. No network access, no credentials, no LLM calls.
- **Deterministic**: temp repositories get fixed author/committer dates;
  digests are content hashes over sorted relative paths; evidence records
  exact argv, exit codes and tool versions.
- **Fail closed**: missing tools, missing configs, missing baselines,
  corrupt patches and malformed manifests are `SETUP_ERROR` (exit 2),
  never a pass. Path traversal in manifest paths is rejected.
- **No side effects**: every variant replays in a fresh temp git repo that
  is removed afterwards; the kit checkout is never mutated.

## Cases

| Case | Regression | Control signal |
|------|-----------|----------------|
| infra-error-empty-success | infra error swallowed into empty success | S38 contract test + nilerr |
| rogue-package | business logic in an undeclared package | package dependency test only |
| weakened-assertion | contract break + weakened assertion | independent overlay probe only |
| duplicated-business-rule | short rule copied into an adapter | semantic review only |
| justified-suppression | suppression count/form matrix | lint + gate-integrity |
| legitimate-di-wiring | policy moved into the composition root | semantic review only |
| gradual-responsibility-drift | policy grown inside wiring helper without owner hint (+ size/fan-out controls, snapshot-only, divergent-base) | semantic review only |

Blind spots recorded in the manifests are verified observations, not
assumptions. See [RUBRIC.md](RUBRIC.md) for how the semantic packets are
graded.
