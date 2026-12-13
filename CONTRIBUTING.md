# Contributing to go-dicom

Thank you for your interest in contributing to go-dicom! This document provides guidelines and instructions for contributing.

## Getting Started

1. Fork the repository on GitHub
2. Clone your fork:
   ```bash
   git clone https://github.com/<your-username>/go-dicom.git
   cd go-dicom
   ```
3. Add the upstream remote:
   ```bash
   git remote add upstream https://github.com/amrshadid/go-dicom.git
   ```
4. Create a feature branch from `develop`:
   ```bash
   git fetch upstream
   git checkout -b feature/my-feature upstream/develop
   ```

## Development Environment

### Prerequisites

- **Go 1.25+** - [Download Go](https://go.dev/dl/). Go releases older than the
  two most recent majors receive no security patches, so building this library
  with one leaves known standard library vulnerabilities in the binary — which
  matters for a library that parses untrusted files and listens on a port.
- **golangci-lint v2** - [Install](https://golangci-lint.run/usage/install/). `.golangci.yml` uses the v2 configuration format, so a v1 binary will refuse to read it. CI pins v2.12.2.
- **Make** (optional)

### Setup

```bash
go mod tidy
go build ./...

# Install pre-commit hook (runs fmt, vet, tests, lint before each commit)
git config core.hooksPath .githooks
```

## Running Tests

```bash
# Run all tests
go test ./...

# Run with race detection
go test -v -race ./...

# Generate coverage report
go test -race -coverprofile=coverage.out ./...
go tool cover -html=coverage.out -o coverage.html

# Or use Make
make test
make test-cover
```

The checks against other implementations, the generators of the standard's
tables, the installers of outside tools and the CI helpers are in `scripts/`,
one folder per kind; [scripts/README.md](scripts/README.md) lists them and the
conventions a new script follows.

## Running Linter

```bash
golangci-lint run
# or
make lint
```

## Code Style

- Follow standard [Go conventions](https://go.dev/doc/effective_go) and [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments)
- Format code with `gofmt -s -w .`
- Manage imports with `goimports`
- Add doc comments for all exported types and functions
- Handle errors explicitly
- Write table-driven tests where appropriate

## API Compatibility

The library's API is kept compatible within 1.x: nothing exported is removed
or changed incompatibly, and what is superseded is marked `Deprecated:` with
what to use instead. `scripts/lib/sh/api-diff.sh` compares a change with the
last release.

The promise covers the library, not the command. Package `cli` is the
implementation of the `go-dicom` command line, imported only by `main`; its
exported names are not part of the 1.x API and may change in any release. The
command's flags and output are documented in `docs/cli/` and change only as
the CHANGELOG says.

### Context in names

Two suffixes say two different things about a `context.Context` argument:

- `XContext(ctx, ...)` stops when `ctx` is done and returns its error
  (`compress.DeflateFrameContext`, the decoders' `DecompressFrameContext`).
  It reads the settings `ctx` carries as well.
- `XWithContext(ctx, ...)` reads settings from `ctx` (the logger of
  `config.WithLogger`, `config.StrictReading`) and does not watch it for
  cancellation. These names exist and stay; no new one is added, and
  `TestNoNewWithContextNames` fails on one. A new function that takes
  settings from a context is named after what it does, or `XContext` if it
  also stops when the context is done.

## Commit Messages

This project follows [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<scope>): <description>
```

### Types

- **feat**: New feature
- **fix**: Bug fix
- **docs**: Documentation changes
- **test**: Adding or updating tests
- **refactor**: Code refactoring
- **chore**: Maintenance tasks
- **perf**: Performance improvements

### Examples

```
feat(anonymize): add support for Clean Pixel Data profile
fix(dataset): handle nil pointer when reading empty sequences
docs(readme): update installation instructions
test(tag): add benchmarks for private tag lookup
```

## Pull Request Process

1. Ensure your branch is up to date: `git fetch upstream && git rebase upstream/develop`
2. All tests pass: `go test ./...`
3. Linter passes: `golangci-lint run`
4. Code is formatted: `gofmt -s -w .`
5. Open a PR against `develop` with a clear description (`main` takes only
   release pull requests from `develop`)
6. Address review feedback

### PR Guidelines

- Keep PRs focused on a single change
- Include tests for new functionality
- Update documentation if the public API changes
- Do not include unrelated formatting fixes
- **Never include Protected Health Information (PHI)** in code, tests, or issues

## Reporting Issues

### Bug Reports

Use the bug report template. Include:
- Steps to reproduce
- Go version and OS
- Sample data (anonymized, never real patient data)

### Feature Requests

Use the feature request template. Describe the use case and proposed approach.

## Releasing

A release is published when it reaches `main`. The `build-release.yml`
workflow does the rest: it cross-compiles the CLI for six platforms, generates
`SHA256SUMS`, extracts the release notes from `CHANGELOG.md`, and publishes the
GitHub release with the binaries attached, creating the tag `vX.Y.Z` at the
commit it built.

1. **Update `CHANGELOG.md`.** Add a section headed exactly `## [X.Y.Z] - YYYY-MM-DD`
   and a comparison link at the bottom of the file. The workflow extracts the
   release notes by matching this heading, so the format matters.
2. **Update `Version` in `main.go`** to `X.Y.Z`.
3. **Merge to `main`** via a pull request, and wait for CI to pass.
4. **Watch the release workflow.** On the push to `main` it sees a version
   with no tag and a changelog section for it, and publishes. A push to `main`
   that is not a new version with its notes builds nothing;
   `scripts/lib/sh/release-tag.sh` is the rule, and `internal/repocheck/release_tag_test.go` tests it.

A tag can still be pushed by hand, and is released as before. That is how a
release candidate is cut, since it never reaches `main`:

```bash
git tag -a vX.Y.Z-rc.1 -m "vX.Y.Z-rc.1" && git push origin vX.Y.Z-rc.1
```

To try a change to the workflow, start it by hand from the branch
(`gh workflow run build-release.yml --ref <branch>`): it builds every binary
and publishes nothing.

### Tag naming

The tag **must** be `vX.Y.Z` — a leading `v` followed by valid
[semver](https://semver.org/), with no other punctuation.

Go's module proxy silently ignores tags that are not valid semver. A tag like
`v.1.2.1` (note the extra dot) looks fine in the GitHub UI but is invisible to
`go get`, so nobody can install that version. Verify after tagging:

```bash
go list -m -versions github.com/amrshadid/go-dicom
```

The new version must appear in that list. If it does not, the tag name is wrong.

### Do not create the release by hand

The workflow owns the GitHub release. Creating one manually with
`gh release create` before the workflow finishes causes it to be overwritten —
the action replaces the name and body of an existing release with its own.

If the notes need changing, edit `CHANGELOG.md` and re-run the workflow, or
edit the release in the GitHub UI *after* the workflow has completed.

## License

By contributing, you agree that your contributions will be licensed under the MIT License.
