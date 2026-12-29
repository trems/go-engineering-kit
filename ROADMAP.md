# Go Engineering Kit Roadmap

**go-engineering-kit** is the repository and project name; **gek** is the CLI.
Direction: a small, removable Go toolkit enforcing structural and brownfield
quality floors for humans and coding agents.

Future work lives in GitHub; repo docs cover current behavior and dated history.

## Current Distribution and History

- Single root Go module (`github.com/trems/go-engineering-kit`) with built-in
  `gek archcheck`, embedded profiles, and templates:
  [Adoption](docs/adoption.md), [Releasing](docs/releasing.md).
- Shipped history: [CHANGELOG.md](CHANGELOG.md),
  [Releases](https://github.com/trems/go-engineering-kit/releases),
  [tags](https://github.com/trems/go-engineering-kit/tags).

## Planned Work (Single Source of Truth)

- [GitHub Milestones](https://github.com/trems/go-engineering-kit/milestones)
- [All open issues](https://github.com/trems/go-engineering-kit/issues)
- [Open `agent-ready` issues](https://github.com/trems/go-engineering-kit/issues?q=is%3Aissue+is%3Aopen+label%3Aagent-ready)

Key surviving obligations:

- [#28 — M9 multi-repository adoption pilot](https://github.com/trems/go-engineering-kit/issues/28):
  current Go distribution, upgrade/rollback, false blocks, effort, and reviewer
  utility (plus evidence before promoting opt-in audit-only signals).
  Intentionally lacks `agent-ready`; requires manual owner/reviewer participation.
- [#33 — v1.0 contract stabilization](https://github.com/trems/go-engineering-kit/issues/33):
  commands/flags, YAML, rule IDs, report formats, exits, and fail-closed
  comparison compatibility.

Closed [#6](https://github.com/trems/go-engineering-kit/issues/6) and
[#7](https://github.com/trems/go-engineering-kit/issues/7) are historical
v0.5.0 single-adopter evidence only — not multi-adopter or v1.0 proof. Consumer
GitLab CI examples remain unexecuted on live runners.
