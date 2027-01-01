# Packages

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Package Architecture

Metadata:

- Packages: 11
- Direct imports: 20 (12 shown after transitive reduction)
- Proven by: [ARCH-LAYERS](../architecture.md#arch-layers-packages-follow-a-one-way-stdlib-only-layer-dag) ([`claim_architecture_test.go`](../../claim_architecture_test.go))
- Verified policies: `forbid deps . -> go/parser`, `forbid deps . -> net/http`, `forbid deps . -> os/exec`, `forbid httpseq -> internal/...`, `strict acyclic layers`, `zero external dependencies`

```mermaid
flowchart TB
  accTitle: Package Architecture
  accDescr: Transitive reduction of the verified acyclic Go package dependency graph.
  subgraph layer_5["L5: CLI Entrypoint"]
    cmd_go_claims["cmd/go-claims"]
  end
  subgraph layer_4["L4: CLI Frontend"]
    internal_cli["internal/cli"]
  end
  subgraph layer_3["L3: Public Adapters"]
    httpseq["httpseq"]
    packages["packages"]
    report["report"]
  end
  subgraph layer_2["L2: SDK and Engines"]
    root_pkg["root (.)"]
    internal_render["internal/render"]
    internal_runner["internal/runner"]
    internal_storage["internal/storage"]
  end
  subgraph layer_1["L1: Data Model"]
    internal_model["internal/model"]
  end
  subgraph layer_0["L0: Sanitization"]
    internal_sanitize["internal/sanitize"]
  end
  cmd_go_claims --> internal_cli
  internal_cli --> report
  httpseq --> root_pkg
  packages --> root_pkg
  report --> internal_render
  report --> internal_runner
  report --> internal_storage
  root_pkg --> internal_model
  internal_render --> internal_model
  internal_runner --> internal_model
  internal_storage --> internal_model
  internal_model --> internal_sanitize
```

| Layer                | Package             | Description                                                                                                                                                                       |
| -------------------- | ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| L5 (CLI Entrypoint)  | `cmd/go-claims`     | Command go-claims runs Go black-box acceptance tests and emits deterministic, redacted Markdown and JSON living specifications.                                                   |
| L4 (CLI Frontend)    | `internal/cli`      | Package cli implements the thin command-line frontend for go-claims.                                                                                                              |
| L3 (Public Adapters) | `httpseq`           | Package httpseq wraps net/http handlers and transports to record execution-grounded sequence diagrams on top of `claims.Sequence.Call`.                                           |
| L3 (Public Adapters) | `packages`          | Package packages verifies Go production package dependency DAGs, layers, direct/transitive import bans, and external dependency boundaries with zero external dependencies.       |
| L3 (Public Adapters) | `report`            | Package report runs Go test suites (or parses go test -json streams) and generates, verifies, diffs, or previews deterministic Schema v3 JSON and Markdown living specifications. |
| L2 (SDK and Engines) | `.`                 | Package claims turns ordinary Go black-box acceptance tests into deterministic, redacted Markdown and JSON living specifications.                                                 |
| L2 (SDK and Engines) | `internal/render`   | Package render implements pure deterministic Markdown and JSON report renderers.                                                                                                  |
| L2 (SDK and Engines) | `internal/runner`   | Package runner executes go test -json, extracts claim attributes, and enforces full-run safety.                                                                                   |
| L2 (SDK and Engines) | `internal/storage`  | Package storage provides os.Root-confined atomic writes, ownership pruning, and drift checking.                                                                                   |
| L1 (Data Model)      | `internal/model`    | Package model defines deterministic data structures and aggregation for go-claims reports.                                                                                        |
| L0 (Sanitization)    | `internal/sanitize` | Package sanitize provides eager secret redaction, path scrubbing, Unicode stripping, and value normalization.                                                                     |
