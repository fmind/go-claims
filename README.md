<p align="center">
  <img src="docs/assets/banner.svg" alt="go-claims: Living specs and grounded diagrams from Go tests" width="760">
</p>

# go-claims

[![CI](https://github.com/fmind/go-claims/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/fmind/go-claims/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/fmind/go-claims.svg)](https://pkg.go.dev/github.com/fmind/go-claims) [![Release](https://img.shields.io/github/v/release/fmind/go-claims)](https://github.com/fmind/go-claims/releases/latest) [![Go Version](https://img.shields.io/github/go-mod/go-version/fmind/go-claims)](go.mod) [![License: MIT](https://img.shields.io/badge/license-MIT-174EA6)](LICENSE)

Turn Go black-box acceptance tests into execution-grounded living specifications and high-level diagrams that never go stale.

Code is for details and `claims/` is for high-level understanding. `go-claims` serves three goals from ordinary `go test` suites:

1. **Grounded verification**: Check agreed intent against real runtime outcomes, tracking implemented, `todo`, `skipped`, and `broken` specs with strict expected-failure enforcement.
2. **Spec generation**: Extract verified behavioral rules, parameterized matrices, and Schema v3 JSON contracts without `TestMain` boilerplate.
3. **Human visualization**: Compile passing claims into Mermaid + C4 architecture, entity, state, and sequence diagrams so humans and coding agents can understand a repository quickly without reading every Go file.

## Features

- **Zero declarative theater**: Every system boundary, package DAG, entity key, state transition, and sequence message must execute and pass before appearing in `claims/`.
- **Small composable core**: Built around pure `Rule` (`Accept`, `AcceptErr`, `Reject`, `RejectErr`), reusable `Module`/`System`/`Boundary`/`Entity[T]`/`StateMachine[S]` descriptors, and `*claims.C` (`Step`, `Note`, `Record`, `Redact`, `Case`, `Rules`, `Sequence`), with optional `packages` and `httpseq` adapters.
- **Deterministic and offline**: Byte-identical Markdown, Mermaid, and [Schema v3 JSON](report/schemas/v3.json) across `-shuffle` runs, plus offline semantic `diff`.
- **Zero external dependencies**: Strictly Go stdlib-only (`CGO_ENABLED=0`), eager secret and path scrubbing, and `os.Root`-confined writes.

Browse live dogfood output in [claims/README.md](claims/README.md) and [claims/CONTEXT.md](claims/CONTEXT.md).

## Install

Requires Go (see [go.mod](go.mod)).

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Or run the CLI directly without adding a tool dependency:

```bash
go run github.com/fmind/go-claims/cmd/go-claims check ./...
```

## Vocabulary

`go-claims` aligns its Go API, Schema v3 JSON, and Markdown vocabulary directly with Go `testing`, C4 System Context, and Mermaid diagrams:

| Concept              | Go API                                                   | Role                                                                                                                                                                                                               |
| :------------------- | :------------------------------------------------------- | :----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Module & Section** | `claims.Module`, `mod.Section(...)`                      | Groups claims into `claims/<slug>.md` (slug auto-derives from `claim_<domain>_test.go`).                                                                                                                           |
| **Spec & Case**      | `claims.Spec`, `c.Case(claims.Case{...}, fn)`            | Declares one behavioral contract (`ID`, `Title`, `Description`, `Status`, `Tags`) and optional parameterized sub-cases.                                                                                            |
| **Status**           | `Implemented`, `Todo`, `Skipped` (plus runtime `broken`) | Tracks lifecycle state (`broken > todo > skipped > implemented`); open items roll up to `claims/README.md`.                                                                                                        |
| **Handle (`*C`)**    | `c.Step`, `c.Note`, `c.Record`, `c.Redact`               | `testing.TB`-compatible handle that records structured evidence and scrubs secrets and temp paths eagerly.                                                                                                         |
| **Rule**             | `Accept`, `AcceptErr`, `Reject`, `RejectErr`             | Pure composable positive and negative runtime proofs (`func()` assertions or `func() error` with compile-time required `RejectErr` sentinels).                                                                     |
| **Boundary (C4)**    | `claims.System`, `claims.Boundary` (`Verify`/`Discover`) | Reusable `Inbound`, `Outbound`, and `Store` descriptors rendering a C4 System Context flowchart in `claims/diagrams/<group>.md`.                                                                                   |
| **Packages**         | `packages.Check`, `packages.Analyze`                     | Audits real Go production import DAGs, `/...` layers, `LayerExceptions`/`AllowOnlyEdges`, `ForbidImports`/`ForbidDeps`, and `ForbidExternal`/`AllowExternal`.                                                      |
| **Entity (ER)**      | `claims.Entity[T]` (`Verify`/`WithRelationships`)        | Reusable descriptor for domain models and verified wire structs: projects opt-in `Fields`, proves `Key` (`KeyPK`/`KeyUK`) and `Constrain` rules, and type-checks `claims.Rel[T]` relations (`FK` earned via rule). |
| **State**            | `claims.StateMachine[S]` (`Observe`)                     | Reusable state descriptor verifying real before/after values via `Start`, `Transition`, `End`, `Reject`, and `RejectErr`, reporting unreached states.                                                              |
| **Sequence**         | `c.Sequence(claims.SequenceSpec{...})`                   | Records linear call/return flows via flat `seq.Call`, plus `httpseq.WrapHandler` and `httpseq.WrapTransport` (with label options) for HTTP.                                                                        |
| **Context**          | `claims/CONTEXT.md`                                      | The single hand-written file under `claims/` holding rationale, trade-offs, and non-goals; its first paragraph introduces `claims/README.md`.                                                                      |

## Usage

<img src="docs/assets/demo.gif" alt="go-claims terminal demo: preview Markdown claim output and verify zero drift across all modules." width="760">

### 1. Write behavioral specs

Put black-box acceptance tests in `claim_<domain>_test.go` (`package <pkg>_test`):

```go
// claim_auth_test.go
package auth_test

import (
	"testing"

	"github.com/fmind/go-claims"
	"myorg/myapp/auth"
)

var modAuth = claims.Module{
	Title:       "Auth",
	Description: "Access control rules for admins and editors.",
}

func TestAdminAssignsRole(t *testing.T) {
	t.Parallel()

	modAuth.Test(t, claims.Spec{
		ID:          "AUTH-ADMIN",
		Title:       "Admin can assign roles to other users",
		Description: "Signed-in admins grant editor permissions while viewers are rejected.",
		Tags:        []string{"auth", "security"},
	}, func(c *claims.C) {
		c.Rules(
			claims.AcceptErr("admin grants editor role", func() error {
				session, err := auth.SignIn("admin@example.com")
				if err != nil {
					return err
				}
				c.Record("session_token", claims.Mask(session.Token))
				return auth.AssignRole(session, "alice@example.com", "editor")
			}),
			claims.RejectErr("viewer cannot grant roles", func() error {
				session, err := auth.SignIn("viewer@example.com")
				if err != nil {
					return err
				}
				return auth.AssignRole(session, "alice@example.com", "editor")
			}, auth.ErrForbidden),
		)
	})
}
```

### 2. Compose grounded views and project helpers

Derive domain helpers directly in plain Go on top of the small core instead of hardcoding domain shortcuts in the SDK:

```go
// Derive a primary-key helper in 3 lines from claims.Key + claims.RejectErr.
func primaryKey(field string, fn func() error, want error, more ...error) claims.EntityConstraint {
	return claims.Key(claims.KeyPK, claims.RejectErr("duplicate "+field, fn, want, more...), field)
}

// Run setup in a plain Go helper taking *claims.C so setup failures fail the test
// instead of masquerading as domain rejections.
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
```

Combine reusable boundaries, entities, states, sequences, and package layers across claims (all views default empty `Group` to `Module.Slug`):

```go
// Declare system boundaries, entities, and state machines once at package scope and reuse across claim files.
var (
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

// 1. System boundary (renders a C4 System Context flowchart in claims/diagrams/<group>.md)
ordersAPI.Verify(c,
	claims.AcceptErr("creates draft order", inTx(c, db, createValidOrder)),
	claims.RejectErr("rejects non-positive total", inTx(c, db, createZeroTotalOrder), domain.ErrInvalidTotal),
)

// 2. Reusable domain or wire entity with opt-in Fields, proven PK/FK, and constraints
orderEntity.WithRelationships(
	claims.Rel[domain.User](claims.Relationship{
		Field:       "customer_id",
		TargetField: "id",
		Label:       "belongs to",
		Rule:        claims.RejectErr("unknown customer", inTx(c, db, insertUnknownCustomerOrder), domain.ErrUnknownCustomer),
	}),
).Verify(c,
	primaryKey("id", inTx(c, db, insertDuplicateOrderID), domain.ErrDuplicateID),
	claims.Constrain(claims.RejectErr("non-positive total", inTx(c, db, createZeroTotalOrder), domain.ErrInvalidTotal), "total_cents"),
)

// 3. Verified state diagram
sm := orderStates.Observe(c, func() domain.Status { return loadOrderStatus(c, db, orderID) })
sm.Start("place order", domain.Draft, placeOrder)
sm.Transition(domain.Draft, "capture payment", domain.Paid, capturePayment)
sm.RejectErr(domain.Paid, "cancel after capture", cancelPaidOrder, domain.ErrAlreadyPaid)

// 4. Runtime HTTP sequence (via optional github.com/fmind/go-claims/httpseq)
seq := c.Sequence(claims.SequenceSpec{Title: "Place order over HTTP"})
srv := httptest.NewServer(httpseq.WrapHandler(seq, "Web Client", "Orders API", router))
defer srv.Close()
// Call seq.Stop() once the primary scenario finishes if the test reuses srv for secondary assertions.

// 5. Package architecture DAG (single module or multi-module go.work via github.com/fmind/go-claims/packages)
packages.Check(c, packages.Spec{
	Group:          "packages",
	ForbidExternal: []string{"./..."},
	Layers: []packages.Layer{
		{Level: 2, Name: "App", Packages: []string{"cmd/orders", "internal/http/..."}},
		{Level: 1, Name: "Domain", Packages: []string{"internal/domain"}},
	},
})
```

### 3. Track planned (`Todo`) and deferred (`Skipped`) specs

Mark agreed behavior with `claims.Todo` before building it, or `claims.Skipped` for deferred work:

```go
modAuth.Test(t, claims.Spec{
	ID:     "AUTH-AUDIT",
	Title:  "Role changes emit an audit event",
	Status: claims.Todo,
	Reason: "Audit log lands in the next milestone",
}, func(c *claims.C) {
	// Assertions written before the feature exists.
})
```

While assertions fail, the suite stays green and lists `broken`, `todo`, and `skipped` entries under **Open Items** in `claims/README.md` (never in compiled diagrams). Suites with zero implemented claims require `-draft` on `generate` and `check`. Once a `claims.Todo` spec passes, `go test` fails loudly so you remove `claims.Todo`.

### 4. Generate, diff, preview, and verify

```bash
go tool go-claims generate ./...
go tool go-claims diff ./...
go tool go-claims check ./...
go tool go-claims preview -run TestAdminAssignsRole ./...
```

Generated layout under `claims/` (everything is mechanical except hand-written `claims/CONTEXT.md`):

- `claims/README.md`: zero-Mermaid index with lead summary from `CONTEXT.md`, status counts, modules, `Open Items`, diagram groups, and tags.
- `claims/<slug>.md` and `claims/json/<slug>.json`: per-module behavioral specs matching [Draft 2020-12 JSON Schema v3](report/schemas/v3.json).
- `claims/diagrams/<group>.md`: focused Mermaid diagram pages (system context boundaries, package layers, entities, states, and sequences) linked back to verifying claims.

For programmatic reporting or diffing in Go, import `github.com/fmind/go-claims/report` (`Generate`, `Check`, `Diff`, `DiffDirs`, `Preview`, `Schema`).

## Commands

| Command            | Purpose                                                                                            |
| :----------------- | :------------------------------------------------------------------------------------------------- |
| `generate` (`gen`) | Run `go test -json -count=1`, enforce full scope and hygiene, and write `claims/`                  |
| `check`            | Verify committed `claims/` match test execution without writing to disk                            |
| `diff`             | Show semantic intent changes between committed `claims/` and live tests, or `-base` / `-head` dirs |
| `preview`          | Print rendered Markdown or JSON to stdout without writing files (`-run` allowed)                   |
| `schema`           | Print the embedded [Draft 2020-12 JSON Schema v3](report/schemas/v3.json)                          |
| `version`          | Print the `go-claims` version from Go build info                                                   |
| `help`             | Show usage, flags, and exit codes (supports `help <command>`)                                      |

Put `go-claims` flags (`-dir`, `-root`, `-no-markdown`, `-draft`, `-race`, `-timeout`, `-json`, `-test-json`, `-stdin`) before `--` and extra `go test` flags after `--`. Run `go tool go-claims help <command>` for the full flag and exit-code reference.

```bash
# Single-pass CI: run race-checked tests with coverage and verify zero drift
go tool go-claims check -race ./... -- -shuffle=on -cover

# Offline directory diff in CI without invoking git
go tool go-claims diff -base /tmp/base-claims -head ./claims
```

## Rules

- **Use `c`, not outer `t`, inside claim callbacks**: Calling outer `t.*` or passing outer `t` to helpers inside `func(c *claims.C)` fails full runs because it bypasses secret/path scrubbing and `Todo` isolation.
- **Keep `claim_*_test.go` claim-only**: Every top-level `Test*` in `claim_<domain>_test.go` must emit a claim event; put fast unit tests in `<domain>_test.go`.
- **Record `c.Case` evidence on `sub`**: Call `Step`, `Note`, `Record`, and view helpers on the sub-case handle (`sub`); use `c.Redact`, `c.TempDir`, or `c.ArtifactDir` on the parent for shared setup.
- **Record JSON-safe values only**: Pass scalars, slices, and string-keyed maps to `c.Record` and `claims.Params`, wrapping raw `[]byte` with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: `generate`, `check`, and live `diff` reject narrowing flags (`-run`, `-skip`, `-short`, `-count != 1`); use `preview` for filtered runs.
- **Focus `claims/` on high-level contracts**: Skip unverified DTO dumps, trivial getters, screenshots, videos, timing dashboards, and tautological pass booleans (`c.Record(..., true)`), reserving `c.Record` for concrete observed values.
- **Group diagrams by domain, not diagram kind**: Reserve `system` (boundaries, or one group per service in multi-service repos) and `packages` (import DAG) for repo-wide structure, and group `entities`, `states`, and `sequences` by product capability (such as `orders`, `content`, `news`, or framework surfaces `cli`, `http`, `mcp`) rather than generic `data`, `usage`, or `runtime` buckets.
- **Prove behavior directly inside views and open `CONTEXT.md` plainly**: Put primary assertions inside reusable `Boundary.Verify` and `Entity.Verify` rules instead of duplicating `c.Step`, and lead `claims/CONTEXT.md` with a 1-sentence project summary because `generate` copies its first paragraph into `claims/README.md`.

Coding agents can install the bundled [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md) skill via GitHub CLI:

```bash
gh skill install fmind/go-claims go-claims
```

## Development

| Task               | Purpose                                                                   |
| :----------------- | :------------------------------------------------------------------------ |
| `mise run install` | Download Go modules and install Git hooks                                 |
| `mise run format`  | Format Go sources, docs, and config files                                 |
| `mise run claims`  | Regenerate dogfood living specs under `claims/`                           |
| `mise run test`    | Run offline tests (`-race -shuffle=on -cover`) and verify `claims/` drift |
| `mise run all`     | Run checks, tests with coverage and claims verification, and build        |
| `mise run vuln`    | Online vulnerability scan via `govulncheck`                               |

## Security

Writes stay confined via `os.Root`, active Markdown renderer fences downgrade to `text`, and secrets (including unexported struct credential fields and URL credentials), host paths, and HTML comments are scrubbed eagerly before emission.

Report vulnerabilities via the [security policy](https://github.com/fmind/go-claims/security/policy).

## License

[MIT](LICENSE) © Médéric Hurier (Fmind)
