# Privacy

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Sequences

### Harvest transient and panic secrets before emission

```mermaid
sequenceDiagram
  accTitle: Harvest transient and panic secrets before emission
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  participant go_test_json as go test -json
  Developer->>+CLI: go-claims generate -draft -test-json ./...
  CLI-->>Developer: scrubbed stream, reason, and sibling params
  deactivate CLI
  Developer->>+go_test_json: go test -json ./... (panic authErr)
  go_test_json--xDeveloper: redacted panic output (***)
  deactivate go_test_json
```

Metadata:

- Participants: `Developer`, `CLI`, `go test -json`
- Messages: 4
- Errors observed: 1
- Proven by: [PRIV-TRANSIENT](../privacy.md#priv-transient-transient-secrets-scrub-failure-reasons-sibling-params-and-panics) ([`claim_privacy_test.go`](../../claim_privacy_test.go))

### Scrub sensitive test evidence before emission

```mermaid
sequenceDiagram
  accTitle: Scrub sensitive test evidence before emission
  accDescr: Single-branch runtime messages captured from real execution in passing claims.
  participant Developer
  participant CLI
  Developer->>+CLI: go-claims generate -test-json ./...
  CLI-->>Developer: scrubbed stream and claims/
  deactivate CLI
```

Metadata:

- Participants: `Developer`, `CLI`
- Messages: 2
- Proven by: [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed) ([`claim_privacy_test.go`](../../claim_privacy_test.go))
