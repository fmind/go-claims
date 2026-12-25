package claims_test

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modSecurity = claims.Module{
	Slug:        "security",
	Title:       "Security",
	Description: "Repository confinement via `os.Root`, tampered index rejection, Markdown safety, and partial-run guards.",
}

func TestSecConfinementAndTamperedIndex(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-CONFINE",
		Title:       "Output directories stay confined via `os.Root`, refuse symlinks and unowned overwrites, and reject tampered indexes",
		Description: "All file operations run through `os.Root` with `Lstat` checks, failing closed on escaping `-dir` paths, symlinks, unowned files, and path-traversal index entries.",
		Tags:        []string{"security", "storage"},
	}, func(c *claims.C) {
		c.Step("Reject escaping and symlinked `-dir` values", func() {
			repo := writeFixtureModule(c, "security_ok", nil)
			outside := c.TempDir()
			if err := os.Symlink(outside, filepath.Join(repo, "symclaims")); err != nil {
				c.Fatal(err)
			}
			if _, _, code := runCLICmd(c, repo, "generate", "-dir", "../escape", "./..."); code == 0 {
				c.Fatal("expected escaping -dir to be rejected")
			}
			if _, _, code := runCLICmd(c, repo, "generate", "-dir", "symclaims", "./..."); code == 0 {
				c.Fatal("expected symlinked -dir to be rejected")
			}
			c.Record("symlink_rejected", true)
		})

		c.Step("Refuse overwriting unowned files and tampered index.json entries", func() {
			repo := writeFixtureModule(c, "security_ok", map[string]string{
				"claims/ok.md": "hand-written content\n",
			})
			if _, _, code := runCLICmd(c, repo, "generate", "./..."); code == 0 {
				c.Fatal("expected unowned file overwrite to be refused")
			}

			tamperedRepo := writeFixtureModule(c, "security_ok", nil)
			tamperedPath := filepath.Join(tamperedRepo, "claims", "json", "index.json")
			if err := os.MkdirAll(filepath.Dir(tamperedPath), 0o755); err != nil {
				c.Fatal(err)
			}
			tampered := `{"schema_version":1,"formats":["json","markdown"],"modules":[{"slug":"../bad","json":"json/../bad.json"}]}`
			if err := os.WriteFile(tamperedPath, []byte(tampered), 0o644); err != nil {
				c.Fatal(err)
			}
			_, errOut, code := runCLICmd(c, tamperedRepo, "generate", "./...")
			if code == 0 || !strings.Contains(errOut, "index.json") {
				c.Fatalf("expected tampered index.json rejection (code=%d stderr=%q)", code, errOut)
			}
			after, err := os.ReadFile(tamperedPath)
			if err != nil || string(after) != tampered {
				c.Fatalf("tampered index.json was modified or unreadable: err=%v got=%q", err, string(after))
			}
			c.Record("tampered_index", "rejected")
		})
	})
}

func TestSecMarkdownSafety(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-MARKDOWN",
		Title:       "Hostile HTML, images, and non-HTTPS links are neutralized in Markdown while JSON stays plain",
		Description: "Markdown rendering escapes raw tags like `<script>` and blocks `javascript:` URLs while keeping safe `https://` links and leaving JSON values unescaped.",
		Tags:        []string{"markdown", "security"},
	}, func(c *claims.C) {
		c.Step("Verify active HTML and JS links are escaped in Markdown while JSON stays unescaped", func() {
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
			c.Record("html_escaped", true)
			c.Record("json_plain", true)
		})
	})
}

func TestSecPartialRunGuards(t *testing.T) {
	t.Parallel()

	modSecurity.Test(t, claims.Spec{
		ID:          "SEC-PARTIAL",
		Title:       "Filtered or partial runs refuse to overwrite `claims/` under `generate` and fail closed under `check`",
		Description: "Running `generate` or `check` on a subset of packages or with `-run` exits non-zero without altering committed reports.",
		Tags:        []string{"cli", "security"},
	}, func(c *claims.C) {
		c.Step("Generate baseline across two packages and verify partial runs are rejected", func() {
			repo := writeFixtureModule(c, "security_partial", nil)
			if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
				c.Fatalf("baseline generate failed: %s", stderr)
			}
			before := readDirTree(c, filepath.Join(repo, "claims"))

			if _, _, code := runCLICmd(c, repo, "generate", "./pkg/a"); code == 0 {
				c.Fatal("expected partial package generate to fail closed")
			}
			if _, _, code := runCLICmd(c, repo, "generate", "./...", "--", "-run", "TestA"); code == 0 {
				c.Fatal("expected filtered -run generate to fail closed")
			}
			if _, _, code := runCLICmd(c, repo, "check", "./pkg/a"); code == 0 {
				c.Fatal("expected partial package check to fail closed")
			}
			after := readDirTree(c, filepath.Join(repo, "claims"))
			if !maps.EqualFunc(before, after, bytes.Equal) {
				c.Fatalf("partial run modified claims/ contents:\n-before: %v\n+after:  %v", before, after)
			}
			c.Record("partial_write", "refused")
			c.Record("partial_check", "failed")
		})
	})
}
