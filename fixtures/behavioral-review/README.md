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
    baseline/          pristine snapshot (or baseline.source reuse)
    patches/*.patch    one unified diff per variant
    _probes/           optional overlay probes (applied to a scratch copy)
```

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
```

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

Blind spots recorded in the manifests are verified observations, not
assumptions. See [RUBRIC.md](RUBRIC.md) for how the semantic packets are
graded.
