package claims_test

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

func TestModuleTestSourceLocationAndSkippedReasonRedaction(t *testing.T) {
	t.Parallel()

	skipSecret := "synth-skip-secret-55123"
	repo := writeTempModule(t, map[string]string{
		"claim_modtest_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var (
	modDemo = claims.Module{Slug: "demo", Title: "Demo", Description: "Module.Test demo."}
	secCore = modDemo.Section("Core", "Core section behaviors.")
)

func TestModHelper(t *testing.T) {
	modDemo.Test(t, claims.Spec{
		ID:    "MOD-1",
		Title: "Module.Test sets caller line and inherits metadata",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}

func TestSectionHelper(t *testing.T) {
	secCore.Test(t, claims.Spec{
		ID:    "SEC-1",
		Title: "Section.Test sets caller line and inherits module and section metadata",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}

func TestSkippedCaseReasonRedactsSecret(t *testing.T) {
	modDemo.Test(t, claims.Spec{
		ID:    "SKIP-1",
		Title: "Skipped case scrubs secret from t.Skip log",
	}, func(c *claims.C) {
		sec := "` + skipSecret + `"
		c.Case(claims.Case{
			Name:   "skip-secret",
			Status: claims.Skipped,
			Params: claims.Params{"api_key": sec},
			Reason: "blocked by " + sec,
		}, func(sub *claims.C) {
			sub.Fatal("must not run")
		})
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	if strings.Contains(out, skipSecret) {
		t.Fatalf("secret leaked in t.Skip output:\n%s", out)
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "-source-lines", "./..."); genCode != 0 {
		t.Fatalf("generate -source-lines failed: %s", stderr)
	}
	demoJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "demo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(demoJSON), `"path": "claim_modtest_test.go"`) || !strings.Contains(string(demoJSON), `"line": 14`) {
		t.Fatalf("expected claim_modtest_test.go:14 for modDemo.Test, got:\n%s", string(demoJSON))
	}
	if !strings.Contains(string(demoJSON), `"section": "Core"`) || !strings.Contains(string(demoJSON), `"section_description": "Core section behaviors."`) || !strings.Contains(string(demoJSON), `"line": 23`) {
		t.Fatalf("expected Section.Test metadata and line 23 in demo.json, got:\n%s", string(demoJSON))
	}
}

func TestSectionRequiresTitleAndSlugRejectsBadHyphens(t *testing.T) {
	t.Parallel()

	t.Run("Section.Test rejects empty section title", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_badsec_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Title: "BadSec"}

func TestEmptySectionTitle(t *testing.T) {
	mod.Section("  ", "desc").Test(t, claims.Spec{ID: "BS-1", Title: "Bad section"}, func(c *claims.C) {})
}
`,
		})
		out, code := runGoTestCmd(t, repo, "./...")
		if code == 0 || !strings.Contains(out, "claims.Section.Test: section title is required") {
			t.Fatalf("expected empty section title error (code=%d):\n%s", code, out)
		}
	})

	t.Run("Section.Test rejects zero-value unbound Section", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_zerosec_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestZeroSection(t *testing.T) {
	var sec claims.Section
	sec.Test(t, claims.Spec{ID: "ZS-1", Title: "Unbound section"}, func(c *claims.C) {})
}
`,
		})
		out, code := runGoTestCmd(t, repo, "./...")
		if code == 0 || !strings.Contains(out, "Module.Section") {
			t.Fatalf("expected unbound section error pointing to Module.Section (code=%d):\n%s", code, out)
		}
	})

	t.Run("Section.Test derived claim ID scrubs DSN, HTML comments, ANSI, and host paths", func(t *testing.T) {
		t.Parallel()
		secPw := "synth-sec-id-pw-7712"
		repo := writeTempModule(t, map[string]string{
			"claim_secid_test.go": `package demo_test

import (
	"os"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Title: "SecID"}

func TestDerivedID(t *testing.T) {
	wd, _ := os.Getwd()
	sec := mod.Section("Conn \x1b[31mpostgres://admin:` + secPw + `@db.local/app\x1b[0m <!-- hidden-comment --> "+wd, "Desc.")
	sec.Test(t, claims.Spec{Title: "Derived ID stays scrubbed"}, func(c *claims.C) {
		c.Note("ok")
	})
}
`,
		})
		if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
			t.Fatalf("generate failed: %s", stderr)
		}
		raw, err := os.ReadFile(filepath.Join(repo, "claims", "json", "secid.json"))
		if err != nil {
			t.Fatal(err)
		}
		js := string(raw)
		lowerJS := strings.ToLower(js)
		for _, leak := range []string{strings.ToLower(secPw), "hidden-comment", "31m", strings.ToLower(filepath.Base(repo))} {
			if strings.Contains(lowerJS, leak) {
				t.Fatalf("derived claim ID or section leaked %q:\n%s", leak, js)
			}
		}
	})

	for _, badSlug := range []string{"-lead", "trail-", "a--b"} {
		t.Run("Module.Test rejects slug "+badSlug, func(t *testing.T) {
			t.Parallel()
			repo := writeTempModule(t, map[string]string{
				"claim_badslug_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "` + badSlug + `", Title: "BadSlug"}

func TestBadSlug(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SLUG-1", Title: "Bad slug"}, func(c *claims.C) {})
}
`,
			})
			out, code := runGoTestCmd(t, repo, "./...")
			if code == 0 || !strings.Contains(out, "claims.Module.Test: invalid or reserved module slug") {
				t.Fatalf("expected invalid module slug error for %q (code=%d):\n%s", badSlug, code, out)
			}
		})
	}
}

func TestLongTagsAndParentSecretsScrubInSubcases(t *testing.T) {
	t.Parallel()

	longSecret := "synth-long-tag-secret-123456"
	parentSecret := "synth-parent-secret-77410"
	repo := writeTempModule(t, map[string]string{
		"claim_tagscrub_test.go": `package demo_test

import (
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "tagscrub", Title: "TagScrub", Description: "Tag truncation and parent secrets."}

func TestLongTag(t *testing.T) {
	secret := "` + longSecret + `"
	specTag := strings.Repeat("p", 40) + secret
	mod.Test(t, claims.Spec{
		ID:    "TAG-LONG",
		Title: "Long tag scrubs runtime secret before 64-byte truncation",
		Tags:  []string{specTag},
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(secret))
	})
}

func TestParentSecretInCase(t *testing.T) {
	parentSec := "` + parentSecret + `"
	mod.Test(t, claims.Spec{
		ID:    "PAR-SEC",
		Title: "Parent secret propagates into sub-cases",
	}, func(c *claims.C) {
		c.Redact(claims.Mask(parentSec))
		c.Case(claims.Case{
			Params: claims.Params{"echo": "val-" + parentSec},
			Tags:   []string{strings.Repeat("q", 40) + parentSec},
		}, func(sub *claims.C) {
			sub.Note("note " + parentSec)
		})
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	if strings.Contains(out, "synth-lon") || strings.Contains(out, parentSecret) {
		t.Fatalf("secret or prefix leaked in go test -json:\n%s", out)
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "./..."); genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	tree := readDirTree(t, filepath.Join(repo, "claims"))
	for name, data := range tree {
		text := string(data)
		if strings.Contains(text, "synth-lon") || strings.Contains(text, parentSecret) {
			t.Fatalf("secret or prefix leaked in %s:\n%s", name, text)
		}
	}
}

func TestAnonymousCaseDoesNotLeakSecretAndCaseTagsSanitized(t *testing.T) {
	t.Parallel()

	secret := "synth-subtest-secret-999"
	tagSecret := "synth-tag-secret-888"
	repo := writeTempModule(t, map[string]string{
		"claim_case_test.go": `package demo_test

import (
	"os"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "case", Title: "Case", Description: "Case safety."}

func TestCaseSafety(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "CASE-1",
		Title: "Subcase safety",
	}, func(c *claims.C) {
		wd, _ := os.Getwd()
		c.Case(claims.Case{
			Params: claims.Params{"api_key": "` + secret + `"},
			Tags:   []string{"ok\x60\n\n<script>alert(1)</script>", wd, "leak-tag-\x60"},
		}, func(sub *claims.C) {
			sub.Record("masked_tag", claims.Mask("` + tagSecret + `"))
		})
		c.Case(claims.Case{
			Name: "tag-secret",
			Tags: []string{"prefix-` + tagSecret + `-suffix"},
		}, func(sub *claims.C) {
			sub.Record("secret_ref", claims.Mask("` + tagSecret + `"))
		})
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("anonymous c.Case leaked raw secret in go test -json output:\n%s", out)
	}
	if strings.Contains(out, "<script>") || strings.Contains(out, tagSecret) {
		t.Fatalf("Case.Tags leaked unsanitized HTML or secret in go test -json:\n%s", out)
	}
	_, stderr, genCode := runCLICmd(t, repo, "generate", "./...")
	if genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	tree := readDirTree(t, filepath.Join(repo, "claims"))
	for name, data := range tree {
		text := string(data)
		if strings.Contains(text, secret) || strings.Contains(text, tagSecret) || strings.Contains(text, repo) {
			t.Fatalf("secret or host path leaked in %s:\n%s", name, text)
		}
		if name == "case.md" || name == "README.md" {
			if strings.Contains(text, "\n<script>") {
				t.Fatalf("raw <script> breakout leaked in %s:\n%s", name, text)
			}
			for line := range strings.SplitSeq(text, "\n") {
				if !strings.Contains(line, "<script>") {
					continue
				}
				if !strings.Contains(line, "``ok` <script>alert(1)</script>``") {
					t.Fatalf("unescaped <script> outside double-backtick code span in %s line %q", name, line)
				}
			}
		}
	}
}

func TestTrimpathResolvesRelativeSourceAndScrubsRepoRoot(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"pkg/sub/sub_test.go": `package sub_test

import (
	"os"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "sub", Title: "Sub", Description: "Sub package."}

func TestSub(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SUB-1", Title: "Trimpath works"}, func(c *claims.C) {
		wd, _ := os.Getwd()
		repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))
		c.Record("file", filepath.Join(repoRoot, "data.txt"))
	})
}
`,
	})
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-trimpath", "./...")
	cmd.Dir = repo
	cmd.Env = cleanGoEnv(t)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("go test -trimpath failed: %v\nstdout: %s\nstderr: %s", err, outBuf.String(), errBuf.String())
	}
	out := outBuf.String()
	if !strings.Contains(out, `\"path\":\"pkg/sub/sub_test.go\"`) {
		t.Fatalf("expected repo-relative source path pkg/sub/sub_test.go under -trimpath:\n%s", out)
	}
	if strings.Contains(out, repo) {
		t.Fatalf("repo root leaked under -trimpath:\n%s", out)
	}
}

func TestTrimpathTabModuleDirectiveResolvesRelativeSource(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"pkg/sub/sub_test.go": `package sub_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "sub", Title: "Sub", Description: "Sub package."}

func TestSub(t *testing.T) {
	t.Chdir("../..")
	mod.Test(t, claims.Spec{ID: "SUB-TAB", Title: "Tab module directive works"}, func(c *claims.C) {
		c.Record("ok", true)
	})
}
`,
	})
	goModPath := filepath.Join(repo, "go.mod")
	data, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatal(err)
	}
	replaced := strings.Replace(string(data), "module ", "module\t", 1)
	if replaced == string(data) {
		t.Fatal("expected module directive in temp go.mod")
	}
	if err := os.WriteFile(goModPath, []byte(replaced), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-trimpath", "./...")
	cmd.Dir = repo
	cmd.Env = cleanGoEnv(t)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("go test -trimpath failed: %v\nstdout: %s\nstderr: %s", err, outBuf.String(), errBuf.String())
	}
	if !strings.Contains(outBuf.String(), `\"path\":\"pkg/sub/sub_test.go\"`) {
		t.Fatalf("expected repo-relative source path pkg/sub/sub_test.go under -trimpath with tab module directive:\n%s", outBuf.String())
	}
}

func TestLargeIntegerRendersWithoutScientificNotation(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_bigint_test.go": `package demo_test

import (
	"math"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "bigint", Title: "BigInt", Description: "Integer formatting."}

func TestBigInt(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "INT-1",
		Title: "Large integers render without scientific notation",
	}, func(c *claims.C) {
		c.Record("rows", 1_000_000)
		c.Record("i64_hi", int64(9007199254740993))
		c.Record("u64_max", uint64(math.MaxUint64))
		c.Record("ratio", float32(0.1))
	})
}

func TestBigIntCase(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "INT-2",
		Title: "Large integers in case params and records render without scientific notation",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Name:   "million",
			Params: claims.Params{"limit": 1_000_000, "id": int64(9007199254740993)},
		}, func(sub *claims.C) {
			sub.Record("rows", 1_000_000)
			sub.Record("i64_hi", int64(9007199254740993))
			sub.Record("u64_max", uint64(math.MaxUint64))
			sub.Record("ratio", float32(0.1))
		})
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	md, err := os.ReadFile(filepath.Join(repo, "claims", "bigint.md"))
	if err != nil {
		t.Fatal(err)
	}
	mdStr := string(md)
	if strings.Contains(mdStr, "1e+06") {
		t.Fatalf("Markdown rendered scientific notation 1e+06:\n%s", mdStr)
	}
	for _, want := range []string{"`1000000`", "`9007199254740993`", "`18446744073709551615`", "`0.1`"} {
		if !strings.Contains(mdStr, want) {
			t.Fatalf("Markdown missing exact %s:\n%s", want, mdStr)
		}
	}
	js, err := os.ReadFile(filepath.Join(repo, "claims", "json", "bigint.json"))
	if err != nil {
		t.Fatal(err)
	}
	jsStr := string(js)
	for _, want := range []string{"9007199254740993", "18446744073709551615", "0.1"} {
		if !strings.Contains(jsStr, want) {
			t.Fatalf("JSON missing exact %s:\n%s", want, jsStr)
		}
	}
	if strings.Contains(jsStr, "0.10000000149011612") {
		t.Fatalf("JSON widened float32(0.1) to float64:\n%s", jsStr)
	}
}

func TestMaskedValueContract(t *testing.T) {
	t.Parallel()

	mv := claims.Mask("synth-val")
	if got := mv.String(); got != "***" {
		t.Errorf("String() = %q, want %q", got, "***")
	}
	if got := mv.GoString(); got != `MaskedValue("***")` {
		t.Errorf("GoString() = %q, want %q", got, `MaskedValue("***")`)
	}
	if got := string(claims.Implemented); got != "implemented" {
		t.Errorf("claims.Implemented = %q, want %q", got, "implemented")
	}

	repo := writeTempModule(t, map[string]string{
		"claim_rawtype_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type rawString string

func (r rawString) Raw() any { return string(r) }

var mod = claims.Module{Slug: "rawtype", Title: "RawType", Description: "Unrelated Raw method stays unmasked."}

func TestUnrelatedRawNotMasked(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "RAW-1",
		Title:  "Unrelated type with Raw method is not treated as MaskedValue",
		Status: claims.Implemented,
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "explicit-impl", Status: claims.Implemented}, func(sub *claims.C) {
			sub.Record("label", rawString("plain-visible"))
		})
	})
}
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "rawtype.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"value": "plain-visible"`) {
		t.Fatalf("unrelated Raw() value was falsely masked:\n%s", data)
	}
}

func TestNilCallbackFailsFastForNonSkippedSpecsAndCases(t *testing.T) {
	t.Parallel()

	t.Run("Test rejects nil fn on Todo and Implemented", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			status string
		}{
			{name: "todo", status: "claims.Todo"},
			{name: "implemented", status: "claims.Implemented"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeTempModule(t, map[string]string{
					"claim_nil_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "nilfn", Title: "NilFn", Description: "Nil callback guard."}

func TestNilBody(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "NIL-1",
		Title:  "Nil callback must fail fast",
		Status: ` + tc.status + `,
	}, nil)
}
`,
				})
				out, code := runGoTestCmd(t, repo, "-json", "./...")
				if code == 0 {
					t.Fatalf("expected non-zero exit code for nil fn (%s), got 0:\n%s", tc.name, out)
				}
				if !strings.Contains(out, "callback fn is required") {
					t.Fatalf("expected explicit nil callback diagnostic (%s), got:\n%s", tc.name, out)
				}
			})
		}
	})

	t.Run("Test allows nil fn on Skipped", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_nilskip_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "nilskip", Title: "NilSkip", Description: "Skipped nil callback."}

func TestNilSkipped(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "NIL-SKIP",
		Title:  "Skipped spec may omit callback",
		Status: claims.Skipped,
		Reason: "deferred",
	}, nil)
}
`,
		})
		if out, code := runGoTestCmd(t, repo, "./..."); code != 0 {
			t.Fatalf("expected Skipped with nil fn to pass, got code %d:\n%s", code, out)
		}
	})

	t.Run("Case rejects nil fn on Todo and Implemented while scrubbing param secrets", func(t *testing.T) {
		t.Parallel()
		sec := "synth-nil-case-secret-55881"
		for _, tc := range []struct {
			name   string
			status string
		}{
			{name: "todo", status: "claims.Todo"},
			{name: "implemented", status: "claims.Implemented"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeTempModule(t, map[string]string{
					"claim_nilcase_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "nilcase", Title: "NilCase", Description: "Nil case callback guard."}

func TestNilCase(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "NIL-CASE",
		Title: "Nil case callback must fail fast",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Name:   "case-` + sec + `",
			Status: ` + tc.status + `,
			Params: claims.Params{"api_key": claims.Mask("` + sec + `")},
		}, nil)
	})
}
`,
				})
				out, code := runGoTestCmd(t, repo, "-json", "./...")
				if code == 0 {
					t.Fatalf("expected non-zero exit code for nil Case fn (%s), got 0:\n%s", tc.name, out)
				}
				if strings.Contains(out, sec) {
					t.Fatalf("raw secret leaked on nil Case fn (%s):\n%s", tc.name, out)
				}
				if !strings.Contains(out, "callback fn is required") {
					t.Fatalf("expected explicit nil callback diagnostic (%s), got:\n%s", tc.name, out)
				}
			})
		}
	})

	t.Run("Case allows nil fn on Skipped", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_nilcaseskip_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "nilcaseskip", Title: "NilCaseSkip", Description: "Skipped nil case."}

func TestNilSkippedCase(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "NIL-CSKIP",
		Title: "Skipped case may omit callback",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "later", Status: claims.Skipped, Reason: "deferred"}, nil)
	})
}
`,
		})
		if out, code := runGoTestCmd(t, repo, "./..."); code != 0 {
			t.Fatalf("expected Skipped Case with nil fn to pass, got code %d:\n%s", code, out)
		}
	})

	t.Run("Step rejects nil fn", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_nilstep_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "nilstep", Title: "NilStep", Description: "Nil step callback guard."}

func TestNilStep(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "NIL-STEP",
		Title: "Nil step callback must fail fast",
	}, func(c *claims.C) {
		c.Step("missing body", nil)
	})
}
`,
		})
		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code for nil Step fn, got 0:\n%s", out)
		}
		if strings.Contains(out, "nil pointer dereference") {
			t.Fatalf("nil Step fn panicked instead of failing fast:\n%s", out)
		}
		if !strings.Contains(out, "claims.Step: callback fn is required") {
			t.Fatalf("expected explicit nil Step diagnostic, got:\n%s", out)
		}
	})

	t.Run("Todo treats nil Step and invalid Record as broken misuse", func(t *testing.T) {
		t.Parallel()
		todoSec := "synth-todo-misuse-val-9999"
		repo := writeTempModule(t, map[string]string{
			"claim_todomisuse_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todomisuse", Title: "TodoMisuse", Description: "Todo misuse guards."}

func TestTodoNilStep(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "TM-STEP",
		Title:  "Nil Step inside Todo fails loudly",
		Status: claims.Todo,
		Reason: "pending",
	}, func(c *claims.C) {
		c.Step("missing body", nil)
	})
}

func TestTodoInvalidRecord(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "TM-REC",
		Title:  "Invalid Record inside Todo fails loudly",
		Status: claims.Todo,
		Reason: "pending",
	}, func(c *claims.C) {
		sec := "` + todoSec + `"
		c.Record("tok", claims.Mask(sec))
		c.Record("https://u:"+"synth-todo-pw"+"@db.example.invalid "+sec, make(chan int))
	})
}
`,
		})
		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code for Todo misuse, got 0:\n%s", out)
		}
		for _, leak := range []string{todoSec, "synth-todo-pw"} {
			if strings.Contains(out, leak) {
				t.Fatalf("Todo misuse t.Fatal leaked %q:\n%s", leak, out)
			}
		}
		for _, want := range []string{"claims.Step: callback fn is required", "claims.Record("} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected %q in Todo misuse output:\n%s", want, out)
			}
		}
	})
}

func TestOversizedClaimEventChunksEndToEnd(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_big_test.go": `package demo_test

import (
	"fmt"
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "big", Title: "Big", Description: "Oversized claim chunking."}

func TestBigClaimEvent(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "BIG-1",
		Title: "Oversized event round-trips cleanly via claims.event.part",
	}, func(c *claims.C) {
		for i := range 30 {
			c.Note(fmt.Sprintf("item-%02d ", i) + strings.Repeat("word ", 30))
		}
	})
}
`,
	})
	rawOut, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, rawOut)
	}
	if !strings.Contains(rawOut, `"Key":"claims.event.part"`) {
		t.Fatalf("expected claims.event.part in raw go test -json output")
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "./..."); genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	if _, stderr, chkCode := runCLICmd(t, repo, "check", "./..."); chkCode != 0 {
		t.Fatalf("check failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "big.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "item-29 ") || !strings.Contains(string(data), "BIG-1") {
		t.Fatalf("big.json missing round-tripped content:\n%s", string(data))
	}
}

func TestMaskedValueMarshalTextAndJSON(t *testing.T) {
	t.Parallel()

	mv := claims.Mask("synth-marshal-secret-111")
	text, err := mv.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText error: %v", err)
	}
	if string(text) != "***" {
		t.Fatalf("MarshalText = %q, want %q", string(text), "***")
	}
	js, err := json.Marshal(mv)
	if err != nil {
		t.Fatalf("json.Marshal(MaskedValue) error: %v", err)
	}
	if string(js) != `"***"` {
		t.Fatalf("json.Marshal(MaskedValue) = %s, want %q", js, "***")
	}
}

func TestTodoContextCanceledBeforeCleanups(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_todoctx_test.go": `package demo_test

import (
	"sync"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todoctx", Title: "TodoCtx", Description: "Todo context lifecycle."}

func TestTodoCtxCleanup(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "TCTX-1",
		Title:  "Todo context cancels before cleanup waits",
		Status: claims.Todo,
		Reason: "pending",
	}, func(c *claims.C) {
		ctx := c.Context()
		var wg sync.WaitGroup
		wg.Go(func() {
			<-ctx.Done()
		})
		c.Cleanup(wg.Wait)
		c.Fatal("expected todo fail")
	})
}
`,
	})
	if out, code := runGoTestCmd(t, repo, "-timeout=15s", "./..."); code != 0 {
		t.Fatalf("todo context lifecycle test failed or deadlocked (code %d):\n%s", code, out)
	}
}

func TestHelperFunctionAttributesClaimFile(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"helper_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func runWrappedClaim(t *testing.T, id string) {
	t.Helper()
	(claims.Module{Title: "Wrapped"}).Test(t, claims.Spec{
		ID:    id,
		Title: "Helper attributes claim file",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}
`,
		"claim_wrapped_test.go": `package demo_test

import "testing"

func TestWrapped(t *testing.T) {
	runWrappedClaim(t, "WRP-1")
}
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed for helper-wrapped claim: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "wrapped.json"))
	if err != nil {
		t.Fatalf("expected derived slug wrapped.json: %v", err)
	}
	if !strings.Contains(string(data), `"path": "claim_wrapped_test.go"`) {
		t.Fatalf("expected claim_wrapped_test.go source attribution, got:\n%s", data)
	}
}

func TestSubtestAutoIDUnique(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_subid_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "subid", Title: "SubID", Description: "Subtest auto ID uniqueness."}

func TestRoles(t *testing.T) {
	t.Run("Admin", func(t *testing.T) {
		mod.Test(t, claims.Spec{Title: "Admin access"}, func(c *claims.C) {
			c.Record("role", "admin")
		})
	})
	t.Run("Editor", func(t *testing.T) {
		mod.Test(t, claims.Spec{Title: "Editor access"}, func(c *claims.C) {
			c.Record("role", "editor")
		})
	})
}
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed on subtest auto IDs: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "subid.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "SUBID-ROLES-ADMIN") || !strings.Contains(string(data), "SUBID-ROLES-EDITOR") {
		t.Fatalf("expected distinct subtest claim IDs in subid.json:\n%s", data)
	}
}

func TestLargeAnonymousCaseChunksEndToEnd(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_bigcase_test.go": `package demo_test

import (
	"fmt"
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "bigcase", Title: "BigCase", Description: "Large anonymous case chunking."}

func TestBigAnonymousCase(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "BIGC-1",
		Title: "Anonymous case with large params chunks cleanly",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Params: claims.Params{
				"p1": strings.Repeat("a", 200),
				"p2": strings.Repeat("b", 200),
				"p3": strings.Repeat("c", 200),
			},
		}, func(sub *claims.C) {
			for i := range 30 {
				sub.Note(fmt.Sprintf("item-%02d ", i) + strings.Repeat("word ", 30))
			}
		})
	})
}
`,
	})
	rawOut, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, rawOut)
	}
	if !strings.Contains(rawOut, `"Key":"claims.event.part"`) {
		t.Fatalf("expected claims.event.part in raw go test -json output")
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "./..."); genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "bigcase.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "item-29 ") || !strings.Contains(string(data), "BIGC-1") {
		t.Fatalf("bigcase.json missing round-tripped content:\n%s", data)
	}
}

func TestCaseNamePreservedScrubbedAndOmittedWhenAnonymous(t *testing.T) {
	t.Parallel()

	sec := "synth-casename-late-secret-6612"
	repo := writeTempModule(t, map[string]string{
		"claim_casename_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "casename", Title: "CaseName", Description: "Case name preservation."}

func TestCaseNames(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "CN-1",
		Title: "Named cases keep scrubbed names and anonymous cases omit case_id",
	}, func(c *claims.C) {
		c.Redact(claims.Mask("` + sec + `"))
		c.Case(claims.Case{
			Name:   "named-" + "` + sec + `",
			Params: claims.Params{"kind": "named"},
		}, func(sub *claims.C) {
			sub.Note("checked")
		})
		c.Case(claims.Case{
			Params: claims.Params{"kind": "anon"},
		}, func(sub *claims.C) {
			sub.Note("checked")
		})
	})
}
`,
	})
	rawStream, testCode := runGoTestCmd(t, repo, "-json", "./...")
	if testCode != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", testCode, rawStream)
	}
	if strings.Contains(rawStream, sec) {
		t.Fatalf("go test -json leaked secret %q in subtest name:\n%s", sec, rawStream)
	}
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	rawJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "casename.json"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(rawJSON)
	if strings.Contains(js, sec) {
		t.Fatalf("casename.json leaked secret %q:\n%s", sec, js)
	}
	if !strings.Contains(js, `"case_id": "named-***"`) {
		t.Fatalf("casename.json missing scrubbed case_id:\n%s", js)
	}
	var report struct {
		Claims []struct {
			Cases []map[string]any `json:"cases"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(rawJSON, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Claims) != 1 || len(report.Claims[0].Cases) != 2 {
		t.Fatalf("unexpected cases: %s", js)
	}
	if _, hasID := report.Claims[0].Cases[0]["case_id"]; hasID {
		t.Fatalf("anonymous case emitted case_id property: %#v", report.Claims[0].Cases[0])
	}
	if got := report.Claims[0].Cases[1]["case_id"]; got != "named-***" {
		t.Fatalf("named case case_id = %#v, want %q", got, "named-***")
	}

	rawMD, err := os.ReadFile(filepath.Join(repo, "claims", "casename.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(rawMD)
	if strings.Contains(md, sec) || !strings.Contains(md, "| Case") || !strings.Contains(md, "named-***") {
		t.Fatalf("unexpected casename.md:\n%s", md)
	}
}

func TestVersionContract(t *testing.T) {
	t.Parallel()

	if strings.TrimSpace(claims.Version()) == "" {
		t.Error("Version() returned empty string")
	}
	if strings.HasPrefix(claims.Version(), "v") {
		t.Errorf("Version() = %q, want no leading \"v\" prefix", claims.Version())
	}
}

func TestCheckAllTodoMissingReportsDraftHint(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_alltodo_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Title: "AllTodo", Description: "All todo."}

func TestOnlyTodo(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "AT-1",
		Title:  "Planned claim",
		Status: claims.Todo,
		Reason: "not yet built",
	}, func(c *claims.C) {
		c.Fatal("not implemented")
	})
}
`,
	})

	_, stderr, code := runCLICmd(t, repo, "check", "./...")
	if code == 0 {
		t.Fatal("expected check without -draft on all-todo suite to fail")
	}
	if !strings.Contains(stderr, "-draft") {
		t.Fatalf("expected check on all-todo suite to suggest -draft, got:\n%s", stderr)
	}
}

func TestTruncatedRecordHarvestsCommentSplitKeysAndFailsClosedOnOverflow(t *testing.T) {
	t.Parallel()

	splitSecret := "synth-trunc-comment-secret-8841"
	repo := writeTempModule(t, map[string]string{
		"claim_trunc_test.go": `package demo_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "trunc", Title: "Trunc"}

func TestTruncatedRecordCommentKeyScrub(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "TR-1",
		Title: "Truncated records still scrub comment-split sensitive keys",
	}, func(c *claims.C) {
		for i := range 50 {
			c.Record(fmt.Sprintf("k%02d", i), i)
		}
		c.Record("api<!--x-->_key", "` + splitSecret + `")
		c.Note("echo ` + splitSecret + `")
	})
}

func TestTruncatedRecordHarvestOverflowFailsClosed(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "TR-2",
		Title: "Truncated record exceeding secret-harvesting bounds fails closed",
	}, func(c *claims.C) {
		for i := range 50 {
			c.Record(fmt.Sprintf("k%02d", i), i)
		}
		oversized := strings.Repeat("x", 70*1024)
		c.Record("api_key", oversized)
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 {
		t.Fatalf("expected TestTruncatedRecordHarvestOverflowFailsClosed to fail closed, got code 0:\n%s", out)
	}
	if strings.Contains(out, splitSecret) {
		t.Fatalf("truncated record comment-split secret leaked:\n%s", out)
	}
	if !strings.Contains(out, "exceeded secret-harvesting") {
		t.Fatalf("expected fail-closed harvest overflow error on truncated record, got:\n%s", out)
	}
}

func TestSpecRequiresValidationAndNormalization(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_req_test.go": `package demo_test

import (
	"fmt"
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "req", Title: "Req"}

func TestBadReqID(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:       "REQ-BAD",
		Title:    "Invalid required claim ID",
		Requires: []string{"bad id with spaces"},
	}, func(c *claims.C) {})
}

func TestSelfReq(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:       "REQ-SELF",
		Title:    "Self requirement",
		Requires: []string{"REQ-SELF"},
	}, func(c *claims.C) {})
}

func TestTooManyReqs(t *testing.T) {
	reqs := make([]string, 33)
	for i := range reqs {
		reqs[i] = fmt.Sprintf("DEP-%02d", i)
	}
	mod.Test(t, claims.Spec{
		ID:       "REQ-MANY",
		Title:    "Too many requirements",
		Requires: reqs,
	}, func(c *claims.C) {})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "./...")
	if code == 0 {
		t.Fatalf("expected Spec.Requires invalid inputs to fail, got code 0:\n%s", out)
	}
	for _, want := range []string{
		"invalid required claim ID",
		"cannot require itself",
		"exceeds limit 32",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in go test output:\n%s", want, out)
		}
	}

	// Valid unsorted, duplicate, whitespace-padded Requires normalize to sorted unique IDs.
	normRepo := writeTempModule(t, map[string]string{
		"claim_norm_test.go": `package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "norm", Title: "Norm"}

func TestCoreBase(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "CORE-1", Title: "Core base"}, func(c *claims.C) { c.Note("ok") })
}

func TestAPIBase(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "API-1", Title: "API base"}, func(c *claims.C) { c.Note("ok") })
}

func TestNormalizedRequires(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:       "APP-1",
		Title:    "Normalized requires",
		Requires: []string{"CORE-1", " API-1 ", "CORE-1"},
	}, func(c *claims.C) { c.Note("ok") })
}
`,
	})
	if _, stderr, genCode := runCLICmd(t, normRepo, "generate", "./..."); genCode != 0 {
		t.Fatalf("generate normalized requires failed (code %d): %s", genCode, stderr)
	}
	normJSON, err := os.ReadFile(filepath.Join(normRepo, "claims", "json", "norm.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(normJSON), "\"requires\": [\n        \"API-1\",\n        \"CORE-1\"\n      ]") {
		t.Fatalf("expected normalized sorted unique requires [API-1, CORE-1] in norm.json:\n%s", normJSON)
	}
}
