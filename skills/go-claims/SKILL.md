---
name: go-claims
description: "Write Go black-box acceptance tests with go-claims to produce grounded living specifications, Mermaid diagrams, and semantic intent diffs."
license: MIT
---

# go-claims

Turn Go `package <pkg>_test` acceptance tests into deterministic living specifications, Mermaid diagrams, and JSON reports under `claims/`.

Code holds details and `claims/` holds high-level intent, so read `claims/README.md` and `claims/CONTEXT.md` first when orienting in a repository.

## Design & Signal Rules

- **Group views by domain**: Use `system` for boundaries, `packages` for import DAGs, and one domain `Group` slug across related entities, states, and sequences.
- **Verify inside views directly**: Put primary assertions inside `Boundary.Verify` and `Entity.Verify` rules instead of duplicating a `c.Step` check.
- **Lead `CONTEXT.md` with one plain sentence**: `generate` copies the first paragraph of `claims/CONTEXT.md` into `claims/README.md`, keeping rationale and budgets in `CONTEXT.md`.
- **Keep claims high-signal and public**: Write plain 6 to 10 word titles without flags or backticks, never exporting `internal/` types for diagrams or recording tautological booleans.
- **Link real prerequisites with `Spec.Requires`**: Declare prerequisite claim IDs when a capability builds on another so requirement and module dependency diagrams stay focused.
- **Skip diagram theater**: Omit `Options`, `Config`, DTO dumps, trivial stdlib interfaces, and 1-hop CLI call wrappers that repeat boundary tables.

## Workflow

### 1. Install

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

### 2. Author black-box specs

- Put acceptance specs in `claim_<domain>_test.go` (`package <pkg>_test`) and keep fast unit tests in `<domain>_test.go`.
- Build project-local helpers in plain Go on top of rules and view descriptors per [views-and-helpers](references/views-and-helpers.md).
- Redact secrets with `claims.Mask` or `c.Redact`, and mark open specs with `claims.Todo` or `claims.Skipped` plus a short `Reason`.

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

- **Use `c`, never outer `t`, inside callbacks**: Full runs audit `*claims.C` callbacks via `go/ast` to reject outer `t.*` calls, aliases, and `t.Output()` (`c.TB` is unexported). Pass `c` to helpers expecting `testing.TB`.
- **Keep `claim_*_test.go` claim-only**: Every top-level `Test*` in `claim_<domain>_test.go` must emit a claim event, while plain unit tests stay in `<domain>_test.go`.
- **Record `c.Case` evidence on `sub`**: Calling `Step`, `Note`, `Record`, `Rules`, or view helpers on the parent handle before or after `c.Case` fails closed. Keep shared `Redact`, `TempDir`, or `ArtifactDir` setup on the parent.
- **Keep `Spec.Requires` acyclic and grounded**: Unknown IDs, self-links, cycles, and implemented claims requiring non-implemented (`todo`, `skipped`, or `broken`) claims fail closed on full runs.
- **Promote `claims.Todo` once passing**: Planned specs stay green while failing and fail loudly once assertions pass or call `c.Skip`.
- **Execute every `StateMachine` and `Sequence`**: Passing claims fail closed when `StateMachine.Observe` records zero transitions or `Sequence` records zero messages.
- **Split async HTTP sequences**: Wrap either the handler or the client transport per `Sequence`, or use separate sequences when testing both over `httptest.Server`.
- **Respect reserved slugs and JSON-safe values**: Never use `context`, `diagrams`, `index`, `readme`, or `requirements` as slugs, and convert raw `[]byte` values in `Record` or `Params` with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: Place CLI flags before `--` and `go test` flags after `--` (`generate`, `check`, and live `diff` reject narrowing flags and `-count != 1`).
- **Never hand-edit generated files**: Update tests or `claims/CONTEXT.md` and run `go tool go-claims generate ./...`.

## Task guides

<!-- guides:start -->

- [views-and-helpers](references/views-and-helpers.md): Compose boundaries, package DAGs, entities, state machines, sequences, and plain Go helpers.

<!-- guides:end -->

## Documentation

- [go-claims repository](https://github.com/fmind/go-claims)
- [go-claims Go reference](https://pkg.go.dev/github.com/fmind/go-claims)
