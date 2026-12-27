# Security Policy

## Supported Versions

| Version | Supported |
| --- | --- |
| `v0.5.x` | Yes |
| `< v0.5.0` | No (historical releases) |

Security fixes are applied to the latest `v0.5.x` release line.

## Reporting a Vulnerability

Do **not** open a public issue for an undisclosed vulnerability.

Report vulnerabilities privately through GitHub private vulnerability reporting:
go to the repository's **Security** tab, open **Advisories**, and choose
**Report a vulnerability**
(<https://github.com/trems/go-engineering-kit/security/advisories/new>).

Please include:

- the affected version or commit;
- a minimal, sanitized reproduction (redact secrets, private paths, and
  proprietary code);
- the impact and any known preconditions or workarounds.

## Response and Disclosure

This is a best-effort, maintainer-run project. We aim to acknowledge reports,
triage them, and agree on a coordinated disclosure timeline with the reporter
before publishing an advisory or fix. Please allow reasonable time for a fix
before public disclosure.

## Scope

In scope:

- the `gek` CLI (`kit/cmd/gek` and `kit/` packages);
- the `archcheck` analyzer (`archcheck/`);
- embedded linter profiles and templates (`profiles/`, `templates/`);
- the release packager and produced release artifacts (`kit/cmd/release`).

Out of scope: vulnerabilities in third-party tools or dependencies (report
those upstream), and issues that require running against untrusted code with
privileges the tool is not designed to hold.
