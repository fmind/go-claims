# Reporting

Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     7 |           7 |    0 |       0 |      0 |

## Overview

| Status | ID | Title | Source |
| --- | --- | --- | --- |
| [implemented] | [RPT-DIAGNOSTICS](#rpt-diagnostics-single-pass-cli-surfaces-coverage-failure-diagnostics-and-scaling-warnings) | Single-pass CLI surfaces coverage, failure diagnostics, and scaling warnings | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptCoverageDiagnosticsAndScalingWarnings`) |
| [implemented] | [RPT-DIFF](#rpt-diff-semantic-diff-reports-claim-and-diagram-deltas-offline) | Semantic diff reports claim and diagram deltas offline | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptSemanticDiff`) |
| [implemented] | [RPT-MULTIPKG](#rpt-multipkg-cross-package-test-streams-aggregate-cleanly-without-testmain) | Cross-package test streams aggregate cleanly without TestMain | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptMultiPackageAggregation`) |
| [implemented] | [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift) | Generate writes paired Markdown and JSON while check detects drift | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPairedMarkdownAndJSON`) |
| [implemented] | [RPT-PREVIEW](#rpt-preview-preview-skips-disk-writes-and-json-only-mode-omits-markdown) | Preview skips disk writes and JSON-only mode omits Markdown | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPreviewAndFormats`) |
| [implemented] | [RPT-PRUNE](#rpt-prune-regeneration-prunes-removed-modules-while-preserving-unowned-files) | Regeneration prunes removed modules while preserving unowned files | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPrunePreservesContextAndUnowned`) |
| [implemented] | [RPT-DETERM](#rpt-determ-generated-reports-stay-byte-identical-across-shuffled-test-runs) | Generated reports stay byte-identical across shuffled test runs | [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptDeterminismAcrossShuffle`) |

## Dependencies

```mermaid
flowchart LR
  accTitle: Reporting Dependencies
  accDescr: Local claim dependencies and direct external prerequisites.
  RPT_DETERM["RPT-DETERM"]
  RPT_DIAGNOSTICS["RPT-DIAGNOSTICS"]
  RPT_DIFF["RPT-DIFF"]
  RPT_MULTIPKG["RPT-MULTIPKG"]
  RPT_PAIRED["RPT-PAIRED"]
  RPT_PREVIEW["RPT-PREVIEW"]
  RPT_PRUNE["RPT-PRUNE"]
  subgraph ext_architecture["Architecture"]
    ARCH_BOUNDARIES(["ARCH-BOUNDARIES"])
  end
  subgraph ext_lifecycle["Lifecycle"]
    LIFE_STATES(["LIFE-STATES"])
  end
  subgraph ext_privacy["Privacy"]
    PRIV_REDACT(["PRIV-REDACT"])
  end
  subgraph ext_security["Security"]
    SEC_CONFINE(["SEC-CONFINE"])
  end
  RPT_DETERM --> RPT_PAIRED
  RPT_DIAGNOSTICS --> RPT_PAIRED
  RPT_DIFF --> RPT_PAIRED
  RPT_MULTIPKG --> RPT_PAIRED
  RPT_PREVIEW --> RPT_PAIRED
  RPT_PRUNE --> RPT_PAIRED
  RPT_PAIRED -.-> ARCH_BOUNDARIES
  RPT_PAIRED -.-> LIFE_STATES
  RPT_PAIRED -.-> PRIV_REDACT
  RPT_PRUNE -.-> SEC_CONFINE
```

## RPT-DIAGNOSTICS: Single-pass CLI surfaces coverage, failure diagnostics, and scaling warnings

Passing `-cover` prints per-package coverage lines in plain mode and JSON summaries without altering `-test-json`, failing tests print bounded scrubbed diagnostics to stderr, and oversized reports or omitted dependency diagrams emit non-fatal scaling warnings.

Steps:

- [x] Print package coverage lines in plain mode and bounded diagnostics on failing runs
- [x] Emit non-fatal scaling warnings when reports exceed size budgets or omit diagrams

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptCoverageDiagnosticsAndScalingWarnings`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)
- Tags: `cli` `reporting`

## RPT-DIFF: Semantic diff reports claim and diagram deltas offline

Diffing compares committed `claims/json/` against live tests or two explicit report directories in Markdown or JSON without invoking git subprocesses.

Steps:

- [x] Report added, removed, status-changed, and edited claims plus diagram deltas against live tests
- [x] Compare two explicit report directories offline via `-base` and `-head`

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptSemanticDiff`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)
- Tags: `cli` `reporting`

## RPT-MULTIPKG: Cross-package test streams aggregate cleanly without TestMain

The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.

Steps:

- [x] Aggregate claims from separate packages into one index without TestMain

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptMultiPackageAggregation`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)
- Tags: `cli` `reporting`

## RPT-PAIRED: Generate writes paired Markdown and JSON while check detects drift

Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, omitting `diagrams/` when zero semantic views or `Requires` links exist, while `check` detects drift without mutating disk.

Steps:

- [x] Generate paired Markdown and JSON reports while excluding plain unit tests
- [x] Verify check passes in sync and reports unified diffs on drift without modifying disk

Records:

- `schema_version`: `5`

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPairedMarkdownAndJSON`)
- Requires: [ARCH-BOUNDARIES](architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts), [LIFE-STATES](lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items), [PRIV-REDACT](privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)
- Tags: `cli` `reporting`

## RPT-PREVIEW: Preview skips disk writes and JSON-only mode omits Markdown

Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.

Steps:

- [x] reject: unsupported preview formats
- [x] Render filtered Markdown or JSON previews without writes and generate JSON-only reports

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPreviewAndFormats`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)
- Tags: `cli` `reporting`

## RPT-PRUNE: Regeneration prunes removed modules while preserving unowned files

Removing a test file deletes only its previously owned report artifacts listed in `json/index.json`, leaving `CONTEXT.md` and custom notes intact.

Steps:

- [x] Prune removed modules while preserving CONTEXT.md and custom files

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptPrunePreservesContextAndUnowned`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [SEC-CONFINE](security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering)
- Tags: `reporting` `storage`

## Determinism & Parallel Runs

Verify byte-identical output across execution orders.

### RPT-DETERM: Generated reports stay byte-identical across shuffled test runs

Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.

Steps:

- [x] Emit byte-identical Markdown and JSON across three -shuffle seeds

Metadata:

- Status: [implemented]
- Source: [`claim_reporting_test.go`](../claim_reporting_test.go) (`TestRptDeterminismAcrossShuffle`)
- Requires: [RPT-PAIRED](#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)
- Tags: `determinism` `reporting`
