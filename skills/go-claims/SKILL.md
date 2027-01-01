---
name: go-claims
description: "Write Go black-box acceptance tests with go-claims to produce grounded living specifications, high-level Mermaid diagrams, and semantic intent diffs."
license: MIT
---

# go-claims

Use `github.com/fmind/go-claims` to turn Go `package <pkg>_test` acceptance tests into deterministic, redacted living specifications and high-level Mermaid diagrams under `claims/`.

Code is for details and `claims/` is for high-level understanding. Always inspect `claims/README.md` and `claims/CONTEXT.md` first when orienting in a repository using `go-claims`. Everything under `claims/` is generated mechanically except hand-written `claims/CONTEXT.md` (its first paragraph introduces `claims/README.md`).

## Vocabulary & Primitives

| Primitive                                              | Package    | What It Verifies & Emits                                                                                                                                                                                                                                                                                                                                            |
| :----------------------------------------------------- | :--------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `claims.Module` / `mod.Section`                        | root       | Organizes claims into `claims/<slug>.md` (omit `Slug` to derive from `claim_<domain>_test.go`).                                                                                                                                                                                                                                                                     |
| `claims.Spec` / `c.Case`                               | root       | Behavioral contract (`ID`, `Title`, `Description`, `Status`, `Reason`, `Tags`) and parameterized case tables.                                                                                                                                                                                                                                                       |
| `claims.Accept` / `AcceptErr` / `Reject` / `RejectErr` | root       | Pure composable runtime proofs (`func()` assertions for CLI/HTTP/MCP, or `func() error` with compile-time required `RejectErr` sentinels) via `c.Rules`, `Boundary.Verify`, `Constrain`, `Key`, or `Relationship.Rule`.                                                                                                                                             |
| `claims.System` / `claims.Boundary`                    | root       | Reusable `Inbound`, `Outbound`, and `Store` descriptors verified across claims via `Verify` or `Discover` to render a C4 System Context flowchart in `claims/diagrams/<group>.md`.                                                                                                                                                                                  |
| `packages.Check` / `packages.Analyze`                  | `packages` | Production Go import DAG across single modules or multi-module `go.work` workspaces and non-`//go:build ignore` files (`Layers` with `/...` subtrees, `AllowPeerImports`, `LayerExceptions`, `AllowOnlyEdges`, `ForbidImports`, `ForbidDeps`, `ForbidExternal`, `AllowExternal`).                                                                                   |
| `claims.Entity[T]` (`Verify` / `WithRelationships`)    | root       | Reusable descriptor for persisted domain models and core verified wire structs: projects opt-in `Fields`, proves `claims.Key(claims.KeyPK\|KeyUK, rejectRule, fields...)` and `claims.Constrain(rule, fields...)`, and type-checks `claims.Rel[T]` relations (direct struct composition or scalar `TargetField` earning `FK` only via a verified rejection `Rule`). |
| `claims.StateMachine[S]` (`Observe`)                   | root       | Reusable state descriptor checking closed `States` membership on `Start`, `Transition`, `End`, `Reject`, and `RejectErr`, reporting unreached declared states.                                                                                                                                                                                                      |
| `c.Sequence(claims.SequenceSpec)`                      | root       | Single-branch runtime flows via flat composable `seq.Call(from, to, msg)`, `seq.Redact` / `seq.Harvest` for adapter scrubbing, and `seq.Stop()` to freeze recording on reused test servers.                                                                                                                                                                         |
| `httpseq.WrapHandler` / `WrapTransport`                | `httpseq`  | Zero-internal HTTP middleware built on `Sequence.Call`, `Sequence.Redact`, and `Sequence.Harvest`, preferring Go 1.22 `r.Pattern`, defaulting `nil` transport to a fresh isolated `http.Transport`, and supporting `WithRequestLabel` / `WithResponseLabel`.                                                                                                        |

All five diagram views default an empty `Group` to the active `Module.Slug`.

## Organization & Signal Selection Rules

Write claims for a busy human who does not read every source file and needs to verify **what the software does**, **what is still open**, and **how the system fits together**:

- **DO** organize modules and diagram groups around **product capabilities (business domains)** (such as `orders`, `billing`, `content`, `news`, or protocol surfaces like `cli`, `http`, `mcp` in frameworks), reserving `system` (boundaries, or one group per service in multi-service repos) and `packages` (import DAG) for repo-wide structure.
- **DO** combine a domain's `entities`, `states`, and `sequences` under one focused group page (for example `diagrams/content.md` or `diagrams/orders.md`) instead of splitting into generic buckets named after diagram kinds (`data`, `entities`, `usage`, `sequences`, `runtime`).
- **DO** put primary behavioral assertions directly inside `Boundary.Verify` and `Entity.Verify` rules (using package-level reusable descriptors) rather than running `c.Step` and repeating a smaller re-check at the end.
- **DO** open `claims/CONTEXT.md` with one plain repository summary sentence (since `generate` pulls its first paragraph as the lead line of `claims/README.md`) and reserve the rest for rationale, trade-offs, and non-goals.
- **DO** focus each claim on one observable behavioral contract with a crisp 6-10 word `Spec.Title`, capturing real system boundaries, package layer DAGs, core domain or verified wire entities, real state machines, and high-level runtime sequences.
- **DO** focus claims and diagrams on the public API and point `AGENTS.md` to `claims/README.md` and `claims/CONTEXT.md` instead of repeating verified contracts or package maps in `AGENTS.md`, never exporting internal types just for diagrams.
- **DO NOT** model `Options`, `Config`, unverified DTO dumps, trivial stdlib interfaces (`fmt.Stringer`, `error`, `io.Reader`), or tautological boolean records (`*_verified: true`, `passed: true`); reserve `c.Record` for concrete observed values (counts, limits, codes, redacted tokens) and keep fast unit tests in `<domain>_test.go`.

## Workflow

### 1. Install the library and CLI tool

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

### 2. Author black-box specs in `claim_<domain>_test.go`

- Put specs in `claim_<domain>_test.go` using `package <pkg>_test` so tests exercise public boundaries.
- Compose thin project-local helpers in plain Go on top of the core (`primaryKey` from `claims.Key`+`claims.RejectErr`, `inTx(c, db, fn)` failing setup via `c.Fatalf` instead of conflating setup errors with `RejectErr`, reusable `claims.System`/`claims.Boundary`/`claims.Entity[T]`/`claims.StateMachine[S]` package-level descriptors, or custom protocol adapters on `seq.Call`).
- Wrap sensitive values in `claims.Mask` (or register them early via `c.Redact`), and mark planned specs with `claims.Todo` (or deferred ones with `claims.Skipped`) plus a concise `Reason`.

```go
var (
	modOrders = claims.Module{
		Title:       "Orders",
		Description: "Order placement boundaries, domain entities, and lifecycle states.",
	}
	sysOrders   = claims.System{Group: "system", Name: "OrderService"}
	ordersAPI   = sysOrders.Inbound("Orders API", "Web Client", "HTTP")
	orderEntity = claims.Entity[domain.Order]{
		Group:       "orders",
		Description: "Customer purchase order.",
		Fields:      []string{"id", "customer_id", "total_cents"},
	}
)

func primaryKey(field string, fn func() error, want error, more ...error) claims.EntityConstraint {
	return claims.Key(claims.KeyPK, claims.RejectErr("duplicate "+field, fn, want, more...), field)
}

func inTx(c *claims.C, db *sql.DB, fn func(tx *sql.Tx) error) func() error {
	return func() error {
		tx, err := db.BeginTx(c.Context(), nil)
		if err != nil {
			c.Fatalf("begin tx: %v", err)
		}
		defer func() { _ = tx.Rollback() }()
		return fn(tx)
	}
}

func TestOrderPlacement(t *testing.T) {
	t.Parallel()

	modOrders.Test(t, claims.Spec{
		ID:    "ORD-PLACE",
		Title: "Orders API accepts valid purchases and rejects non-positive totals",
		Tags:  []string{"orders", "api"},
	}, func(c *claims.C) {
		ordersAPI.Verify(c,
			claims.AcceptErr("creates draft order", inTx(c, db, createValidOrder)),
			claims.RejectErr("rejects non-positive total", inTx(c, db, createZeroTotalOrder), domain.ErrInvalidTotal),
		)

		orderEntity.WithRelationships(
			claims.Rel[domain.User](claims.Relationship{
				Field:       "customer_id",
				TargetField: "id",
				Label:       "belongs to",
				Rule:        claims.RejectErr("unknown customer", inTx(c, db, insertUnknownCustomerOrder), domain.ErrUnknownCustomer),
			}),
		).Verify(c,
			primaryKey("id", inTx(c, db, insertDuplicateOrderID), domain.ErrDuplicateID),
			claims.Constrain(
				claims.RejectErr("non-positive total", inTx(c, db, createZeroTotalOrder), domain.ErrInvalidTotal),
				"total_cents",
			),
		)
	})
}
```

### 3. Generate, diff, preview, and verify

```bash
go tool go-claims generate ./...
go tool go-claims generate -draft ./... # when all claims are still Todo or Skipped
go tool go-claims diff ./...            # semantic intent diff vs committed claims/
go tool go-claims diff -json ./...
go tool go-claims diff -base /tmp/base-claims -head ./claims
go tool go-claims preview -run TestOrderPlacement ./...
go tool go-claims preview -format json -run TestOrderPlacement ./...
go tool go-claims check ./...
# Single-pass CI (add -test-json to stream raw go test -json events):
go tool go-claims check -race ./... -- -shuffle=on -cover
```

Import `github.com/fmind/go-claims/report` when driving `Generate`, `Check`, `Diff`, `DiffDirs`, `Preview`, or `Schema` programmatically from Go.

## Gotchas

### Test lifecycle and hygiene gates

- **Use `c`, not outer `t`, inside `func(c *claims.C)`**: Full runs audit `*claims.C` callbacks via stdlib `go/ast` to reject outer `t.*` calls, outer `t` helper passes, local aliases, and `t.Output()` captures, while `c.TB` is unexported at compile time. Pass `c` to helpers taking `testing.TB` (inner closures declaring their own `*testing.T` parameter, such as `synctest.Test`, remain allowed).
- **Keep `claim_*_test.go` claim-only**: Every top-level `Test*` in `claim_<domain>_test.go` must emit a claim event; put plain unit tests in `<domain>_test.go`.
- **Record `c.Case` evidence on `sub`**: Calling `Step`, `Note`, `Record`, `Rules`, or view functions on the parent handle before or after `c.Case` fails parameterized claims. Use `c.Redact`, `c.TempDir`, or `c.ArtifactDir` on the parent for shared setup.
- **Remove `claims.Todo` once tests pass**: Planned specs stay green while failing and fail loudly once assertions pass or call `c.Skip`.
- **Execute every `StateMachine` and `Sequence`**: Passing claims fail closed if a `StateMachine.Observe` records zero transitions or a `Sequence` records zero messages.
- **Do not share one `Sequence` across both ends of an async TCP hop**: Wrap either the handler or the client transport per sequence, or use separate sequences when testing both over a live `httptest.Server`.
- **Provenance-only diagrams**: `todo`, `skipped`, and `broken` claims appear in `Open Items` and module specs, never in compiled diagrams.

### Files, safety, and flags

- **Never hand-edit generated reports**: Edit tests or `claims/CONTEXT.md` instead, and let `generate` update `claims/` files.
- **Avoid reserved slugs**: `context`, `diagrams`, `index`, and `readme` are reserved for repository-level files and diagram group slugs.
- **Record JSON-safe values only**: Pass scalars, slices, and string-keyed maps to `c.Record` and `claims.Params`, converting raw `[]byte` with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: Put `go-claims` flags before `--` and `go test` flags after `--`. `generate`, `check`, and live `diff` reject narrowing flags and `-count` values other than `1`.

## Documentation

- [go-claims repository](https://github.com/fmind/go-claims)
- [go-claims Go reference](https://pkg.go.dev/github.com/fmind/go-claims)
