# Diagram Views

Grounded Mermaid diagram compilation across boundaries, packages, entities, states, and sequences.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     3 |           3 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                       | Title                                                           | Source                                                                                       |
| ------------- | ---------------------------------------------------------------------------------------- | --------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| [implemented] | [VIEW-GROUNDED](#view-grounded-diagrams-include-only-passing-implemented-claims)         | Diagrams include only passing implemented claims                | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsGroundedDiagramExclusion`)        |
| [implemented] | [VIEW-HTTPSEQ](#view-httpseq-httpseq-wraps-http-handlers-and-transports-on-sequencecall) | `httpseq` wraps HTTP handlers and transports on `Sequence.Call` | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsHTTPSeqComposition`)              |
| [implemented] | [VIEW-SDK](#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants)         | Authoring structs enforce slug, ID, and parameter invariants    | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsAuthoringEntitiesAndConstraints`) |

## VIEW-GROUNDED: Diagrams include only passing implemented claims

Facts emitted inside `todo` or runtime-`skipped` claims never enter `diagrams.json` or `claims/diagrams/`, while passing `implemented` facts compile cleanly.

Steps:

- [x] accept: exclude todo and runtime-skipped entities while compiling passing entities

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsGroundedDiagramExclusion`)
- Tags: `diagrams`

## VIEW-HTTPSEQ: `httpseq` wraps HTTP handlers and transports on `Sequence.Call`

Optional `httpseq.WrapHandler` and `httpseq.WrapTransport` adapters compose purely on `Sequence.Call` to capture live HTTP request and response flows without sharing one sequence across an async TCP hop.

Steps:

- [x] accept: capture client and server HTTP hops into grounded Mermaid sequences

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsHTTPSeqComposition`)
- Tags: `diagrams` `http`

## VIEW-SDK: Authoring structs enforce slug, ID, and parameter invariants

Public authoring types (`Module`, `Spec`, `Case`) project explicit domain fields and reject reserved slugs, duplicate claim IDs, blank titles, and non-JSON parameters.

Steps:

- [x] entity: Module
  - [x] reject: reserved module slugs like readme or index
- [x] entity: Spec
  - [x] reject: duplicate claim ID
  - [x] reject: blank claim title
- [x] entity: Case
  - [x] reject: unsupported non-JSON struct params

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsAuthoringEntitiesAndConstraints`)
- Tags: `diagrams` `sdk`
- Diagrams: [SDK](diagrams/sdk.md)
