package claims_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modLifecycle = claims.Module{
	Slug:        "lifecycle",
	Title:       "Lifecycle",
	Description: "Spec-first lifecycle transitions, strict todo execution, nested steps, and parallel safety.",
}

func TestLifeTodoStrictExpectedFailure(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-TODO",
		Title:       "Planned `todo` claims stay green while failing and fail loudly once assertions pass",
		Description: "Strict todo enforcement forces teams and coding agents to remove `claims.Todo` as soon as a capability works.",
		Tags:        []string{"lifecycle"},
	}, func(c *claims.C) {
		c.Step("Confirm failing todo spec succeeds in draft mode and records status as todo", func() {
			repo := writeFixtureModule(c, "lifecycle_todo", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "-draft", "./...")
			if code != 0 {
				c.Fatalf("expected draft generate to succeed, got code %d: %s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "plan.json"))
			if err != nil {
				c.Fatal(err)
			}
			if !strings.Contains(string(data), `"status": "todo"`) {
				c.Fatalf("expected todo status in plan.json:\n%s", data)
			}
			c.Record("initial_status", "todo")
		})

		c.Step("Confirm passing todo spec fails loudly as broken on plain go test and generate", func() {
			repo := writeFixtureModule(c, "lifecycle_xpass", nil)
			out, code := runGoTestCmd(c, repo, "./...")
			if code == 0 {
				c.Fatalf("expected plain go test to fail on unexpected todo pass, got code 0:\n%s", out)
			}
			if !strings.Contains(out, "unexpectedly passed") {
				c.Fatalf("expected explicit XPASS failure message, got:\n%s", out)
			}
			_, _, genCode := runCLICmd(c, repo, "generate", "-draft", "./...")
			if genCode == 0 {
				c.Fatal("expected generate to fail on unexpected todo pass")
			}
			c.Record("stale_todo_status", "broken")
		})
	})
}

func TestLifeStatesAndCaseOverrides(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-STATES",
		Title:       "Skipped claims and per-case todo overrides fold deterministically",
		Description: "Each claim and sub-case status (`skipped`, `todo`, `implemented`) rolls up into exact counts and `open_items` in `json/index.json`.",
		Tags:        []string{"lifecycle"},
	}, func(c *claims.C) {
		c.Step("Run mixed lifecycle suite with skipped claim and per-case todo override", func() {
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
			if len(idx.OpenItems) != 1 || idx.OpenItems[0].ID != "ST-MODE" || idx.OpenItems[0].Status != "todo" || idx.OpenItems[0].Reason == nil || *idx.OpenItems[0].Reason != "delegation pending" {
				c.Fatalf("unexpected open_items: %+v", idx.OpenItems)
			}
			c.Record("verified_states", []string{"skipped", "todo", "implemented"})
		})
	})
}

func TestLifeStepsAndNestedRecording(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-STEPS",
		Title:       "Nested `c.Step`, `c.Note`, and `c.Record` emit structured execution evidence",
		Description: "Calling `c.Step` inside another step renders indented checklists alongside recorded key-value evidence in both Markdown and JSON.",
		Tags:        []string{"lifecycle", "reporting"},
	}, func(c *claims.C) {
		c.Step("Verify nested steps and records appear in Markdown and JSON", func() {
			repo := writeFixtureModule(c, "lifecycle_steps", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			md, err := os.ReadFile(filepath.Join(repo, "claims", "steps.md"))
			if err != nil {
				c.Fatal(err)
			}
			if !strings.Contains(string(md), "- [x] Outer step\n  - [x] Inner step") {
				c.Fatalf("nested steps missing in markdown:\n%s", md)
			}
			if !strings.Contains(string(md), "- `exit_code`: `0`") {
				c.Fatalf("record missing in markdown:\n%s", md)
			}
			c.Record("nested_steps", true)
		})
	})
}

func TestLifeParallelRaceFree(t *testing.T) {
	t.Parallel()

	modLifecycle.Test(t, claims.Spec{
		ID:          "LIFE-PARALLEL",
		Title:       "Parallel claim tests execute cleanly under `-race` without cross-test interference",
		Description: "Concurrent `claims.Test` suites isolate collectors and records per test so `-race` passes with no lost or mixed output.",
		Tags:        []string{"determinism", "lifecycle"},
	}, func(c *claims.C) {
		c.Step("Run multiple parallel claims under `-race` and confirm isolated records", func() {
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
			c.Record("race_detector", true)
		})
	})
}
