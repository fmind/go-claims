# Reporting

Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     6 |           6 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                           | Title                                                              | Source                                                                                             |
| ------------- | -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------- |
| [implemented] | [RPT-DIFF](#rpt-diff-semantic-diff-reports-claim-and-diagram-deltas-offline)                 | Semantic diff reports claim and diagram deltas offline             | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptSemanticDiff`)                    |
| [implemented] | [RPT-MULTIPKG](#rpt-multipkg-cross-package-test-streams-aggregate-cleanly-without-testmain)  | Cross-package test streams aggregate cleanly without `TestMain`    | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptMultiPackageAggregation`)         |
| [implemented] | [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift) | Generate writes paired Markdown and JSON while check detects drift | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPairedMarkdownAndJSON`)           |
| [implemented] | [RPT-PREVIEW](#rpt-preview-preview-avoids-disk-writes-and--no-markdown-emits-json-only)      | `preview` avoids disk writes and `-no-markdown` emits JSON only    | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPreviewAndFormats`)               |
| [implemented] | [RPT-PRUNE](#rpt-prune-regeneration-prunes-removed-modules-while-preserving-unowned-files)   | Regeneration prunes removed modules while preserving unowned files | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPrunePreservesContextAndUnowned`) |
| [implemented] | [RPT-DETERM](#rpt-determ-generated-reports-are-byte-identical-across--shuffle-seeds)         | Generated reports are byte-identical across `-shuffle` seeds       | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptDeterminismAcrossShuffle`)        |

## RPT-DIFF: Semantic diff reports claim and diagram deltas offline

Diffing compares committed `claims/json/` against live tests or two explicit report directories in Markdown or JSON without invoking git subprocesses.

Steps:

- [x] Report added, removed, status-changed, and edited claims plus diagram deltas against live tests
- [x] Compare two explicit report directories offline via `-base` and `-head`

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptSemanticDiff`)
- Tags: `cli` `reporting`
- Diagrams: [Reporting](diagrams/reporting.md)

## RPT-MULTIPKG: Cross-package test streams aggregate cleanly without `TestMain`

The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.

Steps:

- [x] accept: aggregate claims from separate packages into one index without TestMain

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptMultiPackageAggregation`)
- Tags: `cli` `reporting`

## RPT-PAIRED: Generate writes paired Markdown and JSON while check detects drift

Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, excluding plain unit tests, while `check` detects drift without mutating disk.

Steps:

- [x] Generate paired Markdown and Schema v3 JSON reports while excluding plain unit tests
- [x] Verify `check` passes in sync and reports unified diffs on drift without modifying disk

Records:

- `schema_version`: `3`

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPairedMarkdownAndJSON`)
- Tags: `cli` `reporting`
- Diagrams: [Reporting](diagrams/reporting.md)

## RPT-PREVIEW: `preview` avoids disk writes and `-no-markdown` emits JSON only

Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.

Steps:

- [x] reject: unsupported preview formats
- [x] Render filtered Markdown or JSON previews without writes and generate JSON-only reports

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPreviewAndFormats`)
- Tags: `cli` `reporting`

## RPT-PRUNE: Regeneration prunes removed modules while preserving unowned files

Removing a test file deletes only its previously owned report artifacts listed in `json/index.json`, leaving `CONTEXT.md` and custom notes intact.

Steps:

- [x] accept: prune removed modules while preserving CONTEXT.md and custom files

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPrunePreservesContextAndUnowned`)
- Tags: `reporting` `storage`

## Determinism & Parallel Runs

Verify byte-identical output across execution orders.

### RPT-DETERM: Generated reports are byte-identical across `-shuffle` seeds

Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.

Steps:

- [x] accept: emit byte-identical Markdown and JSON across three -shuffle seeds

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptDeterminismAcrossShuffle`)
- Tags: `determinism` `reporting`
