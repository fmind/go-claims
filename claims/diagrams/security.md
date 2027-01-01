# Security

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Sequences

### Reject partial runs without modifying claims

```mermaid
sequenceDiagram
  accTitle: Reject partial runs without modifying claims
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  Developer->>+CLI: go-claims generate ./pkg/a
  CLI--xDeveloper: rejected partial run (disk unchanged)
  deactivate CLI
  Developer->>+CLI: go-claims check ./pkg/a
  CLI--xDeveloper: rejected partial run (disk unchanged)
  deactivate CLI
  Developer->>+CLI: go-claims generate ./... -- -run TestA
  CLI--xDeveloper: rejected -run (disk unchanged)
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `CLI`
- Messages: 6
- Errors observed: 3
- Proven by: [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims) ([`claim_security_test.go`](../../claim_security_test.go))

### Reject tampered index without mutating disk

```mermaid
sequenceDiagram
  accTitle: Reject tampered index without mutating disk
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  Developer->>+CLI: go-claims generate ./...
  CLI--xDeveloper: rejected invalid index.json (disk unchanged)
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `CLI`
- Messages: 2
- Errors observed: 1
- Proven by: [SEC-CONFINE](../security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering) ([`claim_security_test.go`](../../claim_security_test.go))
