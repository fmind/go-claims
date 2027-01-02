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
- **Use noun-style `Reject` labels**: Describe the rejected condition without a leading `rejects ` prefix (for example `claims.RejectErr("non-positive total", ...)`) because steps prefix `reject: `.
- **Lead `CONTEXT.md` with one plain sentence**: `generate` copies the first paragraph of `claims/CONTEXT.md` into `claims/README.md`, keeping rationale and budgets in `CONTEXT.md`.
- **Keep claims high-signal and public**: Write plain 6 to 10 word titles without flags or backticks, never exporting `internal/` types for diagrams or recording tautological booleans.
- **Link real prerequisites with `Spec.Requires`**: Declare prerequisite claim IDs when a capability builds on another so requirement and module dependency diagrams stay focused.
- **Scale by splitting modules, groups, or submodules**: When non-fatal report warnings flag a `.md` (>32 KiB), `.json` (>64 KiB), or omitted diagram (>20 modules or >32 nodes), split large `claim_<domain>_test.go` files into focused `claim_<domain>_<subarea>_test.go` modules, split crowded diagrams into domain `Group` slugs, or split independent Go submodules with `go-claims generate -root <submodule>`.
- **Skip diagram theater**: Omit `Options`, `Config`, DTO dumps, leaf sub-structs without standalone invariants, trivial stdlib interfaces, and 1-hop CLI call wrappers that repeat boundary tables.

## Workflow

### 1. Install

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Run `generate` and `check` under `TZ=UTC` (no need to add `-count=1` after `--`, as `go-claims` always passes it). If using `dprint`, exclude `"**/claims/**"` with `"!**/claims/CONTEXT.md"` in `dprint.jsonc`.

### 2. Author black-box specs

- Put acceptance specs in `claim_<domain>_test.go` (`package <pkg>_test`) and keep fast unit tests in `<domain>_test.go`.
- Build project-local helpers in plain Go on top of rules and view descriptors per [views-and-helpers](references/views-and-helpers.md).
- Redact secrets with `claims.Mask` or `c.Redact`, and mark open specs with `claims.Todo` or `claims.Skipped` plus a short `Reason`.

### 3. Generate, diff, preview, and verify

```bash
TZ=UTC go tool go-claims generate ./...
TZ=UTC go tool go-claims generate -draft ./...
TZ=UTC go tool go-claims diff ./...
TZ=UTC go tool go-claims diff -base /tmp/base-claims -head ./claims
TZ=UTC go tool go-claims preview -run TestOrderPlacement ./...
TZ=UTC go tool go-claims check -race ./... -- -shuffle=on -cover
```

In plain mode, `check` and `generate` print `-cover` package coverage lines on success, bounded failure/race diagnostics on failure, and non-fatal size or omitted-diagram warnings on `stderr`; `-json` emits `coverage` and `warnings` on `stdout` and `diagnostics` on `stderr` error envelopes (`check`, `generate`, and `diff`).

Import `github.com/fmind/go-claims/report` when driving `Generate`, `Check`, `Diff`, `DiffDirs`, `Preview`, or `Schema` from Go.

## Gotchas

- **Use `c`, never outer `t`, inside callbacks**: Full runs audit `*claims.C` callbacks via `go/ast` to reject outer `t.*` calls, aliases, and `t.Output()` (`c.TB` is unexported). Pass `c` to helpers expecting `testing.TB`.
- **Keep `claim_*_test.go` claim-only**: Every top-level `Test*` in `claim_<domain>_test.go` must emit a claim event, while plain unit tests stay in `<domain>_test.go`.
- **Record `c.Case` evidence on `sub` without duplicate columns**: Calling `Step`, `Note`, `Record`, `Rules`, or view helpers on the parent handle before or after `c.Case` fails closed. Keep shared `Redact`, `TempDir`, or `ArtifactDir` setup on the parent, omit `Params` when `Name` already states the case (or omit `Name` when `Params` describe it), and avoid wrapping every `c.Case` row in a separate dynamic `Boundary.Verify` rule that bloats `diagrams/system.md`.
- **Treat `nil` `*claims.Sequence` as a no-op**: `seq.Call`, `seq.Stop`, `seq.Redact`, `seq.Harvest`, `httpseq.WrapHandler`, and `httpseq.WrapTransport` all accept `nil`, so selective tracing inside `c.Case` needs no `if seq != nil` boilerplate.
- **Normalize dynamic URLs in `httpseq`**: Use Go 1.22 `r.Pattern` routes (auto-resolved on directly wrapped `*http.ServeMux` exact/wildcard patterns) or pass `httpseq.WithRequestLabel` for middleware-wrapped muxes and subtree mounts (`/` or `/api/`) so content updates never cause `claims/` drift.
- **Keep `Spec.Requires` acyclic and grounded**: Unknown IDs, self-links, cycles, and implemented claims requiring non-implemented (`todo`, `skipped`, or `broken`) claims fail closed on full runs.
- **Promote `claims.Todo` once passing**: Planned specs stay green while failing and fail loudly once assertions pass or call `c.Skip`.
- **Execute every `StateMachine` and `Sequence`**: Passing claims fail closed when `StateMachine.Observe` records zero transitions or `Sequence` records zero messages.
- **Split async HTTP sequences**: Wrap either the handler or the client transport per `Sequence`, or use separate sequences when testing both over `httptest.Server`.
- **Respect reserved slugs and JSON-safe values**: Never use `context`, `diagrams`, `index`, `readme`, or `requirements` as slugs, and convert raw `[]byte` values in `Record` or `Params` with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: Place CLI flags before `--` and `go test` flags after `--` (`generate`, `check`, and live `diff` reject narrowing flags and `-count != 1`).
- **Never hand-edit generated files**: Update tests or `claims/CONTEXT.md` and run `TZ=UTC go tool go-claims generate ./...`.

## Task guides

<!-- guides:start -->

- [views-and-helpers](references/views-and-helpers.md): Compose boundaries, package DAGs, entities, state machines, sequences, and plain Go helpers.

<!-- guides:end -->

## Documentation

- [go-claims repository](https://github.com/fmind/go-claims)
- [go-claims Go reference](https://pkg.go.dev/github.com/fmind/go-claims)
