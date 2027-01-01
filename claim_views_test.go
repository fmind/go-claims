package claims_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var (
	modViews = claims.Module{
		Title:       "Diagram Views",
		Description: "Grounded Mermaid diagram compilation across boundaries, packages, requirements, entities, states, and sequences.",
	}
	entModule = claims.Entity[claims.Module]{
		Group:       "sdk",
		Description: "Shared report-level metadata for a suite of claims.",
		Fields:      []string{"Slug", "Title", "Description"},
	}
	entSpec = claims.Entity[claims.Spec]{
		Group:       "sdk",
		Description: "Behavioral claim specification metadata.",
		Fields:      []string{"ID", "Title", "Status", "Tags", "Requires"},
	}
	entCase = claims.Entity[claims.Case]{
		Group:       "sdk",
		Description: "Parameterized sub-case metadata inside a claim.",
		Fields:      []string{"Name", "Params", "Status", "Tags"},
	}
)

func TestViewsAuthoringEntitiesAndConstraints(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-SDK",
		Title:       "Authoring structs enforce slug, ID, and parameter invariants",
		Description: "Public authoring types (`Module`, `Spec`, `Case`) project explicit domain fields and reject reserved slugs, duplicate claim IDs, blank titles, and non-JSON parameters.",
		Tags:        []string{"diagrams", "sdk"},
	}, func(c *claims.C) {
		entModule.Verify(c,
			claims.Constrain(claims.Reject("reserved module slugs like readme or index", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_res_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestReservedSlug(t *testing.T) {
	(claims.Module{Slug: "readme", Title: "Reserved"}).Test(t, claims.Spec{ID: "RES-1", Title: "Reserved"}, func(c *claims.C) {})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "invalid or reserved module slug") {
					c.Fatalf("expected reserved slug rejection, got code=%d out=%q", code, out)
				}
			}), "Slug"),
		)

		entSpec.Verify(c,
			claims.Key(claims.KeyPK, claims.Reject("duplicate claim ID", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_dup_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "dup", Title: "Dup"}

func TestDupA(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "DUP-1", Title: "First"}, func(c *claims.C) {})
}

func TestDupB(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "DUP-1", Title: "Second"}, func(c *claims.C) {})
}
`,
				})
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code == 0 || !strings.Contains(stderr, "duplicate claim ID") {
					c.Fatalf("expected duplicate claim ID rejection, got code=%d stderr=%q", code, stderr)
				}
			}), "ID"),
			claims.Constrain(claims.Reject("blank claim title", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_notitle_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBlankSpecTitle(t *testing.T) {
	(claims.Module{Title: "Mod"}).Test(t, claims.Spec{ID: "NT-1"}, func(c *claims.C) {})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "Spec.Title is required") {
					c.Fatalf("expected blank Spec.Title rejection, got code=%d out=%q", code, out)
				}
			}), "Title"),
			claims.Constrain(claims.Reject("self-referential or invalid required claim IDs", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_badreq_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestSelfRequires(t *testing.T) {
	(claims.Module{Title: "Mod"}).Test(t, claims.Spec{ID: "SELF-1", Title: "Self", Requires: []string{"SELF-1"}}, func(c *claims.C) {})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "cannot require itself") {
					c.Fatalf("expected self-requirement rejection, got code=%d out=%q", code, out)
				}
			}), "Requires"),
		)

		entCase.Verify(c,
			claims.Constrain(claims.Reject("unsupported non-JSON struct params", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_badparam_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type opaque struct{ X int }

func TestBadCaseParam(t *testing.T) {
	(claims.Module{Title: "BadParam"}).Test(t, claims.Spec{ID: "BP-1", Title: "Bad param"}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Params: claims.Params{"obj": opaque{X: 1}}}, func(sub *claims.C) {})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "JSON-safe") {
					c.Fatalf("expected non-JSON param rejection, got code=%d out=%q", code, out)
				}
			}), "Params"),
		)
	})
}

func TestViewsEntityKeysAndForeignKeyCardinality(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-ENTITY-REL",
		Title:       "Entity descriptors verify keys and render accurate foreign-key cardinality",
		Description: "Verified `claims.Rel[T]` foreign keys earn `FK` badges and emit many-to-one (`}o..||` or `}o..o|`), slice many-to-many (`}o..o{`), or strict zero-or-one (`|o..||` / `|o..o|`) cardinality for single-field unique keys (`PK`/`UK`), while composite-key FKs stay many-to-one and invalid declarations fail closed.",
		Tags:        []string{"diagrams", "sdk"},
		Requires:    []string{"VIEW-GROUNDED"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("emit PK, UK, FK badges and accurate ER cardinality for foreign keys", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_er_test.go": `package demo_test

import (
	"database/sql"
	"errors"
	"testing"
	"github.com/fmind/go-claims"
)

var (
	errDup  = errors.New("duplicate")
	errNoFK = errors.New("unknown foreign key")
)

type User struct {
	ID    string ` + "`json:\"id\"`" + `
	Email string ` + "`json:\"email\"`" + `
}

type Order struct {
	ID         string           ` + "`json:\"id\"`" + `
	CustomerID string           ` + "`json:\"customer_id\"`" + `
	ReviewerID sql.Null[string] ` + "`json:\"reviewer_id\"`" + `
	WatcherIDs []string         ` + "`json:\"watcher_ids\"`" + `
}

type Profile struct {
	UserID string ` + "`json:\"user_id\"`" + `
}

type Badge struct {
	ID     string           ` + "`json:\"id\"`" + `
	UserID sql.Null[string] ` + "`json:\"user_id\"`" + `
}

type TeamMember struct {
	TeamID string ` + "`json:\"team_id\"`" + `
	UserID string ` + "`json:\"user_id\"`" + `
}

func TestERCardinality(t *testing.T) {
	(claims.Module{Slug: "er", Title: "ER"}).Test(t, claims.Spec{ID: "ER-1", Title: "Verify ER relations"}, func(c *claims.C) {
		claims.Entity[User]{
			Group:  "shop",
			Fields: []string{"id", "email"},
		}.Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate id", func() error { return errDup }, errDup), "id"),
			claims.Key(claims.KeyUK, claims.RejectErr("duplicate email", func() error { return errDup }, errDup), "email"),
		)
		claims.Entity[Order]{
			Group:  "shop",
			Fields: []string{"id", "customer_id", "reviewer_id", "watcher_ids"},
		}.WithRelationships(
			claims.Rel[User](claims.Relationship{
				Field:       "customer_id",
				TargetField: "id",
				Label:       "belongs to",
				Rule:        claims.RejectErr("unknown customer", func() error { return errNoFK }, errNoFK),
			}),
			claims.Rel[User](claims.Relationship{
				Field:       "reviewer_id",
				TargetField: "id",
				Label:       "reviewed by",
				Rule:        claims.RejectErr("unknown reviewer", func() error { return errNoFK }, errNoFK),
			}),
			claims.Rel[User](claims.Relationship{
				Field:       "watcher_ids",
				TargetField: "id",
				Label:       "watched by",
				Rule:        claims.RejectErr("unknown watcher", func() error { return errNoFK }, errNoFK),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate id", func() error { return errDup }, errDup), "id"),
		)
		claims.Entity[Profile]{
			Group:  "shop",
			Fields: []string{"user_id"},
		}.WithRelationships(
			claims.Rel[User](claims.Relationship{
				Field:       "user_id",
				TargetField: "id",
				Label:       "extends",
				Rule:        claims.RejectErr("unknown user", func() error { return errNoFK }, errNoFK),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate user_id", func() error { return errDup }, errDup), "user_id"),
		)
		claims.Entity[Badge]{
			Group:  "shop",
			Fields: []string{"id", "user_id"},
		}.WithRelationships(
			claims.Rel[User](claims.Relationship{
				Field:       "user_id",
				TargetField: "id",
				Label:       "assigned to",
				Rule:        claims.RejectErr("unknown badge owner", func() error { return errNoFK }, errNoFK),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate badge id", func() error { return errDup }, errDup), "id"),
			claims.Key(claims.KeyUK, claims.RejectErr("duplicate badge user", func() error { return errDup }, errDup), "user_id"),
		)
		claims.Entity[TeamMember]{
			Group:  "shop",
			Fields: []string{"team_id", "user_id"},
		}.WithRelationships(
			claims.Rel[User](claims.Relationship{
				Field:       "user_id",
				TargetField: "id",
				Label:       "member",
				Rule:        claims.RejectErr("unknown member", func() error { return errNoFK }, errNoFK),
			}),
		).Verify(c,
			claims.Key(claims.KeyPK, claims.RejectErr("duplicate membership", func() error { return errDup }, errDup), "team_id", "user_id"),
		)
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				shopMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "shop.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(shopMD)
				for _, want := range []string{
					"string id PK",
					"string email UK",
					"string customer_id FK",
					`string reviewer_id FK "nullable"`,
					"string[] watcher_ids FK",
					`Order }o..|| User : "belongs to (id)"`,
					`Order }o..o| User : "reviewed by (id)"`,
					`Order }o..o{ User : "watched by (id)"`,
					`Profile |o..|| User : "extends (id)"`,
					`Badge |o..o| User : "assigned to (id)"`,
					`TeamMember }o..|| User : "member (id)"`,
				} {
					if !strings.Contains(mdStr, want) {
						c.Fatalf("diagrams/shop.md missing %q:\n%s", want, mdStr)
					}
				}
			}),
			claims.Reject("entities without fields, without constraints, or with mismatched FK types", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_badent_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type Source struct {
	ID string ` + "`json:\"id\"`" + `
}

type Target struct {
	ID int ` + "`json:\"id\"`" + `
}

var mod = claims.Module{Title: "BadEnt"}

func TestNoFields(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BE-1", Title: "Missing fields"}, func(c *claims.C) {
		claims.Entity[Source]{}.Verify(c, claims.Constrain(claims.Accept("ok", func() {})))
	})
}

func TestNoConstraints(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BE-2", Title: "Missing constraints"}, func(c *claims.C) {
		claims.Entity[Source]{Fields: []string{"id"}}.Verify(c)
	})
}

func TestFKTypeMismatch(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BE-3", Title: "Incompatible FK"}, func(c *claims.C) {
		claims.Entity[Source]{
			Fields: []string{"id"},
			Relationships: []claims.Relationship{
				claims.Rel[Target](claims.Relationship{Field: "id", TargetField: "id"}),
			},
		}.Verify(c, claims.Constrain(claims.Accept("ok", func() {}), "id"))
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 ||
					!strings.Contains(out, "Entity.Fields is required") ||
					!strings.Contains(out, "at least one constraint is required") ||
					!strings.Contains(out, "incompatible with Target.id") {
					c.Fatalf("expected entity guard failures, got code=%d out=%q", code, out)
				}
			}),
		)
	})
}

func TestViewsStateMachineGuardsAndTerminal(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-STATES",
		Title:       "State machines verify terminal exits, unreached states, and closed sets",
		Description: "State diagrams record terminal `End` transitions, `RejectErr` guards, and unreached declared states while failing closed on undeclared states, mutated rejected states, or unused observers.",
		Tags:        []string{"diagrams", "sdk"},
		Requires:    []string{"VIEW-GROUNDED"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("record terminal exits, RejectErr guards, and unreached declared states", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_sm_test.go": `package demo_test

import (
	"errors"
	"testing"
	"github.com/fmind/go-claims"
)

type Status string

const (
	Draft     Status = "draft"
	Paid      Status = "paid"
	Cancelled Status = "cancelled"
)

var errAlreadyPaid = errors.New("already paid")

func TestStateDiagram(t *testing.T) {
	(claims.Module{Slug: "sm", Title: "SM"}).Test(t, claims.Spec{ID: "SM-1", Title: "Order states"}, func(c *claims.C) {
		cur := Draft
		sm := (claims.StateMachine[Status]{Group: "sm", States: []Status{Draft, Paid, Cancelled}}).Observe(c, func() Status { return cur })
		sm.Start("create", Draft, func() error { cur = Draft; return nil })
		sm.Transition(Draft, "pay", Paid, func() error { cur = Paid; return nil })
		sm.RejectErr(Paid, "cancel", func() error { return errAlreadyPaid }, errAlreadyPaid)
		sm.End(Paid, "archive", nil)
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				smMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "sm.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(smMD)
				for _, want := range []string{
					"paid --> [*] : archive",
					"Unreached declared states: `cancelled`",
					"rejected (unchanged)",
					"terminal",
				} {
					if !strings.Contains(mdStr, want) {
						c.Fatalf("diagrams/sm.md missing %q:\n%s", want, mdStr)
					}
				}
			}),
			claims.Reject("undeclared states, unused observers, and mutated rejected states", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_badsm_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var (
	mod  = claims.Module{Title: "BadSM"}
	flow = claims.StateMachine[string]{Group: "sm", Name: "Flow", States: []string{"draft", "paid"}}
)

func TestUndeclaredState(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BSM-1", Title: "Undeclared"}, func(c *claims.C) {
		s := "draft"
		sm := flow.Observe(c, func() string { return s })
		sm.Transition("draft", "ship", "shipped", func() error { s = "shipped"; return nil })
	})
}

func TestUnusedObserver(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BSM-2", Title: "Unused"}, func(c *claims.C) {
		_ = flow.Observe(c, func() string { return "draft" })
	})
}

func TestMutatedReject(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "BSM-3", Title: "Mutated reject"}, func(c *claims.C) {
		s := "paid"
		sm := flow.Observe(c, func() string { return s })
		sm.Reject("paid", "reset", func() { s = "draft" })
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 ||
					!strings.Contains(out, `not in StateMachine.States`) ||
					!strings.Contains(out, `recorded zero transitions`) ||
					!strings.Contains(out, `changed to "draft", want unchanged "paid"`) {
					c.Fatalf("expected state machine guard failures, got code=%d out=%q", code, out)
				}
			}),
		)
	})
}

func TestViewsGroundedDiagramExclusion(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-GROUNDED",
		Title:       "Diagrams include only passing implemented claims",
		Description: "Facts emitted inside `todo` or runtime-`skipped` claims never enter `diagrams.json` or `claims/diagrams/`, while passing `implemented` facts compile cleanly.",
		Tags:        []string{"diagrams"},
		Requires:    []string{"LIFE-STATES"},
	}, func(c *claims.C) {
		c.Step("Exclude todo and runtime-skipped entities while compiling passing entities", func() {
			repo := writeTempModule(c, map[string]string{
				"claim_grounded_test.go": `package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

type LiveItem struct {
	ID string ` + "`json:\"id\"`" + `
}

type PlannedItem struct {
	ID string ` + "`json:\"id\"`" + `
}

type DeferredItem struct {
	ID string ` + "`json:\"id\"`" + `
}

var mod = claims.Module{Slug: "grounded", Title: "Grounded"}

func TestImplementedEntity(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "GRD-1", Title: "Live entity compiles"}, func(c *claims.C) {
		claims.Entity[LiveItem]{
			Group:  "domain",
			Fields: []string{"id"},
		}.Verify(c,
			claims.Constrain(claims.Accept("non-empty id", func() {}), "id"),
		)
	})
}

func TestTodoExcluded(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "GRD-TODO",
		Title:  "Planned entity excluded from diagrams",
		Status: claims.Todo,
		Reason: "planned",
	}, func(c *claims.C) {
		claims.Entity[PlannedItem]{
			Group:  "domain",
			Fields: []string{"id"},
		}.Verify(c,
			claims.Constrain(claims.Accept("planned invariant", func() {}), "id"),
		)
		c.Fatal("not built yet")
	})
}

func TestSkippedExcluded(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "GRD-SKIP",
		Title: "Runtime-skipped entity excluded from diagrams",
	}, func(c *claims.C) {
		claims.Entity[DeferredItem]{
			Group:  "domain",
			Fields: []string{"id"},
		}.Verify(c,
			claims.Constrain(claims.Accept("deferred invariant", func() {}), "id"),
		)
		c.Skip("deferred environment")
	})
}
`,
			})
			if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			diagJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "diagrams.json"))
			if err != nil {
				c.Fatal(err)
			}
			jsonStr := string(diagJSON)
			if !strings.Contains(jsonStr, "LiveItem") {
				c.Fatalf("passing LiveItem missing from diagrams.json:\n%s", jsonStr)
			}
			for _, excluded := range []string{"PlannedItem", "DeferredItem"} {
				if strings.Contains(jsonStr, excluded) {
					c.Fatalf("unproven %s leaked into diagrams.json:\n%s", excluded, jsonStr)
				}
			}
			domainMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "domain.md"))
			if err != nil {
				c.Fatal(err)
			}
			mdStr := string(domainMD)
			if !strings.Contains(mdStr, "LiveItem") || strings.Contains(mdStr, "PlannedItem") || strings.Contains(mdStr, "DeferredItem") {
				c.Fatalf("unexpected entities in diagrams/domain.md:\n%s", mdStr)
			}
		})
	})
}

func TestViewsHTTPSeqComposition(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-HTTPSEQ",
		Title:       "Sequences and httpseq adapters capture HTTP flows and enforce bounds",
		Description: "Optional `httpseq.WrapHandler` and `httpseq.WrapTransport` adapters compose on `Sequence.Call` to capture 2xx and 5xx HTTP flows, support `seq.Stop()` and secret redaction, and fail closed when a sequence records zero messages.",
		Tags:        []string{"diagrams", "http"},
		Requires:    []string{"PRIV-REDACT", "VIEW-GROUNDED"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("capture 2xx and 5xx HTTP flows, freeze with Stop, and scrub credentials", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_httpseq_test.go": `package demo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

func TestHTTPSeqCapture(t *testing.T) {
	(claims.Module{Slug: "api", Title: "API"}).Test(t, claims.Spec{ID: "API-1", Title: "Live HTTP sequence"}, func(c *claims.C) {
		handlerSeq := c.Sequence(claims.SequenceSpec{Group: "api", Title: "Handle items request"})
		transportSeq := c.Sequence(claims.SequenceSpec{Group: "api", Title: "Client calls items endpoint"})
		manualVal := "synth-manual-redact-7744"
		authVal := "synth-bearer-token-9921"
		handlerSeq.Redact(manualVal)

		mux := http.NewServeMux()
		mux.Handle("GET /items/{id}", httpseq.WrapHandler(handlerSeq, "Edge", "ItemsAPI", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("id") == "500" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{\"id\":\"42\"}"))
		}), httpseq.WithResponseLabel(func(status int, _ http.Header) string {
			if status == http.StatusInternalServerError {
				return "500 upstream error " + manualVal
			}
			return ""
		})))
		srv := httptest.NewServer(mux)
		defer srv.Close()

		client := &http.Client{Transport: httpseq.WrapTransport(transportSeq, "Browser", "Edge", srv.Client().Transport, httpseq.WithRequestLabel(func(r *http.Request) string {
			return r.Method + " /items/{id}"
		}))}
		for _, path := range []string{"/items/42", "/items/500"} {
			req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, srv.URL+path, nil)
			if err != nil {
				c.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+authVal)
			resp, err := client.Do(req)
			if err != nil {
				c.Fatal(err)
			}
			_ = resp.Body.Close()
		}
		handlerSeq.Stop()
		// Subsequent requests after Stop are ignored without incrementing Omitted.
		req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, srv.URL+"/items/99", nil)
		if err != nil {
			c.Fatal(err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()
		// Echo both the auto-harvested Authorization bearer token and the manually redacted token into notes.
		c.Note("echoed " + authVal + " " + manualVal)
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				apiMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "api.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(apiMD)
				for _, want := range []string{
					"Browser->>+Edge: GET /items/{id}",
					"Edge-->>Browser: 200 application/json",
					"Edge--xBrowser: 500",
					"Edge->>+ItemsAPI: GET /items/{id}",
					"ItemsAPI-->>Edge: 200 application/json",
					"ItemsAPI--xEdge: 500 upstream error ***",
				} {
					if !strings.Contains(mdStr, want) {
						c.Fatalf("diagrams/api.md missing %q:\n%s", want, mdStr)
					}
				}
				for _, forbid := range []string{"/items/42", "/items/99", "synth-bearer-token-9921", "synth-manual-redact-7744", "Omitted"} {
					if strings.Contains(mdStr, forbid) {
						c.Fatalf("diagrams/api.md unexpectedly contains %q:\n%s", forbid, mdStr)
					}
				}
				modMD, err := os.ReadFile(filepath.Join(repo, "claims", "api.md"))
				if err != nil {
					c.Fatal(err)
				}
				modStr := string(modMD)
				if !strings.Contains(modStr, `echoed \*\*\* \*\*\*`) || strings.Contains(modStr, "synth-bearer-token-9921") || strings.Contains(modStr, "synth-manual-redact-7744") {
					c.Fatalf("claims/api.md did not scrub echoed HTTP secrets:\n%s", modStr)
				}
			}),
			claims.Reject("empty sequences with zero messages on passing claims", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_emptyseq_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
)
func TestEmptySeq(t *testing.T) {
	(claims.Module{Title: "Seq"}).Test(t, claims.Spec{ID: "SEQ-0", Title: "Empty sequence"}, func(c *claims.C) {
		_ = c.Sequence(claims.SequenceSpec{Title: "Unused"})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "recorded zero messages") {
					c.Fatalf("expected empty sequence rejection, got code=%d out=%q", code, out)
				}
			}),
		)
	})
}

func TestViewsRequirementsGraphAndDiagram(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-REQUIRES",
		Title:       "Spec.Requires validates claim DAGs and emits requirements diagrams",
		Description: "Declaring `Spec.Requires` compiles a compact module-level dependency `flowchart LR` in `claims/diagrams/requirements.md` and per-module `## Dependencies` zoom diagrams in `claims/<module>.md` with clickable cross-module links while failing closed on unknown targets, cycles, and `implemented` claims requiring unfinished prerequisites.",
		Tags:        []string{"diagrams", "reporting", "sdk"},
		Requires:    []string{"LIFE-STATES", "RPT-PAIRED", "VIEW-SDK"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("compile module overview and per-module Requires zoom diagrams with clickable traceability links", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_core_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var modCore = claims.Module{Slug: "core", Title: "Core"}

func TestCoreBase(t *testing.T) {
	modCore.Test(t, claims.Spec{
		ID:    "CORE-1",
		Title: "Validates core requests",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}
`,
					"claim_api_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var modAPI = claims.Module{Slug: "api", Title: "API"}

func TestAPIEndpoint(t *testing.T) {
	modAPI.Test(t, claims.Spec{
		ID:       "API-1",
		Title:    "Serves authenticated API traffic",
		Requires: []string{"CORE-1"},
	}, func(c *claims.C) {
		c.Note("ok")
	})
}

func TestAPIStreamTodo(t *testing.T) {
	modAPI.Test(t, claims.Spec{
		ID:       "API-TODO",
		Title:    "Streams live API updates",
		Status:   claims.Todo,
		Reason:   "scheduled for next milestone",
		Requires: []string{"API-1", "CORE-1"},
	}, func(c *claims.C) {
		c.Fatal("not built yet")
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				reqMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "requirements.md"))
				if err != nil {
					c.Fatal(err)
				}
				reqStr := string(reqMD)
				for _, want := range []string{
					"flowchart LR",
					`api["API"]`,
					`core["Core"]`,
					`api -->|"2"| core`,
					`| Requires`,
					`| Required by`,
					`[CORE-1](../core.md#core-1-validates-core-requests)`,
				} {
					if !strings.Contains(reqStr, want) {
						c.Fatalf("diagrams/requirements.md missing %q:\n%s", want, reqStr)
					}
				}
				if strings.Contains(reqStr, "requirementDiagram") {
					c.Fatalf("diagrams/requirements.md should use compact module flowchart instead of requirementDiagram:\n%s", reqStr)
				}
				apiMD, err := os.ReadFile(filepath.Join(repo, "claims", "api.md"))
				if err != nil {
					c.Fatal(err)
				}
				for _, want := range []string{
					"- Requires: [CORE-1](core.md#core-1-validates-core-requests)",
					"- Requires: [API-1](#api-1-serves-authenticated-api-traffic), [CORE-1](core.md#core-1-validates-core-requests)",
					"## Dependencies",
					`API_TODO["[todo] API-TODO"]`,
					`API_TODO --> API_1`,
					`API_1 -.-> CORE_1`,
					`style API_TODO fill:none,stroke-dasharray:5 3`,
				} {
					if !strings.Contains(string(apiMD), want) {
						c.Fatalf("claims/api.md missing %q:\n%s", want, apiMD)
					}
				}
				// Filtered preview still works when a cross-module prerequisite is outside -run scope.
				previewOut, stderr, code := runCLICmd(c, repo, "preview", "-run", "TestAPIEndpoint", "./...")
				if code != 0 || !strings.Contains(previewOut, "- Requires: `CORE-1`") {
					c.Fatalf("preview with external Requires got code=%d stderr=%q out=%q", code, stderr, previewOut)
				}
			}),
			claims.Reject("unknown targets, dependency cycles, and implemented claims requiring todo specs", func() {
				badSuites := []struct {
					name    string
					src     string
					wantErr string
				}{
					{
						name: "unknown target",
						src: `package demo_test
import ("testing"; "github.com/fmind/go-claims")
func TestUnknown(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-1", Title: "Dangling", Requires: []string{"NOPE-1"}}, func(c *claims.C) {})
}
`,
						wantErr: `requires unknown claim "NOPE-1"`,
					},
					{
						name: "cycle",
						src: `package demo_test
import ("testing"; "github.com/fmind/go-claims")
var mod = claims.Module{Title: "Cyc"}
func TestA(t *testing.T) { mod.Test(t, claims.Spec{ID: "CYC-A", Title: "A", Requires: []string{"CYC-B"}}, func(c *claims.C) {}) }
func TestB(t *testing.T) { mod.Test(t, claims.Spec{ID: "CYC-B", Title: "B", Requires: []string{"CYC-A"}}, func(c *claims.C) {}) }
`,
						wantErr: "cycle",
					},
					{
						name: "implemented requires todo",
						src: `package demo_test
import ("testing"; "github.com/fmind/go-claims")
var mod = claims.Module{Title: "Ground"}
func TestTodo(t *testing.T) { mod.Test(t, claims.Spec{ID: "G-TODO", Title: "Planned", Status: claims.Todo, Reason: "wip"}, func(c *claims.C) { c.Fatal("wip") }) }
func TestImpl(t *testing.T) { mod.Test(t, claims.Spec{ID: "G-IMPL", Title: "Live", Requires: []string{"G-TODO"}}, func(c *claims.C) {}) }
`,
						wantErr: `implemented claim "G-IMPL" cannot require todo claim "G-TODO"`,
					},
				}
				for _, tc := range badSuites {
					repo := writeTempModule(c, map[string]string{"claim_bad_test.go": tc.src})
					_, stderr, code := runCLICmd(c, repo, "generate", "./...")
					if code == 0 || !strings.Contains(stderr, tc.wantErr) {
						c.Fatalf("%s: expected error containing %q, got code=%d stderr=%q", tc.name, tc.wantErr, code, stderr)
					}
				}
			}),
		)
	})
}
