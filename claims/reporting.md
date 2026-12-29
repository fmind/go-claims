# Reporting

Deterministic Markdown and JSON claim generation across packages, formats, and shuffled runs.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     5 |           5 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                                                    | Title                                                                                                       | Source                                                  |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- | ------------------------------------------------------- |
| [implemented] | [RPT-MULTIPKG](#rpt-multipkg-cross-package-go-test--json-streams-aggregate-into-one-deterministic-repository-report-without-testmain) | Cross-package `go test -json` streams aggregate into one deterministic repository report without `TestMain` | [`claim_reporting_test.go`](../claim_reporting_test.go) |
| [implemented] | [RPT-PAIRED](#rpt-paired-generating-claims-produces-markdown-in-claims-and-json-in-claimsjson-while-excluding-plain-tests)            | Generating claims produces Markdown in `claims/` and JSON in `claims/json/` while excluding plain tests     | [`claim_reporting_test.go`](../claim_reporting_test.go) |
| [implemented] | [RPT-PREVIEW](#rpt-preview-preview--run-renders-markdown-or-json-without-disk-writes-and--no-markdown-emits-json-only)                | `preview -run` renders Markdown or JSON without disk writes and `-no-markdown` emits JSON only              | [`claim_reporting_test.go`](../claim_reporting_test.go) |
| [implemented] | [RPT-PRUNE](#rpt-prune-regenerating-reports-prunes-removed-modules-while-preserving-contextmd-and-unowned-files)                      | Regenerating reports prunes removed modules while preserving `CONTEXT.md` and unowned files                 | [`claim_reporting_test.go`](../claim_reporting_test.go) |
| [implemented] | [RPT-DETERM](#rpt-determ-generated-markdown-and-json-files-are-byte-identical-across--shuffle-seeds)                                  | Generated Markdown and JSON files are byte-identical across `-shuffle` seeds                                | [`claim_reporting_test.go`](../claim_reporting_test.go) |

## RPT-MULTIPKG: Cross-package `go test -json` streams aggregate into one deterministic repository report without `TestMain`

The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.

Steps:

- [x] Generate claims across two separate packages in one module

Records:

- `packages_aggregated`: `2`

Status: [implemented] | Source: [`claim_reporting_test.go`](../claim_reporting_test.go) | Tags: `cli` `reporting`

## RPT-PAIRED: Generating claims produces Markdown in `claims/` and JSON in `claims/json/` while excluding plain tests

Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, and `check` detects drift without mutating disk.

Steps:

- [x] Generate reports for a project with both claim and plain unit tests

Records:

- `schema_version`: `2`

Status: [implemented] | Source: [`claim_reporting_test.go`](../claim_reporting_test.go) | Tags: `cli` `reporting`

## RPT-PREVIEW: `preview -run` renders Markdown or JSON without disk writes and `-no-markdown` emits JSON only

Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.

Steps:

- [x] Verify filtered Markdown and JSON preview write zero files and `-no-markdown` emits JSON only

Records:

- `preview_writes`: `0`
- `preview_formats`: `["markdown","json"]`

Status: [implemented] | Source: [`claim_reporting_test.go`](../claim_reporting_test.go) | Tags: `cli` `reporting`

## RPT-PRUNE: Regenerating reports prunes removed modules while preserving `CONTEXT.md` and unowned files

Removing a test file deletes only its previously owned report artifacts listed in `json/index.json`, leaving `CONTEXT.md` and custom notes intact.

Steps:

- [x] Generate two modules alongside CONTEXT.md and NOTES.md, then drop one module

Records:

- `pruned`: `drop`
- `preserved`: `["CONTEXT.md","NOTES.md"]`

Status: [implemented] | Source: [`claim_reporting_test.go`](../claim_reporting_test.go) | Tags: `reporting` `storage`

## Determinism & Parallel Runs

Verify byte-identical output across execution orders.

### RPT-DETERM: Generated Markdown and JSON files are byte-identical across `-shuffle` seeds

Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.

Steps:

- [x] Generate reports under multiple shuffle seeds and assert byte equality

Records:

- `seeds_compared`: `3`

Status: [implemented] | Source: [`claim_reporting_test.go`](../claim_reporting_test.go) | Tags: `determinism` `reporting`
