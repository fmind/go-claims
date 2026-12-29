# Lifecycle

Spec-first lifecycle transitions, strict todo execution, nested steps, and parallel safety.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     4 |           4 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                               | Title                                                                               | Source                                                  |
| ------------- | ---------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------- | ------------------------------------------------------- |
| [implemented] | [LIFE-PARALLEL](#life-parallel-parallel-claim-tests-execute-cleanly-under--race-without-cross-test-interference) | Parallel claim tests execute cleanly under `-race` without cross-test interference  | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) |
| [implemented] | [LIFE-STATES](#life-states-skipped-claims-and-per-case-todo-overrides-fold-deterministically)                    | Skipped claims and per-case todo overrides fold deterministically                   | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) |
| [implemented] | [LIFE-STEPS](#life-steps-nested-cstep-cnote-and-crecord-emit-structured-execution-evidence)                      | Nested `c.Step`, `c.Note`, and `c.Record` emit structured execution evidence        | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) |
| [implemented] | [LIFE-TODO](#life-todo-planned-todo-claims-stay-green-while-failing-and-fail-loudly-once-assertions-pass)        | Planned `todo` claims stay green while failing and fail loudly once assertions pass | [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) |

## LIFE-PARALLEL: Parallel claim tests execute cleanly under `-race` without cross-test interference

Concurrent `claims.Test` suites isolate collectors and records per test so `-race` passes with no lost or mixed output.

Steps:

- [x] Run multiple parallel claims under `-race` and confirm isolated records

Records:

- `race_detector`: `true`

Status: [implemented] | Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) | Tags: `determinism` `lifecycle`

## LIFE-STATES: Skipped claims and per-case todo overrides fold deterministically

Each claim and sub-case status (`skipped`, `todo`, `implemented`) rolls up into exact counts and `open_items` in `json/index.json`.

Steps:

- [x] Run mixed lifecycle suite with skipped claim and per-case todo override

Records:

- `verified_states`: `["skipped","todo","implemented"]`

Status: [implemented] | Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) | Tags: `lifecycle`

## LIFE-STEPS: Nested `c.Step`, `c.Note`, and `c.Record` emit structured execution evidence

Calling `c.Step` inside another step renders indented checklists alongside recorded key-value evidence in both Markdown and JSON.

Steps:

- [x] Verify nested steps and records appear in Markdown and JSON

Records:

- `nested_steps`: `true`

Status: [implemented] | Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) | Tags: `lifecycle` `reporting`

## LIFE-TODO: Planned `todo` claims stay green while failing and fail loudly once assertions pass

Strict todo enforcement forces teams and coding agents to remove `claims.Todo` as soon as a capability works.

Steps:

- [x] Confirm failing todo spec succeeds in draft mode and records status as todo
- [x] Confirm passing todo spec fails loudly as broken on plain go test and generate

Records:

- `initial_status`: `todo`
- `stale_todo_status`: `broken`

Status: [implemented] | Source: [`claim_lifecycle_test.go`](../claim_lifecycle_test.go) | Tags: `lifecycle`
