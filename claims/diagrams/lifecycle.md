# Lifecycle

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## States

### ClaimLifecycle

```mermaid
stateDiagram-v2
  accTitle: ClaimLifecycle states
  accDescr: State transitions verified by observing real states before and after execution.
  [*] --> implemented : declare implemented with passing assertions
  [*] --> skipped : declare skipped without execution
  [*] --> todo : declare todo with failing assertions
  broken --> implemented : fix regression on active claim
  broken --> implemented : remove Todo marker after XPASS
  implemented --> broken : assertions fail on active claim
  skipped --> implemented : enable deferred spec with passing assertions
  todo --> broken : assertions pass while still todo
  todo --> implemented : implement feature and remove Todo marker
```

| From          | Trigger                                      | To            | Outcome              | Proven by                                                                                                                                                                |
| ------------- | -------------------------------------------- | ------------- | -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `[*]`         | declare implemented with passing assertions  | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go)) |
| `[*]`         | declare skipped without execution            | `skipped`     | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go)) |
| `[*]`         | declare todo with failing assertions         | `todo`        | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go))          |
| `broken`      | fix regression on active claim               | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go)) |
| `broken`      | remove Todo marker after XPASS               | `implemented` | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go))          |
| `implemented` | assertions fail on active claim              | `broken`      | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go)) |
| `skipped`     | enable deferred spec with passing assertions | `implemented` | transition           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go)) |
| `todo`        | assertions pass while still todo             | `broken`      | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go))          |
| `todo`        | implement feature and remove Todo marker     | `implemented` | transition           | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go))          |
| `todo`        | c.Skip                                       | `todo`        | rejected (unchanged) | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted) ([`claim_lifecycle_test.go`](../../claim_lifecycle_test.go))          |
