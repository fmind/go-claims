# Architecture

System I/O boundaries, zero-dependency package layers, and confined runtime execution.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     2 |           2 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                            | Title                                                       | Source                                                                                           |
| ------------- | --------------------------------------------------------------------------------------------- | ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| [implemented] | [ARCH-BOUNDARIES](#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts) | CLI, Go toolchain, and storage boundaries enforce contracts | [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchSystemBoundaries`)       |
| [implemented] | [ARCH-LAYERS](#arch-layers-packages-follow-a-one-way-stdlib-only-layer-dag)                   | Packages follow a one-way stdlib-only layer DAG             | [`claim_architecture_test.go`](../claim_architecture_test.go) (`TestArchPackageLayersAndPolicy`) |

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
- Tags: `architecture`
- Diagrams: [Packages](diagrams/packages.md)
