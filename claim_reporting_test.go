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
	Description: "Deterministic Markdown and JSON claim generation, semantic diffing, and drift verification across packages and shuffled runs.",
}

func TestRptPairedMarkdownAndJSON(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PAIRED",
		Title:       "Generate writes paired Markdown and JSON while check detects drift",
		Description: "Each claim module emits `<slug>.md` and `json/<slug>.json` alongside root `README.md` and `json/index.json`, omitting `diagrams/` when zero semantic views or `Requires` links exist, while `check` detects drift without mutating disk.",
		Tags:        []string{"cli", "reporting"},
		Requires:    []string{"ARCH-BOUNDARIES", "LIFE-STATES", "PRIV-REDACT"},
	}, func(c *claims.C) {
		repo := writeFixtureModule(c, "reporting_paired", nil)

		c.Step("Generate paired Markdown and JSON reports while excluding plain unit tests", func() {
			rawStream, code := runGoTestCmd(c, repo, "-json", "-count=1", "./...")
			if code != 0 {
				c.Fatalf("go test failed: exit %d", code)
			}

			res, err := report.Generate(c.Context(), report.Options{
				Root:  repo,
				Stdin: strings.NewReader(rawStream),
			})
			if err != nil {
				c.Fatalf("generate failed: %v", err)
			}
			if res.Modules != 1 || res.Total != 1 {
				c.Fatalf("unexpected result: %+v", res)
			}

			tree := readDirTree(c, filepath.Join(repo, "claims"))
			wantFiles := []string{"README.md", "alpha.md", "json/alpha.json", "json/index.json"}
			if got := slices.Sorted(maps.Keys(tree)); !slices.Equal(wantFiles, got) {
				c.Fatalf("generated file list mismatch: got %v, want %v", got, wantFiles)
			}
			c.Record("schema_version", report.SchemaVersion)
		})

		c.Step("Verify check passes in sync and reports unified diffs on drift without modifying disk", func() {
			if _, stderr, code := runCLICmd(c, repo, "check", "./..."); code != 0 {
				c.Fatalf("expected check to pass immediately after generate: %s", stderr)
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
		})
	})
}

func TestRptMultiPackageAggregation(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-MULTIPKG",
		Title:       "Cross-package test streams aggregate cleanly without TestMain",
		Description: "The CLI collects claim events from every package in a single `go test -json` stream, requiring no shared `TestMain` hook.",
		Tags:        []string{"cli", "reporting"},
		Requires:    []string{"RPT-PAIRED"},
	}, func(c *claims.C) {
		c.Step("Aggregate claims from separate packages into one index without TestMain", func() {
			repo := writeFixtureModule(c, "reporting_multipkg", nil)
			if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			idxData, err := os.ReadFile(filepath.Join(repo, "claims", "json", "index.json"))
			if err != nil {
				c.Fatal(err)
			}
			if !strings.Contains(string(idxData), `"total": 2`) || !strings.Contains(string(idxData), `"slug": "one"`) || !strings.Contains(string(idxData), `"slug": "two"`) {
				c.Fatalf("expected both packages aggregated in index.json:\n%s", idxData)
			}
		})
	})
}

func TestRptPreviewAndFormats(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-PREVIEW",
		Title:       "Preview skips disk writes and JSON-only mode omits Markdown",
		Description: "Previewing a subset of tests prints rendered Markdown or JSON to stdout without touching `claims/`, and `-no-markdown` writes only `claims/json/` while keeping `json/index.json` ownership intact.",
		Tags:        []string{"cli", "reporting"},
		Requires:    []string{"RPT-PAIRED"},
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
			if !strings.Contains(jsonOut, "--- preview: json/fmt.json ---") || !strings.Contains(jsonOut, `"schema_version": 5`) || !strings.Contains(jsonOut, `"id": "FMT-1"`) || strings.Contains(jsonOut, `"id": "FMT-2"`) {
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
		Requires:    []string{"RPT-PAIRED"},
	}, func(c *claims.C) {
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
			cleanOut, stderr, code := runCLICmd(c, baseRepo, "diff", "./...")
			if code != 0 || !strings.Contains(cleanOut, "No semantic changes detected.") {
				c.Fatalf("clean diff got code=%d out=%q err=%q", code, cleanOut, stderr)
			}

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
			mdOut, stderr, code := runCLICmd(c, baseRepo, "diff", "./...")
			if code != 0 {
				c.Fatalf("diff markdown failed (code=%d): %s", code, stderr)
			}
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

			jsonOut, stderr, code := runCLICmd(c, baseRepo, "diff", "-json", "./...")
			if code != 0 {
				c.Fatalf("diff -json failed (code=%d): %s", code, stderr)
			}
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
			dirOut, stderr, code := runCLICmd(c, baseRepo, "diff", "-base", filepath.Join(baseRepo, "claims"), "-head", headDir)
			if code != 0 || !strings.Contains(dirOut, "D-ADD") || !strings.Contains(dirOut, "D-DROP") || !strings.Contains(dirOut, "attributes (+1/-0)") {
				c.Fatalf("dir-to-dir diff failed (code=%d err=%q):\n%s", code, stderr, dirOut)
			}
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
		Requires:    []string{"RPT-PAIRED", "SEC-CONFINE"},
	}, func(c *claims.C) {
		c.Step("Prune removed modules while preserving CONTEXT.md and custom files", func() {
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
		})
	})
}

func TestRptDeterminismAcrossShuffle(t *testing.T) {
	t.Parallel()

	secDeterminism := modReporting.Section("Determinism & Parallel Runs", "Verify byte-identical output across execution orders.")
	secDeterminism.Test(t, claims.Spec{
		ID:          "RPT-DETERM",
		Title:       "Generated reports stay byte-identical across shuffled test runs",
		Description: "Reports sort modules, claims, tags, and keys deterministically and omit timestamps so different `-shuffle` seeds produce identical bytes.",
		Tags:        []string{"determinism", "reporting"},
		Requires:    []string{"RPT-PAIRED"},
	}, func(c *claims.C) {
		c.Step("Emit byte-identical Markdown and JSON across three -shuffle seeds", func() {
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
		})
	})
}

func TestRptCoverageDiagnosticsAndScalingWarnings(t *testing.T) {
	t.Parallel()

	modReporting.Test(t, claims.Spec{
		ID:          "RPT-DIAGNOSTICS",
		Title:       "Single-pass CLI surfaces coverage, failure diagnostics, and scaling warnings",
		Description: "Passing `-cover` prints per-package coverage lines in plain mode and JSON summaries without altering `-test-json`, failing tests print bounded scrubbed diagnostics to stderr, and oversized reports or omitted dependency diagrams emit non-fatal scaling warnings.",
		Tags:        []string{"cli", "reporting"},
		Requires:    []string{"RPT-PAIRED"},
	}, func(c *claims.C) {
		c.Step("Print package coverage lines in plain mode and bounded diagnostics on failing runs", func() {
			repo := writeTempModule(c, map[string]string{
				"calc.go": "package demo\n\nfunc Inc(n int) int { return n + 1 }\n",
				"claim_calc_test.go": `package demo_test

import (
	"testing"

	"example.com/demo"
	"github.com/fmind/go-claims"
)

func TestCalcInc(t *testing.T) {
	(claims.Module{Title: "Calc"}).Test(t, claims.Spec{ID: "CALC-1", Title: "Increments values"}, func(c *claims.C) {
		if demo.Inc(1) != 2 {
			c.Fatal("wrong sum")
		}
	})
}
`,
			})
			genOut, genErr, code := runCLICmd(c, repo, "generate", "./...", "--", "-cover")
			if code != 0 || genErr != "" || !strings.Contains(genOut, "coverage: 100.0% of statements") {
				c.Fatalf("generate -cover got code=%d out=%q err=%q", code, genOut, genErr)
			}
			chkOut, chkErr, code := runCLICmd(c, repo, "check", "./...", "--", "-cover")
			if code != 0 || chkErr != "" || !strings.Contains(chkOut, "coverage: 100.0% of statements") {
				c.Fatalf("check -cover got code=%d out=%q err=%q", code, chkOut, chkErr)
			}

			failRepo := writeTempModule(c, map[string]string{
				"claim_fail_test.go": `package fail_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

func TestFailingContext(t *testing.T) {
	(claims.Module{Title: "Fail"}).Test(t, claims.Spec{ID: "FAIL-1", Title: "Fails with details"}, func(c *claims.C) {
		c.Log("diagnostic-context-line")
		c.Fatalf("expected 1, got 2")
	})
}
`,
			})
			_, failErr, failCode := runCLICmd(c, failRepo, "check", "./...")
			if failCode == 0 || !strings.Contains(failErr, "diagnostic-context-line") || !strings.Contains(failErr, "expected 1, got 2") {
				c.Fatalf("failing check expected diagnostics in stderr, got code=%d err=%q", failCode, failErr)
			}
		})

		c.Step("Emit non-fatal scaling warnings when reports exceed size budgets or omit diagrams", func() {
			repo := writeFixtureModule(c, "reporting_paired", nil)
			res, err := report.Generate(c.Context(), report.Options{
				Root:             repo,
				MaxMarkdownBytes: 64,
				MaxJSONBytes:     64,
			})
			if err != nil {
				c.Fatalf("generate with low warning budgets should stay non-fatal: %v", err)
			}
			joined := strings.Join(res.Warnings, "\n")
			if !strings.Contains(joined, "alpha.md is ") || !strings.Contains(joined, "json/alpha.json is ") || !strings.Contains(joined, "split claims across focused claim_<domain>_test.go modules") {
				c.Fatalf("expected non-fatal size warnings with split advice, got: %v", res.Warnings)
			}
		})
	})
}
