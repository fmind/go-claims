# Diagram Views

Grounded Mermaid diagram compilation across boundaries, packages, requirements, entities, states, and sequences.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     6 |           6 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                             | Title                                                                      | Source                                                                                          |
| ------------- | -------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| [implemented] | [VIEW-ENTITY-REL](#view-entity-rel-entity-descriptors-verify-keys-and-render-accurate-foreign-key-cardinality) | Entity descriptors verify keys and render accurate foreign-key cardinality | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsEntityKeysAndForeignKeyCardinality`) |
| [implemented] | [VIEW-GROUNDED](#view-grounded-diagrams-include-only-passing-implemented-claims)                               | Diagrams include only passing implemented claims                           | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsGroundedDiagramExclusion`)           |
| [implemented] | [VIEW-HTTPSEQ](#view-httpseq-sequences-and-httpseq-adapters-capture-http-flows-and-enforce-bounds)             | Sequences and httpseq adapters capture HTTP flows and enforce bounds       | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsHTTPSeqComposition`)                 |
| [implemented] | [VIEW-REQUIRES](#view-requires-specrequires-validates-claim-dags-and-emits-requirements-diagrams)              | Spec.Requires validates claim DAGs and emits requirements diagrams         | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsRequirementsGraphAndDiagram`)        |
| [implemented] | [VIEW-SDK](#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants)                               | Authoring structs enforce slug, ID, and parameter invariants               | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsAuthoringEntitiesAndConstraints`)    |
| [implemented] | [VIEW-STATES](#view-states-state-machines-verify-terminal-exits-unreached-states-and-closed-sets)              | State machines verify terminal exits, unreached states, and closed sets    | [`claim_views_test.go`](../claim_views_test.go) (`TestViewsStateMachineGuardsAndTerminal`)      |

## Dependencies

```mermaid
flowchart LR
  accTitle: Diagram Views Dependencies
  accDescr: Local claim dependencies and direct external prerequisites.
  VIEW_ENTITY_REL["VIEW-ENTITY-REL"]
  VIEW_GROUNDED["VIEW-GROUNDED"]
  VIEW_HTTPSEQ["VIEW-HTTPSEQ"]
  VIEW_REQUIRES["VIEW-REQUIRES"]
  VIEW_SDK["VIEW-SDK"]
  VIEW_STATES["VIEW-STATES"]
  subgraph ext_lifecycle["Lifecycle"]
    LIFE_STATES(["LIFE-STATES"])
  end
  subgraph ext_privacy["Privacy"]
    PRIV_REDACT(["PRIV-REDACT"])
  end
  subgraph ext_reporting["Reporting"]
    RPT_PAIRED(["RPT-PAIRED"])
  end
  VIEW_ENTITY_REL --> VIEW_GROUNDED
  VIEW_HTTPSEQ --> VIEW_GROUNDED
  VIEW_REQUIRES --> VIEW_SDK
  VIEW_STATES --> VIEW_GROUNDED
  VIEW_GROUNDED -.-> LIFE_STATES
  VIEW_HTTPSEQ -.-> PRIV_REDACT
  VIEW_REQUIRES -.-> LIFE_STATES
  VIEW_REQUIRES -.-> RPT_PAIRED
```

## VIEW-ENTITY-REL: Entity descriptors verify keys and render accurate foreign-key cardinality

Verified `claims.Rel[T]` foreign keys earn `FK` badges and emit many-to-one (`}o..||` or `}o..o|`), slice many-to-many (`}o..o{`), or strict zero-or-one (`|o..||` / `|o..o|`) cardinality for single-field unique keys (`PK`/`UK`), while composite-key FKs stay many-to-one and invalid declarations fail closed.

Steps:

- [x] accept: emit PK, UK, FK badges and accurate ER cardinality for foreign keys
- [x] reject: entities without fields, without constraints, or with mismatched FK types

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsEntityKeysAndForeignKeyCardinality`)
- Requires: [VIEW-GROUNDED](#view-grounded-diagrams-include-only-passing-implemented-claims)
- Tags: `diagrams` `sdk`

## VIEW-GROUNDED: Diagrams include only passing implemented claims

Facts emitted inside `todo` or runtime-`skipped` claims never enter `diagrams.json` or `claims/diagrams/`, while passing `implemented` facts compile cleanly.

Steps:

- [x] Exclude todo and runtime-skipped entities while compiling passing entities

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsGroundedDiagramExclusion`)
- Requires: [LIFE-STATES](lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)
- Tags: `diagrams`

## VIEW-HTTPSEQ: Sequences and httpseq adapters capture HTTP flows and enforce bounds

Optional `httpseq.WrapHandler` and `httpseq.WrapTransport` adapters compose on `Sequence.Call` to capture 2xx and 5xx HTTP flows, support `seq.Stop()` and secret redaction, and fail closed when a sequence records zero messages.

Steps:

- [x] accept: capture 2xx and 5xx HTTP flows, freeze with Stop, and scrub credentials
- [x] reject: empty sequences with zero messages on passing claims

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsHTTPSeqComposition`)
- Requires: [PRIV-REDACT](privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed), [VIEW-GROUNDED](#view-grounded-diagrams-include-only-passing-implemented-claims)
- Tags: `diagrams` `http`

## VIEW-REQUIRES: Spec.Requires validates claim DAGs and emits requirements diagrams

Declaring `Spec.Requires` compiles a compact module-level dependency `flowchart LR` in `claims/diagrams/requirements.md` and per-module `## Dependencies` zoom diagrams in `claims/<module>.md` with clickable cross-module links while failing closed on unknown targets, cycles, and `implemented` claims requiring unfinished prerequisites.

Steps:

- [x] accept: compile module overview and per-module Requires zoom diagrams with clickable traceability links
- [x] reject: unknown targets, dependency cycles, and implemented claims requiring todo specs

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsRequirementsGraphAndDiagram`)
- Requires: [LIFE-STATES](lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items), [RPT-PAIRED](reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [VIEW-SDK](#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants)
- Tags: `diagrams` `reporting` `sdk`

## VIEW-SDK: Authoring structs enforce slug, ID, and parameter invariants

Public authoring types (`Module`, `Spec`, `Case`) project explicit domain fields and reject reserved slugs, duplicate claim IDs, blank titles, and non-JSON parameters.

Steps:

- [x] entity: Module
  - [x] reject: reserved module slugs like readme or index
- [x] entity: Spec
  - [x] reject: duplicate claim ID
  - [x] reject: blank claim title
  - [x] reject: self-referential or invalid required claim IDs
- [x] entity: Case
  - [x] reject: unsupported non-JSON struct params

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsAuthoringEntitiesAndConstraints`)
- Tags: `diagrams` `sdk`
- Diagrams: [SDK](diagrams/sdk.md)

## VIEW-STATES: State machines verify terminal exits, unreached states, and closed sets

State diagrams record terminal `End` transitions, `RejectErr` guards, and unreached declared states while failing closed on undeclared states, mutated rejected states, or unused observers.

Steps:

- [x] accept: record terminal exits, RejectErr guards, and unreached declared states
- [x] reject: undeclared states, unused observers, and mutated rejected states

Metadata:

- Status: [implemented]
- Source: [`claim_views_test.go`](../claim_views_test.go) (`TestViewsStateMachineGuardsAndTerminal`)
- Requires: [VIEW-GROUNDED](#view-grounded-diagrams-include-only-passing-implemented-claims)
- Tags: `diagrams` `sdk`
