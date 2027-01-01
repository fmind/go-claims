# SDK

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Entities

```mermaid
erDiagram
  accTitle: SDK entities
  accDescr: Verified domain entities, proven keys, and relationships grounded in passing claims.
  Case {
    string Name
    map Params
    string Status
    string[] Tags
  }
  Module {
    string Slug
    string Title
    string Description
  }
  Spec {
    string ID PK
    string Title
    string Status
    string[] Tags
    string[] Requires
  }
```

| Entity   | Description                                         | Proven by                                                                                   |
| -------- | --------------------------------------------------- | ------------------------------------------------------------------------------------------- |
| `Case`   | Parameterized sub-case metadata inside a claim.     | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) |
| `Module` | Shared report-level metadata for a suite of claims. | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) |
| `Spec`   | Behavioral claim specification metadata.            | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) |

### Verified Constraints

| Entity   | Fields     | Key  | Kind     | Rule                                           |
| -------- | ---------- | ---- | -------- | ---------------------------------------------- |
| `Case`   | `Params`   |      | `reject` | unsupported non-JSON struct params             |
| `Module` | `Slug`     |      | `reject` | reserved module slugs like readme or index     |
| `Spec`   | `Requires` |      | `reject` | self-referential or invalid required claim IDs |
| `Spec`   | `Title`    |      | `reject` | blank claim title                              |
| `Spec`   | `ID`       | `PK` | `reject` | duplicate claim ID                             |

## States

### ClaimLifecycle

```mermaid
stateDiagram-v2
  accTitle: ClaimLifecycle states
  accDescr: State transitions verified by observing real states before and after execution.
  [*] --> skipped : defer (skipped)
  [*] --> implemented : pass directly
  [*] --> todo : plan (todo)
  broken --> implemented : fix regression
  broken --> implemented : remove Todo
  implemented --> broken : assertions fail
  skipped --> implemented : enable and pass
  todo --> implemented : promote
  todo --> broken : unexpected pass
```

| From          | Trigger         | To            | Outcome              | Proven by                                                                                                   |
| ------------- | --------------- | ------------- | -------------------- | ----------------------------------------------------------------------------------------------------------- |
| `[*]`         | defer (skipped) | `skipped`     | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) |
| `[*]`         | pass directly   | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) |
| `[*]`         | plan (todo)     | `todo`        | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          |
| `broken`      | fix regression  | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) |
| `broken`      | remove Todo     | `implemented` | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          |
| `implemented` | assertions fail | `broken`      | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) |
| `skipped`     | enable and pass | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) |
| `todo`        | promote         | `implemented` | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          |
| `todo`        | unexpected pass | `broken`      | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          |
| `todo`        | call c.Skip     | `todo`        | rejected (unchanged) | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          |
