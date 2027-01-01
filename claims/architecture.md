# Architecture

System I/O boundaries, zero-dependency package layers, and confined runtime execution.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     3 |           3 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                             | Title                                                                        | Source                                                                                           |
| ------------- | -------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| [implemented] | [ARCH-BOUNDARIES](#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts)                  | CLI, Go toolchain, and storage boundaries enforce contracts                  | [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchSystemBoundaries`)       |
| [implemented] | [ARCH-LAYERS](#arch-layers-packages-follow-a-one-way-stdlib-only-layer-dag)                                    | Packages follow a one-way stdlib-only layer DAG                              | [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchPackageLayersAndPolicy`) |
| [implemented] | [ARCH-PKG-POLICY](#arch-pkg-policy-package-checks-reject-layer-violations-forbidden-deps-and-external-imports) | Package checks reject layer violations, forbidden deps, and external imports | [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchPackagesPolicyGuards`)   |

## Dependencies

```mermaid
flowchart LR
  accTitle: Architecture Dependencies
  accDescr: Local claim dependencies and direct external prerequisites.
  ARCH_LAYERS["ARCH-LAYERS"]
  ARCH_PKG_POLICY["ARCH-PKG-POLICY"]
  ARCH_LAYERS --> ARCH_PKG_POLICY
```

## ARCH-BOUNDARIES: CLI, Go toolchain, and storage boundaries enforce contracts

Every inbound, outbound, and storage boundary of `go-claims` is proved through live accept and reject rules against real temp repositories.

Steps:

- [x] boundary: CLI
  - [x] discover: CLI
  - [x] accept: prints schema and version cleanly
  - [x] reject: unknown command exits with usage code 2
- [x] boundary: Go Toolchain
  - [x] accept: runs go list scope and streams go test -json events
- [x] boundary: Claims Storage
  - [x] accept: writes reports atomically and reads claims/json/ on check

Metadata:

- Status: [implemented]
- Source: [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchSystemBoundaries`)
- Tags: `architecture` `cli` `storage`
- Diagrams: [System](diagrams/system.md)

## ARCH-LAYERS: Packages follow a one-way stdlib-only layer DAG

All production packages stay strictly acyclic from `cmd/go-claims` down to `internal/sanitize` with zero external dependencies, keeping the root SDK transitively free of `os/exec`, `net/http`, and `go/parser`, and keeping `httpseq` free of `internal/` imports.

Steps:

- [x] packages: Package Architecture

Metadata:

- Status: [implemented]
- Source: [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchPackageLayersAndPolicy`)
- Requires: [ARCH-PKG-POLICY](#arch-pkg-policy-package-checks-reject-layer-violations-forbidden-deps-and-external-imports)
- Tags: `architecture`
- Diagrams: [Packages](diagrams/packages.md)

## ARCH-PKG-POLICY: Package checks reject layer violations, forbidden deps, and external imports

Package architecture checks fail closed on upward or unclassified layer imports, forbidden direct or transitive dependencies, and unapproved external packages while supporting explicit peer imports.

Steps:

- [x] reject: upward layer imports and unclassified packages
- [x] reject: forbidden direct imports and transitive dependencies
- [x] reject: unapproved external dependencies
- [x] accept: explicit peer imports and layer exceptions pass cleanly

Metadata:

- Status: [implemented]
- Source: [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchPackagesPolicyGuards`)
- Tags: `architecture` `diagrams`
