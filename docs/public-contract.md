# Public Contract Inventory (v1.0 freeze)

This document is the single inventory of the **live public contract** of
`go-engineering-kit` on `main` (commit `5f6e993`). It is enforced by the
compatibility regression suite introduced for GitHub Issue #33: every group
below links to real test files and executable `Test*` guards. Before **v1.0**
is cut, deliberate contract changes must update this inventory, its tests, the
docs/templates, and the changelog explicitly. After v1.0, breaking changes
require a versioned migration or a major-release decision. Never silently
refresh goldens or hide a failing guard without a documented reason and a
version.

Rule details and remediation guidance live in
[rule-catalog.md](rule-catalog.md); severity semantics in
[Three-Tier Severity Model](rule-catalog.md#three-tier-severity-model).

## 1. CLI surface (`gek`)

Distribution is the single root Go module
`github.com/trems/go-engineering-kit` — `go install
github.com/trems/go-engineering-kit/kit/cmd/gek@<version>` (or Go 1.24+
`go get -tool` / `go tool gek`). Releases are manual git tags
([releasing.md](releasing.md)).

The 20 live subcommands (frozen set):

`init`, `doctor`, `template`, `diff`, `review-pack`, `check`, `verify`,
`audit`, `compare`, `check-architecture`, `archcheck`, `arch-query`,
`gate-integrity`, `modules`, `test`, `test-race`, `mutate`, `upgrade`,
`explain`, `version`.

Guards: `TestPublicContractCLIInventory` in
[kit/internal/cli/contract_test.go](../kit/internal/cli/contract_test.go)
(parses the exact 20-name subcommand listing, omits retired names; every
subcommand `-h` exits 0 with a usage synopsis on stderr; unknown and retired
subcommands exit 2; implicit-CWD `profiles/` and `bin/archcheck` decoys stay
ignored, cross-checked by `TestNoImplicitCWDDiscoveryDecoysIgnored` and
`TestResolveArchcheckDefaultsToBuiltInAndIgnoresDecoys` in
[kit/internal/runner/embed_test.go](../kit/internal/runner/embed_test.go) /
[resolve_test.go](../kit/internal/runner/resolve_test.go),
`TestEmbeddedProfileResolutionWithoutKitRoot`, and the unrelated-CWD runs
`TestRunsFromUnrelatedCwd` / `TestWorksFromUnrelatedCwd`).
`TestHelpUnknownAndRetiredSubcommand` covers a subset of live commands (and
the retired-name rule) in-process.

### Format sets per command group

| Commands | `--format` values |
|---|---|
| `diff`, `check`, `verify`, `audit`, `check-architecture`, `test`, `test-race` | `text`, `json`, `markdown`, `gitlab`, `sarif`, `summary`, `agent` |
| `compare` | `text`, `json`, `markdown`, `summary` |
| `review-pack` | `markdown`, `json` |
| `mutate` | `text`, `json`, `markdown`, `summary`, `agent` |
| `gate-integrity`, `doctor`, `explain` | `text`, `json`, `markdown` |
| `modules`, `init`, `upgrade`, `version` | `text`, `json` |

An out-of-set `--format` exits 2. The **runner** gate commands (`diff`,
`check`, `verify`, `audit`, `check-architecture`) name `agent` in the format
error (agents discover the format by reading the error); `gate-integrity`
reports its own `text|json|markdown` set without naming `agent`. Guard:
`TestPublicContractCLIFormatSets`, plus `TestCLIAgentFormatExitParityAndSections`
for agent-format exit parity (requires `golangci-lint` on PATH for the
`check`/`verify`/`audit` legs; the test skips them when it is absent — the
`diff`/`test`/`test-race`/`check-architecture` legs always run).

### Flag-order and exit-code rules

- `gek explain <RULE_ID> --format json` accepts flags **after** the rule ID
  (checked by `TestPublicContractOfflineStandalone`).
- `gek archcheck` accepts standalone `-version`/`--version`/`-h`/`--help` only
  as the single argument; mixed usage (e.g. `-config missing.yaml --version`)
  fails closed with exit 1. `-gek-config` is rejected with exit 2 (archcheck
  never reads project defaults); a valid config plus an unknown multichecker
  flag exits 2. In-process guards — including the `0/1/2/3`/`-json` exit-code
  matrix and standalone-only help/version — are `TestRunInProcessShortcutsAndValidation`,
  `TestIsVersionAndHelpRequest`, and `TestGekArchcheckIntegration` in
  [archcheck/run_test.go](../archcheck/run_test.go).
- The real-binary archcheck matrix (`-gek-config`, standalone `-version`,
  mixed config+version, unknown multichecker flag) is guarded by
  `TestPublicContractArchcheckCLI` in
  [kit/internal/cli/contract_test.go](../kit/internal/cli/contract_test.go).
- Gate commands (`diff`/`check`/`verify`/`audit`/`check-architecture`):
  exit `0` clean, `1` policy findings, `2` usage/config error.
  `gate-integrity` is different: it exits `0` even with findings unless
  `--fail-on-findings` (or `--strict`) is set; `2` on usage errors.
- `gek archcheck` exit codes: `0` clean (or `-json` output), `1`
  config/load/analysis error (fail closed when no config is found), `2`
  multichecker flag parse error, `3` findings in text mode.
- `gek compare`: exit `0` for any input pair where both files parse as a
  report JSON object with a known `command` — including `comparable: false`
  results for incomparable-but-valid reports. Exit `2` (empty stdout) for
  malformed JSON, non-object JSON (`[]`), an empty object, duplicate-key JSON,
  trailing data, a missing/unknown `command`, missing files, or invalid flags.
- `review-pack`: `0` on success (the source gate's verdict is carried as
  `source_exit_code` evidence), `2` on fatal setup errors (e.g. an
  unresolvable `--base`); there is no findings exit path.
- `mutate`: `0` pass/nothing-to-mutate, `1` below `--min-efficacy`, `2`
  fail-closed (asserted in-process by
  [kit/internal/mutate/render_test.go](../kit/internal/mutate/render_test.go)
  (`TestAggregateThresholdBoundaries`,
  `TestAggregateThresholdFailsClosedIfAnyModuleNotMeasured`) and
  [kit/internal/mutate/regression_test.go](../kit/internal/mutate/regression_test.go)).
- `upgrade` / `init`: `0` success — including dry-runs and runs that report
  conflicts without staging; `1` only when `--apply` staged files and an
  edited `*.kit-new` was preserved (never overwriting local edits — the
  consumer owns rollback: deleting the staged `*.kit-new` files restores the
  pre-apply state); `2` usage/preflight errors. Existing guards:
  `TestModifiedKitNewPreserved` and `TestRunsFromUnrelatedCwd` in
  [kit/internal/adopt/adopt_test.go](../kit/internal/adopt/adopt_test.go).
- The contract suite exercises the apply/preserve/rollback sequence end-to-end
  in `TestPublicContractInitUpgradeDryRun` in
  [kit/internal/cli/contract_test.go](../kit/internal/cli/contract_test.go).

Guards: `TestPublicContractCompareCLI`, `TestPublicContractReviewPackCLI`,
`TestPublicContractMutateCLIFlags`, `TestPublicContractInitUpgradeDryRun`,
`TestPublicContractOfflineStandalone` (all in
[kit/internal/cli/contract_test.go](../kit/internal/cli/contract_test.go)).

### `gek arch-query` (read-only pre-edit policy queries)

`gek arch-query explain [flags] <source.go>` and `gek arch-query propose
[flags] <source.go> <import-path>` answer pre-edit policy questions about one
Go source file against the resolved `archcheck.yaml` contract. Read-only
text only (no `--format`, no JSON): no writes, no builds, no network, no git
history or base-revision dependency — the only external command ever run is
an optional `git rev-parse --show-toplevel` boundary probe during project
config discovery (with git absent, discovery falls back to the nearest
`go.mod` ancestor), and the queries never run the analyzers or CI. Flags
must come **before** positional arguments; flags after positionals exit 2.
`-h`/`--help` on `arch-query`, `explain`, and `propose` exits 0 with the
usage synopsis on stderr.

Shared flags: `--dir` (default `.`), `--gek-config` (explicit file is
required to exist; an auto-discovered `gek.yaml`/`.gek.yaml` is optional),
`--archcheck-config` (explicit `archcheck.yaml` — an explicitly empty value
exits 2; default is the nearest config walking up from the source file to
its owning module, via `modules.ResolveArchcheckConfig`),
`--multi-module auto|on|off`, `--severity-config`, and repeatable
`--rule-severity rule=level` (projectcfg `ApplyArch()` semantics: `tags`,
`multi_module`, `severity`, `advisory` fields apply).

Config and path resolution fail closed (exit 2): a missing explicit
`--gek-config`, an invalid selected config, an absent or invalid `archcheck`
policy, `..`/absolute/drive/backslash/NUL source paths, non-`.go` targets,
Go-ignored base names (empty stem, or a base starting with `.` or `_` —
files the Go toolchain never analyzes), excluded directories (`.git`,
`vendor`, `testdata`, `node_modules`), symlinked path components (including
missing descendants under a symlinked directory), files not owned by any
discovered module, files owned by a module that is not active under the
resolved `--multi-module` setting, invalid import-path targets (whitespace,
control characters, punctuation invalid in Go import paths), ambiguous
`_test.go` identity (a `*_test` package name matching one of several
non-test package names in the same directory), and future (non-existent)
`*_test.go` files whose package clause is unknown all exit 2. Existing
generated files (`exclude_generated`), `exclude_tests` files, and
`exclude_paths` matches are **skipped** (exit 2), mirroring the analyzers'
skip order — `exclude_paths` are matched against the module-relative
filename the analyzer sees (the owning module root as cwd), so a nested
module's patterns are module-relative, not `--dir`-relative; prospective
(non-existent) non-test `.go` files are evaluated as ordinary
non-generated source, and a prospective file in a directory spanning
multiple non-test package names is indeterminate (exit 2). Existing
`_test.go` files use their real package identity: an external test file is
queried as `<import path>_test`.

- `explain` exits 0 (or 2 on the failures above) and renders: the owning
  module, the package import path (external `_test` identity included),
  config provenance (`archcheck.yaml` plus `gek.yaml` when present),
  `protected_packages` status (an unprotected package is not itself subject
  to `domainfields`; `ctorbypass`/`crossconv` still apply to types declared
  in protected packages), `architecture_summary`, the `package_layout`
  membership separately — with the rule's severity-policy-effective
  severity, no claimed finding when the rule is effectively `off`, and the
  caveat that layout membership alone cannot predict a package finding
  (exclusions, `ignore_tests`, and the eligible file anchor decide) — every
  boundary whose `from` patterns match the package (name, reason,
  `allow_imports` exemptions, configured and severity-policy-effective
  severity; configured `off` boundaries are marked unenforceable), and the
  build-selection limits (build tags, GOOS/GOARCH/CGO selection, and
  `//go:build` constraints are not evaluated).
- `propose` evaluates one import edge with the same
  `archcheck.BoundaryEvaluator` the `[ARCH004]` analyzer uses, then applies
  the severity engine (`CLI > severity-config file > archcheck.yaml`,
  qualified before base inside each layer). Exit `1` for any effective
  non-off denial (`blocking`, `advisory`, or `audit`); exit `0` for an
  evaluated edge with zero effective denials — a `no_applicable_boundary`
  edge is labeled explicitly; exit `2` for excluded/indeterminate edges
  (`skipped`) or validation/config errors. A boundary configured `off` in
  `archcheck.yaml` can never be reactivated by `--rule-severity`;
  override-disabled denials are reported as effective `off` (distinct from
  configured `off`), alongside any still-active denials. Every verdict
  states that it is a policy query only: it never implies build or CI
  success.

Guards: `TestArchQueryHelpUsageAndExplainPreserved`,
`TestArchQueryExplainProspectiveAndLayoutSeparation`,
`TestArchQueryProposeDecisionsOverridesAndPrecedence`,
`TestArchQueryExcludedGeneratedAndTestSources`,
`TestArchQueryNestedModulesConfigsAndSecurityBoundaries`, and
`TestArchQueryProposeParityWithMaterializedArchcheck` in
[kit/internal/cli/archquery_cli_test.go](../kit/internal/cli/archquery_cli_test.go),
plus the `kit/internal/archquery` unit tests.

## 2. YAML configuration schemas

### `archcheck.yaml` (schema version 1, strict)

All 12 top-level keys: `version`, `exclude_generated`, `exclude_tests`,
`exclude_paths`, `protected_packages`, `ctorbypass`, `crossconv`,
`domainfields`, `passthrough`, `boundaries`, `package_layout`,
`architecture_summary`. Canonical template:
[templates/archcheck.yaml](../templates/archcheck.yaml); strict profile
variant: [profiles/strict/archcheck.yaml](../profiles/strict/archcheck.yaml).
Unknown keys, wrong types, wrong `version`, malformed YAML, multiple
documents, and merge-key-injected non-scalars fail closed. `passthrough`
([ARCH005], experimental) defaults to `off` when omitted and `audit` when
enabled without an explicit severity. `package_layout` (opt-in
[ARCH004] allowlist) defaults to `off` and reserves the boundary name
`unlisted-package` whenever the block is present, even disabled.
Guards: `TestPublicContractEmbeddedArchcheckSchemasValid`,
`TestPublicContractArchcheckSchemaNegativeControls`,
`TestPublicContractArchcheckSeverityDefaults`,
`TestPublicContractArchcheckContractLoad`, and
`TestLoadContractValidAndIsolation`.

### `gek.yaml` / `.gek.yaml` (version 1, strict)

All 8 keys: `version`, `profile`, `tags`, `multi_module`, `severity_config`,
`fail_on_advisory`, `fail_on_gate`, `clean_packages`. Omitted keys stay nil
(absent ≠ explicit). Unknown keys, wrong versions (`"1"`, `2`, missing),
invalid enums, wrong scalar types, explicit nulls, duplicate keys, merge keys,
and multi-document YAML fail closed. Semantics in
[Project Defaults](rule-catalog.md#project-defaults-gekyaml-gekyaml).
Guard: `TestPublicContractGekYAMLKeySet`,
`TestPublicContractGekYAMLFailClosed` in
[kit/internal/projectcfg/contract_test.go](../kit/internal/projectcfg/contract_test.go).

### Severity config and lint profiles

Severity override files pin `version: 1`. golangci-lint profiles
(`minimal`, `standard`, `strict`) pin golangci-lint schema `version: "2"`
(see [rule-catalog.md](rule-catalog.md)). Guards:
`TestSeverityConfigValidation`, `TestArchcheckSeverityValidation`, and
`TestParseLevel` in
[kit/internal/severity/severity_test.go](../kit/internal/severity/severity_test.go);
archcheck-side schema enforcement lives in
[archcheck/internal/config/](../archcheck/internal/config/) (exercised by the
`archcheck/public_contract_test.go` guards above and the config package's own
tests); profile YAML validity under
[tests/verify_all.sh](../tests/verify_all.sh).

## 3. Severities and rule IDs

Severity enum (everywhere): `blocking`, `advisory`, `audit`, `off`.

Rule IDs: `ARCH001` (ctorbypass), `ARCH002` (crossconv), `ARCH003`
(domainfields), `ARCH004` (domainboundary; qualified as
`ARCH004:<boundary>` and `ARCH004:unlisted-package` for the package_layout
allowlist), `ARCH005` (passthrough; opt-in/experimental, `off` when omitted).
See [archcheck Rules](rule-catalog.md#archcheck-rules-arch001arch005) and
[package_layout](rule-catalog.md#package_layout-allowlist-opt-in-arch004-unlisted-package).
Guards: `TestPublicContractArchcheckSeverityDefaults` and
`TestPublicContractEmbeddedArchcheckSchemasValid` in
[archcheck/public_contract_test.go](../archcheck/public_contract_test.go),
`TestLayeringAndClassify` and `TestBoundarySeveritiesDoNotSetPlainARCH004` in
[kit/internal/severity/severity_test.go](../kit/internal/severity/severity_test.go).

## 4. Machine-readable report shapes

All shapes are asserted from raw JSON (`map[string]any`) — never by
unmarshaling back into the producer structs — in
[kit/internal/report/contract_test.go](../kit/internal/report/contract_test.go),
[kit/internal/mutate/contract_test.go](../kit/internal/mutate/contract_test.go),
and [kit/internal/reviewpack/contract_test.go](../kit/internal/reviewpack/contract_test.go).

- `report.Report` (commands `diff`/`check`/`verify`/`audit`/
  `check-architecture`/`test`/`test-race`/`gate-integrity`): required keys
  `tool`, `command`, `modules`, `tags`, `summary`, `findings`, `gate_findings`,
  `module_plan`. **There is no `schema_version` field today** — adding one is a
  deliberate, documented contract change. `modules`, `tags`, `findings`,
  `gate_findings`, and `module_plan.{discovered,selected,checked,skipped}` are
  always non-null arrays; `summary.by_category` always carries
  `prod`/`test`/`mock`/`generated`; `severity` is the enum above;
  `tool_severity` is omitted when empty. Optional fields (`gate_checked`,
  `baseline`, `context`, `versions`, `complete`, `config_digests`,
  `policy_digest`, `tool_stats`, `notes`, `design_metrics`,
  `design_metrics_delta`) are omitted when unset. Guards:
  `TestPublicContractReportJSONMinimal`, `TestPublicContractReportJSONPopulated`.
- `report.Comparison` (`gek compare --format json`): non-null
  `new`/`fixed`/`existing`; `baseline`/`current` refs carry `modules`/`tags`/
  `tools` as arrays **when non-empty and omitted when empty** (live `omitempty`
  wire behavior); `reasons` omitted when comparable, populated when
  not; `renames` omitted when empty. Guards:
  `TestPublicContractComparisonJSONShapes`,
  `TestPublicContractCompareOrderIndependent`.
- `mutate.Report`: keys `status`, `totals`, `efficacy`, `coverage`,
  `modules`, `files`, `hotspots`, `exit_code`; `efficacy`/`coverage` are
  `null` when the denominator is zero (never a fabricated 0%) and numbers when
  measured, computed by the real `mutate.Aggregate` producer. Guards:
  `TestPublicContractMutateReportJSONShape`,
  `TestPublicContractMutateRenderFormatBoundary`,
  `TestPublicContractMutateCompactSanitizes`.
- `reviewpack.Pack`: `schema_version` is `1`; keys `source_exit_code`,
  `complete`, `baseline`, `report`, and non-null `changed_files`,
  `architecture_contracts`, `checklist`, `unavailable`. A metrics failure sets
  `complete: false` with explicit `unavailable` entries and never fabricates
  zero-value metrics. Guards: `TestPublicContractReviewPackJSONShape`,
  `TestPublicContractReviewPackUnavailableMetrics`.
- GitLab Code Quality: a JSON array with `check_name` (`tool/rule`),
  `description`, a deterministic 64-hex `fingerprint` (line-independent),
  `severity` (`blocking`→`critical`, `advisory`→`minor`, `audit`→`info`),
  `location.path` and `location.lines.begin >= 1`; findings without a
  resolvable location are omitted. SARIF 2.1.0: `version: "2.1.0"`, `$schema`,
  `runs[0].results`, `partialFingerprints["gek/v1"]` (line-independent,
  duplicate-disambiguated, order-independent), escaped relative
  `artifactLocation.uri`, levels `blocking`→`error`, `advisory`→`warning`,
  `audit`→`note`. In-process fingerprint guards `TestSARIFFingerprintLineIndependent`,
  `TestFingerprintDuplicateDisambiguation`, `TestFingerprintOrderIndependence`,
  `TestRenderGitLabCodeQuality`, and `TestRenderSARIF` live in
  [kit/internal/report/formats_test.go](../kit/internal/report/formats_test.go).
- The raw-shape guard for both formats is `TestPublicContractGitLabAndSARIFShapes`
  in [kit/internal/report/contract_test.go](../kit/internal/report/contract_test.go).

### `gek compare` contract

Comparable inputs (complete audit reports with matching
`complete`/`config_digests`/`policy_digest` evidence, `versions` including
`gek`, `gek_commit`, `go`, `go_platform`, `cgo_enabled`, `golangci-lint`, and
`summary`/`tool_stats` consistent with the **actual findings** — per-severity
counts, per-tool counts, and ran-tool marking are cross-checked) produce a
strict new/fixed/existing delta. Anything else fails closed:
`comparable: false` with concrete reasons and **empty** `new`/`fixed`/
`existing` — no fabricated deltas, exit `0`. Input that is not a report JSON
object with a known `command` — malformed JSON, `[]`, `{}`, duplicate keys,
trailing data, missing/unknown `command`, missing files —
exits `2` with empty stdout. A legacy v0.5.0-style report missing the newer
evidence fields, or one whose counts contradict its findings, compares as
`comparable: false`. The raw-shape and cross-check guards
`TestPublicContractCompareLegacyReportFailsClosed`,
`TestPublicContractCompareFindingsCrossChecks`, and
`TestPublicContractCompareOrderIndependent` live in
[kit/internal/report/contract_test.go](../kit/internal/report/contract_test.go).

The real-binary CLI guard `TestPublicContractCompareCLI` (positive control,
legacy fail-closed, and the `[]`/`{}`/unknown-command/syntax/duplicate-key/
missing-file exit-2 table) lives in
[kit/internal/cli/contract_test.go](../kit/internal/cli/contract_test.go).

## 5. Legacy, historical, and ownership boundaries

- Single root module `github.com/trems/go-engineering-kit` with only
  `golang.org/x/tools` and `gopkg.in/yaml.v3` as direct dependencies;
  profiles/templates are embedded (`assets.go`); `gek archcheck` is the
  built-in analyzer runner; `upgrade`, `explain`, `template`, and `version`
  are fully offline.
- Retired surfaces that must stay absent: `scripts/*.sh`, `kit-engine`,
  `check-changes`, `kit/cmd/release`, `kit/go.mod`, `archcheck/go.mod`,
  `archcheck/cmd/archcheck`. Guards: `TestPublicContractModuleAndLegacyBoundaries`
  and `TestPublicContractCLIInventory`.
- Historical evidence honesty: closed issues #6 and #7 are historical
  v0.5.0 single-adopter/archive-era evidence only — not claims of current
  adoption accuracy, human usefulness, or live CI evidence. #28 tracks the
  manual M9 multi-repo pilot; #29 owns the behavioral review corpus; #30 owns
  consumer version pins and the network `smoke_consumer.sh`; #31 owns the
  effective agent STATUS verdict. This suite is a bounded offline regression
  guard, not a substitute for those workstreams.
