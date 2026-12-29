package claims_test

import (
	"bytes"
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
	Description: "Deterministic Markdown and JSON claim generation across packages, formats, and shuffled runs.",
}

func TestRptPairedMarkdownAndJSON(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PAIRED",
		Title:       "Generating claims produces Markdown in `claims/` and JSON in `claims/json/` while excluding plain tests",
		Description: "Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, and `check` detects drift without mutating disk.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		c.Step("Generate reports for a project with both claim and plain unit tests", func() {
			repo := writeFixtureModule(c, "reporting_paired", nil)
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			tree := readDirTree(c, filepath.Join(repo, "claims"))
			wantFiles := []string{"README.md", "alpha.md", "json/alpha.json", "json/index.json"}
			if got := slices.Sorted(maps.Keys(tree)); !slices.Equal(wantFiles, got) {
				c.Fatalf("generated file list mismatch: got %v, want %v", got, wantFiles)
			}
			if _, _, code := runCLICmd(c, repo, "check", "./..."); code != 0 {
				c.Fatal("expected check to pass immediately after generate")
			}
			// Introduce drift and verify check fails without overwriting disk.
			if err := os.WriteFile(filepath.Join(repo, "claims", "alpha.md"), []byte("# Drift\n"), 0o644); err != nil {
				c.Fatal(err)
			}
			_, errOut, code := runCLICmd(c, repo, "check", "./...")
			if code == 0 {
				c.Fatal("expected check to fail on drift")
			}
			if !strings.Contains(errOut, "-# Drift") {
				c.Fatalf("expected unified diff in stderr:\n%s", errOut)
			}
			afterCheck, _ := os.ReadFile(filepath.Join(repo, "claims", "alpha.md"))
			if string(afterCheck) != "# Drift\n" {
				c.Fatal("check mutated claims/alpha.md on disk")
			}
			c.Record("schema_version", report.SchemaVersion)
		})
	})
}

func TestRptMultiPackageAggregation(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-MULTIPKG",
		Title:       "Cross-package `go test -json` streams aggregate into one deterministic repository report without `TestMain`",
		Description: "The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		c.Step("Generate claims across two separate packages in one module", func() {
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
			c.Record("packages_aggregated", 2)
		})
	})
}

func TestRptPreviewAndFormats(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PREVIEW",
		Title:       "`preview -run` renders Markdown or JSON without disk writes and `-no-markdown` emits JSON only",
		Description: "Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.",
		Tags:        []string{"cli", "reporting"},
	}, func(c *claims.C) {
		c.Step("Verify filtered Markdown and JSON preview write zero files and `-no-markdown` emits JSON only", func() {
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
			if !strings.Contains(jsonOut, "--- preview: json/fmt.json ---") || !strings.Contains(jsonOut, `"schema_version": 2`) || !strings.Contains(jsonOut, `"id": "FMT-1"`) || strings.Contains(jsonOut, `"id": "FMT-2"`) {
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
			// Modify claim test on day-2 and verify -no-markdown check diffs and generate succeeds.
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
			c.Record("preview_writes", 0)
			c.Record("preview_formats", []string{"markdown", "json"})
		})
	})
}

func TestRptPrunePreservesContextAndUnowned(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PRUNE",
		Title:       "Regenerating reports prunes removed modules while preserving `CONTEXT.md` and unowned files",
		Description: "Removing a test file deletes only its previously owned report artifacts listed in `json/index.json`, leaving `CONTEXT.md` and custom notes intact.",
		Tags:        []string{"reporting", "storage"},
	}, func(c *claims.C) {
		c.Step("Generate two modules alongside CONTEXT.md and NOTES.md, then drop one module", func() {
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
			c.Record("pruned", "drop")
			c.Record("preserved", []string{"CONTEXT.md", "NOTES.md"})
		})
	})
}

func TestRptDeterminismAcrossShuffle(t *testing.T) {
	t.Parallel()

	secDeterminism := modReporting.Section("Determinism & Parallel Runs", "Verify byte-identical output across execution orders.")
	secDeterminism.Test(t, claims.Spec{
		ID:          "RPT-DETERM",
		Title:       "Generated Markdown and JSON files are byte-identical across `-shuffle` seeds",
		Description: "Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.",
		Tags:        []string{"determinism", "reporting"},
	}, func(c *claims.C) {
		c.Step("Generate reports under multiple shuffle seeds and assert byte equality", func() {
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
			c.Record("seeds_compared", 3)
		})
	})
}
