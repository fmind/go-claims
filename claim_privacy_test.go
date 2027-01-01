package claims_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var modPrivacy = claims.Module{
	Title:       "Privacy",
	Description: "Eager secret redaction, automatic panic and log secret harvesting, path scrubbing, and hostile Unicode sanitization.",
}

func TestPrivRedactSecretsPathsAndUnicode(t *testing.T) {
	t.Parallel()

	modPrivacy.Test(t, claims.Spec{
		ID:          "PRIV-REDACT",
		Title:       "Secrets, host paths, comments, and unsafe Unicode stay scrubbed",
		Description: "Redaction runs eagerly before `testing.TB.Attr` emission while preserving readable placeholders, safe identifier names, and non-secret AI token metrics.",
		Tags:        []string{"privacy", "security"},
	}, func(c *claims.C) {
		redactSeq := c.Sequence(claims.SequenceSpec{Group: "privacy", Title: "Scrub sensitive test evidence before emission"})
		secret := "synth-secret-value-48291"
		repo := writeFixtureModule(c, "privacy_redact", nil, "__SECRET__", secret)
		var rawStream string
		var tree map[string][]byte

		c.Step("Scrub secrets, host paths, ANSI/bidi Unicode, and HTML comments before `testing.TB.Attr` emission", func() {
			done := redactSeq.Call("Developer", "CLI", "go-claims generate -test-json ./...")
			out, stderr, code := runCLICmd(c, repo, "generate", "-test-json", "./...")
			if code != 0 {
				done("generate failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("generate -test-json failed: %s", stderr)
			}
			rawStream = out
			done("scrubbed stream and claims/", nil)

			tree = readDirTree(c, filepath.Join(repo, "claims"))
			for _, forbidden := range []string{secret, repo, "\x1b", "\u202e", "<!-- hidden -->"} {
				if strings.Contains(rawStream, forbidden) {
					c.Fatalf("unscrubbed token %q leaked into raw testing.TB.Attr stream", forbidden)
				}
			}
			for name, data := range tree {
				text := string(data)
				for _, forbidden := range []string{secret, repo, "\x1b", "\u202e", "<!-- hidden -->"} {
					if strings.Contains(text, forbidden) {
						c.Fatalf("unscrubbed token %q leaked in %s:\n%s", forbidden, name, text)
					}
				}
			}
		})

		c.Step("Mask sensitive keys (`api_key`, `auth_header`, `claims.Mask`) while preserving safe identifiers and AI token counters", func() {
			md := string(tree["priv.md"])
			for _, want := range []string{
				"`api_key`: `***`",
				"`auth_header`: `***`",
				"`cookie_name`: `session_id`",
				"`custom_masked`: `***`",
				"`prompt_tokens`: `128`",
				"`token_count`: `42`",
				"secret.txt",
			} {
				if !strings.Contains(md, want) {
					c.Fatalf("expected %q in priv.md:\n%s", want, md)
				}
			}
		})
	})
}

func TestPrivTransientSecretsScrubErrorsParamsAndPanics(t *testing.T) {
	t.Parallel()

	modPrivacy.Test(t, claims.Spec{
		ID:          "PRIV-TRANSIENT",
		Title:       "Transient secrets scrub failure reasons, sibling params, and panics",
		Description: "Masked secrets and structured credential errors (including unexported fields) are harvested eagerly across truncated records, `c.Fatalf`/`c.Logf`, and recovered panics before emission.",
		Tags:        []string{"privacy", "security"},
	}, func(c *claims.C) {
		transientSeq := c.Sequence(claims.SequenceSpec{Group: "privacy", Title: "Harvest transient and panic secrets before emission"})
		c.Step("Scrub masked and truncated-record secrets from raw `testing.TB.Attr` streams, sibling params, and failure reasons", func() {
			paramSecret := "synth-runtime-secret-66420"
			lateSecret := "synth-late-cap-secret-91357"
			repo := writeFixtureModule(c, "privacy_transient", nil, "__PARAM_SECRET__", paramSecret, "__LATE_SECRET__", lateSecret)
			done := transientSeq.Call("Developer", "CLI", "go-claims generate -draft -test-json ./...")
			rawStream, stderr, code := runCLICmd(c, repo, "generate", "-draft", "-test-json", "./...")
			if code != 0 {
				done("generate failed", fmt.Errorf("exit %d: %s", code, stderr))
				c.Fatalf("generate -draft -test-json failed: %s", stderr)
			}
			done("scrubbed stream, reason, and sibling params", nil)

			if strings.Contains(rawStream, paramSecret) || strings.Contains(rawStream, lateSecret) {
				c.Fatalf("transient secret leaked into raw testing.TB.Attr stream")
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
		})

		c.Step("Harvest structured credential secrets automatically from unredacted `panic` values", func() {
			panicSecret := "synth-panic-field-secret-83419"
			repo := writeTempModule(c, map[string]string{
				"claim_panic_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type authErr struct {
	apiKey string
}

func (e authErr) Error() string { return "auth failed: " + e.apiKey }

func TestPanicHarvest(t *testing.T) {
	(claims.Module{Title: "Panic"}).Test(t, claims.Spec{
		ID:    "PAN-1",
		Title: "Panic scrubs structured secrets",
	}, func(c *claims.C) {
		panic(authErr{apiKey: "` + panicSecret + `"})
	})
}
`,
			})
			done := transientSeq.Call("Developer", "go test -json", "go test -json ./... (panic authErr)")
			out, code := runGoTestCmd(c, repo, "-json", "./...")
			if code == 0 {
				done("unexpected pass", nil)
				c.Fatal("expected panicking test to fail")
			}
			done("redacted panic output (***)", errors.New("test panicked"))
			if strings.Contains(out, panicSecret) {
				c.Fatalf("raw structured panic secret leaked:\n%s", out)
			}
			if !strings.Contains(out, "***") {
				c.Fatalf("expected redacted placeholder in panic output:\n%s", out)
			}
		})
	})
}
