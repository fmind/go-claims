# Views & Plain Go Helpers

Compose execution-grounded views on top of the root SDK and optional `packages` and `httpseq` adapters.

Execution views default an empty `Group` to the module slug and compile only from passing implemented claims, while `claims/diagrams/requirements.md` compiles automatically from `Spec.Requires` links.

## Primitives

| Primitive                                              | Package    | Purpose                                                                                             |
| :----------------------------------------------------- | :--------- | :-------------------------------------------------------------------------------------------------- |
| `claims.Module` / `mod.Section`                        | root       | Groups claims into `claims/<slug>.md` and derives `Slug` from `claim_<domain>_test.go` when empty.  |
| `claims.Spec` / `c.Case`                               | root       | Declares contracts, prerequisites (`Requires`), and parameterized case tables.                      |
| `claims.Accept` / `AcceptErr` / `Reject` / `RejectErr` | root       | Positive and negative rule proofs (`func()` or `func() error` with required `RejectErr` sentinels). |
| `claims.System` / `claims.Boundary`                    | root       | `Inbound`, `Outbound`, and `Store` descriptors verified via `Verify` or `Discover`.                 |
| `packages.Check` / `packages.Analyze`                  | `packages` | Audits Go production import DAGs across modules or `go.work`, enforcing layers and import bans.     |
| `claims.Entity[T]` (`Verify` / `WithRelationships`)    | root       | Projects `Fields`, proves `KeyPK`/`KeyUK` and `Constrain` rules, and verifies `claims.Rel[T]`.      |
| `claims.StateMachine[S]` (`Observe`)                   | root       | Verifies before/after states across `Start`, `Transition`, `End`, `Reject`, and `RejectErr`.        |
| `c.Sequence(claims.SequenceSpec)`                      | root       | Captures runtime flows via `seq.Call`, scrubbing via `Redact`/`Harvest`, and freezing via `Stop`.   |
| `httpseq.WrapHandler` / `WrapTransport`                | `httpseq`  | Wraps HTTP handlers and client transports on `Sequence.Call` with `r.Pattern` and label options.    |

## Multi-View & Helper Pattern

Write domain helpers in plain Go and fail setup errors with `c.Fatalf` so setup failures never pass as domain rejections:

```go
var (
	modOrders   = claims.Module{Title: "Orders", Description: "Order placement boundaries, entities, and states."}
	ordersAPI   = (claims.System{Group: "system", Name: "OrderService"}).Inbound("Orders API", "Web Client", "HTTP")
	orderEntity = claims.Entity[domain.Order]{Group: "orders", Fields: []string{"id", "customer_id", "total_cents", "status"}}
	orderStates = claims.StateMachine[domain.Status]{Group: "orders", States: []domain.Status{domain.Draft, domain.Paid, domain.Canceled}}
)

func TestOrderPlacement(t *testing.T) {
	t.Parallel()

	modOrders.Test(t, claims.Spec{
		ID:       "ORD-PLACE",
		Title:    "Orders API accepts valid purchases and rejects non-positive totals",
		Requires: []string{"AUTH-SESSION"},
		Tags:     []string{"orders", "api"},
	}, func(c *claims.C) {
		ordersAPI.Verify(c,
			claims.AcceptErr("creates draft order", createValidOrder),
			claims.RejectErr("non-positive total", createZeroTotalOrder, domain.ErrInvalidTotal),
		)

		orderEntity.WithRelationships(
			claims.Rel[domain.User](claims.Relationship{
				Field: "customer_id", TargetField: "id", Label: "belongs to",
				Rule: claims.RejectErr("unknown customer", insertUnknownCustomerOrder, domain.ErrUnknownCustomer),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate id", insertDuplicateOrderID, domain.ErrDuplicateID), "id"),
			claims.Constrain(claims.RejectErr("non-positive total", createZeroTotalOrder, domain.ErrInvalidTotal), "total_cents"),
		)

		sm := orderStates.Observe(c, func() domain.Status { return loadOrderStatus(c, orderID) })
		sm.Start("place order", domain.Draft, placeOrder)
		sm.Transition(domain.Draft, "capture payment", domain.Paid, capturePayment)
		sm.RejectErr(domain.Paid, "cancel", cancelPaidOrder, domain.ErrAlreadyPaid)
	})
}
```

## Conventions

- **Requirements**: `Spec.Requires` compiles a module overview in `claims/diagrams/requirements.md` (up to 20 connected modules) and a `## Dependencies` diagram per module with edges (up to 32 nodes). Zero edges omit both, and exceeding caps keeps only the tables while emitting a non-fatal scaling warning.
- **Package DAGs**: Put one `packages.Check` claim in `claim_architecture_test.go` with `Group: "packages"`, `ForbidExternal`, and `Layers`. Use `EdgeRule.Except` (for example `{From: "*", Except: []string{"cmd/ops", "internal/ops/..."}, To: "os/exec"}`) instead of repeating identical ban rules per package (unused `IgnorePackages` and unmatched `Except` entries fail closed), and add 1-line `// Package <name> ...` comments so `diagrams/packages.md` populates every package description automatically.
- **HTTP sequences**: Wrap `mux` with `httpseq.WrapHandler` or a client transport with `httpseq.WrapTransport`, calling `seq.Stop()` once the primary scenario finishes. Pass `nil` `*claims.Sequence` directly on untraced cases (all sequence and `httpseq` helpers are nil-safe no-ops), and pass `httpseq.WithRequestLabel` to normalize dynamic URL slugs, dates, or IDs when wrapping middleware around `*http.ServeMux` or mounting bare subtree routes (`/` or `/api/`).
- **ER cardinality**: Scalar `claims.Rel[T]` links render many-to-one (`}o..||` or `}o..o|` when nullable), slice links render many-to-many (`}o..o{`), and single-field unique keys narrow to zero-or-one (`|o..||` or `|o..o|` when nullable).
- **Scaling large repos**: Keep generated reports under the default 32 KiB `.md` and 64 KiB `.json` warning ceilings so diagrams stay legible and easy to review. Split oversized modules across focused `claim_<domain>_<subarea>_test.go` files, split crowded entity/state/sequence pages across distinct `Group` slugs, and split large multi-domain repos into independent Go submodules checked via `go-claims check -root <submodule> ./...`.
- **Short labels**: Keep state transition triggers to 2 to 3 words and sequence messages under 35 characters so Mermaid diagrams stay legible.
