package claims_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modLifecycle = claims.Module{
	Title:       "Lifecycle",
	Description: "Spec-first lifecycle transitions, strict todo execution, parameterized cases, nested steps, and parallel safety.",
}

var claimLifecycle = claims.StateMachine[string]{
	Group:  "lifecycle",
	Name:   "ClaimLifecycle",
	States: []string{"todo", "implemented", "skipped", "broken"},
}

func readSingleClaimStatus(c *claims.C, raw []byte) string {
	c.Helper()
	var mod struct {
		Claims []struct {
			Status string `json:"status"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(raw, &mod); err != nil || len(mod.Claims) != 1 {
		c.Fatalf("decode module report: err=%v mod=%+v", err, mod)
	}
	return mod.Claims[0].Status
}

func TestLifeTodoStrictExpectedFailure(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-TODO",
		Title:       "Planned `todo` claims enforce expected failure until promoted",
		Description: "Strict `todo` enforcement keeps failing specs green, rejects `c.Skip`, turns unexpected passes `broken`, and promotes cleanly to `implemented` once `claims.Todo` is removed.",
		Tags:        []string{"lifecycle"},
	}, func(c *claims.C) {
		var status string
		sm := claimLifecycle.Observe(c, func() string { return status })

		sm.Start("declare todo with failing assertions", "todo", func() error {
			repo := writeFixtureModule(c, "lifecycle_todo", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "-draft", "./...")
			if code != 0 {
				return fmt.Errorf("draft generate failed (code %d): %s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "plan.json"))
			if err != nil {
				return err
			}
			status = readSingleClaimStatus(c, data)
			return nil
		})

		sm.Reject("todo", "c.Skip", func() {
			repo := writeTempModule(c, map[string]string{
				"claim_todoskip_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestTodoSkip(t *testing.T) {
	(claims.Module{Title: "Plan"}).Test(t, claims.Spec{
		ID:     "PLAN-SKIP",
		Title:  "Todo must not skip",
		Status: claims.Todo,
	}, func(c *claims.C) {
		c.Skip("not allowed")
	})
}
`,
			})
			out, code := runGoTestCmd(c, repo, "./...")
			if code == 0 || !strings.Contains(out, "todo claim must not call Skip") {
				c.Fatalf("expected todo Skip rejection, got code=%d out=%q", code, out)
			}
		})

		sm.Transition("todo", "implement feature and remove Todo marker", "implemented", func() error {
			repo := writeFixtureModule(c, "lifecycle_todo", nil)
			planPath := filepath.Join(repo, "claim_todo_test.go")
			raw, err := os.ReadFile(planPath)
			if err != nil {
				return err
			}
			implemented := strings.ReplaceAll(string(raw), "Status: claims.Todo,", "Status: claims.Implemented,")
			implemented = strings.ReplaceAll(implemented, `c.Fatal("not implemented yet")`, `c.Note("feature shipped")`)
			if err := os.WriteFile(planPath, []byte(implemented), 0o644); err != nil {
				return err
			}
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				return fmt.Errorf("direct promotion generate failed (code %d): %s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "plan.json"))
			if err != nil {
				return err
			}
			status = readSingleClaimStatus(c, data)
			return nil
		})

		var xpassStatus string
		xpassSM := claimLifecycle.Observe(c, func() string { return xpassStatus })

		xpassSM.Start("declare todo with failing assertions", "todo", func() error {
			repo := writeFixtureModule(c, "lifecycle_todo", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "-draft", "./...")
			if code != 0 {
				return fmt.Errorf("draft generate failed (code %d): %s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "plan.json"))
			if err != nil {
				return err
			}
			xpassStatus = readSingleClaimStatus(c, data)
			return nil
		})

		xpassSM.Transition("todo", "assertions pass while still todo", "broken", func() error {
			repo := writeFixtureModule(c, "lifecycle_xpass", nil)
			out, code := runGoTestCmd(c, repo, "./...")
			if code == 0 {
				return fmt.Errorf("expected plain go test to fail on unexpected todo pass, got code 0:\n%s", out)
			}
			if !strings.Contains(out, "unexpectedly passed") {
				return fmt.Errorf("expected explicit XPASS failure message, got:\n%s", out)
			}
			previewOut, _, _ := runCLICmd(c, repo, "preview", "-format", "json", "./...")
			_, jsonBody, ok := strings.Cut(previewOut, "--- preview: json/plan.json ---\n")
			if !ok {
				return fmt.Errorf("expected plan.json in preview output:\n%s", previewOut)
			}
			xpassStatus = readSingleClaimStatus(c, []byte(jsonBody))
			if _, _, genCode := runCLICmd(c, repo, "generate", "-draft", "./..."); genCode == 0 {
				return errors.New("expected generate to fail on unexpected todo pass")
			}
			return nil
		})

		xpassSM.Transition("broken", "remove Todo marker after XPASS", "implemented", func() error {
			repo := writeFixtureModule(c, "lifecycle_xpass", nil)
			planPath := filepath.Join(repo, "claim_xpass_test.go")
			raw, err := os.ReadFile(planPath)
			if err != nil {
				return err
			}
			promoted := strings.ReplaceAll(string(raw), "Status: claims.Todo,", "Status: claims.Implemented,")
			if err := os.WriteFile(planPath, []byte(promoted), 0o644); err != nil {
				return err
			}
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				return fmt.Errorf("promoted generate failed (code %d): %s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "plan.json"))
			if err != nil {
				return err
			}
			xpassStatus = readSingleClaimStatus(c, data)
			return nil
		})
	})
}

func TestLifeStatesAndOpenItems(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-STATES",
		Title:       "Claim statuses fold deterministically into counts and open items",
		Description: "Each claim and sub-case status (`implemented`, `todo`, `skipped`, `broken`) folds deterministically with `open_items` ordered `broken > todo > skipped`.",
		Tags:        []string{"lifecycle"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Reject("undeclared status values", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_badstatus_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBadStatus(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{
		ID:     "BAD-ST",
		Title:  "Unknown status fails",
		Status: claims.Status("draft"),
	}, func(c *claims.C) {})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "invalid claim status") {
					c.Fatalf("expected invalid claim status rejection, got code=%d out=%q", code, out)
				}
			}),
		)

		byID := make(map[string]string)
		c.Step("Fold mixed lifecycle statuses into counts and ordered `open_items`", func() {
			repo := writeFixtureModule(c, "lifecycle_states", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			indexData, err := os.ReadFile(filepath.Join(repo, "claims", "json", "index.json"))
			if err != nil {
				c.Fatal(err)
			}
			var idx struct {
				Counts struct {
					Total       int `json:"total"`
					Implemented int `json:"implemented"`
					Todo        int `json:"todo"`
					Skipped     int `json:"skipped"`
					Broken      int `json:"broken"`
				} `json:"counts"`
				OpenItems []struct {
					ID     string  `json:"id"`
					Status string  `json:"status"`
					Reason *string `json:"reason"`
				} `json:"open_items"`
			}
			if err := json.Unmarshal(indexData, &idx); err != nil {
				c.Fatalf("decode index.json: %v\n%s", err, indexData)
			}
			if idx.Counts.Total != 3 || idx.Counts.Implemented != 1 || idx.Counts.Todo != 1 || idx.Counts.Skipped != 1 || idx.Counts.Broken != 0 {
				c.Fatalf("unexpected index counts: %+v", idx.Counts)
			}
			if len(idx.OpenItems) != 2 ||
				idx.OpenItems[0].ID != "ST-MODE" || idx.OpenItems[0].Status != "todo" || idx.OpenItems[0].Reason == nil || *idx.OpenItems[0].Reason != "delegation pending" ||
				idx.OpenItems[1].ID != "ST-SKIP" || idx.OpenItems[1].Status != "skipped" || idx.OpenItems[1].Reason == nil || *idx.OpenItems[1].Reason != "deferred to v2" {
				c.Fatalf("unexpected open_items (expected todo then skipped): %+v", idx.OpenItems)
			}
			statesData, err := os.ReadFile(filepath.Join(repo, "claims", "json", "states.json"))
			if err != nil {
				c.Fatal(err)
			}
			var mod struct {
				Claims []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"claims"`
			}
			if err := json.Unmarshal(statesData, &mod); err != nil {
				c.Fatalf("decode states.json: %v", err)
			}
			for _, cl := range mod.Claims {
				byID[cl.ID] = cl.Status
			}
		})

		var activeStatus string
		activeSM := claimLifecycle.Observe(c, func() string { return activeStatus })
		activeSM.Start("declare implemented with passing assertions", "implemented", func() error {
			activeStatus = byID["ST-OK"]
			return nil
		})
		activeSM.Transition("implemented", "assertions fail on active claim", "broken", func() error {
			repo := writeTempModule(c, map[string]string{
				"claim_fail_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestActiveRegression(t *testing.T) {
	(claims.Module{Slug: "fail", Title: "Fail"}).Test(t, claims.Spec{
		ID:    "FAIL-1",
		Title: "Active regression breaks claim",
	}, func(c *claims.C) {
		c.Fatal("regression detected")
	})
}
`,
				"claim_open_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var modOpen = claims.Module{Slug: "open", Title: "Open"}

func TestOpenTodo(t *testing.T) {
	modOpen.Test(t, claims.Spec{
		ID:     "OPEN-TODO",
		Title:  "Pending claim",
		Status: claims.Todo,
		Reason: "pending",
	}, func(c *claims.C) {
		c.Fatal("pending")
	})
}

func TestOpenSkipped(t *testing.T) {
	modOpen.Test(t, claims.Spec{
		ID:     "OPEN-SKIP",
		Title:  "Deferred claim",
		Status: claims.Skipped,
		Reason: "deferred",
	}, nil)
}
`,
			})
			previewOut, _, _ := runCLICmd(c, repo, "preview", "-format", "json", "./...")
			_, idxJSON, ok := strings.Cut(previewOut, "--- preview: json/index.json ---\n")
			if !ok {
				return fmt.Errorf("expected index.json in preview output:\n%s", previewOut)
			}
			idxBody, _, _ := strings.Cut(idxJSON, "\n--- preview:")
			var idx struct {
				Counts struct {
					Broken  int `json:"broken"`
					Todo    int `json:"todo"`
					Skipped int `json:"skipped"`
				} `json:"counts"`
				OpenItems []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"open_items"`
			}
			if err := json.Unmarshal([]byte(idxBody), &idx); err != nil {
				return fmt.Errorf("decode preview index.json: %w", err)
			}
			if idx.Counts.Broken != 1 || idx.Counts.Todo != 1 || idx.Counts.Skipped != 1 {
				return fmt.Errorf("unexpected mixed open counts: %+v", idx.Counts)
			}
			if len(idx.OpenItems) != 3 ||
				idx.OpenItems[0].ID != "FAIL-1" || idx.OpenItems[0].Status != "broken" ||
				idx.OpenItems[1].ID != "OPEN-TODO" || idx.OpenItems[1].Status != "todo" ||
				idx.OpenItems[2].ID != "OPEN-SKIP" || idx.OpenItems[2].Status != "skipped" {
				return fmt.Errorf("expected broken > todo > skipped order in open_items, got %+v", idx.OpenItems)
			}
			_, jsonBody, ok := strings.Cut(previewOut, "--- preview: json/fail.json ---\n")
			if !ok {
				return fmt.Errorf("expected fail.json in preview output:\n%s", previewOut)
			}
			failBody, _, _ := strings.Cut(jsonBody, "\n--- preview:")
			activeStatus = readSingleClaimStatus(c, []byte(failBody))
			return nil
		})
		activeSM.Transition("broken", "fix regression on active claim", "implemented", func() error {
			repo := writeTempModule(c, map[string]string{
				"claim_fail_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestActiveRegression(t *testing.T) {
	(claims.Module{Slug: "fail", Title: "Fail"}).Test(t, claims.Spec{
		ID:    "FAIL-1",
		Title: "Active regression fixed",
	}, func(c *claims.C) {
		c.Note("regression resolved")
	})
}
`,
			})
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				return fmt.Errorf("fixed active claim generate failed: %s", stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "fail.json"))
			if err != nil {
				return err
			}
			activeStatus = readSingleClaimStatus(c, data)
			return nil
		})

		var skipStatus string
		skipSM := claimLifecycle.Observe(c, func() string { return skipStatus })
		skipSM.Start("declare skipped without execution", "skipped", func() error {
			skipStatus = byID["ST-SKIP"]
			return nil
		})
		skipSM.Transition("skipped", "enable deferred spec with passing assertions", "implemented", func() error {
			repo := writeTempModule(c, map[string]string{
				"claim_enable_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestEnabledDeferred(t *testing.T) {
	(claims.Module{Slug: "enable", Title: "Enable"}).Test(t, claims.Spec{
		ID:    "EN-1",
		Title: "Deferred spec enabled",
	}, func(c *claims.C) {
		c.Note("enabled")
	})
}
`,
			})
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				return fmt.Errorf("enabled deferred spec generate failed: %s", stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "enable.json"))
			if err != nil {
				return err
			}
			skipStatus = readSingleClaimStatus(c, data)
			return nil
		})
	})
}

func TestLifeParameterizedCases(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-CASES",
		Title:       "Parameterized `c.Case` tables roll up worst-case status precedence",
		Description: "Multiple `c.Case` entries render one parameter matrix while rolling up `broken > todo > skipped > implemented` precedence into the parent claim.",
		Tags:        []string{"lifecycle"},
	}, func(c *claims.C) {
		for _, tc := range []struct {
			name     string
			statuses []string
			want     string
		}{
			{name: "all-implemented", statuses: []string{"implemented", "implemented"}, want: "implemented"},
			{name: "implemented-and-skipped", statuses: []string{"implemented", "skipped"}, want: "skipped"},
			{name: "todo-and-skipped", statuses: []string{"skipped", "todo"}, want: "todo"},
			{name: "broken-and-todo", statuses: []string{"todo", "broken"}, want: "broken"},
		} {
			c.Case(claims.Case{
				Name:   tc.name,
				Params: claims.Params{"case_statuses": tc.statuses, "expected_rollup": tc.want},
			}, func(sub *claims.C) {
				var casesCode strings.Builder
				for i, st := range tc.statuses {
					switch st {
					case "implemented":
						fmt.Fprintf(&casesCode, "\t\tc.Case(claims.Case{Name: \"c%d\", Params: claims.Params{\"idx\": %d}}, func(s *claims.C) { s.Note(\"ok\") })\n", i, i)
					case "skipped":
						fmt.Fprintf(&casesCode, "\t\tc.Case(claims.Case{Name: \"c%d\", Params: claims.Params{\"idx\": %d}, Status: claims.Skipped, Reason: \"later\"}, nil)\n", i, i)
					case "todo":
						fmt.Fprintf(&casesCode, "\t\tc.Case(claims.Case{Name: \"c%d\", Params: claims.Params{\"idx\": %d}, Status: claims.Todo, Reason: \"wip\"}, func(s *claims.C) { s.Fatal(\"wip\") })\n", i, i)
					case "broken":
						fmt.Fprintf(&casesCode, "\t\tc.Case(claims.Case{Name: \"c%d\", Params: claims.Params{\"idx\": %d}}, func(s *claims.C) { s.Fatal(\"regression\") })\n", i, i)
					}
				}
				repo := writeTempModule(sub, map[string]string{
					"claim_cases_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestMatrix(t *testing.T) {
	(claims.Module{Slug: "matrix", Title: "Matrix"}).Test(t, claims.Spec{
		ID:    "MTX-1",
		Title: "Matrix rollup",
	}, func(c *claims.C) {
` + casesCode.String() + `	})
}
`,
				})
				if tc.want == "broken" {
					previewOut, _, _ := runCLICmd(sub, repo, "preview", "-format", "json", "./...")
					_, jsonBody, ok := strings.Cut(previewOut, "--- preview: json/matrix.json ---\n")
					if !ok {
						sub.Fatalf("expected matrix.json in preview output:\n%s", previewOut)
					}
					if got := readSingleClaimStatus(sub, []byte(jsonBody)); got != tc.want {
						sub.Fatalf("rollup status = %q, want %q", got, tc.want)
					}
					return
				}
				_, stderr, code := runCLICmd(sub, repo, "generate", "-draft", "./...")
				if code != 0 {
					sub.Fatalf("generate -draft failed: %s", stderr)
				}
				raw, err := os.ReadFile(filepath.Join(repo, "claims", "json", "matrix.json"))
				if err != nil {
					sub.Fatal(err)
				}
				var mod struct {
					Claims []struct {
						Status string `json:"status"`
						Cases  []struct {
							CaseID string `json:"case_id"`
						} `json:"cases"`
					} `json:"claims"`
				}
				if err := json.Unmarshal(raw, &mod); err != nil || len(mod.Claims) != 1 {
					sub.Fatalf("decode matrix.json: err=%v mod=%+v", err, mod)
				}
				if mod.Claims[0].Status != tc.want {
					sub.Fatalf("rollup status = %q, want %q", mod.Claims[0].Status, tc.want)
				}
				if len(mod.Claims[0].Cases) != len(tc.statuses) {
					sub.Fatalf("case count = %d, want %d", len(mod.Claims[0].Cases), len(tc.statuses))
				}
				mdRaw, err := os.ReadFile(filepath.Join(repo, "claims", "matrix.md"))
				if err != nil {
					sub.Fatal(err)
				}
				mdStr := string(mdRaw)
				for _, want := range []string{"| Case", "| idx", "| c0", "| c1"} {
					if !strings.Contains(mdStr, want) {
						sub.Fatalf("matrix.md missing parameter table token %q:\n%s", want, mdStr)
					}
				}
			})
		}
	})
}

func TestLifeStepsAndNestedRecording(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-STEPS",
		Title:       "Nested steps, notes, and records emit structured evidence",
		Description: "Calling `c.Step` inside another step renders indented checklists and nested JSON `children` alongside `c.Note` prose and `c.Record` key-value evidence.",
		Tags:        []string{"lifecycle", "reporting"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("emit indented step checklists, notes, and key-value records", func() {
				repo := writeFixtureModule(c, "lifecycle_steps", nil)
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				md, err := os.ReadFile(filepath.Join(repo, "claims", "steps.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(md)
				for _, want := range []string{"- [x] Outer step\n  - [x] Inner step", "- inner completed", "- `exit_code`: `0`"} {
					if !strings.Contains(mdStr, want) {
						c.Fatalf("steps.md missing %q:\n%s", want, mdStr)
					}
				}

				rawJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "steps.json"))
				if err != nil {
					c.Fatal(err)
				}
				var doc struct {
					Claims []struct {
						Cases []struct {
							Steps []struct {
								Title    string `json:"title"`
								Status   string `json:"status"`
								Children []struct {
									Title  string `json:"title"`
									Status string `json:"status"`
								} `json:"children"`
							} `json:"steps"`
							Records []struct {
								Key   string `json:"key"`
								Value any    `json:"value"`
								Text  string `json:"text"`
							} `json:"records"`
						} `json:"cases"`
					} `json:"claims"`
				}
				if err := json.Unmarshal(rawJSON, &doc); err != nil {
					c.Fatalf("decode json/steps.json: %v", err)
				}
				if len(doc.Claims) != 1 || len(doc.Claims[0].Cases) != 1 {
					c.Fatalf("unexpected steps.json structure: %s", rawJSON)
				}
				cs := doc.Claims[0].Cases[0]
				if len(cs.Steps) != 1 || cs.Steps[0].Title != "Outer step" || len(cs.Steps[0].Children) != 1 || cs.Steps[0].Children[0].Title != "Inner step" || cs.Steps[0].Children[0].Status != "passed" {
					c.Fatalf("nested step children missing in json/steps.json: %+v", cs.Steps)
				}
				if len(cs.Records) != 2 || cs.Records[0].Text != "inner completed" || cs.Records[1].Key != "exit_code" {
					c.Fatalf("expected Note and Record in json/steps.json, got %+v", cs.Records)
				}
			}),
		)
	})
}

func TestLifeParallelRaceFree(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-PARALLEL",
		Title:       "Parallel claim tests isolate collectors cleanly under `-race`",
		Description: "Concurrent `Module.Test` suites isolate collectors and records per test so `-race` passes with no lost or mixed output.",
		Tags:        []string{"determinism", "lifecycle"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("isolate per-test records across concurrent suites under -race", func() {
				repo := writeFixtureModule(c, "lifecycle_parallel", nil)
				_, stderr, code := runCLICmd(c, repo, "generate", "-race", "./...")
				if code != 0 {
					c.Fatalf("generate -race failed: %s", stderr)
				}
				data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "par.json"))
				if err != nil {
					c.Fatal(err)
				}
				var mod struct {
					Claims []struct {
						ID    string `json:"id"`
						Cases []struct {
							Records []struct {
								Key   string `json:"key"`
								Value string `json:"value"`
							} `json:"records"`
						} `json:"cases"`
					} `json:"claims"`
				}
				if err := json.Unmarshal(data, &mod); err != nil {
					c.Fatalf("decode par.json: %v\n%s", err, data)
				}
				owners := make(map[string]string, len(mod.Claims))
				for _, cl := range mod.Claims {
					if len(cl.Cases) != 1 || len(cl.Cases[0].Records) != 1 || cl.Cases[0].Records[0].Key != "owner" {
						c.Fatalf("unexpected records for %s: %+v", cl.ID, cl.Cases)
					}
					owners[cl.ID] = cl.Cases[0].Records[0].Value
				}
				if len(owners) != 2 {
					c.Fatalf("expected 2 parallel claims, got %+v", owners)
				}
				seen := make(map[string]bool, 2)
				for _, v := range owners {
					seen[v] = true
				}
				if !seen["one"] || !seen["two"] {
					c.Fatalf("expected distinct owners one and two, got %+v", owners)
				}
			}),
		)
	})
}
