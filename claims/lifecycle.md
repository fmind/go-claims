# Lifecycle

Spec-first lifecycle transitions, strict todo execution, parameterized cases, nested steps, and parallel safety.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     6 |           6 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                     | Title                                                                | Source                                                                                        |
| ------------- | ------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| [implemented] | [LIFE-CASE-GUARD](#life-case-guard-parameterized-claims-reject-evidence-recorded-on-the-parent-handle) | Parameterized claims reject evidence recorded on the parent handle   | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeCaseParentHandleGuard`)     |
| [implemented] | [LIFE-CASES](#life-cases-parameterized-cases-roll-up-worst-case-status-precedence)                     | Parameterized cases roll up worst-case status precedence             | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParameterizedCases`)        |
| [implemented] | [LIFE-PARALLEL](#life-parallel-parallel-claim-tests-isolate-collectors-cleanly-under-race-detection)   | Parallel claim tests isolate collectors cleanly under race detection | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParallelRaceFree`)          |
| [implemented] | [LIFE-STATES](#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)           | Claim statuses fold deterministically into counts and open items     | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStatesAndOpenItems`)        |
| [implemented] | [LIFE-STEPS](#life-steps-nested-steps-notes-and-records-emit-structured-evidence)                      | Nested steps, notes, and records emit structured evidence            | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStepsAndNestedRecording`)   |
| [implemented] | [LIFE-TODO](#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)                    | Planned todo claims enforce expected failure until promoted          | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeTodoStrictExpectedFailure`) |

## Dependencies

```mermaid
flowchart LR
  accTitle: Lifecycle Dependencies
  accDescr: Local claim dependencies and direct external prerequisites.
  LIFE_CASE_GUARD["LIFE-CASE-GUARD"]
  LIFE_CASES["LIFE-CASES"]
  LIFE_PARALLEL["LIFE-PARALLEL"]
  LIFE_STATES["LIFE-STATES"]
  LIFE_STEPS["LIFE-STEPS"]
  LIFE_TODO["LIFE-TODO"]
  LIFE_CASE_GUARD --> LIFE_CASES
  LIFE_CASES --> LIFE_STATES
  LIFE_PARALLEL --> LIFE_STEPS
  LIFE_TODO --> LIFE_STATES
```

## LIFE-CASE-GUARD: Parameterized claims reject evidence recorded on the parent handle

Calling `Step`, `Note`, `Record`, or view helpers on the parent `*claims.C` handle before or after `c.Case` fails closed so all sub-case evidence stays isolated on `sub`.

Steps:

- [x] reject: recording parent evidence before c.Case
- [x] reject: recording parent evidence after c.Case

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeCaseParentHandleGuard`)
- Requires: [LIFE-CASES](#life-cases-parameterized-cases-roll-up-worst-case-status-precedence)
- Tags: `lifecycle` `security`

## LIFE-CASES: Parameterized cases roll up worst-case status precedence

Multiple `c.Case` entries render one parameter matrix while rolling up `broken > todo > skipped > implemented` precedence into the parent claim.

| Case                    | case_statuses                   | expected_rollup | Status        |
| ----------------------- | ------------------------------- | --------------- | ------------- |
| all-implemented         | `["implemented","implemented"]` | `implemented`   | [implemented] |
| broken-and-todo         | `["todo","broken"]`             | `broken`        | [implemented] |
| implemented-and-skipped | `["implemented","skipped"]`     | `skipped`       | [implemented] |
| todo-and-skipped        | `["skipped","todo"]`            | `todo`          | [implemented] |

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParameterizedCases`)
- Requires: [LIFE-STATES](#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)
- Tags: `lifecycle`

## LIFE-PARALLEL: Parallel claim tests isolate collectors cleanly under race detection

Concurrent `Module.Test` suites isolate collectors and records per test so `-race` passes with no lost or mixed output.

Steps:

- [x] Isolate per-test records across concurrent suites under -race

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParallelRaceFree`)
- Requires: [LIFE-STEPS](#life-steps-nested-steps-notes-and-records-emit-structured-evidence)
- Tags: `determinism` `lifecycle`

## LIFE-STATES: Claim statuses fold deterministically into counts and open items

Each claim and sub-case status (`implemented`, `todo`, `skipped`, `broken`) folds deterministically with `open_items` ordered `broken > todo > skipped`.

Steps:

- [x] reject: undeclared status values
- [x] Fold mixed lifecycle statuses into counts and ordered open_items
- [x] state start to `implemented` (pass directly)
- [x] state `implemented` to `broken` (assertions fail)
- [x] state `broken` to `implemented` (fix regression)
- [x] state start to `skipped` (defer (skipped))
- [x] state `skipped` to `implemented` (enable and pass)

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStatesAndOpenItems`)
- Tags: `lifecycle`
- Diagrams: [SDK](diagrams/sdk.md)

## LIFE-STEPS: Nested steps, notes, and records emit structured evidence

Calling `c.Step` inside another step renders indented checklists and nested JSON `children` alongside `c.Note` prose and JSON-safe `c.Record` evidence.

Steps:

- [x] accept: emit indented step checklists, notes, and key-value records
- [x] reject: non-JSON struct values passed to c.Record

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStepsAndNestedRecording`)
- Tags: `lifecycle` `reporting`

## LIFE-TODO: Planned todo claims enforce expected failure until promoted

Strict `todo` enforcement keeps failing specs green, rejects `c.Skip`, turns unexpected passes `broken`, and promotes cleanly to `implemented` once `claims.Todo` is removed.

Steps:

- [x] state start to `todo` (plan (todo))
- [x] state reject call c.Skip in `todo`
- [x] state `todo` to `implemented` (promote)
- [x] state `todo` to `broken` (unexpected pass)
- [x] state `broken` to `implemented` (remove Todo)

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeTodoStrictExpectedFailure`)
- Requires: [LIFE-STATES](#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)
- Tags: `lifecycle`
- Diagrams: [SDK](diagrams/sdk.md)
