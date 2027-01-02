# Claims Context

`go-claims` turns ordinary Go black-box acceptance tests into deterministic Markdown specifications, grounded Mermaid diagrams, and JSON reports.

Code holds details and `claims/` holds high-level intent, so start with [claims/README.md](README.md) to browse verified behavior and open work.

## Architectural Rationale

- **Stdlib-only core (`CGO_ENABLED=0`)**: Zero external dependencies avoid `go.sum` churn, version conflicts, and supply-chain exposure when added via `go get -tool`.
- **Test-stream aggregation over `TestMain`**: Consuming `go test -json` eliminates per-package `TestMain` boilerplate and runs race, coverage, and drift checks in one pass.
- **Small composable primitives**: A minimal root API lets callers build domain helpers in plain Go while optional subpackages hold protocol and toolchain adapters.
- **Grounded views and requirement links**: Execution views compile only from passing implemented claims, while `requirements.md` maps validated `Spec.Requires` edges.
- **Test-side scrubbing and confined writes**: Secrets and host paths are scrubbed before leaving `go test`, and ownership-tracked `os.Root` confinement protects unrelated files.
- **Git-first determinism and strict todo promotion**: Omitting volatile metadata keeps diffs clean, and failing unexpectedly passing todo specs stops stale markers from rotting.

## Agreed Assumptions

- **Go toolchain**: Targets Go 1.27+ stdlib APIs (`os.Root`, `encoding/json/v2`, and `testing.TB.Attr`).
- **Offline suites**: Claim tests run offline under `TZ=UTC` with scanner-safe synthetic fixtures and emit no timestamps or host paths.
- **Single-pass CI**: Consumers run `go tool go-claims check -race ./... -- -shuffle=on -cover` to verify races, coverage, and report drift together.

## Runtime & Safety Budgets

| Surface            | Cap                                                                                                                        |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------- |
| Text lengths       | 400 B single-line field, 4,000 B claim summary, 4,096 B raw capture before redaction                                       |
| Case evidence      | 100 steps (max depth 8), 50 records, 64 tags, 32 rules per item                                                            |
| Diagram facts      | 32 boundaries or entities, 64 attributes, relations, transitions, or messages per item                                     |
| Package graphs     | 128 packages, 512 edges, 64 policies or exceptions, 128 external dependencies                                              |
| Requirements       | 32 prerequisites per claim, 20 connected modules in overview graph, 32 nodes in module zoom                                |
| Markdown tables    | 240-rune row width or 256 KiB padded table ceiling before falling back to compact unpadded Markdown                        |
| Report warnings    | 32 KiB per generated `.md`, 64 KiB per generated `.json`, plus omitted dependency diagrams (non-fatal)                     |
| Runner diagnostics | 120 lines / 16 KiB test or build failure output (64 lines / 8 KiB per test), 24 lines / 4 KiB stderr, 512 coverage entries |

## Non-Goals

- No API-reference dumps, class/interface diagrams, DTO catalogs, screenshots, videos, latency histograms, or trend dashboards.
