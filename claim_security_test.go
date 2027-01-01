package claims_test

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/report"
)

var modSecurity = claims.Module{
	Title:       "Security",
	Description: "Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and compile-time plus AST hygiene gates.",
}

func TestSecConfinementAndTamperedIndex(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-CONFINE",
		Title:       "Storage stays confined via os.Root and rejects tampering",
		Description: "All file operations run through `os.Root` with `Lstat` checks, failing closed on escaping `-dir` paths, symlinks, unowned files, and path-traversal index entries.",
		Tags:        []string{"security", "storage"},
		Requires:    []string{"ARCH-BOUNDARIES"},
	}, func(c *claims.C) {
		storageBoundary.Verify(c,
			claims.Reject("escaping -dir outside repository root", func() {
				repo := writeFixtureModule(c, "security_ok", nil)
				_, errOut, code := runCLICmd(c, repo, "generate", "-dir", "../escape", "./...")
				if code != 2 || !strings.Contains(errOut, "subdirectory inside repo root") {
					c.Fatalf("expected exit 2 escaping -dir rejection, got code=%d err=%q", code, errOut)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "escape")); !os.IsNotExist(err) {
					c.Fatalf("escaping -dir created path outside repo root: err=%v", err)
				}
			}),
			claims.Reject("symlinked -dir output directory", func() {
				repo := writeFixtureModule(c, "security_ok", nil)
				outside := c.TempDir()
				if err := os.Symlink(outside, filepath.Join(repo, "symclaims")); err != nil {
					c.Fatal(err)
				}
				_, errOut, code := runCLICmd(c, repo, "generate", "-dir", "symclaims", "./...")
				if code != 2 || !strings.Contains(errOut, "symlink") {
					c.Fatalf("expected exit 2 symlink rejection, got code=%d err=%q", code, errOut)
				}
				entries, err := os.ReadDir(outside)
				if err != nil || len(entries) != 0 {
					c.Fatalf("symlinked -dir wrote into outside dir: err=%v entries=%v", err, entries)
				}
			}),
			claims.Reject("overwriting unowned files", func() {
				repo := writeFixtureModule(c, "security_ok", map[string]string{
					"claims/ok.md": "hand-written content\n",
				})
				_, errOut, code := runCLICmd(c, repo, "generate", "./...")
				if code == 0 || !strings.Contains(errOut, "unowned") {
					c.Fatalf("expected unowned file rejection, got code=%d err=%q", code, errOut)
				}
				after, err := os.ReadFile(filepath.Join(repo, "claims", "ok.md"))
				if err != nil || string(after) != "hand-written content\n" {
					c.Fatalf("unowned file was modified: err=%v got=%q", err, string(after))
				}
			}),
			claims.Reject("tampered index.json entries without mutating disk", func() {
				tamperedRepo := writeFixtureModule(c, "security_ok", nil)
				tamperedPath := filepath.Join(tamperedRepo, "claims", "json", "index.json")
				if err := os.MkdirAll(filepath.Dir(tamperedPath), 0o755); err != nil {
					c.Fatal(err)
				}
				tampered := `{"schema_version":5,"markdown":true,"modules":[{"slug":"../bad","json":"json/../bad.json"}]}`
				if err := os.WriteFile(tamperedPath, []byte(tampered), 0o644); err != nil {
					c.Fatal(err)
				}
				_, errOut, code := runCLICmd(c, tamperedRepo, "generate", "./...")
				if code == 0 || !strings.Contains(errOut, "index.json") {
					c.Fatalf("expected tampered index.json rejection, got code=%d err=%q", code, errOut)
				}
				after, rerr := os.ReadFile(tamperedPath)
				if rerr != nil || string(after) != tampered {
					c.Fatalf("tampered index.json was modified or unreadable: err=%v got=%q", rerr, string(after))
				}
			}),
		)
	})
}

func TestSecMarkdownSafety(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-MARKDOWN",
		Title:       "Markdown neutralizes active HTML, links, and renderer fences",
		Description: "Markdown rendering escapes raw tags like `<script>`, blocks `javascript:` URLs, and downgrades active renderer code fences (`mermaid`, `html`, `svg`, `math`) to `text` while keeping safe `https://` links and plain JSON values.",
		Tags:        []string{"markdown", "security"},
		Requires:    []string{"PRIV-REDACT"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Accept("escape active HTML and javascript: links in Markdown while keeping JSON plain", func() {
				repo := writeFixtureModule(c, "security_markdown", nil)
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				md, err := os.ReadFile(filepath.Join(repo, "claims", "md.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(md)
				if strings.Contains(mdStr, "<script>") || strings.Contains(mdStr, "](javascript:") {
					c.Fatalf("active HTML or JS link leaked in md.md:\n%s", mdStr)
				}
				if !strings.Contains(mdStr, "[ok](https://example.com)") {
					c.Fatalf("safe https link stripped from md.md:\n%s", mdStr)
				}
				js, err := os.ReadFile(filepath.Join(repo, "claims", "json", "md.json"))
				if err != nil {
					c.Fatal(err)
				}
				if !strings.Contains(string(js), "<script>alert(1)</script>") {
					c.Fatalf("expected plain JSON value without HTML escaping:\n%s", js)
				}
			}),
			claims.Accept("downgrade active renderer fences to text in Markdown", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_fence_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestFenceGuard(t *testing.T) {
	(claims.Module{Slug: "fence", Title: "Fence"}).Test(t, claims.Spec{
		ID:          "FNC-1",
		Title:       "Renderer fences downgrade cleanly",
		Description: "Injected block:\n\n` + "```mermaid" + `\nflowchart LR\n  A-->B\n` + "```" + `",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("generate failed: %s", stderr)
				}
				md, err := os.ReadFile(filepath.Join(repo, "claims", "fence.md"))
				if err != nil {
					c.Fatal(err)
				}
				if strings.Contains(string(md), "```mermaid") || !strings.Contains(string(md), "```text") {
					c.Fatalf("expected mermaid fence downgraded to text in fence.md:\n%s", md)
				}
			}),
		)
	})
}

func TestSecPartialRunGuards(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-PARTIAL",
		Title:       "Filtered or partial runs fail closed without modifying claims",
		Description: "Running `generate` or `check` on a subset of packages or with `-run` exits non-zero without altering committed reports.",
		Tags:        []string{"cli", "security"},
		Requires:    []string{"ARCH-BOUNDARIES"},
	}, func(c *claims.C) {
		repo := writeFixtureModule(c, "security_partial", nil)
		if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
			c.Fatalf("baseline generate failed: %s", stderr)
		}
		before := readDirTree(c, filepath.Join(repo, "claims"))
		assertUnchanged := func() {
			after := readDirTree(c, filepath.Join(repo, "claims"))
			if !maps.EqualFunc(before, after, bytes.Equal) {
				c.Fatalf("partial run modified claims/ contents:\n-before: %v\n+after:  %v", before, after)
			}
		}

		goTestBoundary.Verify(c,
			claims.Reject("partial package subset on generate", func() {
				_, err := report.Generate(c.Context(), report.Options{
					Root:     repo,
					Patterns: []string{"./pkg/a"},
				})
				if err == nil || !strings.Contains(err.Error(), "partial run") {
					c.Fatalf("expected partial package generate rejection, got err=%v", err)
				}
				assertUnchanged()
			}),
			claims.Reject("partial package subset on check", func() {
				_, err := report.Check(c.Context(), report.Options{
					Root:     repo,
					Patterns: []string{"./pkg/a"},
				})
				if err == nil || !strings.Contains(err.Error(), "partial run") {
					c.Fatalf("expected partial package check rejection, got err=%v", err)
				}
				assertUnchanged()
			}),
		)

		cliBoundary.Verify(c,
			claims.Reject("narrowing -run flag on generate", func() {
				_, errOut, code := runCLICmd(c, repo, "generate", "./...", "--", "-run", "TestA")
				if code != 2 || !strings.Contains(errOut, "narrowing flag") {
					c.Fatalf("expected CLI exit 2 narrowing flag rejection, got code=%d err=%q", code, errOut)
				}
				assertUnchanged()
			}),
		)

		c.Rules(
			claims.RejectErr("report.Generate rejects narrowing -run flag", func() error {
				_, err := report.Generate(c.Context(), report.Options{
					Root:     repo,
					TestArgs: []string{"-run", "TestA"},
				})
				assertUnchanged()
				return err
			}, report.ErrNarrowingFlag),
		)
	})
}

func TestSecClaimTestHygieneGate(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-HYGIENE",
		Title:       "Hygiene gates reject outer testing.T bypasses and unclaimed tests",
		Description: "Full-run verification audits test and helper packages with stdlib `go/ast` so outer `testing.T` calls, helper passes, and unclaimed `Test*` functions fail closed, while `c.TB` is unexported at compile time.",
		Tags:        []string{"lifecycle", "security"},
		Requires:    []string{"SEC-PARTIAL"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Reject("renamed outer testing.T call inside claim body", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_bad_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestOuterTBypass(tt *testing.T) {
	(claims.Module{Title: "Bad"}).Test(tt, claims.Spec{ID: "BAD-T", Title: "Bypass"}, func(c *claims.C) {
		_ = tt.TempDir()
	})
}
`,
				})
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code == 0 || !strings.Contains(stderr, "direct outer tt.TempDir") {
					c.Fatalf("expected outer tt.TempDir rejection, got code=%d stderr=%q", code, stderr)
				}
			}),
			claims.Reject("passing outer testing.T to helper inside claim body", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_helper_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func helper(t *testing.T) { t.Log("leak") }

func TestOuterTHelperPass(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-H", Title: "Bypass"}, func(c *claims.C) {
		helper(t)
	})
}
`,
				})
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code == 0 || !strings.Contains(stderr, "outer t reference") {
					c.Fatalf("expected outer t reference rejection, got code=%d stderr=%q", code, stderr)
				}
			}),
			claims.Reject("direct c.TB access at compile time", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_bad_tb_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestDirectTB(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-TB", Title: "Bypass"}, func(c *claims.C) {
		c.TB.Log("leak")
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "c.TB undefined") {
					c.Fatalf("expected compile-time c.TB undefined error, got code=%d out=%q", code, out)
				}
			}),
			claims.Reject("plain non-claim test function inside a claim test file", func() {
				repo := writeTempModule(c, map[string]string{
					"claim_mixed_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestClaimed(t *testing.T) {
	(claims.Module{Title: "Mixed"}).Test(t, claims.Spec{ID: "MIX-1", Title: "Claimed"}, func(c *claims.C) {})
}

func TestPlainBypass(t *testing.T) {}
`,
				})
				_, stderr, code := runCLICmd(c, repo, "generate", "./...")
				if code == 0 || !strings.Contains(stderr, "TestPlainBypass") {
					c.Fatalf("expected TestPlainBypass rejection, got code=%d stderr=%q", code, stderr)
				}
			}),
		)
	})
}
