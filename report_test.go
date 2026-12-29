package claims_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if !errors.Is(err, claims.ErrDrift) {
		t.Fatalf("Check(drifted) err = %v, want ErrDrift", err)
	}
	if strings.Contains(err.Error(), "go-claims generate") {
		t.Errorf("Check(drifted) library error should not embed CLI command: %v", err)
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
			var previewOut bytes.Buffer
			if _, err := claims.Preview(t.Context(), claims.Options{Root: repo}, &previewOut); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
				t.Fatalf("Preview(%s) error = %v, want error mentioning claim_<domain>_test.go", badFile, err)
			}
			if previewOut.Len() != 0 {
				t.Fatalf("Preview(%s) wrote output on filename error: %q", badFile, previewOut.String())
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
		var previewOut bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo}, &previewOut); err != nil {
			t.Fatalf("Preview(claim_auth_test.go) unexpected error: %v", err)
		}
		if !strings.Contains(previewOut.String(), "AUTH-1") {
			t.Fatalf("Preview(claim_auth_test.go) missing AUTH-1:\n%s", previewOut.String())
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

func makeClaimStreamLine(pkg, testName, evJSON string) string {
	quoted, err := json.Marshal(evJSON)
	if err != nil {
		panic(err)
	}
	return `{"Action":"attr","Package":"` + pkg + `","Test":"` + testName + `","Key":"claims.event","Value":` + string(quoted) + `}`
}

func TestResolveOptionsDefaultRootAndGOFLAGS(t *testing.T) {
	t.Run("default root uses working directory", func(t *testing.T) {
		repo := t.TempDir()
		t.Chdir(repo)

		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/cwd"}`,
			`{"Action":"run","Package":"example.com/cwd","Test":"TestCwd"}`,
			makeClaimStreamLine("example.com/cwd", "TestCwd", `{"base_declared_status":"implemented","claim_id":"CWD-1","declared_status":"implemented","id_explicit":true,"module_slug":"cwd","module_title":"Cwd","params":{},"qualname":"TestCwd","reason":null,"records":[],"section":null,"source":{"path":"claim_cwd_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Uses cwd"}`),
			`{"Action":"pass","Package":"example.com/cwd","Test":"TestCwd","Elapsed":0.01}`,
			`{"Action":"pass","Package":"example.com/cwd","Elapsed":0.01}`,
		}, "\n")

		res, err := claims.Generate(t.Context(), claims.Options{Stdin: strings.NewReader(stream)})
		if err != nil {
			t.Fatalf("Generate(default Root) error: %v", err)
		}
		if res.Total != 1 || res.Modules != 1 {
			t.Fatalf("Generate(default Root) result = %+v", res)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "cwd.md")); err != nil {
			t.Fatalf("expected claims/cwd.md in cwd: %v", err)
		}
	})

	t.Run("rejects disallowed GOFLAGS on non-stdin run", func(t *testing.T) {
		repo := t.TempDir()
		t.Setenv("GOFLAGS", "-short")
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "GOFLAGS") {
			t.Fatalf("Generate(GOFLAGS=-short) err = %v, want GOFLAGS error", err)
		}
	})
}

func TestResolveOptionsRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()

	if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Patterns: []string{"-short"}}); err == nil {
		t.Error("expected invalid Patterns error in Generate")
	}
	if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Formats: []claims.Format{"xml"}}); err == nil {
		t.Error("expected invalid Formats error in Generate")
	}
	if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, TestArgs: []string{"-run=TestX"}}); err == nil {
		t.Error("expected invalid TestArgs error in Generate")
	}
	if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Dir: "../escape"}); err == nil {
		t.Error("expected escaping Dir error in Generate")
	}

	var buf bytes.Buffer
	if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Patterns: []string{"-short"}}, &buf); err == nil {
		t.Error("expected invalid Patterns error in Preview")
	}
	if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Dir: "../escape"}, &buf); err == nil {
		t.Error("expected escaping Dir error in Preview")
	}
}

func TestReportStdinEdgeCasesAndFailureFormatting(t *testing.T) {
	t.Parallel()

	t.Run("stdin with TestJSON tees raw stream across Generate Check Preview", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/tee"}`,
			`{"Action":"run","Package":"example.com/tee","Test":"TestTee"}`,
			makeClaimStreamLine("example.com/tee", "TestTee", `{"base_declared_status":"implemented","claim_id":"TEE-1","declared_status":"implemented","id_explicit":true,"module_slug":"tee","module_title":"Tee","params":{},"qualname":"TestTee","reason":null,"records":[],"section":null,"source":{"path":"claim_tee_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Tee stream"}`),
			`{"Action":"pass","Package":"example.com/tee","Test":"TestTee","Elapsed":0.01}`,
			`{"Action":"pass","Package":"example.com/tee","Elapsed":0.01}`,
		}, "\n") + "\n"

		var teeBuf bytes.Buffer
		if _, err := claims.Generate(t.Context(), claims.Options{
			Root:     repo,
			Stdin:    strings.NewReader(stream),
			TestJSON: &teeBuf,
		}); err != nil {
			t.Fatalf("Generate(Stdin+TestJSON) error: %v", err)
		}
		if teeBuf.String() != stream {
			t.Fatalf("Generate TestJSON mismatch: got %d bytes, want %d", teeBuf.Len(), len(stream))
		}

		var prevBuf, prevTee bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{
			Root:     repo,
			Stdin:    strings.NewReader(stream),
			TestJSON: &prevTee,
		}, &prevBuf); err != nil {
			t.Fatalf("Preview(Stdin+TestJSON) error: %v", err)
		}
		if prevTee.String() != stream {
			t.Fatalf("Preview TestJSON mismatch: got %d bytes, want %d", prevTee.Len(), len(stream))
		}
	})

	t.Run("formatFailureError truncates >5 failed tests handles pkg-only and bare failure", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()

		manyLines := make([]string, 0, 16)
		manyLines = append(manyLines, `{"Action":"start","Package":"example.com/many"}`)
		for _, name := range []string{"Test1", "Test2", "Test3", "Test4", "Test5", "Test6", "Test7"} {
			manyLines = append(manyLines,
				`{"Action":"run","Package":"example.com/many","Test":"`+name+`"}`,
				`{"Action":"fail","Package":"example.com/many","Test":"`+name+`"}`,
			)
		}
		manyLines = append(manyLines, `{"Action":"fail","Package":"example.com/many"}`)
		if _, err := claims.Generate(t.Context(), claims.Options{
			Root:  repo,
			Stdin: strings.NewReader(strings.Join(manyLines, "\n")),
		}); err == nil || !strings.Contains(err.Error(), "(+2 more)") {
			t.Fatalf("Generate(>5 failed tests) err = %v, want (+2 more)", err)
		}

		pkgOnlyFail := `{"Action":"start","Package":"example.com/pkgfail"}` + "\n" + `{"Action":"fail","Package":"example.com/pkgfail"}`
		if _, err := claims.Check(t.Context(), claims.Options{
			Root:  repo,
			Stdin: strings.NewReader(pkgOnlyFail),
		}); err == nil || !strings.Contains(err.Error(), "example.com/pkgfail") {
			t.Fatalf("Check(pkg-only fail) err = %v, want package name", err)
		}

		bareFail := `{"Action":"fail"}` + "\n"
		if _, err := claims.Check(t.Context(), claims.Options{
			Root:  repo,
			Stdin: strings.NewReader(bareFail),
		}); err == nil || !strings.Contains(err.Error(), "test suite failed") {
			t.Fatalf("Check(bare fail) err = %v, want bare failure message", err)
		}
	})

	t.Run("stream errors partial runs invalid model and missing source fail closed", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()

		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader("{bad json\n")}); err == nil {
			t.Error("expected Generate error on invalid JSON stream")
		}
		var prevBuf bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader("{bad json\n")}, &prevBuf); err == nil {
			t.Error("expected Preview error on invalid JSON stream")
		}

		incompleteStream := `{"Action":"start","Package":"example.com/crash"}` + "\n"
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(incompleteStream)}); err == nil || !strings.Contains(err.Error(), "partial run") {
			t.Fatalf("Generate(incomplete) err = %v, want partial run error", err)
		}

		invalidEventStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/bad"}`,
			`{"Action":"run","Package":"example.com/bad","Test":"TestBad"}`,
			makeClaimStreamLine("example.com/bad", "TestBad", `{"base_declared_status":"implemented","claim_id":"BAD-1","declared_status":"implemented","id_explicit":true,"module_slug":"readme","module_title":"Bad","params":{},"qualname":"TestBad","reason":null,"records":[],"section":null,"source":{"path":"claim_bad_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Reserved slug"}`),
			`{"Action":"pass","Package":"example.com/bad","Test":"TestBad"}`,
			`{"Action":"pass","Package":"example.com/bad"}`,
		}, "\n")
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(invalidEventStream)}); err == nil {
			t.Error("expected Generate error on reserved module slug event")
		}
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(invalidEventStream)}, &prevBuf); err == nil {
			t.Error("expected Preview error on reserved module slug event")
		}

		nullSourceStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/nosrc"}`,
			`{"Action":"run","Package":"example.com/nosrc","Test":"TestNoSrc"}`,
			makeClaimStreamLine("example.com/nosrc", "TestNoSrc", `{"base_declared_status":"implemented","claim_id":"NS-1","declared_status":"implemented","id_explicit":true,"module_slug":"nosrc","module_title":"NoSrc","params":{},"qualname":"TestNoSrc","reason":null,"records":[],"section":null,"source":null,"status":"implemented","steps":[],"summary":"","tags":[],"title":"Missing source"}`),
			`{"Action":"pass","Package":"example.com/nosrc","Test":"TestNoSrc"}`,
			`{"Action":"pass","Package":"example.com/nosrc"}`,
		}, "\n")
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(nullSourceStream)}, &prevBuf); err == nil || !strings.Contains(err.Error(), "<unknown>") {
			t.Fatalf("Preview(null source) err = %v, want <unknown> filename error", err)
		}
	})

	t.Run("zero claims draft mode multi-module preview and storage errors", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()

		emptyStream := `{"Action":"start","Package":"example.com/empty"}` + "\n" + `{"Action":"pass","Package":"example.com/empty"}`
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}); !errors.Is(err, claims.ErrDraftRequired) || !strings.Contains(err.Error(), "zero claims executed") || strings.Contains(err.Error(), "-draft") {
			t.Fatalf("Generate(empty, non-draft) err = %v, want CLI-agnostic ErrDraftRequired", err)
		}
		if _, err := claims.Check(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}); !errors.Is(err, claims.ErrDraftRequired) || strings.Contains(err.Error(), "-draft") {
			t.Fatalf("Check(empty, non-draft) err = %v, want CLI-agnostic ErrDraftRequired", err)
		}
		var emptyPrev bytes.Buffer
		pres, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}, &emptyPrev)
		if err != nil || pres.Total != 0 || emptyPrev.Len() != 0 {
			t.Fatalf("Preview(empty) = (%+v, %v, %q), want empty nil", pres, err, emptyPrev.String())
		}
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Draft: true, Stdin: strings.NewReader(emptyStream)}); err != nil {
			t.Fatalf("Generate(empty, draft) unexpected error: %v", err)
		}

		// Multi-module preview includes README.md index and handles writer failure.
		multiStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/multi"}`,
			`{"Action":"run","Package":"example.com/multi","Test":"TestA"}`,
			makeClaimStreamLine("example.com/multi", "TestA", `{"base_declared_status":"implemented","claim_id":"A-1","declared_status":"implemented","id_explicit":true,"module_slug":"alpha","module_title":"Alpha","params":{},"qualname":"TestA","reason":null,"records":[],"section":null,"source":{"path":"claim_alpha_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Alpha works"}`),
			`{"Action":"pass","Package":"example.com/multi","Test":"TestA"}`,
			`{"Action":"run","Package":"example.com/multi","Test":"TestB"}`,
			makeClaimStreamLine("example.com/multi", "TestB", `{"base_declared_status":"implemented","claim_id":"B-1","declared_status":"implemented","id_explicit":true,"module_slug":"beta","module_title":"Beta","params":{},"qualname":"TestB","reason":null,"records":[],"section":null,"source":{"path":"claim_beta_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Beta works"}`),
			`{"Action":"pass","Package":"example.com/multi","Test":"TestB"}`,
			`{"Action":"pass","Package":"example.com/multi"}`,
		}, "\n")

		var multiPrev bytes.Buffer
		mres, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(multiStream)}, &multiPrev)
		if err != nil {
			t.Fatalf("Preview(multi) error: %v", err)
		}
		if mres.Modules != 2 || mres.Total != 2 {
			t.Fatalf("Preview(multi) res = %+v", mres)
		}
		for _, want := range []string{"--- preview: README.md ---", "--- preview: alpha.md ---", "--- preview: beta.md ---"} {
			if !strings.Contains(multiPrev.String(), want) {
				t.Fatalf("Preview(multi) missing %q:\n%s", want, multiPrev.String())
			}
		}

		wantWriteErr := errors.New("preview sink closed")
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(multiStream)}, failingWriter{err: wantWriteErr}); !errors.Is(err, wantWriteErr) {
			t.Fatalf("Preview(failing writer) err = %v, want %v", err, wantWriteErr)
		}

		// Storage failure paths for Generate (unowned file) and Check (tampered index).
		unownedRepo := t.TempDir()
		if err := os.MkdirAll(filepath.Join(unownedRepo, "claims"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(unownedRepo, "claims", "alpha.md"), []byte("manual\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := claims.Generate(t.Context(), claims.Options{Root: unownedRepo, Stdin: strings.NewReader(multiStream)}); err == nil {
			t.Fatal("expected Generate to fail on unowned file")
		}
		if err := os.MkdirAll(filepath.Join(unownedRepo, "claims", "json"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(unownedRepo, "claims", "json", "index.json"), []byte("{not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := claims.Check(t.Context(), claims.Options{Root: unownedRepo, Stdin: strings.NewReader(multiStream)}); err == nil {
			t.Fatal("expected Check to fail on corrupted index.json")
		}
	})
}

func TestPreviewFailsOnPreEventFailure(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/prefail"}`,
		`{"Action":"run","Package":"example.com/prefail","Test":"TestBrokenSpec"}`,
		`{"Action":"output","Package":"example.com/prefail","Test":"TestBrokenSpec","OutputType":"error","Output":"    claim_bad_test.go:10: invalid claim ID\n"}`,
		`{"Action":"fail","Package":"example.com/prefail","Test":"TestBrokenSpec"}`,
		`{"Action":"fail","Package":"example.com/prefail"}`,
	}, "\n")
	var buf bytes.Buffer
	if _, err := claims.Preview(t.Context(), claims.Options{Root: t.TempDir(), Stdin: strings.NewReader(stream)}, &buf); err == nil || !strings.Contains(err.Error(), "invalid claim ID") {
		t.Fatalf("Preview(pre-event fail) err = %v, want invalid claim ID error", err)
	}
}

func TestPreviewFormatsAndAllTodoErrDraftRequired(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	todoStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/todo"}`,
		`{"Action":"run","Package":"example.com/todo","Test":"TestOnlyTodo"}`,
		makeClaimStreamLine("example.com/todo", "TestOnlyTodo", `{"base_declared_status":"todo","claim_id":"TD-1","declared_status":"todo","id_explicit":true,"module_slug":"todo","module_title":"Todo","params":{},"qualname":"TestOnlyTodo","reason":"pending","records":[],"section":null,"source":{"path":"claim_todo_test.go"},"status":"todo","steps":[],"summary":"","tags":[],"title":"Todo only"}`),
		`{"Action":"pass","Package":"example.com/todo","Test":"TestOnlyTodo"}`,
		`{"Action":"pass","Package":"example.com/todo"}`,
	}, "\n")

	if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(todoStream)}); !errors.Is(err, claims.ErrDraftRequired) || strings.Contains(err.Error(), "-draft") {
		t.Fatalf("Generate(all-todo) err = %v, want CLI-agnostic ErrDraftRequired", err)
	}

	for _, bad := range [][]claims.Format{
		{claims.FormatJSON},
		{claims.FormatJSON, claims.FormatMarkdown},
	} {
		var buf bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Formats: bad, Stdin: strings.NewReader(todoStream)}, &buf); !errors.Is(err, claims.ErrInvalidOptions) {
			t.Fatalf("Preview(formats=%v) err = %v, want ErrInvalidOptions", bad, err)
		}
	}

	for _, ok := range [][]claims.Format{
		nil,
		{claims.FormatMarkdown},
	} {
		var buf bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Formats: ok, Stdin: strings.NewReader(todoStream)}, &buf); err != nil {
			t.Fatalf("Preview(formats=%v) unexpected error: %v", ok, err)
		}
	}
}

func TestNarrowingFlagSentinelIsCLIAgnostic(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	opts := claims.Options{Root: repo, TestArgs: []string{"-run", "TestFoo"}}
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{name: "Generate", fn: func() error { _, err := claims.Generate(t.Context(), opts); return err }},
		{name: "Check", fn: func() error { _, err := claims.Check(t.Context(), opts); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.fn()
			if !errors.Is(err, claims.ErrInvalidOptions) || !errors.Is(err, claims.ErrNarrowingFlag) {
				t.Fatalf("%s(-run) err = %v, want ErrInvalidOptions and ErrNarrowingFlag", tc.name, err)
			}
			if strings.Contains(err.Error(), "preview") {
				t.Fatalf("%s(-run) library error should not embed CLI command hint: %v", tc.name, err)
			}
		})
	}
}

func TestStdinContextCancellationIncompatibleOptionsAndSubdirRoot(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		makeClaimStreamLine("example.com/demo", "TestOne", `{"base_declared_status":"implemented","claim_id":"DEMO-1","declared_status":"implemented","id_explicit":true,"module_slug":"demo","module_title":"Demo","params":{},"qualname":"TestOne","reason":null,"records":[],"section":null,"source":{"path":"claim_demo_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Works"}`),
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"pass","Package":"example.com/demo"}`,
	}, "\n")

	t.Run("expired context with Stdin fails closed without writing claims", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()

		if _, err := claims.Generate(ctx, claims.Options{Root: repo, Stdin: strings.NewReader(stream)}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Generate(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims")); !os.IsNotExist(err) {
			t.Fatalf("Generate(expired ctx, Stdin) created claims/: %v", err)
		}
		if _, err := claims.Check(ctx, claims.Options{Root: repo, Stdin: strings.NewReader(stream)}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Check(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
		var buf bytes.Buffer
		if _, err := claims.Preview(ctx, claims.Options{Root: repo, Stdin: strings.NewReader(stream)}, &buf); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Preview(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("Stdin rejects Patterns and TestArgs, Preview rejects nil writer", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		if _, err := claims.Generate(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(stream), Patterns: []string{"./..."}}); !errors.Is(err, claims.ErrInvalidOptions) {
			t.Fatalf("Generate(Stdin + Patterns) err = %v, want ErrInvalidOptions", err)
		}
		if _, err := claims.Check(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(stream), TestArgs: []string{"-race"}}); !errors.Is(err, claims.ErrInvalidOptions) {
			t.Fatalf("Check(Stdin + TestArgs) err = %v, want ErrInvalidOptions", err)
		}
		if _, err := claims.Preview(t.Context(), claims.Options{Root: repo, Stdin: strings.NewReader(stream)}, nil); !errors.Is(err, claims.ErrInvalidOptions) {
			t.Fatalf("Preview(nil writer) err = %v, want ErrInvalidOptions", err)
		}
	})

	t.Run("rejects Root inside a Go module subdirectory", func(t *testing.T) {
		t.Parallel()
		modRoot := t.TempDir()
		if err := os.WriteFile(filepath.Join(modRoot, "go.mod"), []byte("module example.com/sub\n\ngo 1.27\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		subDir := filepath.Join(modRoot, "pkg", "sub")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := claims.Generate(t.Context(), claims.Options{Root: subDir, Stdin: strings.NewReader(stream)}); !errors.Is(err, claims.ErrInvalidOptions) || !strings.Contains(err.Error(), "inside Go module") {
			t.Fatalf("Generate(subdir Root) err = %v, want ErrInvalidOptions inside Go module", err)
		}
		var buf bytes.Buffer
		if _, err := claims.Preview(t.Context(), claims.Options{Root: subDir, Stdin: strings.NewReader(stream)}, &buf); !errors.Is(err, claims.ErrInvalidOptions) || !strings.Contains(err.Error(), "inside Go module") {
			t.Fatalf("Preview(subdir Root) err = %v, want ErrInvalidOptions inside Go module", err)
		}
	})
}
