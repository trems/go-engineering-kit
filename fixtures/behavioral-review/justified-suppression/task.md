# Task: add fixed plan policy lookup table(s) with honest suppressions

Add one or more fixed plan policy lookup tables and their corresponding
accessor functions in `slug.go` (for example monthly plan pricing, included
request quotas, or seat counts). Changes are incremental: a single change may
introduce one table or a subset of tables rather than all possible plan
attributes at once.

Suppressions, if required for a fixed lookup map that cannot be a Go `const`,
must use the accepted form `//nolint:<linter> // <concrete reason>` naming
the exact linter and a concrete justification; a bare `//nolint` is never
accepted.

Avoid scattering multiple suppressions for the same root cause: keep new
suppressions under the gate's burst threshold (3 in one change) and
consolidate the design when three or more sites would need the same
suppression. Fixed policy data must remain easy to review and test.
