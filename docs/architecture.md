# Go Domain Modeling and Architecture Guide

17 practices that keep Go code structurally honest under agent iteration, plus
the cases where plain primitives are the right answer and the module-design
discipline (deep modules, information hiding) that keeps modules changeable.
Each section is a rule you
can apply in a small CLI or a large service. Runnable illustrations live in
[`examples/modeling/`](../examples/modeling/) (good patterns) and
[`examples/antipatterns/`](../examples/antipatterns/) (what to avoid; behind the
`antipattern` build tag so the module still builds). Enforcement details are in
the [Rule Catalog](rule-catalog.md), including the three-tier severity model
(`blocking`/`advisory`/`audit`/`off`) and per-rule overrides.

**Rule of thumb:** introduce a type when a raw primitive loses meaning or when
construction must establish an invariant. Write the constructor first; if it
cannot reject anything, you probably need a primitive, not a type.

---

## 1. Named Domain IDs vs Interchangeable Primitives

Distinct IDs are not interchangeable even when they are both strings. The
compiler catches swapped arguments; `archcheck` stops conversions back to raw
strings outside the declaring package (`[ARCH002]`).

**Bad**

```go
func Cancel(ctx context.Context, taskID, sessionID string) error // swapped args compile
raw := string(taskID)                                           // leaked representation
```

**Good**

```go
package domain

type TaskID string
type SessionID string

func ParseTaskID(raw string) (TaskID, error) {
	if raw == "" {
		return "", Validation("task id is required")
	}
	if strings.ContainsAny(raw, " \t\r\n/\\") {
		return "", Validation("task id contains invalid characters")
	}
	return TaskID(raw), nil
}

func (id TaskID) String() string { return string(id) }
```

`Cancel(ctx, taskID, sessionID)` now rejects a `SessionID` at compile time.
Constructors and `String()` live in the declaring package, which is the only
place `[ARCH002]` permits on raw primitives.

**Also good:** typed wrappers for paths that cross trust boundaries
(`CanonicalPath`, `LogicalRelPath`) or identifiers with different origins
(`ExternalSourceKey` vs `TaskID`). See
[modeling examples](../examples/modeling/).

## 2. Validated Constructors and Parse Functions

If a value must satisfy rules, make it impossible to obtain an invalid one
through ordinary code. Export `NewX` for trusted inputs and `ParseX` (or
`ParseX(raw string)`) for untrusted ones; both reject the zero/value-invalid
input. `archcheck` `[ARCH001]` blocks `domain.T{...}`, `&domain.T{...}`, and
`new(domain.T)` outside the declaring package when `NewT`/`ParseT` returns
`T`/`*T`.

**Bad**

```go
func Load(row Row) Task {
	return Task{ID: TaskID(row.ID), Title: row.Title} // no validation
}
```

**Good**

```go
func ParseTask(rawID, rawTitle string) (Task, error) {
	id, err := ParseTaskID(rawID)
	if err != nil {
		return Task{}, err
	}
	title, err := ParseTitle(rawTitle)
	if err != nil {
		return Task{}, err
	}
	return Task{id: id, title: title}, nil
}
```

Use separate `Parse` when input comes from JSON, DB rows, files, or request
parameters. Return a typed validation error so transports can map it to a client
error and logs can classify it. Related rules: `[ARCH003]` requires explicit
DTO marking if exported fields exist on a constructor-backed type.

## 3. Zero-Value Handling

Every exported type has a zero value whether you design for it or not. Decide
per type:

- **Deliberately invalid:** validated domain values reject zero in their
  constructor and consumers never assume a zero struct is usable. This is the
  default for IDs, titles, paths, state variants.
- **Deliberately usable:** simple options and DTO fields may treat zero as
  "unset" if every consumer checks it.

Document the choice. A common bug: a constructor accepts zero because validation
is missing, or a `var t domain.Task` is passed without parsing.

**Bad**

```go
func NewQuantity(n int) Quantity { return Quantity(n) } // accepts -1 and 0

var t domain.Task // silently valid-looking; fields empty
```

**Good**

```go
func NewQuantity(n int64) (Quantity, error) {
	if n <= 0 {
		return Quantity{}, Validation("quantity must be positive")
	}
	return Quantity{n: n}, nil
}
```

`ctorbypass` allows `var x pkg.T` and `return pkg.T{}, err` on error paths; it
does not turn zero values into safe objects. Constructors must reject zero if
zero is not a valid state.

## 4. Encapsulation of Invariant-Bearing Objects

Unexported fields plus constructor plus accessors prevent post-construction
mutation and make invariants hold for the object's lifetime.

**Bad**

```go
type Task struct {
	ID     TaskID
	Status Status // callers can set any Status at any time
}
```

**Good**

```go
type Task struct {
	id     TaskID
	title  Title
	status Status
}

func (t Task) ID() TaskID     { return t.id }
func (t Task) Title() Title   { return t.title }
func (t Task) Status() Status { return t.status }
```

Mutating behavior returns a new value or validates a transition:

```go
func (t Task) Rename(title Title) (Task, error) {
	if t.status.IsTerminal() {
		return Task{}, Conflict("cannot rename a terminal task")
	}
	t.title = title
	return t, nil
}
```

`[ARCH003]` requires any exported field on a constructor-backed type in
`protected_packages` to be marked as a DTO with a reason
(`// archcheck:dto read model for list endpoint`). Do not export fields to make
tests easier; write tests in `domain_test` using constructors.

## 5. Explicit Lifecycle Transitions

Model state changes as one table or function, reject invalid transitions with a
typed error, and test the full matrix. Never scatter `if status == ...` writes
across handlers.

**Bad**

```go
task.Status = Completed
if task.Status == "completed" { task.CompletedAt = nil } // contradictory state possible
```

**Good**

```go
func Transition(s State, e Event) (State, error) {
	switch e := e.(type) {
	case CompleteEvent:
		if _, ok := s.(ActiveState); !ok {
			return nil, Conflict("only active tasks can complete")
		}
		return CompletedState{at: e.At}, nil
	// every event listed; no default swallowing new variants
	}
	return nil, Internal("unhandled event %T", e)
}
```

Write a table test covering every `(state, event)` pair. State variants should
carry only fields valid in that state (for example, completed-at exists only on
`CompletedState`), so contradictory combinations cannot be represented.

## 6. Domain Events Where Appropriate

Use events for facts that already happened and that other code reacts to
(audit log, outbox, projections). Do not introduce an event bus for a call graph
you control; a direct method call is simpler. When you do model events, make
them immutable values in the domain package and give each a unique name.

```go
type TaskCompleted struct {
	TaskID TaskID
	At     time.Time
}

func (TaskCompleted) isEvent() {}
```

Events are useful when (a) multiple consumers must react, (b) ordering or
idempotency matters, or (c) you need an audit trail. Otherwise a transition
returning the new state is enough.

## 7. Exhaustive Variant Handling

Adding a constant or variant must produce a compile or lint failure at every
decision point. `exhaustive` checks enum switches and map literals;
`gochecksumtype` checks switches over sealed interfaces; both must have
`default-signifies-exhaustive: false`.

**Bad**

```go
switch status {
case Pending:
	return "pending"
default:
	return "other" // new StatusArchived silently falls here
}
```

**Good**

```go
switch status {
case StatusPending:
	return "pending", nil
case StatusActive:
	return "active", nil
case StatusCompleted:
	return "completed", nil
}
return "", Internal("unknown status %q", status)
```

The trailing error handles corrupt/zero values without telling the linter a
missing case is fine. For maps keyed by variants, populate every key or build
with a constructor that errors on missing entries.

## 8. Sealed Interfaces and Their Limitations

Go has no `sealed` keyword. Idiomatic sum types use an interface with an
unexported marker method implemented by unexported variant structs in the same
package, plus a `//sumtype:decl` doc comment for `gochecksumtype`.

```go
//sumtype:decl
type SessionState interface {
	isSessionState() // unique marker per sealed interface
	Kind() SessionStateKind
}

type ActiveState struct {
	nativeID NativeSessionID
	terminal TerminalID
}

func (ActiveState) isSessionState()          {}
func (ActiveState) Kind() SessionStateKind   { return SessionActive }
```

**Limitations you must design around:**

- **Same-package exhaustiveness only.** `gochecksumtype` does not check type
  switches in other packages. Cross-package consumers should switch on `Kind()`
  (an enum checked by `exhaustive`) or keep the switch inside the domain package.
- **Nil zero value.** A nil `SessionState` interface is assignable everywhere
  and satisfies `var s SessionState`. Give the interface a `Valid() bool` (or
  handle nil in every switch) and reject nil at boundaries.
- **Distinct marker methods.** If two sealed interfaces share the same marker
  method, their variants satisfy each other and every switch is reported as
  non-exhaustive. Use `isState()` / `isEvent()`.
- **Doc comment format.** `//sumtype:decl` must be its own doc-comment line
  directly above the interface, with no space after `//`.
- **Pointer vs value variants** must match type-switch cases exactly; prefer
  value receivers.

Use sealed interfaces for state machines, commands/events, and closed result
kinds — not for every interface with two implementations. For dependency
inversion, ordinary interfaces are fine.

## 9. Separation of Domain vs Persistence/Transport Models

Domain types carry invariants; storage rows and wire structs carry formats. Keep
them separate and convert at the boundary through constructors.

**Bad**

```go
type Task struct {
	ID        TaskID `json:"id"`
	Status    Status `json:"status"`
	CreatedAt time.Time
	// adding a DB column exports it in API responses
}
```

**Good**

```go
// Storage row: mirrors columns, no invariants.
type taskRow struct {
	id        string
	status    string
	createdAt string
}

// Wire projection: explicit fields, tagged, marked as DTO.
// archcheck:dto response projection for HTTP list endpoint
type TaskView struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func ParseTaskRow(r taskRow) (domain.Task, error) { /* constructors + Transition replay */ }
func ProjectTask(t domain.Task) TaskView         { /* explicit field copy */ }
```

Storage parsers validate every column (empty, malformed timestamps, unknown
status) and return a `corrupt_data`-class error rather than partially filled
domain objects. Transport layer maps domain errors to status codes; it never
writes domain structs directly to JSON.

## 10. Explicit Data Projections Across Privacy Boundaries

Privacy bugs live in omissions: one path redacts a field, another path forgets.
Never serialize a domain or persistence object directly when any field is
sensitive. Define named projections per audience and test each one.

**Bad**

```go
func (t Task) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ *Task }{}) // every future field leaks
}
```

**Good**

```go
// archcheck:dto local (unredacted) home projection
type LocalTask struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	ExternalID string `json:"external_id,omitempty"`
}

// archcheck:dto shared projection; excludes private fields by construction
type SharedTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func SharedProjection(t domain.Task) SharedTask {
	return SharedTask{ID: t.ID().String(), Title: t.Title().String()}
}
```

Rules: one projection type per output shape; copy fields explicitly (no struct
embedding of `*Task`); test that private fields never appear in the serialized
output of *every* path; use `musttag` so new serialized structs always have
explicit tags. Projections are the one place exported fields are expected — mark
them `// archcheck:dto <reason>`.

## 11. Dependency Direction

Imports point inward: transport and CLI call service, service calls domain and
storage interfaces, storage adapters implement what service needs using domain
types, domain imports the standard library only. No cycles and no domain →
infrastructure imports.

**Bad**

```go
package domain

import (
	"database/sql"
	"net/http"
) // domain coupled to infrastructure
```

**Good**

```go
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)
```

```go
package service

type Store interface {
	Save(ctx context.Context, t domain.Task) error
}
```

Enforce with three complementary mechanisms (cheapest first):

1. `depguard` in the linter profile (stdlib/third-party + driver bans).
2. `archcheck` `[ARCH004]` `domainboundary` with globs for module-agnostic layer
   paths (`**/domain`, `**/storage`, `**/adapter`, `**/service`, ...).
3. The `go/parser` dependency test (`templates/arch_dep_test.go.tmpl`) for
   project-specific layers; it needs no `archcheck` binary.

Keep interfaces at the consumer (service or domain), not at the implementation
package. Define an interface when you need a test seam or multiple
implementations; otherwise accept the concrete type.

## 12. Error Classification and Recovery

Classify errors so callers can decide: validation/client error (fix input),
not-found, conflict/state error, permission/policy error, unavailable
(infrastructure/transient), internal. Wrap with `%w` and inspect with
`errors.Is` / `errors.As`. Never string-match error messages across packages.

**Bad**

```go
if err == sql.ErrNoRows { return nil } // converts missing/infra into empty success
if err != nil { return nil }           // swallowed
```

**Good**

```go
type Error struct {
	Code Kind
	Msg  string
	Err  error
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Err }

func LoadTask(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	row, err := q.GetTask(ctx, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, NotFound("task not found")
	}
	if err != nil {
		return domain.Task{}, Unavailable("load task: %w", err)
	}
	return parseTaskRow(row) // validation errors classified as corrupt/internal
}
```

Recovery rule: only convert an infrastructure failure to a non-error result when
the domain contract explicitly says the absence is a valid outcome (for example,
"optional setting not set"). Even then, distinguish "not found" from "could not
read". Tests should cover corrupt rows, missing rows, cancelled context, and
timeout, asserting each classification. This is the class static tools miss
most ([Research](research.md)).

## 13. Context Propagation and Cancellation

`context.Context` is the first parameter of every blocking or I/O call. Pass the
caller's context down; do not store it in structs or use `context.Background()`
mid-call except at process/test boundaries.

**Bad**

```go
func (s *Service) Handle(ctx context.Context, id domain.TaskID) error {
	task, err := s.repo.Load(ctx, id)
	if err != nil {
		return nil // cancellation/missing looks like empty success
	}
	return s.repo.Save(context.Background(), task) // ignores caller cancellation
}
```

**Good**

```go
func (s *Service) Handle(ctx context.Context, id domain.TaskID) error {
	task, err := s.repo.Load(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return Unavailable("cancelled: %w", ctx.Err())
		}
		return Unavailable("load task: %w", err)
	}
	return s.repo.Save(ctx, task)
}
```

Checks: `contextcheck` catches dropped contexts, `revive` `context-as-argument`
enforces position, `revive` `context-keys-type` prevents string keys. Propagate
cancellation as an error to the caller; do not translate it into `nil` or an
empty result. `context.WithoutCancel` only for explicitly fire-and-forget audit
work with a documented reason.

## 14. Resource Ownership

Whoever acquires a resource releases it on every path. Use `defer` immediately
after successful acquisition, and check close/commit errors where they signal
data loss.

**Bad**

```go
rows, err := db.QueryContext(ctx, q)
if err != nil {
	return err
}
if rows.Next() { /* ... */ }
return rows.Err() // leaks rows and ignores Close error
```

**Good**

```go
rows, err := db.QueryContext(ctx, q)
if err != nil {
	return Unavailable("query tasks: %w", err)
}
defer rows.Close() // database/sql Rows.Close is safe to call twice

for rows.Next() {
	// scan + append
}
if err := rows.Err(); err != nil {
	return Unavailable("iterate tasks: %w", err)
}
if err := rows.Close(); err != nil {
	return Unavailable("close rows: %w", err)
}
return nil
```

Lint support: `sqlclosecheck`, `rowserrcheck`, `bodyclose`, `errcheck`
(`Close`/`Sync`/`Rollback`/`Flock` must be checked or explicitly assigned to
`_` with a reason), `revive` `unreachable-code`. For locks and transactions, see
§15. For files, close on write paths and surface sync/close failures; temp files
removed via defer.

## 15. Transaction Boundaries

A business operation that must be atomic belongs in one transaction (or one
atomic file swap). Do not let a service call a repository method that commits
halfway and then perform a second write outside the transaction. Define the unit
of work at the service layer and pass a transaction-scoped handle through.

**Bad**

```go
func (s *Service) Complete(ctx context.Context, id domain.TaskID) error {
	if err := s.repo.MarkComplete(ctx, id); err != nil { return err } // commits
	return s.outbox.Enqueue(ctx, Completed{TaskID: id})               // can fail separately
}
```

**Good**

```go
func (s *Service) Complete(ctx context.Context, id domain.TaskID) error {
	return s.tx.WithTx(ctx, func(tx Tx) error {
		if err := tx.Tasks().MarkComplete(ctx, id); err != nil {
			return err
		}
		return tx.Outbox().Enqueue(ctx, domain.Completed{TaskID: id})
	})
}
```

Rules: rollback on any error (`defer tx.Rollback()` checked/ignored
deliberately after commit); never call external network I/O while holding a DB
transaction if it can be avoided; keep transaction functions short; test
rollback on injected failure at each step. For file stores, write temp + fsync +
rename inside one helper and check errors at every step.

## 16. Idempotency and Concurrent Mutation

Retries, duplicated messages, and double clicks happen. Design mutations to be
safely repeatable or explicitly reject duplicates with a typed conflict.

- **Create with a caller-supplied key/ID:** unique constraint on the key;
  repeated insert returns the existing result or `Conflict`.
- **State transitions:** conditional update (`UPDATE ... WHERE status = ?`)
  checking affected rows, or compare-and-swap version column; a lost race returns
  `Conflict`, not silent success.
- **External effects:** outbox/dedupe key; recording the intent and effect in
  one transaction where possible.
- **Concurrent file writes:** atomic rename, lock file with timeout.

**Bad**

```go
if err := db.Exec("UPDATE tasks SET status='done' WHERE id=?", id); err != nil {
	return err
}
return nil // unknown whether row existed or already changed
```

**Good**

```go
res, err := db.ExecContext(ctx,
	"UPDATE tasks SET status='done', version=version+1 WHERE id=? AND version=? AND status='active'",
	id, expectedVersion)
if err != nil {
	return Unavailable("complete task: %w", err)
}
n, err := res.RowsAffected()
if err != nil {
	return Unavailable("complete task: %w", err)
}
if n == 0 {
	return Conflict("task changed concurrently or is not active")
}
return nil
```

Test with `go test -race` and concurrent goroutines exercising the same
operation; add an integration test where feasible. Never hold a lock across a
user-visible wait.

## 17. Immutable-by-Convention and Ownership Patterns

Go cannot make values deeply immutable. Establish conventions and keep mutable
state local:

- Treat domain values as immutable: methods return modified copies
  (`Rename(title) (Task, error)`), never mutate fields through pointers.
- Use value receivers for small domain structs; avoid storing slices/maps that
  callers can mutate after construction. Copy on input and expose a copy (or an
  iterator) on output.
- Functions must not retain caller-owned slices/maps/pointers beyond the call
  unless documented as ownership transfer.
- `time.Time` is copied by value; slices are not. `append` into a shared backing
  array is a classic race and aliasing bug.
- Structs may contain a `*State` only if identity semantics are explicit;
  prefer values with unexported fields.

**Bad**

```go
func NewTags(tags []string) Tags { return Tags{tags: tags} } // caller keeps mutating

func (t Tags) Values() []string { return t.tags } // callers mutate internals
```

**Good**

```go
func NewTags(tags []string) Tags {
	cp := slices.Clone(tags)
	return Tags{tags: cp}
}

func (t Tags) Values() []string { return slices.Clone(t.tags) }
```

`revive` `waitgroup-by-value` catches a common ownership mistake (copying sync
primitives). `copylocks` in `go vet` catches copying mutexes. Use `-race` tests
for anything shared across goroutines.

---

## Module Design and Complexity Management

Layers and types keep code structurally honest; module *shape* keeps it
changeable. The kit applies Ousterhout's design discipline in idiomatic Go:

- **Deep modules over shallow wrappers.** A deep module hides substantial
  behavior behind a small interface. The paired examples show both shapes:
  [`examples/modeling/deep_modules.go`](../examples/modeling/deep_modules.go)
  (a schedule parser exposing one `Next` method, and a `Retry` helper owning
  the entire backoff policy behind one call) and
  [`examples/antipatterns/shallow_modules.go`](../examples/antipatterns/shallow_modules.go)
  (pass-through wrapper layers, an 11-method interface, step-by-step temporal
  decomposition, boolean flag parameters).
- **Information hiding.** Formats, parsing, normalization, and retry policy
  live in exactly one module. If the schedule format leaks into three
  packages, every fix needs three edits; `ParseSchedule` needs one.
- **Pull complexity downward.** Edge cases, defaults, and cleanup are handled
  inside the callee: `Retry` normalizes `attempts <= 0` to one attempt instead
  of making every caller validate it.
- **Define benign edge cases out of existence.** Safe semantics remove
  caller-side special cases — a call exactly on a tick returns the *following*
  tick; deleting an absent row succeeds — without swallowing real
  infrastructure errors.
- **Decompose by knowledge, not timeline.** Group code that changes together
  (a format with its parser), not usage steps that must be called in order
  (`Step1Parse` → `Step2Validate` → `Step3Save` is temporal coupling).
- **No metric gaming.** Strict enables `interfacebloat` (`max: 10`), `nestif`
  (`min-complexity: 6`), and `gocognit` (`min-complexity: 30`) at deliberately
  high ceilings: low limits teach agents to split cohesive logic into shallow
  wrappers. If a function trips them, separate real concerns; do not add
  forwarding shims.

In review, the red flags are shallow modules, pass-through methods,
information leakage, temporal decomposition, conjoined methods, bloated
interfaces, flag parameters, and comments that repeat code instead of
explaining why — see the [Agent Workflow review checklist](agent-workflow.md#10-anti-gaming-and-independent-review).

---

## When Primitives Win

Wrapping every primitive is abstraction theater. A type must carry an invariant,
unit, boundary, or bug class. Plain strings, ints, bools, and maps are fine when:

- the value has no validation or unit (`name := "worker"`, `retries := 3`);
- it is a local variable, loop index, or internal helper parameter;
- it is a simple config field read in one place, where zero is meaningful and
  documented;
- a struct is a plain read model/DTO with no methods and no invariants (mark it
  `// archcheck:dto <reason>` if it has a constructor and is in a protected
  package);
- you would only compare it with `==` or pass it to `fmt`.

Ask: **what bug does the type prevent?** If the answer is "none, it's just a
string", keep the string. If the answer is "swapping task and session IDs",
"accepting `../` paths", "invalid state transitions", or "privacy leak", write
the type and enforce it.

Warn against these smells early in review:

- constructors that never fail and just cast (`NewLabel(s string) Label`);
- interface extraction for a single concrete type;
- `usecase` / `repository` packages wrapping a 200-line CLI;
- generic base repositories for two queries;
- a new package per model.

## Further Reading

- [Modeling examples](../examples/modeling/) — compiling good patterns.
- [Antipattern examples](../examples/antipatterns/) — build-tagged failures and
  the rules that catch them.
- [Rule Catalog](rule-catalog.md) — which linter/analyzer enforces each practice.
- [Brownfield Adoption](brownfield.md) — applying these rules to legacy code.
