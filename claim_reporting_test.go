package claims_test

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/report"
)

var modReporting = claims.Module{
	Title:       "Reporting",
	Description: "Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs.",
}

func TestRptPairedMarkdownAndJSON(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PAIRED",
		Title:       "Generate writes paired Markdown and JSON while check detects drift",
		Description: "Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, excluding plain unit tests, while `check` detects drift without mutating disk.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		syncSeq := c.Sequence(claims.SequenceSpec{Group: "reporting", Title: "Generate and verify synced claims"})
		driftSeq := c.Sequence(claims.SequenceSpec{Group: "reporting", Title: "Verify drift detection without mutating disk"})
		repo := writeFixtureModule(c, "reporting_paired", nil)

		c.Step("Generate paired Markdown and Schema v3 JSON reports while excluding plain unit tests", func() {
			doneTest := syncSeq.Call("Developer", "go test -json", "go test -json -count=1 ./...")
			rawStream, code := runGoTestCmd(c, repo, "-json", "-count=1", "./...")
			if code != 0 {
				doneTest("go test failed", fmt.Errorf("go test exit %d", code))
				c.Fatalf("go test failed: exit %d", code)
			}
			doneTest("NDJSON event stream", nil)

			doneGen := syncSeq.Call("Developer", "Report", "Generate(opts with Stdin)")
			doneStore := syncSeq.Call("Report", "Storage", "write claims via os.Root")
			res, err := report.Generate(c.Context(), report.Options{
				Root:  repo,
				Stdin: strings.NewReader(rawStream),
			})
			if err != nil {
				doneStore("write failed", err)
				doneGen("generate failed", err)
				c.Fatalf("generate failed: %v", err)
			}
			if res.Modules != 1 || res.Total != 1 {
				uerr := fmt.Errorf("unexpected result: %+v", res)
				doneStore("unexpected counts", uerr)
				doneGen("unexpected counts", uerr)
				c.Fatal(uerr)
			}
			doneStore("wrote claims/", nil)
			doneGen("1 module, 1 claim", nil)

			tree := readDirTree(c, filepath.Join(repo, "claims"))
			wantFiles := []string{"README.md", "alpha.md", "json/alpha.json", "json/index.json"}
			if got := slices.Sorted(maps.Keys(tree)); !slices.Equal(wantFiles, got) {
				c.Fatalf("generated file list mismatch: got %v, want %v", got, wantFiles)
			}
			c.Record("schema_version", report.SchemaVersion)
		})

		c.Step("Verify `check` passes in sync and reports unified diffs on drift without modifying disk", func() {
			doneCheck := syncSeq.Call("Developer", "CLI", "go-claims check ./...")
			_, stderr, code := runCLICmd(c, repo, "check", "./...")
			if code != 0 {
				doneCheck("check failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("expected check to pass immediately after generate: %s", stderr)
			}
			doneCheck("in sync", nil)

			// Introduce drift and verify check fails without overwriting disk.
			if err := os.WriteFile(filepath.Join(repo, "claims", "alpha.md"), []byte("# Drift\n"), 0o644); err != nil {
				c.Fatal(err)
			}
			doneDrift := driftSeq.Call("Developer", "CLI", "go-claims check ./...")
			_, errOut, code := runCLICmd(c, repo, "check", "./...")
			if code == 0 {
				doneDrift("in sync", nil)
				c.Fatal("expected check to fail on drift")
			}
			doneDrift("exit 1 (drift, disk unchanged)", report.ErrDrift)
			if !strings.Contains(errOut, "-# Drift") {
				c.Fatalf("expected unified diff in stderr:\n%s", errOut)
			}
			afterCheck, _ := os.ReadFile(filepath.Join(repo, "claims", "alpha.md"))
			if string(afterCheck) != "# Drift\n" {
				c.Fatal("check mutated claims/alpha.md on disk")
			}
		})
	})
}

func TestRptMultiPackageAggregation(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-MULTIPKG",
		Title:       "Cross-package test streams aggregate cleanly without `TestMain`",
		Description: "The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("aggregate claims from separate packages into one index without TestMain", func() {
				repo := writeFixtureModule(c, "reporting_multipkg", nil)
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				idxData, err := os.ReadFile(filepath.Join(repo, "claims", "json", "index.json"))
				if err != nil {
					c.Fatal(err)
				}
				if !strings.Contains(string(idxData), `"total": 2`) || !strings.Contains(string(idxData), `"slug": "one"`) || !strings.Contains(string(idxData), `"slug": "two"`) {
					c.Fatalf("expected both packages aggregated in index.json:\n%s", idxData)
				}
			}),
		)
	})
}

func TestRptPreviewAndFormats(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PREVIEW",
		Title:       "`preview` avoids disk writes and `-no-markdown` emits JSON only",
		Description: "Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		c.Rules(
			claims.RejectErr("unsupported preview formats", func() error {
				var buf bytes.Buffer
				_, err := report.Preview(c.Context(), report.Options{Root: c.TempDir()}, report.PreviewFormat("yaml"), &buf)
				return err
			}, report.ErrInvalidOptions),
		)

		c.Step("Render filtered Markdown or JSON previews without writes and generate JSON-only reports", func() {
			repo := writeFixtureModule(c, "reporting_preview", nil)
			out, stderr, code := runCLICmd(c, repo, "preview", "-run", "TestFirst", "./...")
			if code != 0 {
				c.Fatalf("preview failed: %s", stderr)
			}
			if !strings.Contains(out, "FMT-1") || strings.Contains(out, "FMT-2") {
				c.Fatalf("preview filter mismatch:\n%s", out)
			}
			jsonOut, stderr, code := runCLICmd(c, repo, "preview", "-format", "json", "-run", "TestFirst", "./...")
			if code != 0 {
				c.Fatalf("preview -format json failed: %s", stderr)
			}
			if !strings.Contains(jsonOut, "--- preview: json/fmt.json ---") || !strings.Contains(jsonOut, `"schema_version": 3`) || !strings.Contains(jsonOut, `"id": "FMT-1"`) || strings.Contains(jsonOut, `"id": "FMT-2"`) {
				c.Fatalf("preview -format json mismatch:\n%s", jsonOut)
			}
			if _, err := os.Stat(filepath.Join(repo, "claims")); !os.IsNotExist(err) {
				c.Fatal("preview must not create claims/")
			}

			_, stderr, code = runCLICmd(c, repo, "generate", "-no-markdown", "./...")
			if code != 0 {
				c.Fatalf("json-only generate failed: %s", stderr)
			}
			tree := readDirTree(c, filepath.Join(repo, "claims"))
			wantJSON := []string{"json/fmt.json", "json/index.json"}
			if got := slices.Sorted(maps.Keys(tree)); !slices.Equal(wantJSON, got) {
				c.Fatalf("json-only files mismatch: got %v, want %v", got, wantJSON)
			}
			fmtTestPath := filepath.Join(repo, "claim_fmt_test.go")
			origFmtTest, err := os.ReadFile(fmtTestPath)
			if err != nil {
				c.Fatal(err)
			}
			updatedFmtTest := strings.Replace(string(origFmtTest), "FMT-1", "FMT-1-UPDATED", 1)
			if err := os.WriteFile(fmtTestPath, []byte(updatedFmtTest), 0o644); err != nil {
				c.Fatal(err)
			}
			_, driftOut, code := runCLICmd(c, repo, "check", "-no-markdown", "./...")
			if code == 0 {
				c.Fatal("expected json-only check to fail on drift")
			}
			if !strings.Contains(driftOut, "FMT-1-UPDATED") {
				c.Fatalf("expected unified diff in json-only check stderr:\n%s", driftOut)
			}
			if _, stderr, code = runCLICmd(c, repo, "generate", "-no-markdown", "./..."); code != 0 {
				c.Fatalf("json-only day-2 generate failed: %s", stderr)
			}
			if _, stderr, code = runCLICmd(c, repo, "check", "-no-markdown", "./..."); code != 0 {
				c.Fatalf("json-only day-2 check failed: %s", stderr)
			}
		})
	})
}

func TestRptSemanticDiff(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-DIFF",
		Title:       "Semantic diff reports claim and diagram deltas offline",
		Description: "Diffing compares committed `claims/json/` against live tests or two explicit report directories in Markdown or JSON without invoking git subprocesses.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		diffSeq := c.Sequence(claims.SequenceSpec{Group: "reporting", Title: "Semantic diff against live tests and offline dirs"})
		baseRepo := writeTempModule(c, map[string]string{
			"claim_diff_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type Order struct {
	ID string ` + "`json:\"id\"`" + `
}

var modDiff = claims.Module{Slug: "diff", Title: "Diff"}

func TestKeep(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-KEEP", Title: "Original title", Tags: []string{"v1"}}, func(c *claims.C) {
		claims.Entity[Order]{
			Group:  "domain",
			Fields: []string{"id"},
		}.Verify(c,
			claims.Constrain(claims.Accept("valid order id", func() {}), "id"),
		)
	})
}

func TestPromote(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-PROMOTE", Title: "Planned feature", Status: claims.Todo, Reason: "wip"}, func(c *claims.C) {
		c.Fatal("wip")
	})
}

func TestDrop(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-DROP", Title: "Legacy claim"}, func(c *claims.C) {
		c.Note("legacy")
	})
}
`,
		})

		c.Step("Report added, removed, status-changed, and edited claims plus diagram deltas against live tests", func() {
			if _, stderr, code := runCLICmd(c, baseRepo, "generate", "./..."); code != 0 {
				c.Fatalf("baseline generate failed: %s", stderr)
			}
			doneClean := diffSeq.Call("Developer", "CLI", "go-claims diff ./...")
			cleanOut, stderr, code := runCLICmd(c, baseRepo, "diff", "./...")
			if code != 0 || !strings.Contains(cleanOut, "No semantic changes detected.") {
				doneClean("diff failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("clean diff got code=%d out=%q err=%q", code, cleanOut, stderr)
			}
			doneClean("no changes", nil)

			updated := `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type Order struct {
	ID     string ` + "`json:\"id\"`" + `
	Amount int    ` + "`json:\"amount\"`" + `
}

var modDiff = claims.Module{Slug: "diff", Title: "Diff"}

func TestKeep(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-KEEP", Title: "Updated title", Tags: []string{"v1", "v2"}}, func(c *claims.C) {
		claims.Entity[Order]{
			Group:  "domain",
			Fields: []string{"id", "amount"},
		}.Verify(c,
			claims.Constrain(claims.Accept("valid order id", func() {}), "id"),
		)
	})
}

func TestPromote(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-PROMOTE", Title: "Planned feature"}, func(c *claims.C) {
		c.Note("done")
	})
}

func TestAdd(t *testing.T) {
	modDiff.Test(t, claims.Spec{ID: "D-ADD", Title: "New capability"}, func(c *claims.C) {
		c.Note("new")
	})
}
`
			if err := os.WriteFile(filepath.Join(baseRepo, "claim_diff_test.go"), []byte(updated), 0o644); err != nil {
				c.Fatal(err)
			}
			doneDelta := diffSeq.Call("Developer", "CLI", "go-claims diff ./...")
			mdOut, stderr, code := runCLICmd(c, baseRepo, "diff", "./...")
			if code != 0 {
				doneDelta("diff failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("diff markdown failed (code=%d): %s", code, stderr)
			}
			doneDelta("claim and entity deltas", nil)
			for _, want := range []string{
				"**Added** `diff/D-ADD`",
				"**Status** `diff/D-PROMOTE` [todo] -> [implemented]",
				"**Changed** `diff/D-KEEP`",
				"**Removed** `diff/D-DROP`",
				"`entities`",
				"Order`",
				"attributes (+1/-0)",
			} {
				if !strings.Contains(mdOut, want) {
					c.Fatalf("diff markdown missing %q:\n%s", want, mdOut)
				}
			}

			doneJSON := diffSeq.Call("Developer", "CLI", "go-claims diff -json ./...")
			jsonOut, stderr, code := runCLICmd(c, baseRepo, "diff", "-json", "./...")
			if code != 0 {
				doneJSON("diff -json failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("diff -json failed (code=%d): %s", code, stderr)
			}
			doneJSON("JSON delta (has_changes=true)", nil)
			for _, want := range []string{`"has_changes":true`, `"D-ADD"`, `"D-PROMOTE"`, `"D-KEEP"`, `"D-DROP"`, `"attributes (+1/-0)"`} {
				if !strings.Contains(jsonOut, want) {
					c.Fatalf("diff -json missing %q:\n%s", want, jsonOut)
				}
			}
		})

		c.Step("Compare two explicit report directories offline via `-base` and `-head`", func() {
			headDir := filepath.Join(baseRepo, "claims-head")
			if _, stderr, code := runCLICmd(c, baseRepo, "generate", "-dir", "claims-head", "./..."); code != 0 {
				c.Fatalf("head generate failed: %s", stderr)
			}
			doneDir := diffSeq.Call("Developer", "CLI", "go-claims diff -base claims -head claims-head")
			dirOut, stderr, code := runCLICmd(c, baseRepo, "diff", "-base", filepath.Join(baseRepo, "claims"), "-head", headDir)
			if code != 0 || !strings.Contains(dirOut, "D-ADD") || !strings.Contains(dirOut, "D-DROP") || !strings.Contains(dirOut, "attributes (+1/-0)") {
				doneDir("dir diff failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("dir-to-dir diff failed (code=%d err=%q):\n%s", code, stderr, dirOut)
			}
			doneDir("offline claim and entity deltas", nil)
		})
	})
}

func TestRptPrunePreservesContextAndUnowned(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PRUNE",
		Title:       "Regeneration prunes removed modules while preserving unowned files",
		Description: "Removing a test file deletes only its previously owned report artifacts listed in `json/index.json`, leaving `CONTEXT.md` and custom notes intact.",
		Tags:        []string{"reporting", "storage"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("prune removed modules while preserving CONTEXT.md and custom files", func() {
				repo := writeFixtureModule(c, "reporting_prune", map[string]string{
					"claims/CONTEXT.md": "# Context\n",
					"claims/NOTES.md":   "# Notes\n",
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("initial generate failed: %s", stderr)
				}
				if err := os.Remove(filepath.Join(repo, "claim_drop_test.go")); err != nil {
					c.Fatal(err)
				}
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("second generate failed: %s", stderr)
				}
				tree := readDirTree(c, filepath.Join(repo, "claims"))
				want := []string{"CONTEXT.md", "NOTES.md", "README.md", "json/index.json", "json/keep.json", "keep.md"}
				if got := slices.Sorted(maps.Keys(tree)); !slices.Equal(want, got) {
					c.Fatalf("files after prune mismatch: got %v, want %v", got, want)
				}
				if !strings.Contains(string(tree["README.md"]), "See [CONTEXT.md](CONTEXT.md)") {
					c.Fatal("expected README.md to auto-link CONTEXT.md")
				}
			}),
		)
	})
}

func TestRptDeterminismAcrossShuffle(t *testing.T) {
	t.Parallel()

	secDeterminism := modReporting.Section("Determinism & Parallel Runs", "Verify byte-identical output across execution orders.")
	secDeterminism.Test(t, claims.Spec{
		ID:          "RPT-DETERM",
		Title:       "Generated reports are byte-identical across `-shuffle` seeds",
		Description: "Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.",
		Tags:        []string{"determinism", "reporting"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("emit byte-identical Markdown and JSON across three -shuffle seeds", func() {
				repo := writeFixtureModule(c, "reporting_determinism", nil)
				var baseline map[string][]byte
				for i, seed := range []string{"101", "202", "303"} {
					if _, stderr, code := runCLICmd(c, repo, "generate", "./...", "--", "-shuffle="+seed); code != 0 {
						c.Fatalf("generate with seed %s failed: %s", seed, stderr)
					}
					cur := readDirTree(c, filepath.Join(repo, "claims"))
					if i == 0 {
						baseline = cur
						continue
					}
					for _, k := range slices.Sorted(maps.Keys(baseline)) {
						if !bytes.Equal(baseline[k], cur[k]) {
							c.Fatalf("output %s differed under seed %s", k, seed)
						}
					}
				}
			}),
		)
	})
}
