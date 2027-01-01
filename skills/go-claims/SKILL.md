---
name: go-claims
description: "Write Go black-box acceptance tests with go-claims to produce grounded living specifications, Mermaid diagrams, and semantic intent diffs."
license: MIT
---

# go-claims

Use `github.com/fmind/go-claims` to turn Go `package <pkg>_test` acceptance tests into deterministic, redacted living specifications and grounded Mermaid diagrams under `claims/`.

Code is for details and `claims/` is for high-level understanding. Always inspect `claims/README.md` and `claims/CONTEXT.md` first when orienting in a repository using `go-claims`.

## Organization & Signal Rules

Write claims for a busy human who needs to verify what the software does, what stays open, and how the system fits together:

- **Group by product domain**: Reserve `system` for boundaries and `packages` for import DAGs, grouping `entities`, `states`, and `sequences` by business domain or protocol surface rather than diagram kind. `requirements` is generated automatically across the whole suite.
- **Combine related views on one page**: Pair a domain's entities, states, and sequences under one `Group` slug instead of fragmenting into single-kind pages.
- **Prove inside views directly**: Put primary assertions inside package-level `Boundary.Verify` and `Entity.Verify` rules rather than running `c.Step` and repeating a smaller re-check.
- **Open `CONTEXT.md` with one plain sentence**: `generate` copies the first paragraph of `claims/CONTEXT.md` into `claims/README.md`. Keep rationale, agreed assumptions, budgets, and non-goals in `CONTEXT.md`.
- **Keep claims high-signal and public**: Model public contracts with plain 6 to 10 word titles without CLI flags or backtick clutter, never exporting `internal/` types for diagrams or recording tautological pass booleans.
- **Link real claim dependencies with `Spec.Requires`**: Declare prerequisite claim IDs on `Spec.Requires` when one capability builds on another so `claims/diagrams/requirements.md` surfaces module traceability and clickable cross-module links without inventing noisy edges.
- **Skip diagram theater**: Skip `Options`, `Config`, DTO dumps, trivial stdlib interfaces, and 1-hop CLI call wrappers that repeat boundary tables without multi-hop flow.

## Workflow

### 1. Install the library and CLI tool

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

### 2. Author black-box specs in `claim_<domain>_test.go`

- Put acceptance specs in `claim_<domain>_test.go` using `package <pkg>_test`, and keep fast unit tests in `<domain>_test.go`.
- Compose small project-local helpers in plain Go on top of pure rules and reusable view descriptors per [views-and-helpers](references/views-and-helpers.md).
- Wrap secrets in `claims.Mask` or register them via `c.Redact`, and mark planned specs with `claims.Todo` or deferred ones with `claims.Skipped` plus a short `Reason`.

### 3. Generate, diff, preview, and verify

```bash
go tool go-claims generate ./...
go tool go-claims generate -draft ./...
go tool go-claims diff ./...
go tool go-claims diff -base /tmp/base-claims -head ./claims
go tool go-claims preview -run TestOrderPlacement ./...
go tool go-claims check -race ./... -- -shuffle=on -cover
```

Import `github.com/fmind/go-claims/report` when driving `Generate`, `Check`, `Diff`, `DiffDirs`, `Preview`, or `Schema` from Go.

## Gotchas

- **Use `c`, never outer `t`, inside claim callbacks**: Full runs audit `*claims.C` callbacks via `go/ast` to reject outer `t.*` calls, helper passes, aliases, and `t.Output()`, while `c.TB` is unexported at compile time. Pass `c` to helpers accepting `testing.TB`.
- **Keep `claim_*_test.go` claim-only**: Every top-level `Test*` in `claim_<domain>_test.go` must emit a claim event. Put plain unit tests in `<domain>_test.go`.
- **Record `c.Case` evidence on `sub`**: Calling `Step`, `Note`, `Record`, `Rules`, or view helpers on the parent handle before or after `c.Case` fails closed. Keep shared `Redact`, `TempDir`, or `ArtifactDir` setup on the parent.
- **Keep `Spec.Requires` acyclic and grounded**: Unknown claim IDs, self-links, dependency cycles, and `implemented` claims requiring `todo`, `skipped`, or `broken` claims fail closed on full runs. Planned `todo` and `skipped` specs may require any valid claim and appear with dashed borders in `claims/diagrams/requirements.md`.
- **Promote `claims.Todo` once passing**: Planned specs stay green while failing and fail loudly once assertions pass or call `c.Skip`.
- **Execute every `StateMachine` and `Sequence`**: Passing claims fail closed if `StateMachine.Observe` records zero transitions or `Sequence` records zero messages.
- **Split async TCP sequences**: Wrap either the handler or the client transport per `Sequence`, or use separate sequences when testing both sides over a live `httptest.Server`.
- **Respect reserved slugs and JSON-safe records**: Never use `context`, `diagrams`, `index`, or `readme` as module or group slugs, and convert raw `[]byte` values with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: Put `go-claims` flags before `--` and `go test` flags after `--`. `generate`, `check`, and live `diff` reject narrowing flags and `-count` values other than `1`.
- **Never hand-edit generated files**: Edit tests or `claims/CONTEXT.md` and regenerate with `go tool go-claims generate ./...`.

## Task guides

<!-- guides:start -->

- [views-and-helpers](references/views-and-helpers.md): Compose boundaries, package DAGs, entities, state machines, sequences, and plain Go helpers.

<!-- guides:end -->

## Documentation

- [go-claims repository](https://github.com/fmind/go-claims)
- [go-claims Go reference](https://pkg.go.dev/github.com/fmind/go-claims)
