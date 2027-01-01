package claims_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modViews = claims.Module{
	Title:       "Diagram Views",
	Description: "Grounded Mermaid diagram compilation across boundaries, packages, entities, states, and sequences.",
}

func TestViewsAuthoringEntitiesAndConstraints(t *testing.T) {
	t.Parallel()

	var (
		entModule = claims.Entity[claims.Module]{
			Group:       "sdk",
			Description: "Shared report-level metadata for a suite of claims.",
			Fields:      []string{"Slug", "Title", "Description"},
		}
		entSpec = claims.Entity[claims.Spec]{
			Group:       "sdk",
			Description: "Behavioral claim specification metadata.",
			Fields:      []string{"ID", "Title", "Status", "Tags"},
		}
		entCase = claims.Entity[claims.Case]{
			Group:       "sdk",
			Description: "Parameterized sub-case metadata inside a claim.",
			Fields:      []string{"Name", "Params", "Status", "Tags"},
		}
	)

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

func TestViewsGroundedDiagramExclusion(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-GROUNDED",
		Title:       "Diagrams include only passing implemented claims",
		Description: "Facts emitted inside `todo` or runtime-`skipped` claims never enter `diagrams.json` or `claims/diagrams/`, while passing `implemented` facts compile cleanly.",
		Tags:        []string{"diagrams"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("exclude todo and runtime-skipped entities while compiling passing entities", func() {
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
			}),
		)
	})
}

func TestViewsHTTPSeqComposition(t *testing.T) {
	t.Parallel()

	modViews.Test(t, claims.Spec{
		ID:          "VIEW-HTTPSEQ",
		Title:       "`httpseq` wraps HTTP handlers and transports on `Sequence.Call`",
		Description: "Optional `httpseq.WrapHandler` and `httpseq.WrapTransport` adapters compose purely on `Sequence.Call` to capture live HTTP request and response flows without sharing one sequence across an async TCP hop.",
		Tags:        []string{"diagrams", "http"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("capture client and server HTTP hops into grounded Mermaid sequences", func() {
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

		mux := http.NewServeMux()
		mux.Handle("GET /items/{id}", httpseq.WrapHandler(handlerSeq, "Edge", "ItemsAPI", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{\"id\":\"42\"}"))
		})))
		srv := httptest.NewServer(mux)
		defer srv.Close()

		client := &http.Client{Transport: httpseq.WrapTransport(transportSeq, "Browser", "Edge", srv.Client().Transport, httpseq.WithRequestLabel(func(r *http.Request) string {
			return r.Method + " /items/{id}"
		}))}
		req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, srv.URL+"/items/42", nil)
		if err != nil {
			c.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()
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
					"Edge->>+ItemsAPI: GET /items/{id}",
					"ItemsAPI-->>Edge: 200 application/json",
				} {
					if !strings.Contains(mdStr, want) {
						c.Fatalf("diagrams/api.md missing %q:\n%s", want, mdStr)
					}
				}
				if strings.Contains(mdStr, "/items/42") {
					c.Fatalf("dynamic path ID leaked into diagrams/api.md:\n%s", mdStr)
				}
			}),
		)
	})
}
