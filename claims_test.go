package claims_test

import (
	"bytes"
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

var modDemo = claims.Module{Slug: "demo", Title: "Demo", Description: "Module.Test demo."}

func TestModHelper(t *testing.T) {
	modDemo.Test(t, claims.Spec{
		ID:    "MOD-1",
		Title: "Module.Test sets caller line and inherits metadata",
	}, func(c *claims.C) {
		c.Note("ok")
	})
}

func TestModOverride(t *testing.T) {
	modDemo.Test(t, claims.Spec{
		Module: claims.Module{Slug: "override", Title: "Override", Description: "Explicit override."},
		ID:     "OVR-1",
		Title:  "Explicit Spec.Module fields take precedence",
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
	if !strings.Contains(string(demoJSON), `"path": "claim_modtest_test.go"`) || !strings.Contains(string(demoJSON), `"line": 11`) {
		t.Fatalf("expected claim_modtest_test.go:11 for modDemo.Test, got:\n%s", string(demoJSON))
	}
	overrideJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "override.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(overrideJSON), `"title": "Override"`) {
		t.Fatalf("expected explicit Spec.Module override in override.json, got:\n%s", string(overrideJSON))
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
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "TAG-LONG",
		Title:  "Long tag scrubs runtime secret before 64-byte truncation",
		Tags:   []string{specTag},
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(secret))
	})
}

func TestParentSecretInCase(t *testing.T) {
	parentSec := "` + parentSecret + `"
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "PAR-SEC",
		Title:  "Parent secret propagates into sub-cases",
	}, func(c *claims.C) {
		c.Record("parent_key", claims.Mask(parentSec))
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
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CASE-1",
		Title:  "Subcase safety",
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
	claims.Test(t, claims.Spec{Module: mod, ID: "SUB-1", Title: "Trimpath works"}, func(c *claims.C) {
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
	claims.Test(t, claims.Spec{Module: mod, ID: "SUB-TAB", Title: "Tab module directive works"}, func(c *claims.C) {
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
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "INT-1",
		Title:  "Large integers render without scientific notation",
	}, func(c *claims.C) {
		c.Record("rows", 1_000_000)
		c.Record("i64_hi", int64(9007199254740993))
		c.Record("u64_max", uint64(math.MaxUint64))
		c.Record("ratio", float32(0.1))
	})
}

func TestBigIntCase(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "INT-2",
		Title:  "Large integers in case params and records render without scientific notation",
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
	if got := mv.Raw(); got != "synth-val" {
		t.Errorf("Raw() = %v, want %q", got, "synth-val")
	}
	if got := mv.String(); got != "***" {
		t.Errorf("String() = %q, want %q", got, "***")
	}
	if got := mv.GoString(); got != `MaskedValue("***")` {
		t.Errorf("GoString() = %q, want %q", got, `MaskedValue("***")`)
	}
}
