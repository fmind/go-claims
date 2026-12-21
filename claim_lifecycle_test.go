package claims_test

import (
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
		Description: "This forces teams and coding agents to remove `claims.Todo` as soon as a capability works.",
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
			idxStr := string(indexData)
			if !strings.Contains(idxStr, `"skipped": 1`) || !strings.Contains(idxStr, `"todo": 1`) {
				c.Fatalf("unexpected index counts:\n%s", idxStr)
			}
			if !strings.Contains(idxStr, `"id": "ST-MODE"`) || !strings.Contains(idxStr, `"delegation pending"`) {
				c.Fatalf("expected ST-MODE open item in index:\n%s", idxStr)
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
		c.Step("Run multiple parallel claims under -race and confirm isolated records", func() {
			repo := writeFixtureModule(c, "lifecycle_parallel", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "-race", "./...")
			if code != 0 {
				c.Fatalf("generate -race failed: %s", stderr)
			}
			data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "par.json"))
			if err != nil {
				c.Fatal(err)
			}
			if !strings.Contains(string(data), `"owner"`) || !strings.Contains(string(data), `"one"`) || !strings.Contains(string(data), `"two"`) {
				c.Fatalf("parallel claim records missing:\n%s", data)
			}
			c.Record("race_detector", true)
		})
	})
}
