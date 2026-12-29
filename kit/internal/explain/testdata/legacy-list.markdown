# archcheck Rules

| ID | Name | Default Severity | Summary |
|---|---|---|---|
| `ARCH001` | `ctorbypass` | `blocking` | Reject composite literals (pkg.T{...}, &pkg.T{...}) and new(pkg.T) outside the declaring package when pkg exports a New<T>/Parse<T> constructor. |
| `ARCH002` | `crossconv` | `blocking` | Reject direct conversions between a protected named basic type and raw basic types, untyped constants, or other named basic types outside the declaring package. |
| `ARCH003` | `domainfields` | `blocking` | Reject exported struct fields on constructor-backed structs in protected packages unless marked with // archcheck:dto <reason>. |
| `ARCH004` | `domainboundary` | `blocking` | Enforce config-driven package import boundaries declared under boundaries, plus the opt-in package_layout allowlist requiring every package to belong to a declared layer, in archcheck.yaml. |
| `ARCH005` | `passthrough` | `audit` (experimental, off by default) | Experimental (disabled by default; defaults to audit when enabled): flag single-statement functions/methods that forward all parameters verbatim to one non-builtin call. |
