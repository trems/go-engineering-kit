# Linter Profiles

Three golangci-lint v2.16.0 configurations (`version: "2"`) and one strict
`archcheck.yaml`. Every `.golangci.yml` here is verified with
`golangci-lint config verify -c <profile>/.golangci.yml`.

Pick one profile and copy or reference it from CI/`Makefile`. The profiles are
additive: **minimal → standard → strict**, so a repository can climb without
rewriting its baseline.

## Comparison Matrix

| Area | minimal | standard (recommended) | strict |
| --- | --- | --- | --- |
| Goal | day-1 brownfield, small tools, low friction | default for services and libraries | mature services, domain-heavy code, security-conscious teams |
| Core correctness | standard set: errcheck, govet, ineffassign, staticcheck, unused | same | same |
| Error handling | errorlint | errorlint, nilerr | errorlint, nilerr |
| Exhaustiveness | — | exhaustive, gochecksumtype | exhaustive, gochecksumtype |
| Context / resources | — | contextcheck, bodyclose, sqlclosecheck, rowserrcheck, fatcontext | same + noctx |
| Type / model discipline | — | forcetypeassert, unconvert | same + nilnil, musttag |
| Boundaries | — | depguard example rule | depguard example rule |
| Test hygiene | — | thelper, tparallel | thelper, tparallel |
| Suppressions | nolintlint (explanation + specific) | same | same |
| Strict extras | — | — | forbidigo, gochecknoglobals, revive (targeted subset) |
| Formatter | gofmt handled separately (`gofmt -l`) | gofmt (`simplify: true`) | gofmt (`simplify: true`) |
| Generated files | excluded (`generated: strict`) | excluded (`generated: strict`) | excluded (`generated: strict`) |
| Custom architecture rules | optional `archcheck` | optional `archcheck` | `archcheck.yaml` included; run `archcheck` |

All profiles set `issues.max-issues-per-linter: 0`,
`issues.max-same-issues: 0`, and `issues.uniq-by-line: false`. None enables the
blind `std-error-handling` preset: `errcheck` still checks `Close`, `Remove`,
`Sync`, `Flock`, etc., while program output (`fmt.Print*`, `fmt.Fprint*`) is
explicitly excluded.

## Which Profile Should I Use?

- **minimal** — small CLI tools, scripts, prototypes, or a legacy repository on
  day 1. Fastest to adopt, almost no noise beyond the standard set.
- **standard** — the recommended default for almost every Go service or
  library. Catches real bugs and architectural drift without ceremony.
- **strict** — after standard is clean and the team wants stronger guardrails:
  global state, missing `context`, `(nil, nil)` returns, wire-format tags,
  library printing/exit discipline, and a targeted revive set. Includes
  `profiles/strict/archcheck.yaml` for the `archcheck` architecture rules.

## Upgrade Path

1. **minimal → standard** — switch the `-c` config. Expect new findings from:
   `exhaustive`, `gochecksumtype`, `nilerr`, `contextcheck`, `bodyclose`,
   `sqlclosecheck`, `rowserrcheck`, `fatcontext`, `forcetypeassert`,
   `unconvert`, `depguard`, `thelper`, `tparallel`, checked `Close()` errors,
   and the `gofmt` formatter. Fix or annotate with
   `//nolint:<linter> // reason` (bare nolints are rejected).
2. **standard → strict** — switch the `-c` config and review the strict extras:
   `musttag`, `forbidigo`, `gochecknoglobals`, `noctx`, `nilnil`, `revive`.
   Copy `profiles/strict/archcheck.yaml` to your module root (or adapt
   `protected_packages`/`boundaries` to your layout) and run `archcheck`.
3. For brownfield adoption, enable a profile for changed code first
   (`golangci-lint run --new-from-rev=<base>`) and widen to the whole repo once
   the baseline is clean.

## Expected Overhead

All golangci-lint runs cache results; warm runs are much faster than cold runs.
Rough expectations on a typical laptop/CI runner:

- **minimal**: lowest overhead; roughly the existing `staticcheck`/`go vet`
  cost plus `errorlint` and `nolintlint`.
- **standard**: modestly higher than minimal; the extra analyzers
  (`exhaustive`, `gochecksumtype`, `contextcheck`, SQL/HTTP resource checks)
  add analysis work and are most noticeable on cold caches and large repos.
- **strict**: highest of the three; `revive`, `gochecknoglobals`, `musttag`,
  `forbidigo`, and `noctx` add pass work. Budget for it in a separate CI job if
  development feedback is latency-sensitive.

Measure on your own repository and hardware; exact times depend on module size,
cache state, and CPU count.

## Running and Verifying

```sh
# Verify all configs parse against golangci-lint 2.16.0
for p in minimal standard strict; do
  golangci-lint config verify -c "profiles/$p/.golangci.yml"
done

# Run a profile from a repository root
golangci-lint run -c /path/to/profiles/standard/.golangci.yml ./...
```

The `archcheck` analyzers ([ARCH001]–[ARCH004], plus the experimental
[ARCH005] `passthrough`, off by default) are a separate Go module and
tool, not golangci-lint linters. Build and run it standalone or through
`go vet -vettool`; see [`../archcheck/README.md`](../archcheck/README.md) and
`profiles/strict/archcheck.yaml`.
