package claims_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modPrivacy = claims.Module{
	Slug:        "privacy",
	Title:       "Privacy",
	Description: "Eager secret redaction, path scrubbing, and hostile Unicode sanitization.",
}

func TestPrivRedactSecretsPathsAndUnicode(t *testing.T) {
	t.Parallel()

	modPrivacy.Test(t, claims.Spec{
		ID:          "PRIV-REDACT",
		Title:       "Secrets, local paths, HTML comments, and unsafe Unicode never leak into reports",
		Description: "Redaction runs eagerly before `testing.TB.Attr` emission while preserving readable placeholders and non-secret AI metrics.",
		Tags:        []string{"privacy", "security"},
	}, func(c *claims.C) {
		c.Step("Run a claim suite with synthetic secrets, local paths, AI metrics, and hostile Unicode", func() {
			secret := "synth-secret-value-48291"
			repo := writeFixtureModule(c, "privacy_redact", nil, "__SECRET__", secret)
			_, stderr, code := runCLICmd(c, repo, "generate", "./...")
			if code != 0 {
				c.Fatalf("generate failed: %s", stderr)
			}
			tree := readDirTree(c, filepath.Join(repo, "claims"))
			for name, data := range tree {
				text := string(data)
				if strings.Contains(text, secret) {
					c.Fatalf("secret leaked in %s:\n%s", name, text)
				}
				if strings.Contains(text, repo) {
					c.Fatalf("repo path leaked in %s:\n%s", name, text)
				}
				if strings.Contains(text, "\x1b") || strings.ContainsRune(text, '\u202e') {
					c.Fatalf("unsafe unicode leaked in %s", name)
				}
				if strings.Contains(text, "<!-- hidden -->") {
					c.Fatalf("HTML comment leaked in %s", name)
				}
			}
			md := string(tree["priv.md"])
			for _, want := range []string{"`api_key`: `***`", "`custom_masked`: `***`", "`prompt_tokens`: `128`", "`token_count`: `42`", "secret.txt"} {
				if !strings.Contains(md, want) {
					c.Fatalf("expected %q in priv.md:\n%s", want, md)
				}
			}
			c.Record("scrubbed_patterns", 5)
		})
	})
}

func TestPrivTransientSecretsScrubErrorsAndParams(t *testing.T) {
	t.Parallel()

	modPrivacy.Test(t, claims.Spec{
		ID:          "PRIV-TRANSIENT",
		Title:       "Transient runtime secrets scrub failure reasons, steps, sibling params, and values past record caps",
		Description: "Masked secrets seen during execution are harvested even past record caps and scrubbed from failure reasons and sibling parameters before emission.",
		Tags:        []string{"privacy", "security"},
	}, func(c *claims.C) {
		c.Step("Run a failing todo case containing distinct masked secrets in sibling params and past record caps", func() {
			paramSecret := "synth-runtime-secret-66420"
			lateSecret := "synth-late-cap-secret-91357"
			repo := writeFixtureModule(c, "privacy_transient", nil, "__PARAM_SECRET__", paramSecret, "__LATE_SECRET__", lateSecret)
			_, stderr, code := runCLICmd(c, repo, "generate", "-draft", "./...")
			if code != 0 {
				c.Fatalf("generate -draft failed: %s", stderr)
			}
			tree := readDirTree(c, filepath.Join(repo, "claims"))
			for name, data := range tree {
				if strings.Contains(string(data), paramSecret) || strings.Contains(string(data), lateSecret) {
					c.Fatalf("transient secret leaked in %s:\n%s", name, data)
				}
			}
			if !strings.Contains(string(tree["trans.md"]), `boom with \*\*\*`) {
				c.Fatalf("expected scrubbed reason in trans.md:\n%s", tree["trans.md"])
			}
			if !strings.Contains(string(tree["json/trans.json"]), `"reason": "boom with ***"`) {
				c.Fatalf("expected plain scrubbed reason in json/trans.json:\n%s", tree["json/trans.json"])
			}
			if !strings.Contains(string(tree["json/trans.json"]), `"context": "echo ***"`) {
				c.Fatalf("expected sibling param scrubbed in json/trans.json:\n%s", tree["json/trans.json"])
			}
			c.Record("past_cap_harvested", true)
			c.Record("sibling_params_scrubbed", true)
			c.Record("error_scrubbed", true)
		})
	})
}
