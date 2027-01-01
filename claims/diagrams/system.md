# System

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Boundaries

```mermaid
flowchart LR
  accTitle: System boundaries
  accDescr: Runtime-verified inbound actors, external services, and data stores grounded in passing claims.
  system["go-claims"]
  in_Developer_CI(["Developer / CI"])
  in_Developer_CI -->|"CLI"| system
  ext_go_test_list_mod["go test / list / mod"]
  system -.->|"Go Toolchain (subprocess)"| ext_go_test_list_mod
  store_Local_Repository[("Local Repository")]
  system -->|"Claims Storage (os.Root)"| store_Local_Repository
  style ext_go_test_list_mod fill:none,stroke-dasharray:5 3
```

| Kind       | Name           | Peer                 | Transport    | Capabilities                                                        | Verified Rules                                                                                                                                                                                                                                                | Proven by                                                                                                                                                                                                                                                                                                                                              |
| ---------- | -------------- | -------------------- | ------------ | ------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `inbound`  | CLI            | Developer / CI       | `CLI`        | `check`, `diff`, `generate`, `help`, `preview`, `schema`, `version` | accept: prints schema and version cleanly; reject: narrowing `-run` flag on `generate`; reject: unknown command exits with usage code 2                                                                                                                       | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts) ([`claim_architecture_test.go`](../../claim_architecture_test.go)), [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims) ([`claim_security_test.go`](../../claim_security_test.go)) |
| `outbound` | Go Toolchain   | go test / list / mod | `subprocess` |                                                                     | accept: runs go list scope and streams go test -json events; reject: partial package subset on `check`; reject: partial package subset on `generate`                                                                                                          | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts) ([`claim_architecture_test.go`](../../claim_architecture_test.go)), [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims) ([`claim_security_test.go`](../../claim_security_test.go)) |
| `store`    | Claims Storage | Local Repository     | `os.Root`    |                                                                     | accept: writes reports atomically and reads claims/json/ on check; reject: escaping `-dir` outside repository root; reject: overwriting unowned files; reject: symlinked `-dir` output directory; reject: tampered `index.json` entries without mutating disk | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts) ([`claim_architecture_test.go`](../../claim_architecture_test.go)), [SEC-CONFINE](../security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering) ([`claim_security_test.go`](../../claim_security_test.go))       |
