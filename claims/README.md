# Claims

`go-claims` turns ordinary Go black-box acceptance tests into deterministic Markdown specifications, grounded Mermaid diagrams, and Schema v3 JSON.

See [CONTEXT.md](CONTEXT.md) for background context and agreed assumptions.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|    22 |          22 |    0 |       0 |      0 |

## Modules

| Module                          | Summary                                                                                                                       | Total | Implemented | Todo | Skipped | Broken |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- | ----: | ----------: | ---: | ------: | -----: |
| [Architecture](architecture.md) | System I/O boundaries, zero-dependency package layers, and confined runtime execution.                                        |     2 |           2 |    0 |       0 |      0 |
| [Lifecycle](lifecycle.md)       | Spec-first lifecycle transitions, strict todo execution, parameterized cases, nested steps, and parallel safety.              |     5 |           5 |    0 |       0 |      0 |
| [Privacy](privacy.md)           | Eager secret redaction, automatic panic and log secret harvesting, path scrubbing, and hostile Unicode sanitization.          |     2 |           2 |    0 |       0 |      0 |
| [Reporting](reporting.md)       | Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs. |     6 |           6 |    0 |       0 |      0 |
| [Security](security.md)         | Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and compile-time plus AST hygiene gates.     |     4 |           4 |    0 |       0 |      0 |
| [Diagram Views](views.md)       | Grounded Mermaid diagram compilation across boundaries, packages, entities, states, and sequences.                            |     3 |           3 |    0 |       0 |      0 |

## Diagrams

Grounded visual diagrams compiled from passing `implemented` claims.

| Group                              | Kinds        | Summary                                           | Claims |
| ---------------------------------- | ------------ | ------------------------------------------------- | -----: |
| [Lifecycle](diagrams/lifecycle.md) | `states`     | 1 state diagram (9 transitions, 1 rejected guard) |      2 |
| [Packages](diagrams/packages.md)   | `packages`   | 11 packages, 20 imports, 6 policies               |      1 |
| [Privacy](diagrams/privacy.md)     | `sequences`  | 2 sequences (6 messages)                          |      2 |
| [Reporting](diagrams/reporting.md) | `sequences`  | 3 sequences (18 messages)                         |      2 |
| [SDK](diagrams/sdk.md)             | `entities`   | 3 entities, 4 constraints                         |      1 |
| [Security](diagrams/security.md)   | `sequences`  | 2 sequences (8 messages)                          |      2 |
| [System](diagrams/system.md)       | `boundaries` | 3 boundaries                                      |      3 |

## Tags

| Tag            | Total | Implemented | Todo | Skipped | Broken |
| -------------- | ----: | ----------: | ---: | ------: | -----: |
| `architecture` |     2 |           2 |    0 |       0 |      0 |
| `cli`          |     6 |           6 |    0 |       0 |      0 |
| `determinism`  |     2 |           2 |    0 |       0 |      0 |
| `diagrams`     |     3 |           3 |    0 |       0 |      0 |
| `http`         |     1 |           1 |    0 |       0 |      0 |
| `lifecycle`    |     6 |           6 |    0 |       0 |      0 |
| `markdown`     |     1 |           1 |    0 |       0 |      0 |
| `privacy`      |     2 |           2 |    0 |       0 |      0 |
| `reporting`    |     7 |           7 |    0 |       0 |      0 |
| `sdk`          |     1 |           1 |    0 |       0 |      0 |
| `security`     |     6 |           6 |    0 |       0 |      0 |
| `storage`      |     3 |           3 |    0 |       0 |      0 |
