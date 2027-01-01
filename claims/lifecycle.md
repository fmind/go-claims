# Lifecycle

Spec-first lifecycle transitions, strict todo execution, parameterized cases, nested steps, and parallel safety.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     5 |           5 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                           | Title                                                              | Source                                                                                        |
| ------------- | -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ | --------------------------------------------------------------------------------------------- |
| [implemented] | [LIFE-CASES](#life-cases-parameterized-ccase-tables-roll-up-worst-case-status-precedence)    | Parameterized `c.Case` tables roll up worst-case status precedence | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParameterizedCases`)        |
| [implemented] | [LIFE-PARALLEL](#life-parallel-parallel-claim-tests-isolate-collectors-cleanly-under--race)  | Parallel claim tests isolate collectors cleanly under `-race`      | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParallelRaceFree`)          |
| [implemented] | [LIFE-STATES](#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items) | Claim statuses fold deterministically into counts and open items   | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStatesAndOpenItems`)        |
| [implemented] | [LIFE-STEPS](#life-steps-nested-steps-notes-and-records-emit-structured-evidence)            | Nested steps, notes, and records emit structured evidence          | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStepsAndNestedRecording`)   |
| [implemented] | [LIFE-TODO](#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)          | Planned `todo` claims enforce expected failure until promoted      | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeTodoStrictExpectedFailure`) |

## LIFE-CASES: Parameterized `c.Case` tables roll up worst-case status precedence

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
- Tags: `lifecycle`

## LIFE-PARALLEL: Parallel claim tests isolate collectors cleanly under `-race`

Concurrent `Module.Test` suites isolate collectors and records per test so `-race` passes with no lost or mixed output.

Steps:

- [x] accept: isolate per-test records across concurrent suites under -race

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeParallelRaceFree`)
- Tags: `determinism` `lifecycle`

## LIFE-STATES: Claim statuses fold deterministically into counts and open items

Each claim and sub-case status (`implemented`, `todo`, `skipped`, `broken`) folds deterministically with `open_items` ordered `broken > todo > skipped`.

Steps:

- [x] reject: undeclared status values
- [x] Fold mixed lifecycle statuses into counts and ordered `open_items`
- [x] state start to `implemented` (declare implemented with passing assertions)
- [x] state `implemented` to `broken` (assertions fail on active claim)
- [x] state `broken` to `implemented` (fix regression on active claim)
- [x] state start to `skipped` (declare skipped without execution)
- [x] state `skipped` to `implemented` (enable deferred spec with passing assertions)

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStatesAndOpenItems`)
- Tags: `lifecycle`
- Diagrams: [Lifecycle](diagrams/lifecycle.md)

## LIFE-STEPS: Nested steps, notes, and records emit structured evidence

Calling `c.Step` inside another step renders indented checklists and nested JSON `children` alongside `c.Note` prose and `c.Record` key-value evidence.

Steps:

- [x] accept: emit indented step checklists, notes, and key-value records

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeStepsAndNestedRecording`)
- Tags: `lifecycle` `reporting`

## LIFE-TODO: Planned `todo` claims enforce expected failure until promoted

Strict `todo` enforcement keeps failing specs green, rejects `c.Skip`, turns unexpected passes `broken`, and promotes cleanly to `implemented` once `claims.Todo` is removed.

Steps:

- [x] state start to `todo` (declare todo with failing assertions)
- [x] state reject c.Skip in `todo`
- [x] state `todo` to `implemented` (implement feature and remove Todo marker)
- [x] state start to `todo` (declare todo with failing assertions)
- [x] state `todo` to `broken` (assertions pass while still todo)
- [x] state `broken` to `implemented` (remove Todo marker after XPASS)

Metadata:

- Status: [implemented]
- Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) (`TestLifeTodoStrictExpectedFailure`)
- Tags: `lifecycle`
- Diagrams: [Lifecycle](diagrams/lifecycle.md)
