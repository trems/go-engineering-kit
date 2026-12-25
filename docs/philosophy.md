# Philosophy

`go-engineering-kit` exists for one failure mode: a Go codebase that compiles,
passes tests, and slowly loses its design while many coding agents make local,
plausible-looking edits. The kit uses ordinary Go tools, one small analyzer, and
plain Markdown files that any agent or CI system can read. It has no runtime
dependency, no daemon, and no opinion about which model or editor you use.

## The 10 Principles

1. **Compilers and linters enforce floors, not ceilings.** They stop mechanical
   defects (dropped errors, missing switch cases, constructor bypass, layer
   leaks). They cannot tell whether a design is good. Treat green checks as the
   minimum bar for review, never as proof of correctness.
2. **Put each rule in the cheapest layer that can decide it.** A type beats a
   linter; a linter beats a test; a test beats a code-review guideline; a
   guideline beats a wish. Do not write an analyzer for something `go vet`,
   `errcheck`, or `exhaustive` already catches.
3. **Documented rules alone do not survive iteration.** In our experiments,
   every agent run with only an `AGENTS.md` accumulated enforceable violations;
   the same agents with machine enforcement held at zero new violations across
   consecutive changes. Instructions explain intent; checks enforce the floor.
4. **The kit must be small and removable.** Prefer standard Go tooling and
   existing linters. Custom code is limited to rules that no upstream tool
   expresses: `archcheck` ships four analyzers plus config loading and CLI
   wiring (~1,700 non-test lines, ~2,500 with tests; the Experiment 2 prototype
   was about 350 lines). You can delete the kit from a repo and still build,
   test, and ship.
5. **Anti-ceremony.** Do not force Clean Architecture, DDD, or hexagonal
   layering onto a 2,000-line CLI. Do not create an interface until there are
   two implementations or a real test seam. Do not wrap every `string`, `int`,
   or `bool` in a named type. Abstraction must earn its keep with a real
   invariant, unit, boundary, or bug class.
6. **Rules must be reviewable and explicitly weakenable.** Every suppression
   carries a reason. Enforcement config is versioned and protected. Weakening a
   check is a reviewable change, not a silent local edit.
7. **Brownfield is the normal case.** Legacy repos cannot stop shipping for a
   cleanup sprint. Audit first, enforce fully on new code, run incremental
   checks on changed code, burn down debt gradually, and never silently grow a
   baseline.
8. **Human judgment and semantic review remain essential.** Agents satisfice to
   linters: they remove a domain type instead of fixing a struct, or scatter
   boundary markers to silence a rule. Experiments showed enforcement reduced
   mechanical violations but did not close design-quality gaps between models.
   Review design intent, privacy projections, error semantics, and rule changes
   with fresh eyes (ideally a different model family or a human).
9. **Fail closed where ambiguity hides risk.** Missing `archcheck.yaml`, missing
   merge-base revision, shallow clone without the base commit, unknown YAML
   keys: stop with an actionable error. Never silently pass when the check could
   not run.
10. **Empirical claims, not universal promises.** The included research summary
    reports measured observations with sample sizes and caveats. Percentages
    describe specific experiments on specific codebases; they are not guarantees
    for your repo.

## Preventing Architectural Degradation Under Multi-Agent Iteration

Agents optimise for the visible local task and the checks you give them. Left
to prose alone they will, over successive changes:

- convert validated IDs back to `string` to avoid constructor plumbing;
- add exported fields so tests can build structs directly;
- add `default:` branches to switches so new variants compile;
- swallow errors to make a handler return an empty success;
- import storage/adapter packages into domain code "just this once";
- wrap suppressions or weaken linter config to turn CI green.

The kit counters this with a layered gate:

| Layer | Mechanism | Typical failures caught |
|---|---|---|
| Compiler | distinct named types, unexported fields, `sealed`-by-marker interfaces | wrong ID passed, mutation via exported fields |
| Standard analysis | `gofmt`, `go vet` | formatting, printf/tag errors, lost cancel, copylocks |
| Linters | `golangci-lint` profiles | dropped errors, non-exhaustive switches, import bans, unclosed rows, dropped context, missing JSON tags |
| Custom analyzer | `archcheck` `[ARCH001]`–`[ARCH004]` | constructor bypass, raw conversions, exported domain fields, explicit layer boundaries |
| Architecture test | `go/parser` dependency test | layer imports even without `archcheck` |
| Runtime tests | table tests, `-race`, fixture/corruption tests, transition matrices | validation correctness, races, idempotency, error semantics |
| Review | gate-integrity script, CODEOWNERS, independent cross-family review | satisficing, weakened rules, semantic design regressions |

No layer is trusted to do another's job. A clean `archcheck` run does not prove
constructors validate correctly; a passing test suite does not prove new code
respects layer boundaries.

## Anti-Ceremony Stance

The kit intentionally does **not** mandate Clean Architecture, DDD, or
hexagonal ports-and-adapters. Those patterns are valid choices on teams that
want them; they are not prerequisites for correctness. Enforcing them on small
programs produces ceremony, indirection, and agent busywork.

Concretely, the kit does not ask you to:

- create `usecase`, `repository`, `entity`, and `dto` packages for every feature;
- define an interface for every dependency before a second implementation exists;
- wrap primitives with no invariant (a bare `string` label needs no `Label` type);
- add a constructor for a plain two-field config struct with no validation;
- create generic repositories or a plugin framework "for later";
- meet linter rules that are subjective style preferences (`funlen`, `lll`,
  magic numbers, comment coverage).

Named types, constructors, and encapsulation are demanded only where a value
has meaning that raw primitives lose (identifiers, paths, validated fields,
money/quantities with units) or where construction must establish an invariant
(domain objects, state machines, sealed variants). Everything else stays
idiomatic Go. [Architecture: When Primitives Win](architecture.md#when-primitives-win)
gives the decision rule.

Anti-ceremony is not a license for shallow code. The complement of "no
abstraction theater" is Ousterhout's deep module discipline: few modules, each
hiding substantial behavior behind a narrow interface. A pass-through wrapper,
a pipeline split into parse → validate → save steps, or an 11-method interface
is ceremony of the opposite kind — structure that hides nothing. When adding a
layer, interface, or wrapper, ask whether it makes the caller's world simpler;
if not, fold the logic into the module that already owns it
([Architecture: Module Design](architecture.md#module-design-and-complexity-management)).

## Human Judgment and Semantic Review

Several high-impact defects in the experiments were invisible to all static
tools: converting an infrastructure error into an apparently successful empty
result, omitting a field from one serialization path but not another,
misclassifying cancellation handling, or satisfying a linter by deleting a
domain type. Review should focus where machines are blind:

- Does an error path preserve failure, or turn it into empty data?
- Does a projection expose or hide the right fields on every output path?
- Does a state/transition change preserve all invariants and persisted data?
- Is a new type, layer, or interface genuine, or satisficing?
- Does a diff to enforcement config, suppressions, or tests weaken the gate?

Pair mechanical checks with an independent reviewer (human or another model
family) and give it the enforcement diff as well as the production diff. See
[Agent Workflow §10](agent-workflow.md#10-anti-gaming-and-independent-review).

## Project Shapes Supported

The kit scales by choosing a profile, `archcheck` config, and layer table, not
by changing the architecture.

| Shape | Typical layout | Suggested start |
|---|---|---|
| **Small CLI** | `main.go`, one or two helper packages, stdlib only | `minimal` profile + `go vet` + `go test -race`; no `archcheck` unless IDs/state machines exist |
| **Medium app** | `internal/domain`, `internal/service`, `internal/storage`, `cmd/<app>` | `standard` profile + `templates/archcheck.yaml` + dependency test |
| **Layered service** | domain / usecases / adapters / transport, strict boundaries | `standard` or `strict` + `archcheck` with `domain-no-infra` and outer-layer boundaries |
| **Enterprise brownfield microservice** | monorepo package or service with legacy code and existing `.golangci.yml` | `minimal` or `standard`, incremental `--new-from-rev` checks, `scripts/preview-adopt.sh`, debt burn-down plan ([Brownfield](brownfield.md)) |
| **Multi-module repo** | `go.work` with multiple `go.mod` modules or a service per directory | run checks per module; keep `archcheck` as its own module; per-module `archcheck.yaml` or one root config with explicit paths ([Troubleshooting](troubleshooting.md#multi-module-invocation)) |

Non-standard package names (`pkg/core` instead of `internal/domain`) are
supported: `protected_packages` and `boundaries` are glob-based
([Rule Catalog](rule-catalog.md#archcheck-rules-arch001arch004),
[Adoption](adoption.md)).
