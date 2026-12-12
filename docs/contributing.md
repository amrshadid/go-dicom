# Contributing and reporting

go-dicom is open to contributions: bug reports, feature requests, fixes,
tests and documentation are all welcome. This page says where each kind of
report goes and how a change gets in.

## Where to go

```mermaid
flowchart TB
  Q{"What do you have?"} -->|"a bug"| B["Open an issue<br/>with the bug report template"]
  Q -->|"an idea or a missing feature"| F["Open an issue<br/>with the feature request template"]
  Q -->|"a question, or something you built"| D["Start a discussion"]
  Q -->|"a security vulnerability"| S["Report it privately<br/>as a security advisory"]
  Q -->|"a fix or an improvement"| P["Open a pull request<br/>against develop"]
  classDef private fill:#f3e9e6,stroke:#c8201a,stroke-width:2px,color:#141414
  class S private
```

| You have | Where it goes |
|---|---|
| A bug | [New issue → Bug Report](https://github.com/amrshadid/go-dicom/issues/new?template=bug_report.md) |
| A feature request | [New issue → Feature Request](https://github.com/amrshadid/go-dicom/issues/new?template=feature_request.md) |
| A question, or a project built on go-dicom | [Discussions](https://github.com/amrshadid/go-dicom/discussions) |
| A security vulnerability | [Private security advisory](https://github.com/amrshadid/go-dicom/security/advisories/new), never a public issue |
| Code or documentation | A pull request against `develop` ([CONTRIBUTING.md](../CONTRIBUTING.md)) |

> [!CAUTION]
> **Never include real patient data** in an issue, a discussion, a pull
> request or a test file. DICOM files carry Protected Health Information.
> Use synthetic or public test files, or de-identify first with
> `go-dicom anonymize`.

## Report a bug

Use the bug report template, and include:

- what you ran (the command, or the smallest Go program that shows it);
- what you expected and what happened, with the error text;
- the go-dicom version (`go-dicom version`, or the version in your
  `go.mod`), your Go version and OS;
- a file that shows it, if you can share one: synthetic or de-identified.

`go-dicom show --json file.dcm` and the `-events` log of a network command
are often the quickest way to show what go-dicom saw.

## Ask for a feature

Use the feature request template. Say what you are trying to do and why,
not only the API you have in mind: the use case decides the design. If a
standard defines the behavior, name the part and section (PS3.x).

## Report a security vulnerability

Report it privately through a
[GitHub security advisory](https://github.com/amrshadid/go-dicom/security/advisories/new).
The form is visible only to you and the maintainers. Include what an attacker
gains, what access they need, and how to reproduce it.

**Do not open a public issue for a vulnerability.** go-dicom parses files
from untrusted sources and listens on network ports, often inside clinical
networks where upgrades are slow; a public report is an exploit recipe before
anyone has patched. The full policy, with the supported versions and response
times, is in [SECURITY.md](../SECURITY.md).

## Contribute code or documentation

```mermaid
flowchart LR
  A["Fork, then branch<br/>from develop"] --> B["Change, with tests"]
  B --> C["go test -race ./...<br/>golangci-lint run"]
  C --> D["Pull request<br/>against develop"]
  D --> E["CI and review"]
  E --> F["Merged into develop"]
  F --> G["Released from main"]
```

1. Fork the repository and branch from `develop`.
2. Make the change with tests. For a public API change, update the package
   documentation and these docs (`docs/`).
3. Run `go test -race ./...`, `golangci-lint run` (v2) and `gofmt -s -w .`.
4. Open a pull request against `develop`, with a clear description of what
   changed and why. Keep it to one change.

Commit messages follow Conventional Commits (`fix(network): …`,
`feat(dataset): …`). The details, the development setup and the pre-commit
hook are in [CONTRIBUTING.md](../CONTRIBUTING.md).

The API is kept compatible within 1.x: nothing is removed or changed
incompatibly; what is superseded is marked `Deprecated:` with what to use
instead. The promise covers the library; package `cli` is the command's
implementation and outside it. A function named `XContext` stops when its
context is done; the older `XWithContext` names only read settings from their
context, and no new one is added. [CONTRIBUTING.md](../CONTRIBUTING.md#api-compatibility)
has both rules.

### Improve these docs

Every page here is a Markdown file in [`docs/`](https://github.com/amrshadid/go-dicom/tree/main/docs);
"Open" at the top of a page links its source. The site under `website/` is
built from those files, so a fix to a page is a pull request to its file.

## Code of conduct

Everyone taking part is expected to follow the
[Code of Conduct](../CODE_OF_CONDUCT.md).

## See also

- [CONTRIBUTING.md](../CONTRIBUTING.md): setup, tests, commit style
- [SECURITY.md](../SECURITY.md): the security policy
- [Built with go-dicom](built-with.md)
