# Security

Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and partial-run guards.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     3 |           3 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                                                         | Title                                                                                                               | Source                                                |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------- |
| [implemented] | [SEC-CONFINE](#sec-confine-output-directories-stay-confined-via-osroot-refuse-symlinks-and-unowned-overwrites-and-reject-tampered-indexes) | Output directories stay confined via `os.Root`, refuse symlinks and unowned overwrites, and reject tampered indexes | [`claim_security_test.go`](../claim_security_test.go) |
| [implemented] | [SEC-MARKDOWN](#sec-markdown-hostile-html-images-and-non-https-links-are-neutralized-in-markdown-while-json-stays-plain)                   | Hostile HTML, images, and non-HTTPS links are neutralized in Markdown while JSON stays plain                        | [`claim_security_test.go`](../claim_security_test.go) |
| [implemented] | [SEC-PARTIAL](#sec-partial-filtered-or-partial-runs-refuse-to-overwrite-claims-under-generate-and-fail-closed-under-check)                 | Filtered or partial runs refuse to overwrite `claims/` under `generate` and fail closed under `check`               | [`claim_security_test.go`](../claim_security_test.go) |

## SEC-CONFINE: Output directories stay confined via `os.Root`, refuse symlinks and unowned overwrites, and reject tampered indexes

All file operations run through `os.Root` with `Lstat` checks, failing closed on escaping `-dir` paths, symlinks, unowned files, and path-traversal index entries.

Steps:

- [x] Reject escaping and symlinked `-dir` values
- [x] Refuse overwriting unowned files and tampered index.json entries

Records:

- `symlink_rejected`: `true`
- `tampered_index`: `rejected`

Status: [implemented] | Source: [`claim_security_test.go`](../claim_security_test.go) | Tags: `security` `storage`

## SEC-MARKDOWN: Hostile HTML, images, and non-HTTPS links are neutralized in Markdown while JSON stays plain

Markdown rendering escapes raw tags like `<script>` and blocks `javascript:` URLs while keeping safe `https://` links and leaving JSON values unescaped.

Steps:

- [x] Verify active HTML and JS links are escaped in Markdown while JSON stays unescaped

Records:

- `html_escaped`: `true`
- `json_plain`: `true`

Status: [implemented] | Source: [`claim_security_test.go`](../claim_security_test.go) | Tags: `markdown` `security`

## SEC-PARTIAL: Filtered or partial runs refuse to overwrite `claims/` under `generate` and fail closed under `check`

Running `generate` or `check` on a subset of packages or with `-run` exits non-zero without altering committed reports.

Steps:

- [x] Generate baseline across two packages and verify partial runs are rejected

Records:

- `partial_write`: `refused`
- `partial_check`: `failed`

Status: [implemented] | Source: [`claim_security_test.go`](../claim_security_test.go) | Tags: `cli` `security`
