# Claims Context

`go-claims` turns ordinary Go black-box acceptance tests into deterministic Markdown specifications, grounded Mermaid diagrams, and Schema v3 JSON.

Code is for details and `claims/` is for high-level understanding. Start with [claims/README.md](README.md) to browse verified behavior and open work.

## Architectural Rationale

- **Stdlib-only core (`CGO_ENABLED=0`)**: Consumer repositories import both the library and the CLI tool via `go get -tool`, so keeping zero external dependencies prevents transitive `go.sum` churn, version conflicts, and supply-chain exposure downstream.
- **Test-stream aggregation over `TestMain`**: Consuming Go's native `go test -json` event stream eliminates per-package `TestMain` boilerplate and lets CI run race checks, coverage, and claims verification in one pass.
- **Small composable primitives over domain shortcuts**: Keeping the root API small lets projects derive domain helpers in plain Go while pushing protocol and toolchain integrations into optional subpackages.
- **Execution-grounded views only**: Diagrams compile strictly from passing implemented claims across five GitHub-safe Mermaid views (boundaries, packages, entities, states, and sequences). Unfinished or failing work stays isolated in open-item tracking so architecture visuals never drift from reality.
- **Test-side scrubbing and confined writes**: Sensitive values and host paths are removed before events leave `go test` so secrets never hit CI logs, and ownership-tracked repo confinement prevents clobbering unrelated files.
- **Git-first determinism and strict `todo` promotion**: Omitting volatile runtime metadata keeps diffs noise-free in version control, and failing unexpectedly passing `todo` specs prevents stale planned markers from rotting.

## Agreed Assumptions

- **Go stdlib baseline**: Targets Go 1.27+ stdlib primitives (`os.Root`, `encoding/json/v2`, and `testing.TB.Attr`) without cgo or third-party runtime dependencies.
- **Offline deterministic suites**: All claim tests run offline under `TZ=UTC` with scanner-safe synthetic fixtures and emit no timestamps or host-specific paths.
- **Single-pass CI verification**: Repositories run `go tool go-claims check -race ./... -- -shuffle=on -cover` to verify race safety, test coverage, and zero report drift together.

## Runtime & Safety Budgets

| Surface         | Cap                                                                                        |
| --------------- | ------------------------------------------------------------------------------------------ |
| Text lengths    | `400` B single-line field, `4,000` B claim summary, `4,096` B raw capture before redaction |
| Case evidence   | `100` steps (max depth `8`), `50` records, `64` tags, `32` rules per item                  |
| Diagram facts   | `32` boundaries or entities, `64` attributes, relations, transitions, or messages per item |
| Package graphs  | `128` packages, `512` edges, `64` policies or exceptions, `128` external dependencies      |
| Markdown tables | `256 KiB` padded table ceiling before falling back to compact unpadded Markdown            |

## Non-Goals

- No API-reference dumps, class/interface diagrams, DTO catalogs, screenshots, videos, latency histograms, or trend dashboards.
- No hand-edited generated files under `claims/` (keep rationale, trade-offs, budgets, and external assumptions here in `CONTEXT.md`).
