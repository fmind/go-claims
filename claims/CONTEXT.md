# Claims Context

`go-claims` turns ordinary Go black-box acceptance tests into deterministic Markdown specifications, grounded Mermaid diagrams, and Schema v3 JSON.

Code is for details and `claims/` is for high-level understanding. Start with [claims/README.md](README.md) to browse verified behavior and open work.

## Architectural Rationale

- **Stdlib-only core (`CGO_ENABLED=0`)**: Consumer repositories import both the library and the CLI tool via `go get -tool`, so keeping zero external dependencies prevents transitive `go.sum` churn, version conflicts, and supply-chain exposure downstream.
- **Test-stream aggregation over `TestMain`**: Consuming Go's native `go test -json` event stream eliminates per-package `TestMain` boilerplate and lets CI run race checks, coverage, and claims verification in one pass.
- **Small composable primitives over domain shortcuts**: Keeping the root API small lets projects derive domain helpers in plain Go while pushing protocol and toolchain integrations into optional subpackages.
- **Execution-grounded views only**: Diagrams compile strictly from passing implemented claims across five GitHub-safe Mermaid views (`boundaries`, `packages`, `entities`, `states`, and `sequences`) rendered with `flowchart`, `erDiagram`, `stateDiagram-v2`, and `sequenceDiagram` so architecture visuals stay portable and never drift from reality, while unfinished or failing work stays isolated in open-item tracking.
- **Test-side scrubbing and confined writes**: Sensitive values and host paths are removed before events leave `go test` so secrets never hit CI logs, and ownership-tracked repo confinement prevents clobbering unrelated files.
- **Git-first determinism and strict `todo` promotion**: Omitting volatile runtime metadata keeps diffs noise-free in version control, and failing unexpectedly passing `todo` specs prevents stale planned markers from rotting.

## Non-Goals

- No API-reference dumps, class/interface diagrams, DTO catalogs, screenshots, videos, latency histograms, or trend dashboards.
- No hand-edited generated files under `claims/` (keep rationale, trade-offs, and external assumptions here in `CONTEXT.md`).
