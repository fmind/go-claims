---
name: views-and-helpers
description: "Compose boundaries, package DAGs, entities, state machines, sequences, and plain Go helpers."
---

# Views & Plain Go Helpers

Compose execution-grounded views on top of the small root SDK and optional `packages` and `httpseq` adapters.

All five execution diagram views (`boundaries`, `packages`, `entities`, `states`, and `sequences`) default an empty `Group` to the active `Module.Slug` and compile only from passing `implemented` claims. The suite-wide `requirements` view (`claims/diagrams/requirements.md`) is emitted automatically whenever claims exist, mapping modules to all claims and validated `Spec.Requires` edges with dashed borders on open items.

## Primitive Reference

| Primitive                                              | Package    | What It Verifies & Emits                                                                                                                                    |
| :----------------------------------------------------- | :--------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `claims.Module` / `mod.Section`                        | root       | Groups claims into `claims/<slug>.md` and derives `Slug` from `claim_<domain>_test.go` when omitted.                                                        |
| `claims.Spec` / `c.Case`                               | root       | Declares behavioral contracts, prerequisite claim IDs (`Requires`), and parameterized case tables with `broken > todo > skipped > implemented` rollup.      |
| `claims.Accept` / `AcceptErr` / `Reject` / `RejectErr` | root       | Pure positive and negative proofs (`func()` assertions or `func() error` with required `RejectErr` sentinels).                                              |
| `claims.System` / `claims.Boundary`                    | root       | Reusable `Inbound`, `Outbound`, and `Store` descriptors verified via `Verify` or `Discover` to render a C4 System Context flowchart.                        |
| `packages.Check` / `packages.Analyze`                  | `packages` | Audits Go production import DAGs across single modules or `go.work` workspaces, enforcing layers, edge bans, and external dependency boundaries.            |
| `claims.Entity[T]` (`Verify` / `WithRelationships`)    | root       | Projects opt-in `Fields`, proves `KeyPK`/`KeyUK` and `Constrain` rules, and verifies `claims.Rel[T]` links (scalar FKs render `}o..\|\|` or `}o..o\|`).     |
| `claims.StateMachine[S]` (`Observe`)                   | root       | Verifies live before/after states across `Start`, `Transition`, `End`, `Reject`, and `RejectErr`, checking closed `States` membership and unreached states. |
| `c.Sequence(claims.SequenceSpec)`                      | root       | Captures single-branch flows via `seq.Call(from, to, msg)`, adapter scrubbing via `seq.Redact` and `seq.Harvest`, and freezing via `seq.Stop()`.            |
| `httpseq.WrapHandler` / `WrapTransport`                | `httpseq`  | Composes HTTP handler and client middleware on `Sequence.Call` with `r.Pattern`, isolated default transport, and custom request/response label options.     |

## Plain Go Helper & Multi-View Pattern

Derive domain helpers in plain Go instead of hardcoding domain shortcuts in the SDK, failing setup errors via `c.Fatalf` so setup failures never masquerade as domain rejections:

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
		Fields:      []string{"id", "customer_id", "total_cents", "status"},
	}
	orderStates = claims.StateMachine[domain.Status]{
		Group:  "orders",
		States: []domain.Status{domain.Draft, domain.Paid, domain.Canceled},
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

		sm := orderStates.Observe(c, func() domain.Status { return loadOrderStatus(c, db, orderID) })
		sm.Start("place order", domain.Draft, placeOrder)
		sm.Transition(domain.Draft, "capture payment", domain.Paid, capturePayment)
		sm.RejectErr(domain.Paid, "cancel", cancelPaidOrder, domain.ErrAlreadyPaid)
	})
}
```

## Requirements Traceability

Link specs across modules with `Spec.Requires` when one contract depends on another:

```go
modOrders.Test(t, claims.Spec{
	ID:       "ORD-REFUND",
	Title:    "Refunds reverse captured payments and restore inventory",
	Status:   claims.Todo,
	Reason:   "pending payment provider webhook",
	Requires: []string{"ORD-PLACE", "AUTH-SESSION"},
}, func(c *claims.C) {
	c.Fatal("not implemented yet")
})
```

`generate` and `check` validate that every required ID exists, reject self-links and dependency cycles, and fail closed if an `implemented` claim requires a `todo`, `skipped`, or `broken` claim. Open `todo` and `skipped` specs may depend on implemented or open claims and render with dashed borders in `claims/diagrams/requirements.md` alongside clickable `Requires` / `Required by` tables and module links.

## HTTP Sequences & Package Layers

- **HTTP sequences**: Wrap `mux` with `httpseq.WrapHandler(seq, "Web Client", "Orders API", mux)` or a client transport with `httpseq.WrapTransport`, calling `seq.Stop()` once the primary scenario finishes if the test reuses the server.
- **Package DAGs**: Put one architecture claim in `claim_architecture_test.go` using `packages.Check`:

```go
packages.Check(c, packages.Spec{
	Group:          "packages",
	ForbidExternal: []string{"./..."},
	Layers: []packages.Layer{
		{Level: 2, Name: "App", Packages: []string{"cmd/orders", "internal/http/..."}},
		{Level: 1, Name: "Domain", Packages: []string{"internal/domain"}},
	},
})
```

## Diagram Cardinality & Table Conventions

- **Foreign keys**: Scalar `claims.Rel[T]` links render many-to-one (`}o..||` or `}o..o|` when nullable), slice foreign keys infer many-to-many (`}o..o{`), and single-field unique keys (`PK` or `UK`) narrow to zero-or-one (`|o..||` or `|o..o|` when nullable).
- **Short labels**: Keep state transition triggers to 2 to 3 words and sequence messages under 35 chars so Mermaid labels stay legible without colliding with boxes or lifelines.
- **Document assumptions**: Add `## Agreed Assumptions` and `## Runtime & Safety Budgets` in `claims/CONTEXT.md` for constraints enforced outside claims.
