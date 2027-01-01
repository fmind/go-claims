# Security

Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and compile-time plus AST hygiene gates.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     4 |           4 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                           | Title                                                               | Source                                                                                       |
| ------------- | -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| [implemented] | [SEC-CONFINE](#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering)          | Storage stays confined via `os.Root` and rejects tampering          | [`claim_security_test.go`](../claim_security_test.go) (`TestSecConfinementAndTamperedIndex`) |
| [implemented] | [SEC-HYGIENE](#sec-hygiene-hygiene-gates-reject-outer-testingt-bypasses-and-unclaimed-tests) | Hygiene gates reject outer `testing.T` bypasses and unclaimed tests | [`claim_security_test.go`](../claim_security_test.go) (`TestSecClaimTestHygieneGate`)        |
| [implemented] | [SEC-MARKDOWN](#sec-markdown-markdown-neutralizes-active-html-links-and-renderer-fences)     | Markdown neutralizes active HTML, links, and renderer fences        | [`claim_security_test.go`](../claim_security_test.go) (`TestSecMarkdownSafety`)              |
| [implemented] | [SEC-PARTIAL](#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims)    | Filtered or partial runs fail closed without modifying claims       | [`claim_security_test.go`](../claim_security_test.go) (`TestSecPartialRunGuards`)            |

## SEC-CONFINE: Storage stays confined via `os.Root` and rejects tampering

All file operations run through `os.Root` with `Lstat` checks, failing closed on escaping `-dir` paths, symlinks, unowned files, and path-traversal index entries.

Steps:

- [x] boundary: Claims Storage
  - [x] reject: escaping `-dir` outside repository root
  - [x] reject: symlinked `-dir` output directory
  - [x] reject: overwriting unowned files
  - [x] reject: tampered `index.json` entries without mutating disk

Metadata:

- Status: [implemented]
- Source: [`claim_security_test.go`](../claim_security_test.go) (`TestSecConfinementAndTamperedIndex`)
- Tags: `security` `storage`
- Diagrams: [Security](diagrams/security.md), [System](diagrams/system.md)

## SEC-HYGIENE: Hygiene gates reject outer `testing.T` bypasses and unclaimed tests

Full-run verification audits test and helper packages with stdlib `go/ast` so outer `testing.T` calls, helper passes, and unclaimed `Test*` functions fail closed, while `c.TB` is unexported at compile time.

Steps:

- [x] reject: renamed outer testing.T call inside claim body
- [x] reject: passing outer testing.T to helper inside claim body
- [x] reject: direct c.TB access fails to compile
- [x] reject: plain non-claim `Test*` function inside `claim_*_test.go`

Metadata:

- Status: [implemented]
- Source: [`claim_security_test.go`](../claim_security_test.go) (`TestSecClaimTestHygieneGate`)
- Tags: `lifecycle` `security`

## SEC-MARKDOWN: Markdown neutralizes active HTML, links, and renderer fences

Markdown rendering escapes raw tags like `<script>`, blocks `javascript:` URLs, and downgrades active renderer code fences (`mermaid`, `html`, `svg`, `math`) to `text` while keeping safe `https://` links and plain JSON values.

Steps:

- [x] accept: escape active HTML and javascript: links in Markdown while keeping JSON plain
- [x] accept: downgrade active renderer fences to text in Markdown

Metadata:

- Status: [implemented]
- Source: [`claim_security_test.go`](../claim_security_test.go) (`TestSecMarkdownSafety`)
- Tags: `markdown` `security`

## SEC-PARTIAL: Filtered or partial runs fail closed without modifying claims

Running `generate` or `check` on a subset of packages or with `-run` exits non-zero without altering committed reports.

Steps:

- [x] boundary: Go Toolchain
  - [x] reject: partial package subset on `generate`
  - [x] reject: partial package subset on `check`
- [x] boundary: CLI
  - [x] reject: narrowing `-run` flag on `generate`

Metadata:

- Status: [implemented]
- Source: [`claim_security_test.go`](../claim_security_test.go) (`TestSecPartialRunGuards`)
- Tags: `cli` `security`
- Diagrams: [Security](diagrams/security.md), [System](diagrams/system.md)
