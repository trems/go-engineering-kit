# Agent Instructions

This repository is a Go service maintained by humans and multiple coding agents.
Your job is to make the smallest correct change that satisfies the request and
keeps the checks green. Do not weaken checks, widen suppressions, or rewrite
unrelated code to make them pass.

Project rules live in `docs/project-specific-rules.md`. Read it first: it holds
the layer table, domain invariants, verification commands, and review triggers.
This file holds the rules that apply everywhere.

## Before You Edit

- Read the target package, its callers, its tests, and `docs/project-specific-rules.md`.
- List every place the change must reach: callers, tests, fixtures, config, exports.
- If the request is ambiguous or changes a public contract, state the assumed
  behavior in one line, or ask before editing.
- Prefer existing helpers, patterns, and standard library over new abstractions.
- Do not add a dependency for a few lines of code.

## Correctness Rules

- Errors are returned, wrapped with `%w`, and handled. Never drop an error,
  discard a `Close`/`Rows.Err` result, or turn an infrastructure failure into a
  successful empty result.
- Do not compare errors with `==` across wrapping boundaries; use `errors.Is`/`errors.As`.
- `context.Context` is the first parameter of every I/O or blocking call. Pass it
  through; surface cancellation/deadline as an error, never as empty success.
- Close every resource you open (`rows.Close`, `rows.Err`, files, locks, bodies)
  on every path. Prefer `defer` immediately after acquisition.
- Use `go test -race` for shared state, concurrency, or lifecycle changes.
- Validate untrusted input at boundaries (HTTP, CLI, files, DB rows, env). Parse
  into domain types through their constructors; do not cast raw values into domain types.
- Never expose private/sensitive fields in logs, serialization, or responses.
  Project explicitly to DTOs; do not serialize domain structs directly.
- Keep zero values safe or deliberately invalid: constructors must reject their
  zero value, and code must not assume an uninitialized struct is valid.
- Preserve idempotency and transaction boundaries. If retries are possible, make
  writes safe to repeat; do not split atomic updates across transactions.

## Domain and Architecture Rules

- Named domain IDs and paths are not interchangeable with `string`/primitives.
  Convert only inside the declaring domain package via constructors and `String()`.
- Invariant-bearing structs keep unexported fields and validated constructors.
  Do not construct them with composite literals or `new(T)` outside their package.
- Export a read model only with `// archcheck:dto <reason>` and clear intent.
- Sealed variants: every type switch lists every variant explicitly; no `default:`
  hiding a new case. Check the trailing defensive error path.
- Keep imports inside the layer table from `docs/project-specific-rules.md`:
  domain imports stdlib only, inner layers never import outer layers.
- New package or layer: update the layer table and the dependency test in the same change.
- Do not wrap every primitive in a type. Only introduce a type when it carries a
  real invariant, unit, or boundary.

## Design and Module Quality

- **Deep modules over shallow wrappers.** A module hides real work behind a
  small interface: no pass-through layers, no 3-line splits for length, no
  forwarding methods that make zero decisions.
- **Information hiding.** Formats, parsing, retries, SQL, and git plumbing
  each live in exactly one module. Two modules that know the same secret are
  a bug: fix the ownership, not the symptom.
- **Pull complexity downward.** Edge cases, defaults, normalization, and
  cleanup are handled inside the callee so callers stay simple; never push a
  special case or a `bool` mode flag up to every caller.
- **Decompose by knowledge, not timeline.** Group code around invariants and
  decisions that change together, not around usage steps (a parse → validate
  → save split is temporal coupling that breaks when steps interleave).
- **Narrow consumer-side interfaces.** Define 1–3 method interfaces where they
  are consumed, not wide producer interfaces; no interface for a single
  concrete type.
- **Define benign edge cases out of existence.** Give deletes idempotent
  semantics and treat an empty slice as empty — but never swallow a real
  infrastructure error to get there.
- **No metric gaming.** Do not split cohesive logic into shallow wrappers or
  add flag parameters to appease a complexity metric; if a function is truly
  too complex, separate its concerns, otherwise leave it whole.

## Workflow and Verification

Run fast checks during every edit loop, and the full gate before declaring done:

```sh
make check-fast          # every iteration: gofmt + go vet + configured lint profile
make check               # before done: configured lint profile + unit tests
make check-architecture  # archcheck + package dependency test
make diff                # brownfield/MR: only changed code against KIT_BASE
make test-race           # concurrency-sensitive packages, or full repo
make verify              # full pre-MR gate
```

These targets call the `gek` CLI; used directly: `gek check --fast`, `gek check`, `gek verify`, `gek diff --base origin/main`,
`gek doctor`, `gek audit --report-only`, `gek template --list`, `gek template arch_dep_test.go.tmpl` (embedded templates).

If a command is missing, use the raw fallbacks in `docs/project-specific-rules.md`.
Run checks yourself and paste the exact result in your final message. Never claim
a test passed without running it. If a check fails, fix the cause; do not disable it.

## Suppressions and Scope

- Accepted suppression form: `//nolint:<linter> // <reason>`. Explain *why* it is
  a false positive or unavoidable exception; never add a bare `//nolint`.
- `// archcheck:dto` requires a reason. Do not add exclusions, `t.Skip`, or new
  ignores to hide a real finding.
- Do not edit `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, CI configs, or
  `docs/project-specific-rules.md` unless the task explicitly asks for it.
  Call out such changes in your final message for review.
- Do not modify generated files by hand; fix the generator and regenerate.
- Keep diffs focused. Report what changed, what you verified, and any unverified risk.
