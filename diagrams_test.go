package claims_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims/report"
)

func TestSemanticDiagramsEndToEndAndPruning(t *testing.T) {
	t.Parallel()

	secret := "synth-seq-secret-77321"
	repo := writeTempModule(t, map[string]string{
		"internal/domain/doc.go": `// Package domain defines core business entities and rules.
package domain

import (
	"database/sql"
	"errors"
)

var (
	ErrDuplicateID   = errors.New("duplicate id")
	ErrDuplicateMail = errors.New("duplicate email")
	ErrInvalidTotal  = errors.New("total_cents must be positive")
	ErrBlankEmail    = errors.New("email required")
	ErrCannotCancel  = errors.New("cannot cancel paid order")
	ErrUnknownOwner  = errors.New("unknown customer_id")
)

// OrderStatus represents the lifecycle state of an order.
type OrderStatus string

const (
	OrderDraft     OrderStatus = "draft"
	OrderPaid      OrderStatus = "paid"
	OrderCancelled OrderStatus = "cancelled"
)

// PgText mimics a pointer-receiver sql.Scanner scalar type like pgtype.Text.
type PgText struct {
	String string
	Valid  bool
}

func (p *PgText) Scan(src any) error {
	if s, ok := src.(string); ok {
		p.String, p.Valid = s, true
	}
	return nil
}

// EmbeddedMoney mimics an embedded scalar implementing encoding.TextMarshaler.
type EmbeddedMoney struct{ Cents int }

func (m EmbeddedMoney) MarshalText() ([]byte, error) { return []byte("0"), nil }

// UUID mimics a named [16]byte scalar type implementing encoding.TextMarshaler (such as uuid.UUID).
type UUID [16]byte

func (u UUID) MarshalText() ([]byte, error) { return []byte("00000000-0000-0000-0000-000000000000"), nil }

// User describes an authenticated customer.
type User struct {
	ID    string ` + "`json:\"id\"`" + `
	Email string ` + "`json:\"email\"`" + `
	Bio   PgText ` + "`json:\"bio\"`" + `
	Ref   UUID   ` + "`json:\"ref\"`" + `
	Raw   string ` + "`json:\"-\"`" + `
}

// Order describes one customer purchase.
type Order struct {
	EmbeddedMoney
	ID         string             ` + "`json:\"id\"`" + `
	CustomerID sql.Null[string]   ` + "`json:\"customer_id\"`" + `
	TotalCents int                ` + "`json:\"total_cents\"`" + `
	Status     OrderStatus        ` + "`json:\"status\"`" + `
	Note       *string            ` + "`json:\"note,omitempty\"`" + `
	Internal   string             ` + "`json:\"internal\"`" + `
}

// MemoryStore is an in-memory order store for tests.
type MemoryStore struct {
	items map[string]Order
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{items: make(map[string]Order)}
}

func (m *MemoryStore) Save(o Order) error {
	if _, dup := m.items[o.ID]; dup {
		return ErrDuplicateID
	}
	m.items[o.ID] = o
	return nil
}

func (m *MemoryStore) Get(id string) (Order, error) {
	o, ok := m.items[id]
	if !ok {
		return Order{}, errors.New("not found")
	}
	return o, nil
}
`,
		"internal/app/app.go": `// Package app orchestrates order placement over domain entities.
package app

import (
	"database/sql"
	"errors"

	"example.com/demo/internal/domain"
)

func Place(u domain.User, totalCents int, save func(domain.Order) error) (domain.Order, error) {
	if u.Email == "" {
		return domain.Order{}, domain.ErrBlankEmail
	}
	if totalCents <= 0 {
		return domain.Order{}, domain.ErrInvalidTotal
	}
	o := domain.Order{
		ID:         "ord-1",
		CustomerID: sql.Null[string]{V: u.ID, Valid: u.ID != ""},
		TotalCents: totalCents,
		Status:     domain.OrderDraft,
	}
	if err := save(o); err != nil {
		return domain.Order{}, err
	}
	return o, nil
}

func Charge(o *domain.Order) error {
	if o.Status != domain.OrderDraft {
		return errors.New("only draft orders can be charged")
	}
	o.Status = domain.OrderPaid
	return nil
}

func Cancel(o *domain.Order) error {
	if o.Status == domain.OrderPaid {
		return domain.ErrCannotCancel
	}
	o.Status = domain.OrderCancelled
	return nil
}
`,
		"claim_orders_test.go": `package demo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/demo/internal/app"
	"example.com/demo/internal/domain"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
	"github.com/fmind/go-claims/packages"
)

var (
	modOrders = claims.Module{Title: "Orders", Description: "Order domain, boundaries, entities, states, sequences, and packages."}
	entUser   = claims.Entity[domain.User]{
		Group:       "orders",
		Description: "Authenticated customer.",
		Fields:      []string{"id", "email", "bio", "ref"},
	}
	entOrder = claims.Entity[domain.Order]{
		Group:       "orders",
		Description: "Customer purchase.",
		Fields:      []string{"id", "customer_id", "total_cents", "status", "note"},
		Relationships: []claims.Relationship{
			claims.Rel[domain.User](claims.Relationship{
				Field:       "customer_id",
				TargetField: "id",
				Label:       "belongs to",
			}),
		},
	}
)

func TestOrderBoundariesEntitiesAndSequence(t *testing.T) {
	modOrders.Test(t, claims.Spec{
		ID:    "ORD-FLOW",
		Title: "Order placement verifies boundaries, entities, constraints, and live sequences",
	}, func(c *claims.C) {
		secret := "` + secret + `"
		c.Redact(secret)

		store := domain.NewMemoryStore()

		var (
			sysOrders = claims.System{Group: "orders", Name: "OrderService"}
			ordersAPI = sysOrders.Inbound("Orders HTTP API", "Checkout Client", "HTTP")
			webhook   = sysOrders.Outbound("Order Webhook", "Checkout Client", "HTTP")
			ordStore  = sysOrders.Store("Order Store", "MemoryStore", "in-memory")
		)

		ordersAPI.Discover(c,
			func() ([]string, error) {
				return []string{"POST /orders", "GET /orders/{id}"}, nil
			},
			claims.AcceptErr("creates draft order", func() error {
				_, err := app.Place(domain.User{ID: "u-api", Email: "api@example.com"}, 500, domain.NewMemoryStore().Save)
				return err
			}),
			claims.RejectErr("rejects non-positive total", func() error {
				_, err := app.Place(domain.User{ID: "u-api", Email: "api@example.com"}, 0, domain.NewMemoryStore().Save)
				return err
			}, domain.ErrInvalidTotal),
		)

		webhook.Verify(c, claims.Accept("notifies client", func() {}))

		ordStore.Verify(c,
			claims.AcceptErr("persists and fetches order", func() error {
				ms := domain.NewMemoryStore()
				if err := ms.Save(domain.Order{ID: "o-1"}); err != nil {
					return err
				}
				_, err := ms.Get("o-1")
				return err
			}),
		)

		entUser.Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate id", func() error { return domain.ErrDuplicateID }, domain.ErrDuplicateID), "id"),
			claims.Key(claims.KeyUK, claims.RejectErr("duplicate email", func() error { return domain.ErrDuplicateMail }, domain.ErrDuplicateMail), "email"),
			claims.Constrain(claims.RejectErr("blank email", func() error {
				_, err := app.Place(domain.User{ID: "u-0"}, 100, store.Save)
				return err
			}, domain.ErrBlankEmail), "email"),
		)

		entOrder.WithRelationships(
			claims.Rel[domain.User](claims.Relationship{
				Field:       "customer_id",
				TargetField: "id",
				Label:       "belongs to",
				Rule:        claims.RejectErr("unknown customer_id", func() error { return domain.ErrUnknownOwner }, domain.ErrUnknownOwner),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate id", func() error {
				ms := domain.NewMemoryStore()
				_ = ms.Save(domain.Order{ID: "o-pk"})
				return ms.Save(domain.Order{ID: "o-pk"})
			}, domain.ErrDuplicateID), "id"),
		)

		seq := c.Sequence(claims.SequenceSpec{Group: "orders", Title: "Place order over HTTP"})
		mux := http.NewServeMux()
		mux.HandleFunc("POST /orders", func(w http.ResponseWriter, r *http.Request) {
			user := domain.User{ID: "u-1", Email: "alice@example.com"}
			o, err := app.Place(user, 1200, func(ord domain.Order) error {
				done := seq.Call("OrderAPI", "Store", "Save")
				saveErr := store.Save(ord)
				done("saved "+ord.ID, saveErr)
				return saveErr
			})
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{\"id\":\"" + o.ID + "\"}"))
		})
		srv := httptest.NewServer(httpseq.WrapHandler(seq, "Client", "OrderAPI", mux))
		defer srv.Close()

		doneBuyer := seq.Call("Buyer", "Client", "submit with "+secret)
		req, err := http.NewRequestWithContext(c.Context(), http.MethodPost, srv.URL+"/orders", nil)
		if err != nil {
			doneBuyer("request build error", err)
			c.Fatal(err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			doneBuyer("transport error", err)
			c.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			doneBuyer("unexpected status", nil)
			c.Fatalf("status = %d, want 201", resp.StatusCode)
		}
		doneBuyer("order ord-1", nil)
	})
}

var orderStates = claims.StateMachine[domain.OrderStatus]{
	Group:  "orders",
	States: []domain.OrderStatus{domain.OrderDraft, domain.OrderPaid, domain.OrderCancelled},
}

func TestOrderStateMachine(t *testing.T) {
	modOrders.Test(t, claims.Spec{
		ID:    "ORD-STATE",
		Title: "Orders transition from draft to paid, reject cancel once paid, and surface unreached states",
	}, func(c *claims.C) {
		store := domain.NewMemoryStore()
		var order domain.Order
		sm := orderStates.Observe(c, func() domain.OrderStatus { return order.Status })
		sm.Start("create", domain.OrderDraft, func() error {
			var err error
			order, err = app.Place(domain.User{ID: "u-1", Email: "alice@example.com"}, 500, store.Save)
			return err
		})
		sm.Transition(domain.OrderDraft, "charge", domain.OrderPaid, func() error {
			return app.Charge(&order)
		})
		sm.RejectErr(domain.OrderPaid, "cancel", func() error {
			return app.Cancel(&order)
		}, domain.ErrCannotCancel)
		sm.End(domain.OrderPaid, "settled", func() error { return nil })
		// Reuse package-level entOrder across claims without repeating Fields/Description or mutating Relationships.
		entOrder.Verify(c,
			claims.Constrain(claims.RejectErr("non-positive total", func() error {
				_, err := app.Place(domain.User{ID: "u-1", Email: "a@b.c"}, 0, store.Save)
				return err
			}, domain.ErrInvalidTotal), "total_cents"),
		)
	})
}

func TestOrderTodoExcludedFromDiagrams(t *testing.T) {
	modOrders.Test(t, claims.Spec{
		ID:     "ORD-TODO",
		Title:  "Unimplemented refund entity must never leak into proven diagrams",
		Status: claims.Todo,
		Reason: "Refund flow lands later",
	}, func(c *claims.C) {
		type PlannedRefund struct {
			ID string ` + "`json:\"id\"`" + `
		}
		claims.Entity[PlannedRefund]{
			Group:  "orders",
			Fields: []string{"id"},
		}.Verify(c,
			claims.Constrain(claims.Accept("planned refund id", func() {}), "id"),
		)
		c.Fatal("not implemented yet")
	})
}

func TestOrderPackages(t *testing.T) {
	modOrders.Test(t, claims.Spec{
		ID:    "ORD-ARCH",
		Title: "App depends only downward on domain with zero external dependencies",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Group:          "packages",
			Title:          "Package Layers",
			ForbidExternal: []string{"./..."},
			ForbidImports:  []packages.EdgeRule{{From: "internal/domain", To: "net/http"}},
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"internal/app"}},
				{Level: 0, Name: "Domain", Packages: []string{"internal/domain"}},
			},
		})
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	if _, stderr, code := runCLICmd(t, repo, "check", "./..."); code != 0 {
		t.Fatalf("check failed: %s", stderr)
	}

	// Verify claims/README.md is strictly an index (zero Mermaid) linking directly to diagrams/<slug>.md with no special diagrams.md file.
	readmeBytes, err := os.ReadFile(filepath.Join(repo, "claims", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(readmeBytes)
	if strings.Contains(readme, "```mermaid") {
		t.Fatalf("claims/README.md must never embed Mermaid:\n%s", readme)
	}
	if strings.Contains(readme, "PlannedRefund") {
		t.Fatalf("todo claim entity leaked into claims/README.md:\n%s", readme)
	}
	for _, want := range []string{
		"## Diagrams",
		"| Group",
		"| Claims |",
		"[Orders](diagrams/orders.md)",
		"[Packages](diagrams/packages.md)",
		"|      2 |",
		"|      1 |",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("claims/README.md missing %q:\n%s", want, readme)
		}
	}
	if strings.Contains(readme, "[ORD-FLOW](orders.md#") {
		t.Fatalf("claims/README.md should use compact Claims counts instead of inline provenance links:\n%s", readme)
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "diagrams.md")); !os.IsNotExist(err) {
		t.Fatalf("expected no special claims/diagrams.md file (err=%v)", err)
	}

	// Verify claims/orders.md links forward to proven diagram groups without synthetic sequence teardown steps.
	ordersSpecBytes, err := os.ReadFile(filepath.Join(repo, "claims", "orders.md"))
	if err != nil {
		t.Fatal(err)
	}
	ordersSpec := string(ordersSpecBytes)
	for _, want := range []string{
		"- Diagrams: [Orders](diagrams/orders.md)",
		"- Diagrams: [Packages](diagrams/packages.md)",
	} {
		if !strings.Contains(ordersSpec, want) {
			t.Fatalf("claims/orders.md missing %q:\n%s", want, ordersSpec)
		}
	}
	if strings.Contains(ordersSpec, "sequence: Place order over HTTP") {
		t.Fatalf("claims/orders.md should not synthesize teardown sequence steps:\n%s", ordersSpec)
	}

	// Verify claims/diagrams/packages.md and claims/diagrams/orders.md.
	pkgMDBytes, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "packages.md"))
	if err != nil {
		t.Fatal(err)
	}
	pkgMD := string(pkgMDBytes)
	for _, want := range []string{
		"# Packages",
		"[Claims](../README.md)",
		"flowchart TB",
		`internal_app["L1: internal/app"]`,
		`internal_domain["L0: internal/domain"]`,
		"internal_app --> internal_domain",
		"`zero external dependencies`",
		"`forbid internal/domain -> net/http`",
	} {
		if !strings.Contains(pkgMD, want) {
			t.Fatalf("claims/diagrams/packages.md missing %q:\n%s", want, pkgMD)
		}
	}
	if strings.Contains(pkgMD, "subgraph layer_") {
		t.Fatalf("claims/diagrams/packages.md should omit TB subgraphs:\n%s", pkgMD)
	}

	ordersMDBytes, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "orders.md"))
	if err != nil {
		t.Fatal(err)
	}
	ordersMD := string(ordersMDBytes)
	for _, want := range []string{
		"## Boundaries",
		"flowchart LR",
		`system["OrderService"]`,
		`["Checkout Client"]`,
		`[("MemoryStore")]`,
		"`GET /orders/{id}`, `POST /orders`",
		"## Entities",
		"erDiagram",
		"string id PK",
		"string email UK",
		"PgText bio",
		"UUID ref",
		`string customer_id FK "nullable"`,
		`string note "nullable"`,
		`Order }o..o| User : "belongs to (id)"`,
		"### Verified Rules",
		"### Verified Constraints",
		"| `id`",
		"| `PK`",
		"| `email`",
		"| `UK`",
		"| `customer_id`",
		"| `FK`",
		"| `total_cents`",
		"duplicate id",
		"duplicate email",
		"unknown customer_id",
		"non-positive total",
		"[ORD-FLOW](../orders.md#",
		"[ORD-STATE](../orders.md#",
		"## States",
		"stateDiagram-v2",
		"[*] --> draft : create",
		"draft --> paid : charge",
		"paid --> [*] : settled",
		"Unreached declared states: `cancelled`",
		"rejected (unchanged)",
		"## Sequences",
		"sequenceDiagram",
		"participant Buyer",
		"Buyer->>+Client: submit with ***",
		"Client->>+OrderAPI: POST /orders",
		"OrderAPI->>+Store: Save",
		"Store-->>OrderAPI: saved ord-1",
		"deactivate Store",
		"OrderAPI-->>Client: 201 application/json",
		"deactivate OrderAPI",
		"Client-->>Buyer: order ord-1",
		"deactivate Client",
	} {
		if !strings.Contains(ordersMD, want) {
			t.Fatalf("claims/diagrams/orders.md missing %q:\n%s", want, ordersMD)
		}
	}
	if strings.Count(ordersMD, `["Checkout Client"]`) != 1 {
		t.Fatalf("claims/diagrams/orders.md did not merge bidirectional Checkout Client peer:\n%s", ordersMD)
	}
	if strings.Count(ordersMD, `Order }o`) != 1 {
		t.Fatalf("claims/diagrams/orders.md duplicated merged FK relationship edge:\n%s", ordersMD)
	}
	for _, forbid := range []string{"subgraph tier_", "Raw", "internal", "PlannedRefund", "paid --> paid", "participant Buyer as Buyer", secret} {
		if strings.Contains(ordersMD, forbid) {
			t.Fatalf("claims/diagrams/orders.md unexpectedly contains %q:\n%s", forbid, ordersMD)
		}
	}

	// Verify claims/json/diagrams.json excludes PlannedRefund, includes system and requirements, and matches schema_version 4.
	diagRaw, err := os.ReadFile(filepath.Join(repo, "claims", "json", "diagrams.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diagRaw), "PlannedRefund") {
		t.Fatalf("todo entity leaked into diagrams.json:\n%s", diagRaw)
	}
	var diagDoc map[string]any
	if err := json.Unmarshal(diagRaw, &diagDoc); err != nil {
		t.Fatalf("invalid diagrams.json: %v", err)
	}
	if diagDoc["schema_version"] != float64(report.SchemaVersion) {
		t.Fatalf("diagrams.json schema_version = %v, want %d", diagDoc["schema_version"], report.SchemaVersion)
	}
	if _, hasTopSystem := diagDoc["system"]; hasTopSystem {
		t.Fatalf("diagrams.json unexpectedly has top-level system:\n%s", diagRaw)
	}
	groups, _ := diagDoc["groups"].([]any)
	if len(groups) != 3 {
		t.Fatalf("diagrams.json groups count = %d, want 3:\n%s", len(groups), diagRaw)
	}
	ordersGroup, _ := groups[0].(map[string]any)
	if ordersGroup["system"] != "OrderService" {
		t.Fatalf("orders group system = %v, want OrderService:\n%s", ordersGroup["system"], diagRaw)
	}
	pkgGroup, _ := groups[1].(map[string]any)
	if _, hasPkgSystem := pkgGroup["system"]; hasPkgSystem {
		t.Fatalf("packages group unexpectedly has system:\n%s", diagRaw)
	}
	reqGroup, _ := groups[2].(map[string]any)
	if reqGroup["slug"] != "requirements" {
		t.Fatalf("third group slug = %v, want requirements:\n%s", reqGroup["slug"], diagRaw)
	}

	// Remove all semantic diagrams and verify stale custom diagrams/*.md are pruned while diagrams/requirements.md stays for remaining claims.
	plainTest := `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var modOrders = claims.Module{Title: "Orders", Description: "Plain claim."}

func TestPlain(t *testing.T) {
	modOrders.Test(t, claims.Spec{ID: "ORD-PLAIN", Title: "Plain behavior"}, func(c *claims.C) {
		c.Note("ok")
	})
}
`
	if err := os.WriteFile(filepath.Join(repo, "claim_orders_test.go"), []byte(plainTest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("regenerate without diagrams failed: %s", stderr)
	}
	for _, stale := range []string{
		filepath.Join(repo, "claims", "diagrams", "orders.md"),
		filepath.Join(repo, "claims", "diagrams", "packages.md"),
	} {
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Fatalf("expected stale diagram path %s to be pruned (err=%v)", stale, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "diagrams", "requirements.md")); err != nil {
		t.Fatalf("expected claims/diagrams/requirements.md to remain for active claims: %v", err)
	}

	// Removing all claims in -draft mode prunes diagrams/requirements.md, empty diagrams/, and json/diagrams.json.
	if err := os.Remove(filepath.Join(repo, "claim_orders_test.go")); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runCLICmd(t, repo, "generate", "-draft", "./..."); code != 0 {
		t.Fatalf("regenerate empty draft failed: %s", stderr)
	}
	for _, stale := range []string{
		filepath.Join(repo, "claims", "diagrams"),
		filepath.Join(repo, "claims", "json", "diagrams.json"),
	} {
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Fatalf("expected stale diagram path %s to be pruned in empty draft (err=%v)", stale, err)
		}
	}
}

func TestSemanticGuardsFailClosed(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"internal/bad/bad.go": `/* //go:build ignore */
package bad

import "net/http"

func UseHTTP() *http.Client { return nil }
`,
		"claim_bad_test.go": `package demo_test

import (
	"errors"
	"testing"

	"example.com/demo/internal/bad"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

var (
	errWant  = errors.New("want")
	errOther = errors.New("other")
)

type sample struct {
	ID    string ` + "`json:\"id\"`" + `
	Extra int    ` + "`json:\"extra\"`" + `
}

type target struct {
	ID int ` + "`json:\"id\"`" + `
}

var modBad = claims.Module{Title: "Bad"}

func TestBadRejectNil(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-RULE-NIL", Title: "RejectErr returning nil fails"}, func(c *claims.C) {
		c.Rules(claims.RejectErr("must fail", func() error { return nil }, errWant))
	})
}

func TestBadRejectSentinelMismatch(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-RULE-ERR", Title: "RejectErr returning wrong sentinel fails"}, func(c *claims.C) {
		c.Rules(claims.RejectErr("wrong sentinel", func() error { return errOther }, errWant))
	})
}

func TestBadEntityMissingFields(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-ENT-FIELDS", Title: "Entity without opt-in Fields fails"}, func(c *claims.C) {
		claims.Entity[sample]{}.Verify(c,
			claims.Constrain(claims.Accept("ok", func() {})),
		)
	})
}

func TestBadEntityZeroConstraints(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-ENT-CON", Title: "Entity without constraints fails"}, func(c *claims.C) {
		claims.Entity[sample]{
			Fields: []string{"id"},
		}.Verify(c)
	})
}

func TestBadAcceptWithPKFails(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-ACCPK", Title: "Key(KeyPK) requires a Reject rule"}, func(c *claims.C) {
		claims.Entity[sample]{
			Fields: []string{"id"},
		}.Verify(c,
			claims.Key(claims.KeyPK, claims.Accept("valid", func() {}), "id"),
		)
	})
}

func TestBadManualFKKeyConstraintFails(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-KEYFK", Title: "Manual FK EntityKey rejected outside Relationships"}, func(c *claims.C) {
		claims.Entity[sample]{
			Fields: []string{"id"},
		}.Verify(c,
			claims.Key(claims.EntityKey("FK"), claims.Reject("manual fk", func() {}), "id"),
		)
	})
}

func TestBadFKTypeMismatch(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-FKTYPE", Title: "Incompatible FK field types fail"}, func(c *claims.C) {
		claims.Entity[sample]{
			Fields: []string{"id"},
			Relationships: []claims.Relationship{
				claims.Rel[target](claims.Relationship{Field: "id", TargetField: "id"}),
			},
		}.Verify(c,
			claims.Constrain(claims.Accept("ok", func() {}), "id"),
		)
	})
}

func TestBadFKMissingTargetField(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-FKTARGET", Title: "Scalar relation without TargetField fails"}, func(c *claims.C) {
		claims.Entity[sample]{
			Fields: []string{"id"},
			Relationships: []claims.Relationship{
				claims.Rel[target](claims.Relationship{Field: "id"}),
			},
		}.Verify(c,
			claims.Constrain(claims.Accept("ok", func() {}), "id"),
		)
	})
}

func TestBadBoundaryRequiresRule(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-BOUND", Title: "Boundary without rules fails"}, func(c *claims.C) {
		claims.Boundary{
			Group: "sys",
			Name:  "API",
			Kind:  claims.Inbound,
			Peer:  "Client",
		}.Verify(c)
	})
}

func TestBadStateBuiltinName(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-STATE-NAME", Title: "Builtin state type requires explicit name"}, func(c *claims.C) {
		state := "draft"
		_ = (claims.StateMachine[string]{Group: "bad"}).Observe(c, func() string { return state })
	})
}

func TestBadStateTransitionMismatch(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-STATE-TRANS", Title: "State transition mismatch fails"}, func(c *claims.C) {
		state := "draft"
		sm := (claims.StateMachine[string]{Group: "bad", Name: "OrderState"}).Observe(c, func() string { return state })
		sm.Transition("draft", "pay", "paid", func() error { return nil })
	})
}

func TestBadStateRejectMutated(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-STATE-REJ", Title: "Rejected transition mutating state fails"}, func(c *claims.C) {
		state := "paid"
		sm := (claims.StateMachine[string]{Group: "bad", Name: "OrderState"}).Observe(c, func() string { return state })
		sm.Reject("paid", "cancel", func() {
			state = "cancelled"
		})
	})
}

func TestBadPackagesForbidImport(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-PKG", Title: "Forbidden import fails even with commented build tag"}, func(c *claims.C) {
		_ = bad.UseHTTP
		packages.Check(c, packages.Spec{
			ForbidImports: []packages.EdgeRule{{From: "internal/bad", To: "net/http"}},
			Layers:        []packages.Layer{{Level: 0, Packages: []string{"internal/bad"}}},
		})
	})
}

func TestBadPackagesWildcardExternal(t *testing.T) {
	modBad.Test(t, claims.Spec{ID: "BAD-PKG-WILD", Title: "Bare wildcard AllowExternal fails"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			AllowExternal: []packages.EdgeRule{{From: "internal/bad", To: "*"}},
			Layers:        []packages.Layer{{Level: 0, Packages: []string{"internal/bad"}}},
		})
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-v", "./...")
	if code == 0 {
		t.Fatalf("expected semantic guard tests to fail, got code 0:\n%s", out)
	}
	for _, want := range []string{
		`expected non-nil error, got nil`,
		`did not match expected sentinel`,
		`Entity.Fields is required`,
		`at least one constraint is required`,
		`requires a claims.Reject or claims.RejectErr rule`,
		`FK constraints must be declared via Entity.Relationships`,
		`relationship sample.id (string) is incompatible with target.id (int)`,
		`set TargetField for scalar foreign-key references`,
		`at least one Rule is required`,
		`builtin or unnamed state type`,
		`state after "pay" = "draft", want "paid"`,
		`state after rejected "cancel" changed to "cancelled", want unchanged "paid"`,
		`forbidden import internal/bad -> net/http`,
		`wildcard`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected guard failure containing %q, got:\n%s", want, out)
		}
	}
}

func TestPackagesSubpackageRootAndHexagonalPeers(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"internal/domain/domain.go": `// Package domain holds core types.
package domain

type Item struct{ ID string }
`,
		"internal/adapter/a/a.go": `// Package a adapts domain items.
package a

import "example.com/demo/internal/domain"

func Wrap(it domain.Item) string { return it.ID }
`,
		"internal/adapter/b/b.go": `// Package b reuses adapter a and domain.
package b

import (
	"example.com/demo/internal/adapter/a"
	"example.com/demo/internal/domain"
)

func Handle(it domain.Item) string { return a.Wrap(it) }
`,
		"internal/adapter/b/claim_hex_test.go": `package b_test

import (
	"testing"

	"example.com/demo/internal/adapter/b"
	"example.com/demo/internal/domain"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

var modHex = claims.Module{Title: "Hexagonal"}

func TestSubpackagePackagesAutoRoot(t *testing.T) {
	modHex.Test(t, claims.Spec{
		ID:    "HEX-ARCH",
		Title: "Subpackage test auto-discovers module root and allows peer adapter imports",
	}, func(c *claims.C) {
		if got := b.Handle(domain.Item{ID: "x"}); got != "x" {
			c.Fatalf("got %q", got)
		}
		packages.Check(c, packages.Spec{
			Group:            "hex",
			Title:            "Hexagonal Tiers",
			AllowPeerImports: true,
			ForbidExternal:   []string{"./..."},
			Layers: []packages.Layer{
				{Level: 1, Name: "Adapters", Packages: []string{"internal/adapter/a", "internal/adapter/b"}},
				{Level: 0, Name: "Domain", Packages: []string{"internal/domain"}},
			},
		})
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("subpackage generate failed: %s", stderr)
	}
	if _, stderr, code := runCLICmd(t, repo, "check", "./..."); code != 0 {
		t.Fatalf("subpackage check failed: %s", stderr)
	}
	hexMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "hex.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"flowchart TB",
		"internal_adapter_b --> internal_adapter_a",
		"internal_adapter_a --> internal_domain",
	} {
		if !strings.Contains(string(hexMD), want) {
			t.Fatalf("diagrams/hex.md missing %q:\n%s", want, hexMD)
		}
	}
}

func TestSemanticHardeningRecursiveEntitiesHTTPSeqAndPackages(t *testing.T) {
	t.Parallel()

	edgeSecret := "synth-secret-tenant-4421"
	urlSecret := "synth-url-pass-8891"
	repo := writeTempModule(t, map[string]string{
		"internal/modelpkg/model.go": `// Package modelpkg defines embedded, recursive, and generic entity types.
package modelpkg

// Audit holds shared audit metadata.
type Audit struct {
	ID      string ` + "`json:\"id\"`" + `
	Created string ` + "`json:\"created\"`" + `
}

type hiddenTenant struct {
	Tenant string ` + "`json:\"tenant\"`" + `
}

// Meta holds inline metadata.
type Meta struct {
	Version int ` + "`json:\"version\"`" + `
}

// Address is a non-promoted nested struct.
type Address struct {
	City string ` + "`json:\"city\"`" + `
}

// ExternalAccount is referenced via FK without being promoted as an Entity in the same group.
type ExternalAccount struct {
	ID string ` + "`json:\"id\"`" + `
}

// RecursiveEmbed tests cycle-safe embedded struct traversal.
type RecursiveEmbed struct {
	*RecursiveEmbed
	Label string ` + "`json:\"label\"`" + `
}

// Invoice embeds Audit and hiddenTenant and inlines Meta while keeping literal hyphen tag.
type Invoice struct {
	Audit
	hiddenTenant
	AccountID string          ` + "`json:\"account_id\"`" + `
	Meta      Meta            ` + "`json:\",inline\"`" + `
	Dash      string          ` + "`json:\"-,\"`" + `
	Skipped   string          ` + "`json:\"-\"`" + `
	ShipTo    Address         ` + "`json:\"ship_to\"`" + `
	Self      *Invoice        ` + "`json:\"self\"`" + `
	Tree      *RecursiveEmbed ` + "`json:\"tree\"`" + `
}
`,
		"internal/" + edgeSecret + "/pkg.go": `// Package secretpkg imports modelpkg.
package secretpkg

import "example.com/demo/internal/modelpkg"

func Use(inv modelpkg.Invoice) string { return inv.ID }
`,
		"internal/modelpkg/gen_ignore.go": `//go:build ignore

package main

import _ "example.com/nonexistent/external"

func main() {}
`,
		"nested/go.mod": "module example.com/nested\n\ngo 1.27\n",
		"nested/nested.go": `package nested

func Nested() {}
`,
		"claim_hardening_test.go": `package demo_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/demo/internal/modelpkg"
	secretpkg "example.com/demo/internal/` + edgeSecret + `"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
	"github.com/fmind/go-claims/packages"
)

var modHard = claims.Module{Title: "Hardening"}

func TestEmbeddedRecursiveEntitiesAndPackageEdgeRedaction(t *testing.T) {
	modHard.Test(t, claims.Spec{
		ID:    "HARD-1",
		Title: "Embedded recursive entities, build-ignored files, and redacted package edges work",
	}, func(c *claims.C) {
		c.Redact("` + edgeSecret + `")
		_ = secretpkg.Use(modelpkg.Invoice{})

		claims.Entity[modelpkg.Invoice]{
			Group:  "billing",
			Fields: []string{"id", "created", "tenant", "account_id", "version", "-", "ship_to"},
			Relationships: []claims.Relationship{
				claims.Rel[modelpkg.ExternalAccount](claims.Relationship{Field: "account_id", TargetField: "id", Label: "billed to"}),
				claims.Rel[modelpkg.RecursiveEmbed](claims.Relationship{Field: "tree", Label: "has tree"}),
			},
		}.Verify(c,
			claims.Key(claims.KeyPK, claims.Reject("duplicate id", func() {}), "id"),
			claims.Constrain(claims.Accept("valid shipping address value object", func() {}), "ship_to"),
		)
		claims.Entity[modelpkg.RecursiveEmbed]{
			Group:  "billing",
			Fields: []string{"label"},
		}.Verify(c,
			claims.Constrain(claims.Accept("non-empty label", func() {}), "label"),
		)

		packages.Check(c, packages.Spec{
			Group:          "layers",
			Title:          "Hardened Layers",
			ForbidExternal: []string{"./..."},
			Layers: []packages.Layer{
				{Level: 1, Name: "Tenant", Packages: []string{"internal/` + edgeSecret + `"}},
				{Level: 0, Name: "Model", Packages: []string{"internal/modelpkg"}},
			},
		})
	})
}

func TestHTTPSeq1xxTransportErrorsAndPanicRecovery(t *testing.T) {
	modHard.Test(t, claims.Spec{
		ID:    "HARD-SEQ",
		Title: "HTTP sequence wrappers handle 1xx headers, transport errors, and panics cleanly",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "HTTP transport and handler edge cases"})

		mux := http.NewServeMux()
		mux.HandleFunc("GET /early", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ready"))
		})
		srv := httptest.NewServer(httpseq.WrapHandler(seq, "Client", "Server", mux))
		defer srv.Close()

		client := &http.Client{
			Transport: httpseq.WrapTransport(seq, "Caller", "Edge", srv.Client().Transport),
		}
		req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, srv.URL+"/early", nil)
		if err != nil {
			c.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()

		// Exercise WrapHandler panic recovery directly.
		panicHandler := httpseq.WrapHandler(seq, "Direct", "Boom", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("boom")
		}))
		func() {
			defer func() { _ = recover() }()
			rec := httptest.NewRecorder()
			reqBoom := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://svc:` + urlSecret + `@example.invalid/boom", nil)
			panicHandler.ServeHTTP(rec, reqBoom)
		}()

		// Exercise WrapTransport transport error harvesting and panic recovery.
		badRT := httpseq.WrapTransport(seq, "Caller", "Down", roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial failed with ` + urlSecret + `")
		}))
		reqErr := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://svc:` + urlSecret + `@example.invalid/down", nil)
		_, _ = badRT.RoundTrip(reqErr)

		panicRT := httpseq.WrapTransport(seq, "Caller", "Abort", roundTripFunc(func(*http.Request) (*http.Response, error) {
			panic("rt-panic")
		}))
		func() {
			defer func() { _ = recover() }()
			reqPanic := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://example.invalid/abort", nil)
			_, _ = panicRT.RoundTrip(reqPanic)
		}()
		c.Note("checked " + "` + urlSecret + `")
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	if _, stderr, code := runCLICmd(t, repo, "check", "./..."); code != 0 {
		t.Fatalf("check failed: %s", stderr)
	}

	// Verify redacted secrets never leak into any generated file (including Packages DirectEdges/ReducedEdges).
	tree := readDirTree(t, filepath.Join(repo, "claims"))
	for name, data := range tree {
		text := string(data)
		if strings.Contains(text, edgeSecret) {
			t.Fatalf("%s leaked Packages path secret %q:\n%s", name, edgeSecret, text)
		}
		if strings.Contains(text, urlSecret) {
			t.Fatalf("%s leaked URL secret %q:\n%s", name, urlSecret, text)
		}
	}

	billingMD := string(tree["diagrams/billing.md"])
	for _, want := range []string{
		"string id PK",
		"string created",
		"string tenant",
		"string account_id\n",
		"int version",
		"string field",
		"Address ship_to",
		"string label",
		`Invoice }o..|| ExternalAccount : "billed to (id)"`,
		`Invoice ||..o| RecursiveEmbed : "has tree"`,
	} {
		if !strings.Contains(billingMD, want) {
			t.Fatalf("diagrams/billing.md missing %q:\n%s", want, billingMD)
		}
	}
	for _, forbid := range []string{"Skipped", "example.com/demo", "ExternalAccount billed_to", "string account_id FK"} {
		if strings.Contains(billingMD, forbid) {
			t.Fatalf("diagrams/billing.md leaked %q:\n%s", forbid, billingMD)
		}
	}

	httpMD := string(tree["diagrams/http.md"])
	for _, want := range []string{
		"Server-->>Client: 200 text/plain",
		"Boom--xDirect: panic",
		"Down--xCaller: transport error",
		"Abort--xCaller: panic",
	} {
		if !strings.Contains(httpMD, want) {
			t.Fatalf("diagrams/http.md missing %q:\n%s", want, httpMD)
		}
	}

	layersMD := string(tree["diagrams/layers.md"])
	if !strings.Contains(layersMD, "Nested modules:") || !strings.Contains(layersMD, "`nested`") {
		t.Fatalf("diagrams/layers.md missing explicit nested module exclusion:\n%s", layersMD)
	}

	// Verify -no-markdown prunes diagrams/ while preserving json/diagrams.json.
	if _, stderr, code := runCLICmd(t, repo, "generate", "-no-markdown", "./..."); code != 0 {
		t.Fatalf("generate -no-markdown failed: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "diagrams")); !os.IsNotExist(err) {
		t.Fatalf("expected claims/diagrams to be pruned under -no-markdown, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "json", "diagrams.json")); err != nil {
		t.Fatalf("expected claims/json/diagrams.json to remain under -no-markdown: %v", err)
	}
}

func TestV3CoreContractsDeclaredStatesEmptyAndForeignGoroutine(t *testing.T) {
	t.Parallel()

	t.Run("StateMachine.States enforces declared membership and rejects unused state/sequence on passing claims", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_strict_test.go": `package demo_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"github.com/fmind/go-claims"
)

type Parent struct {
	ID string ` + "`json:\"id\"`" + `
}

type BadTarget struct {
	IDs []string ` + "`json:\"ids\"`" + `
}

var (
	mod  = claims.Module{Slug: "strict", Title: "Strict"}
	flow = claims.StateMachine[string]{Group: "st", Name: "Flow", States: []string{"draft", "paid"}}
)

func TestUndeclaredStateStart(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ST-UNDEC-1", Title: "Undeclared Start state"}, func(c *claims.C) {
		s := "typo"
		sm := flow.Observe(c, func() string { return s })
		sm.Start("init", "typo", func() error { return nil })
	})
}

func TestUndeclaredStateTransition(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ST-UNDEC-2", Title: "Undeclared Transition state"}, func(c *claims.C) {
		s := "draft"
		sm := flow.Observe(c, func() string { return s })
		sm.Transition("draft", "ship", "shipped", func() error { s = "shipped"; return nil })
	})
}

func TestUndeclaredStateReject(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ST-UNDEC-3", Title: "Undeclared Reject state"}, func(c *claims.C) {
		s := "ghost"
		sm := flow.Observe(c, func() string { return s })
		sm.Reject("ghost", "op", func() {})
	})
}

func TestEmptyStatePassingFailsClosed(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ST-EMPTY", Title: "Unused StateMachine fails closed"}, func(c *claims.C) {
		_ = (claims.StateMachine[string]{Group: "st", Name: "Unused"}).Observe(c, func() string { return "draft" })
	})
}

func TestEmptySequencePassingFailsClosed(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SEQ-EMPTY", Title: "Unused Sequence fails closed"}, func(c *claims.C) {
		_ = c.Sequence(claims.SequenceSpec{Group: "seq", Title: "Unused"})
	})
}

func TestEmptyStateAndSequenceAllowedInTodo(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "TODO-EMPTY",
		Title:  "Unused StateMachine and Sequence allowed while Todo fails",
		Status: claims.Todo,
		Reason: "wip",
	}, func(c *claims.C) {
		_ = (claims.StateMachine[string]{Group: "st", Name: "Planned"}).Observe(c, func() string { return "draft" })
		_ = c.Sequence(claims.SequenceSpec{Group: "seq", Title: "Planned"})
		c.Fatal("not implemented yet")
	})
}

func TestFKTargetSliceRejected(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "FK-SLICE", Title: "FK targeting slice TargetField rejected"}, func(c *claims.C) {
		claims.Entity[Parent]{
			Group:  "fk",
			Fields: []string{"id"},
			Relationships: []claims.Relationship{
				claims.Rel[BadTarget](claims.Relationship{Field: "id", TargetField: "ids"}),
			},
		}.Verify(c,
			claims.Constrain(claims.Accept("ok", func() {}), "id"),
		)
	})
}

func TestSequenceCallPreservesResultOnError(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SEQ-CALL", Title: "Sequence.Call keeps result label on error"}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "obs", Title: "Call error label"})
		done := seq.Call("Client", "API", "POST /pay")
		done("402 Payment Required", errors.New("declined"))
	})
}

func TestSequenceCallInvalidFromForeignGoroutineDoesNotPanic(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SEQ-GOROUTINE", Title: "Invalid Sequence.Call from HTTP handler fails cleanly"}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "g", Title: "Foreign"})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			// Blank participant from server goroutine must record failure without FailNow/Goexit panic.
			done := seq.Call("", "API", "GET /bad")
			done("ok", nil)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		resp, err := srv.Client().Get(srv.URL)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()
	})
}

func TestTodoInvalidSemanticsBecomesBroken(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "TODO-BADSEM",
		Title:  "Todo with comment-only semantic title turns broken cleanly",
		Status: claims.Todo,
		Reason: "wip",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "seq", Title: "<!--onlycomment-->"})
		done := seq.Call("A", "B", "ping")
		done("pong", nil)
		c.Fatal("wip")
	})
}

func TestContextCarrierInLogAndRedactIsRaceFree(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "CTX-PURE",
		Title: "Values embedding c.Context() do not traverse *claims.C during secret harvesting",
	}, func(c *claims.C) {
		req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/ping?api_key=synth-ctx-qsec-8811", nil)
		if err != nil {
			c.Fatal(err)
		}
		c.Log(req)
		c.Redact(req)
		c.Note("checked synth-ctx-qsec-8811")
	})
}
`,
		})

		// Todo empty state/sequence, Sequence.Call error label, and pure c.Context() carrier pass cleanly.
		okOut, okCode := runGoTestCmd(t, repo, "-race", "-json", "-run", "TestEmptyStateAndSequenceAllowedInTodo|TestSequenceCallPreservesResultOnError|TestContextCarrierInLogAndRedactIsRaceFree", "./...")
		if okCode != 0 {
			t.Fatalf("expected Todo empty + Call error label + Context carrier tests to pass (code=%d):\n%s", okCode, okOut)
		}
		if !strings.Contains(okOut, `402 Payment Required`) {
			t.Fatalf("Sequence.Call did not preserve custom result label on error:\n%s", okOut)
		}
		if strings.Contains(okOut, "synth-ctx-qsec-8811") {
			t.Fatalf("URL query secret leaked from c.Redact(req):\n%s", okOut)
		}

		// Todo with invalid semantic data fails go test AND sets WireEvent status to broken (zero split-brain).
		badSemOut, badSemCode := runGoTestCmd(t, repo, "-json", "-run", "^TestTodoInvalidSemanticsBecomesBroken$", "./...")
		if badSemCode == 0 || !strings.Contains(badSemOut, `\"status\":\"broken\"`) {
			t.Fatalf("expected invalid Todo semantics to fail and emit status=broken (code=%d):\n%s", badSemCode, badSemOut)
		}

		for _, tc := range []struct {
			test string
			want string
		}{
			{test: "TestUndeclaredStateStart", want: `state "typo" is not in StateMachine.States`},
			{test: "TestUndeclaredStateTransition", want: `state "shipped" is not in StateMachine.States`},
			{test: "TestUndeclaredStateReject", want: `state "ghost" is not in StateMachine.States`},
			{test: "TestEmptyStatePassingFailsClosed", want: `recorded zero transitions`},
			{test: "TestEmptySequencePassingFailsClosed", want: `recorded zero messages`},
			{test: "TestFKTargetSliceRejected", want: `incompatible with BadTarget.ids ([]string)`},
			{test: "TestSequenceCallInvalidFromForeignGoroutineDoesNotPanic", want: `from, to, and message are required`},
		} {
			out, code := runGoTestCmd(t, repo, "-v", "-run", "^"+tc.test+"$", "./...")
			if code == 0 || !strings.Contains(out, tc.want) {
				t.Fatalf("%s: expected fail-closed %q (code=%d):\n%s", tc.test, tc.want, code, out)
			}
			if strings.Contains(out, "FailNow") || strings.Contains(out, "panic:") {
				t.Fatalf("%s: unexpected panic/FailNow:\n%s", tc.test, out)
			}
		}
	})

	t.Run("sequences do not synthesize teardown steps and exclude non-implemented claims from diagrams", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_seqstatus_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var modSeq = claims.Module{Slug: "seq", Title: "Seq"}

func TestSeqPassed(t *testing.T) {
	modSeq.Test(t, claims.Spec{ID: "SEQ-OK", Title: "Passing sequence"}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "seq", Title: "Happy flow"})
		done := seq.Call("A", "B", "ping")
		done("pong", nil)
		seq.Stop()
		// Subsequent calls after Stop are ignored cleanly without incrementing omitted counts.
		after := seq.Call("A", "B", "ignored-after-stop")
		after("ignored", nil)
	})
}

func TestSeqTodo(t *testing.T) {
	modSeq.Test(t, claims.Spec{ID: "SEQ-TODO", Title: "Todo sequence", Status: claims.Todo, Reason: "wip"}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "seq", Title: "Planned flow"})
		done := seq.Call("A", "B", "ping")
		done("pong", nil)
		c.Fatal("not implemented yet")
	})
}
`,
		})
		if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
			t.Fatalf("generate failed (code=%d):\n%s", code, stderr)
		}
		seqMDBytes, err := os.ReadFile(filepath.Join(repo, "claims", "seq.md"))
		if err != nil {
			t.Fatal(err)
		}
		seqMD := string(seqMDBytes)
		if !strings.Contains(seqMD, "- Diagrams: [Seq](diagrams/seq.md)") {
			t.Fatalf("claims/seq.md missing diagram link:\n%s", seqMD)
		}
		for _, forbid := range []string{
			"sequence: Happy flow",
			"sequence: Planned flow",
			"- Status: [broken]",
		} {
			if strings.Contains(seqMD, forbid) {
				t.Fatalf("claims/seq.md unexpectedly contains %q:\n%s", forbid, seqMD)
			}
		}
		diagBytes, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "seq.md"))
		if err != nil {
			t.Fatal(err)
		}
		diagMD := string(diagBytes)
		if !strings.Contains(diagMD, "Happy flow") || strings.Contains(diagMD, "Planned flow") || strings.Contains(diagMD, "ignored-after-stop") || strings.Contains(diagMD, "Omitted") {
			t.Fatalf("unexpected sequences in diagrams/seq.md:\n%s", diagMD)
		}
	})
}
