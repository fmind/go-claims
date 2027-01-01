# Claims

`go-claims` turns ordinary Go black-box acceptance tests into deterministic Markdown specifications, grounded Mermaid diagrams, and Schema v4 JSON.

See [CONTEXT.md](CONTEXT.md) for background context and agreed assumptions.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|    27 |          27 |    0 |       0 |      0 |

## Modules

| Module                          | Summary                                                                                                                       | Total | Implemented | Todo | Skipped | Broken |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- | ----: | ----------: | ---: | ------: | -----: |
| [Architecture](architecture.md) | System I/O boundaries, zero-dependency package layers, and confined runtime execution.                                        |     3 |           3 |    0 |       0 |      0 |
| [Lifecycle](lifecycle.md)       | Spec-first lifecycle transitions, strict todo execution, parameterized cases, nested steps, and parallel safety.              |     6 |           6 |    0 |       0 |      0 |
| [Privacy](privacy.md)           | Eager secret redaction, automatic panic and log secret harvesting, path scrubbing, and hostile Unicode sanitization.          |     2 |           2 |    0 |       0 |      0 |
| [Reporting](reporting.md)       | Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs. |     6 |           6 |    0 |       0 |      0 |
| [Security](security.md)         | Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and compile-time plus AST hygiene gates.     |     4 |           4 |    0 |       0 |      0 |
| [Diagram Views](views.md)       | Grounded Mermaid diagram compilation across boundaries, packages, requirements, entities, states, and sequences.              |     6 |           6 |    0 |       0 |      0 |

## Diagrams

Visual diagrams compiled from verified claims and requirement links.

| Group                                    | Kinds                | Summary                                                                      | Claims |
| ---------------------------------------- | -------------------- | ---------------------------------------------------------------------------- | -----: |
| [Packages](diagrams/packages.md)         | `packages`           | 11 packages, 20 imports, 6 policies                                          |      1 |
| [Requirements](diagrams/requirements.md) | `requirements`       | 27 claims, 6 modules, 27 dependencies                                        |     27 |
| [SDK](diagrams/sdk.md)                   | `entities`, `states` | 3 entities, 5 constraints, 1 state diagram (9 transitions, 1 rejected guard) |      3 |
| [System](diagrams/system.md)             | `boundaries`         | 3 boundaries                                                                 |      3 |

## Tags

| Tag            | Total | Implemented | Todo | Skipped | Broken |
| -------------- | ----: | ----------: | ---: | ------: | -----: |
| `architecture` |     3 |           3 |    0 |       0 |      0 |
| `cli`          |     6 |           6 |    0 |       0 |      0 |
| `determinism`  |     2 |           2 |    0 |       0 |      0 |
| `diagrams`     |     7 |           7 |    0 |       0 |      0 |
| `http`         |     1 |           1 |    0 |       0 |      0 |
| `lifecycle`    |     7 |           7 |    0 |       0 |      0 |
| `markdown`     |     1 |           1 |    0 |       0 |      0 |
| `privacy`      |     2 |           2 |    0 |       0 |      0 |
| `reporting`    |     8 |           8 |    0 |       0 |      0 |
| `sdk`          |     4 |           4 |    0 |       0 |      0 |
| `security`     |     7 |           7 |    0 |       0 |      0 |
| `storage`      |     3 |           3 |    0 |       0 |      0 |
