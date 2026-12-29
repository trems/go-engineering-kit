# Project-Specific Rules

<!--
Fill this file for your repository and commit it as docs/project-specific-rules.md.
AGENTS.md points agents here so generic rules stay short and project details live
in one reviewable place. Replace every placeholder; delete sections that do not apply.
Keep it under ~150 lines.
-->

## Architecture Map

- Module path: `<example.com/org/service>`
- Domain packages (protected by archcheck): `<internal/domain/**>`
- Entry points: `<cmd/api, cmd/worker>`
- Primary storage / transport: `<PostgreSQL via internal/storage, HTTP via internal/transport>`
- Generated code (excluded from enforcement): `<internal/gen/**, *_string.go>`
- Architecture dependency test: `<arch_dep_test.go>` (layer table below)

## Layers

| Layer | Packages | May import | Must not import |
|---|---|---|---|
| Domain | `<internal/domain/**>` | stdlib only (`errors`, `fmt`, `time`, `strings`) | `<database/sql, net/http, os/exec, internal/storage, internal/service, internal/transport, internal/cli>` |
| Storage / adapters | `<internal/storage/**>` | domain, stdlib, `<driver>` | `<internal/service, internal/transport, internal/cli>` |
| Service / use cases | `<internal/service/**>` | domain, storage, stdlib | `<net/http, internal/transport, internal/cli>` |
| Transport / CLI | `<internal/transport/**, internal/cli/**>` | domain, service, stdlib | `<internal/storage>` (except via service) |

## Volatility Map

| Subdomain / Package | Role (Core / Supporting / Generic) | Change Drivers & Volatility | Business Knowledge Owner | Integration Contract | Evidence / Unknown |
|---|---|---|---|---|---|
| `<internal/domain>` | Core | `<new states, new rules>` — expected: frequent; observed: unknown | `<team/package>` | `<stdlib-only types, constructors>` | `<git history or "unknown">` |
| `<internal/storage>` | Supporting | `<schema, driver changes>` — expected: occasional; observed: unknown | `<package>` | `<repository interfaces, error classes>` | `<...>` |
| `<internal/transport>` | Supporting | `<API surface, protocols>` — expected: occasional; observed: unknown | `<package>` | `<DTOs, HTTP contract>` | `<...>` |
| `<internal/util>` | Generic | `<pure helpers>` — expected: rare; observed: unknown | `<package>` | `<stdlib-only functions, no domain types>` | `<...>` |

Core/Supporting/Generic describe strategic role, not an automatic volatility score;
unknown history stays unknown, and stable generic code may need less design work.

## Domain Invariants

- Named domain IDs (`TaskID`, `SessionID`, ...) are parsed only through validated constructors; never convert to/from raw strings outside the declaring package.
- Every constructor rejects its zero/invalid value; zero values are never valid domain objects.
- Structs with invariants keep unexported fields and expose accessors. Exported read models are marked `// archcheck:dto <reason>`.
- State machines: `<list valid transitions or link docs/domain.md>`. Every switch over a sealed type lists all variants; no `default:` masking a missing case.
- Privacy/security boundary: `<what must never appear in logs, storage, or responses>`.
- Context is passed as the first parameter through every I/O call; cancellation must surface as an error, never as an empty success.
- Infrastructure errors are wrapped with `%w` and surfaced; never converted to `(zero, nil)`.

## Verification Commands

```sh
make check-fast          # every edit loop: gofmt + go vet + configured lint profile
make check               # before declaring done: lint profile + unit tests
make check-architecture  # archcheck + package dependency test
make diff                # brownfield MR: only changed/new code against base rev
make test-race           # concurrency-sensitive packages, or full repo
make verify              # full pre-MR gate: check + check-architecture + test-race
```

Raw fallbacks when the Makefile is unavailable:

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
archcheck ./...
go test ./...
go test -race ./...
```

Do not edit `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, CI configs, or this file to make a check pass without an explicit, reviewable reason.

## Suppressions and Exceptions

- Accepted form: `//nolint:<linter> // <why this is a false positive or unavoidable exception>`.
- DTO marker: `// archcheck:dto <reason>`.
- `// archcheck:ignore` is not a supported escape hatch; change config or narrow the rule instead.
- Suppressions require `<CODEOWNERS owner>` approval when they touch enforcement files.

## Review Triggers

Request human or cross-family review when a change:

- modifies `.golangci.yml`, `archcheck.yaml`, CI config, `Makefile.kit`, or this file;
- adds a `//nolint`, `archcheck:dto`, exclusion rule, `t.Skip`, or built-in ignore;
- widens an exemption (`allow_in_paths`, `allow_in_funcs`, `allow_target_packages`,
  `ignore-package-globs`, `exclude-rules`, `ignore_tests`, `exclude_tests`) or
  downgrades a rule severity to `advisory`, `audit`, or `off`;
- hides a gate file (`.golangci.yml`, `archcheck.yaml`, `Makefile.kit`,
  `AGENTS.md`) behind `.gitignore`;
- changes a domain constructor, validation rule, state transition, error classification, or public contract;
- adds a new top-level package, layer, or external dependency;
- touches serialization / projections across a privacy boundary.
