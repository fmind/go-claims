# Reporting

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Sequences

### Generate and verify synced claims

```mermaid
sequenceDiagram
  accTitle: Generate and verify synced claims
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant go_test_json as go test -json
  participant Report
  participant Storage
  participant CLI
  Developer->>+go_test_json: go test -json -count=1 ./...
  go_test_json-->>Developer: NDJSON event stream
  deactivate go_test_json
  Developer->>+Report: Generate(opts with Stdin)
  Report->>+Storage: write claims via os.Root
  Storage-->>Report: wrote claims/
  deactivate Storage
  Report-->>Developer: 1 module, 1 claim
  deactivate Report
  Developer->>+CLI: go-claims check ./...
  CLI-->>Developer: in sync
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `go test -json`, `Report`, `Storage`, `CLI`
- Messages: 8
- Proven by: [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift) ([`claim_reporting_test.go`](../../claim_reporting_test.go))

### Semantic diff against live tests and offline dirs

```mermaid
sequenceDiagram
  accTitle: Semantic diff against live tests and offline dirs
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  Developer->>+CLI: go-claims diff ./...
  CLI-->>Developer: no changes
  deactivate CLI
  Developer->>+CLI: go-claims diff ./...
  CLI-->>Developer: claim and entity deltas
  deactivate CLI
  Developer->>+CLI: go-claims diff -json ./...
  CLI-->>Developer: JSON delta (has_changes=true)
  deactivate CLI
  Developer->>+CLI: go-claims diff -base claims -head claims-head
  CLI-->>Developer: offline claim and entity deltas
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `CLI`
- Messages: 8
- Proven by: [RPT-DIFF](../reporting.md#rpt-diff-semantic-diff-reports-claim-and-diagram-deltas-offline) ([`claim_reporting_test.go`](../../claim_reporting_test.go))

### Verify drift detection without mutating disk

```mermaid
sequenceDiagram
  accTitle: Verify drift detection without mutating disk
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  Developer->>+CLI: go-claims check ./...
  CLI--xDeveloper: exit 1 (drift, disk unchanged)
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `CLI`
- Messages: 2
- Errors observed: 1
- Proven by: [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift) ([`claim_reporting_test.go`](../../claim_reporting_test.go))
