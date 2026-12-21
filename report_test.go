package claims_test

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

func TestGenerateCheckAndPreviewFromStdin(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestHello"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestHello","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"DEMO-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"Demo module.\",\"module_slug\":\"demo\",\"module_title\":\"Demo\",\"params\":{},\"qualname\":\"TestHello\",\"reason\":null,\"records\":[{\"key\":\"role\",\"value\":\"admin\"}],\"section\":null,\"source\":{\"path\":\"claim_demo_test.go\"},\"status\":\"implemented\",\"steps\":[{\"status\":\"passed\",\"title\":\"Greet\"}],\"summary\":\"Works cleanly.\",\"tags\":[\"demo\"],\"title\":\"Demo works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestHello","Elapsed":0.01}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.02}`,
	}, "\n")

	// Preview writes nothing to disk.
	var previewBuf bytes.Buffer
	pres, err := claims.Preview(t.Context(), claims.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	}, &previewBuf)
	if err != nil {
		t.Fatalf("Preview() error: %v", err)
	}
	if pres.Total != 1 || !strings.Contains(previewBuf.String(), "DEMO-1: Demo works") {
		t.Fatalf("unexpected preview result=%+v out=%q", pres, previewBuf.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "claims")); !os.IsNotExist(err) {
		t.Fatalf("Preview() created claims/ directory: %v", err)
	}

	// Generate writes paired Markdown and JSON.
	gres, err := claims.Generate(t.Context(), claims.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	})
	if err != nil {
		t.Fatalf("Generate() error: %v", err)
	}
	if gres.Implemented != 1 || gres.Modules != 1 {
		t.Errorf("Generate() result = %+v", gres)
	}

	// Check passes when synced.
	if _, err := claims.Check(t.Context(), claims.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	}); err != nil {
		t.Fatalf("Check(synced) error: %v", err)
	}

	// Corrupt README.md -> Check fails with unified diff without modifying disk.
	readmePath := filepath.Join(repo, "claims", "README.md")
	if err := os.WriteFile(readmePath, []byte("# Drifted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cres, err := claims.Check(t.Context(), claims.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	})
	if err == nil {
		t.Fatal("Check(drifted) expected error")
	}
	if !strings.Contains(cres.UnifiedDiff, "-# Drifted") {
		t.Errorf("expected unified diff showing drift, got %q", cres.UnifiedDiff)
	}
}

func TestRealSubprocessBuildAndTestFailureDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("compile error preserves compiler diagnostic across Generate Check Preview", func(t *testing.T) {
		t.Parallel()
		root := writeTempModule(t, map[string]string{
			"broken_test.go": `package broken_test

import "testing"

func TestBrokenBuild(t *testing.T) {
	missingCompileSymbol()
}
`,
		})

		opts := claims.Options{Root: root}
		if _, err := claims.Generate(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
			t.Fatalf("Generate() error = %v, want compiler diagnostic %q", err, "undefined: missingCompileSymbol")
		}
		if _, err := claims.Check(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
			t.Fatalf("Check() error = %v, want compiler diagnostic %q", err, "undefined: missingCompileSymbol")
		}
		var previewOut strings.Builder
		if _, err := claims.Preview(t.Context(), opts, &previewOut); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
			t.Fatalf("Preview() error = %v, want compiler diagnostic %q", err, "undefined: missingCompileSymbol")
		}
	})

	t.Run("real failing test preserves OutputType error diagnostic", func(t *testing.T) {
		t.Parallel()
		root := writeTempModule(t, map[string]string{
			"fail_test.go": `package fail_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

func TestRealFail(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: claims.Module{Slug: "fail", Title: "Fail"},
		ID:     "FAIL-1",
		Title:  "Failing claim",
	}, func(c *claims.C) {
		c.Fatalf("real-failure-sentinel-42")
	})
}
`,
		})

		opts := claims.Options{Root: root}
		if _, err := claims.Generate(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "real-failure-sentinel-42") {
			t.Fatalf("Generate() error = %v, want failure diagnostic %q", err, "real-failure-sentinel-42")
		}
		if _, err := claims.Check(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "real-failure-sentinel-42") {
			t.Fatalf("Check() error = %v, want failure diagnostic %q", err, "real-failure-sentinel-42")
		}
	})
}

func TestEnforcesClaimFilenameConvention(t *testing.T) {
	t.Parallel()

	for _, badFile := range []string{"auth_test.go", "claim_test.go", "claim__test.go"} {
		t.Run("rejects "+badFile, func(t *testing.T) {
			t.Parallel()
			repo := writeTempModule(t, map[string]string{
				badFile: `package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

func TestBadFile(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: claims.Module{Slug: "auth", Title: "Auth"},
		ID:     "AUTH-1",
		Title:  "Claim in wrong filename",
	}, func(c *claims.C) {})
}
`,
			})
			if _, err := claims.Generate(t.Context(), claims.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
				t.Fatalf("Generate(%s) error = %v, want error mentioning claim_<domain>_test.go", badFile, err)
			}
			if _, err := claims.Check(t.Context(), claims.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
				t.Fatalf("Check(%s) error = %v, want error mentioning claim_<domain>_test.go", badFile, err)
			}
		})
	}

	t.Run("accepts claim_<domain>_test.go and derives domain slug", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_auth_test.go": `package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

func TestGoodFile(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: claims.Module{Title: "Auth"},
		ID:     "AUTH-1",
		Title:  "Claim in canonical filename",
	}, func(c *claims.C) {})
}
`,
		})
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo}); err != nil {
			t.Fatalf("Generate(claim_auth_test.go) unexpected error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "auth.md")); err != nil {
			t.Fatalf("expected derived slug report claims/auth.md: %v", err)
		}
		if _, err := claims.Check(t.Context(), claims.Options{Root: repo}); err != nil {
			t.Fatalf("Check(claim_auth_test.go) unexpected error: %v", err)
		}
	})
}

func TestCheckAllTodoMissingReportsDraftHint(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_alltodo_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "alltodo", Title: "AllTodo", Description: "All todo."}

func TestOnlyTodo(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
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

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestOptionsTestJSONStreamsSubprocessAndFailsClosed(t *testing.T) {
	t.Parallel()

	repo := writeFixtureModule(t, "reporting_paired", nil)

	var genBuf bytes.Buffer
	if _, err := claims.Generate(t.Context(), claims.Options{
		Root:     repo,
		Dir:      "claims",
		TestJSON: &genBuf,
	}); err != nil {
		t.Fatalf("Generate(TestJSON) error: %v", err)
	}
	assertValidNDJSONStream(t, genBuf.String())

	var checkBuf bytes.Buffer
	if _, err := claims.Check(t.Context(), claims.Options{
		Root:     repo,
		Dir:      "claims",
		TestJSON: &checkBuf,
	}); err != nil {
		t.Fatalf("Check(TestJSON) error: %v", err)
	}
	assertValidNDJSONStream(t, checkBuf.String())

	// Fail closed when TestJSON writer fails.
	freshRepo := writeFixtureModule(t, "reporting_paired", nil)
	wantErr := errors.New("broken pipe")
	if _, err := claims.Generate(t.Context(), claims.Options{
		Root:     freshRepo,
		Dir:      "claims",
		TestJSON: failingWriter{err: wantErr},
	}); !errors.Is(err, wantErr) {
		t.Fatalf("Generate(failing TestJSON) err = %v, want errors.Is(_, %v)", err, wantErr)
	}
	if _, err := os.Stat(filepath.Join(freshRepo, "claims")); !os.IsNotExist(err) {
		t.Fatalf("expected claims/ not to be created on TestJSON write failure, stat err = %v", err)
	}
}

func assertValidNDJSONStream(t *testing.T, raw string) {
	t.Helper()
	var lines int
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", line, err)
		}
		lines++
	}
	if lines == 0 {
		t.Fatal("expected non-empty NDJSON stream")
	}
	if !strings.Contains(raw, `"Action":"pass"`) || !strings.Contains(raw, `"claims.event"`) {
		t.Fatalf("expected pass and claims.event records in NDJSON stream:\n%s", raw)
	}
}
