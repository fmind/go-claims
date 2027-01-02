package report_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fmind/go-claims/report"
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
	pres, err := report.Preview(t.Context(), report.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	}, report.PreviewMarkdown, &previewBuf)
	if err != nil {
		t.Fatalf("Preview() error: %v", err)
	}
	if pres.Total != 1 || !strings.Contains(previewBuf.String(), "DEMO-1: Demo works") {
		t.Fatalf("unexpected preview result=%+v out=%q", pres, previewBuf.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "claims")); !os.IsNotExist(err) {
		t.Fatalf("Preview() created claims/ directory: %v", err)
	}

	// JSON preview renders JSON without touching disk.
	var previewJSONBuf bytes.Buffer
	jres, err := report.Preview(t.Context(), report.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	}, report.PreviewJSON, &previewJSONBuf)
	if err != nil {
		t.Fatalf("Preview(JSON) error: %v", err)
	}
	if jres.Total != 1 || !strings.Contains(previewJSONBuf.String(), "--- preview: json/demo.json ---") || !strings.Contains(previewJSONBuf.String(), `"schema_version": 5`) {
		t.Fatalf("unexpected JSON preview result=%+v out=%q", jres, previewJSONBuf.String())
	}

	// Markdown preview renders Markdown even when NoMarkdown is true on Options.
	var mdNoMD bytes.Buffer
	if _, err := report.Preview(t.Context(), report.Options{
		Root:       repo,
		Dir:        "claims",
		NoMarkdown: true,
		Stdin:      strings.NewReader(stream),
	}, report.PreviewMarkdown, &mdNoMD); err != nil {
		t.Fatalf("Preview(Markdown, NoMarkdown=true) error: %v", err)
	}
	if !strings.Contains(mdNoMD.String(), "DEMO-1: Demo works") {
		t.Fatalf("Preview(Markdown, NoMarkdown=true) missing rendered claim:\n%s", mdNoMD.String())
	}

	// Partial-run errors unwrap underlying cause via errors.Unwrap.
	if _, err := report.Check(t.Context(), report.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(""),
	}); err == nil || errors.Unwrap(err) == nil {
		t.Fatalf("Check(empty stdin) expected wrapped partial-run error, got %v", err)
	}

	// Generate writes paired Markdown and JSON.
	gres, err := report.Generate(t.Context(), report.Options{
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
	if _, err := report.Check(t.Context(), report.Options{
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
	cres, err := report.Check(t.Context(), report.Options{
		Root:  repo,
		Dir:   "claims",
		Stdin: strings.NewReader(stream),
	})
	if err == nil {
		t.Fatal("Check(drifted) expected error")
	}
	if !errors.Is(err, report.ErrDrift) {
		t.Fatalf("Check(drifted) err = %v, want ErrDrift", err)
	}
	if strings.Contains(err.Error(), "go-claims generate") {
		t.Errorf("Check(drifted) library error should not embed CLI command: %v", err)
	}
	if !strings.Contains(cres.UnifiedDiff, "-# Drifted") {
		t.Errorf("expected unified diff showing drift, got %q", cres.UnifiedDiff)
	}

	// Generate with NoMarkdown prunes Markdown and keeps JSON with markdown: false.
	if _, err := report.Generate(t.Context(), report.Options{
		Root:       repo,
		Dir:        "claims",
		NoMarkdown: true,
		Stdin:      strings.NewReader(stream),
	}); err != nil {
		t.Fatalf("Generate(NoMarkdown) error: %v", err)
	}
	if _, err := os.Stat(readmePath); !os.IsNotExist(err) {
		t.Fatalf("expected README.md to be pruned under NoMarkdown, stat err = %v", err)
	}
	idxRaw, err := os.ReadFile(filepath.Join(repo, "claims", "json", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(idxRaw), `"markdown": false`) || !strings.Contains(string(idxRaw), `"schema_version": 5`) {
		t.Fatalf("unexpected NoMarkdown index.json:\n%s", idxRaw)
	}
	if _, err := report.Check(t.Context(), report.Options{
		Root:       repo,
		Dir:        "claims",
		NoMarkdown: true,
		Stdin:      strings.NewReader(stream),
	}); err != nil {
		t.Fatalf("Check(NoMarkdown) error: %v", err)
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

		opts := report.Options{Root: root}
		if _, err := report.Generate(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
			t.Fatalf("Generate() error = %v, want compiler diagnostic %q", err, "undefined: missingCompileSymbol")
		}
		if _, err := report.Check(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
			t.Fatalf("Check() error = %v, want compiler diagnostic %q", err, "undefined: missingCompileSymbol")
		}
		var previewOut strings.Builder
		if _, err := report.Preview(t.Context(), opts, report.PreviewMarkdown, &previewOut); err == nil || !strings.Contains(err.Error(), "undefined: missingCompileSymbol") {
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

var modFail = claims.Module{Slug: "fail", Title: "Fail"}

func TestRealFail(t *testing.T) {
	modFail.Test(t, claims.Spec{
		ID:    "FAIL-1",
		Title: "Failing claim",
	}, func(c *claims.C) {
		c.Fatalf("real-failure-sentinel-42")
	})
}
`,
		})

		opts := report.Options{Root: root}
		if _, err := report.Generate(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "real-failure-sentinel-42") {
			t.Fatalf("Generate() error = %v, want failure diagnostic %q", err, "real-failure-sentinel-42")
		}
		if _, err := report.Check(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "real-failure-sentinel-42") {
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

var modAuth = claims.Module{Slug: "auth", Title: "Auth"}

func TestBadFile(t *testing.T) {
	modAuth.Test(t, claims.Spec{
		ID:    "AUTH-1",
		Title: "Claim in wrong filename",
	}, func(c *claims.C) {})
}
`,
			})
			if _, err := report.Generate(t.Context(), report.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
				t.Fatalf("Generate(%s) error = %v, want error mentioning claim_<domain>_test.go", badFile, err)
			}
			if _, err := report.Check(t.Context(), report.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
				t.Fatalf("Check(%s) error = %v, want error mentioning claim_<domain>_test.go", badFile, err)
			}
			var previewOut bytes.Buffer
			if _, err := report.Preview(t.Context(), report.Options{Root: repo}, report.PreviewMarkdown, &previewOut); err == nil || !strings.Contains(err.Error(), "claim_<domain>_test.go") {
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

var modAuth = claims.Module{Title: "Auth"}

func TestGoodFile(t *testing.T) {
	modAuth.Test(t, claims.Spec{
		ID:    "AUTH-1",
		Title: "Claim in canonical filename",
	}, func(c *claims.C) {})
}
`,
		})
		if _, err := report.Generate(t.Context(), report.Options{Root: repo}); err != nil {
			t.Fatalf("Generate(claim_auth_test.go) unexpected error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "auth.md")); err != nil {
			t.Fatalf("expected derived slug report claims/auth.md: %v", err)
		}
		if _, err := report.Check(t.Context(), report.Options{Root: repo}); err != nil {
			t.Fatalf("Check(claim_auth_test.go) unexpected error: %v", err)
		}
		var previewOut bytes.Buffer
		if _, err := report.Preview(t.Context(), report.Options{Root: repo}, report.PreviewMarkdown, &previewOut); err != nil {
			t.Fatalf("Preview(claim_auth_test.go) unexpected error: %v", err)
		}
		if !strings.Contains(previewOut.String(), "AUTH-1") {
			t.Fatalf("Preview(claim_auth_test.go) missing AUTH-1:\n%s", previewOut.String())
		}
	})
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
	if _, err := report.Generate(t.Context(), report.Options{
		Root:     repo,
		Dir:      "claims",
		TestJSON: &genBuf,
	}); err != nil {
		t.Fatalf("Generate(TestJSON) error: %v", err)
	}
	assertValidNDJSONStream(t, genBuf.String())

	var checkBuf bytes.Buffer
	if _, err := report.Check(t.Context(), report.Options{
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
	if _, err := report.Generate(t.Context(), report.Options{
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

		res, err := report.Generate(t.Context(), report.Options{Stdin: strings.NewReader(stream)})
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
		if _, err := report.Generate(t.Context(), report.Options{Root: repo}); err == nil || !strings.Contains(err.Error(), "GOFLAGS") {
			t.Fatalf("Generate(GOFLAGS=-short) err = %v, want GOFLAGS error", err)
		}
	})
}

func TestResolveOptionsRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()

	if _, err := report.Generate(t.Context(), report.Options{Root: repo, Patterns: []string{"-short"}}); err == nil {
		t.Error("expected invalid Patterns error in Generate")
	}
	if _, err := report.Generate(t.Context(), report.Options{Root: repo, TestArgs: []string{"-run=TestX"}}); err == nil {
		t.Error("expected invalid TestArgs error in Generate")
	}
	if _, err := report.Generate(t.Context(), report.Options{Root: repo, Dir: "../escape"}); err == nil {
		t.Error("expected escaping Dir error in Generate")
	}

	var buf bytes.Buffer
	if _, err := report.Preview(t.Context(), report.Options{Root: repo, Patterns: []string{"-short"}}, report.PreviewMarkdown, &buf); err == nil {
		t.Error("expected invalid Patterns error in Preview")
	}
	if _, err := report.Preview(t.Context(), report.Options{Root: repo, Dir: "../escape"}, report.PreviewMarkdown, &buf); err == nil {
		t.Error("expected escaping Dir error in Preview")
	}
	if _, err := report.Preview(t.Context(), report.Options{Root: repo}, "xml", &buf); !errors.Is(err, report.ErrInvalidOptions) {
		t.Errorf("expected ErrInvalidOptions for invalid PreviewFormat in Preview, got %v", err)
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
		if _, err := report.Generate(t.Context(), report.Options{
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
		if _, err := report.Preview(t.Context(), report.Options{
			Root:     repo,
			Stdin:    strings.NewReader(stream),
			TestJSON: &prevTee,
		}, report.PreviewMarkdown, &prevBuf); err != nil {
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
		if _, err := report.Generate(t.Context(), report.Options{
			Root:  repo,
			Stdin: strings.NewReader(strings.Join(manyLines, "\n")),
		}); err == nil || !strings.Contains(err.Error(), "(+2 more)") {
			t.Fatalf("Generate(>5 failed tests) err = %v, want (+2 more)", err)
		}

		pkgOnlyFail := `{"Action":"start","Package":"example.com/pkgfail"}` + "\n" + `{"Action":"fail","Package":"example.com/pkgfail"}`
		if _, err := report.Check(t.Context(), report.Options{
			Root:  repo,
			Stdin: strings.NewReader(pkgOnlyFail),
		}); err == nil || !strings.Contains(err.Error(), "example.com/pkgfail") {
			t.Fatalf("Check(pkg-only fail) err = %v, want package name", err)
		}

		bareFail := `{"Action":"fail"}` + "\n"
		if _, err := report.Check(t.Context(), report.Options{
			Root:  repo,
			Stdin: strings.NewReader(bareFail),
		}); err == nil || !strings.Contains(err.Error(), "test suite failed") {
			t.Fatalf("Check(bare fail) err = %v, want bare failure message", err)
		}
	})

	t.Run("stream errors partial runs invalid model and missing source fail closed", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()

		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader("{bad json\n")}); err == nil {
			t.Error("expected Generate error on invalid JSON stream")
		}
		var prevBuf bytes.Buffer
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader("{bad json\n")}, report.PreviewMarkdown, &prevBuf); err == nil {
			t.Error("expected Preview error on invalid JSON stream")
		}

		incompleteStream := `{"Action":"start","Package":"example.com/crash"}` + "\n"
		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(incompleteStream)}); err == nil || !strings.Contains(err.Error(), "partial run") {
			t.Fatalf("Generate(incomplete) err = %v, want partial run error", err)
		}

		invalidEventStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/bad"}`,
			`{"Action":"run","Package":"example.com/bad","Test":"TestBad"}`,
			makeClaimStreamLine("example.com/bad", "TestBad", `{"base_declared_status":"implemented","claim_id":"BAD-1","declared_status":"implemented","id_explicit":true,"module_slug":"readme","module_title":"Bad","params":{},"qualname":"TestBad","reason":null,"records":[],"section":null,"source":{"path":"claim_bad_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Reserved slug"}`),
			`{"Action":"pass","Package":"example.com/bad","Test":"TestBad"}`,
			`{"Action":"pass","Package":"example.com/bad"}`,
		}, "\n")
		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(invalidEventStream)}); err == nil {
			t.Error("expected Generate error on reserved module slug event")
		}
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(invalidEventStream)}, report.PreviewMarkdown, &prevBuf); err == nil {
			t.Error("expected Preview error on reserved module slug event")
		}

		nullSourceStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/nosrc"}`,
			`{"Action":"run","Package":"example.com/nosrc","Test":"TestNoSrc"}`,
			makeClaimStreamLine("example.com/nosrc", "TestNoSrc", `{"base_declared_status":"implemented","claim_id":"NS-1","declared_status":"implemented","id_explicit":true,"module_slug":"nosrc","module_title":"NoSrc","params":{},"qualname":"TestNoSrc","reason":null,"records":[],"section":null,"source":null,"status":"implemented","steps":[],"summary":"","tags":[],"title":"Missing source"}`),
			`{"Action":"pass","Package":"example.com/nosrc","Test":"TestNoSrc"}`,
			`{"Action":"pass","Package":"example.com/nosrc"}`,
		}, "\n")
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(nullSourceStream)}, report.PreviewMarkdown, &prevBuf); err == nil || !strings.Contains(err.Error(), "<unknown>") {
			t.Fatalf("Preview(null source) err = %v, want <unknown> filename error", err)
		}
	})

	t.Run("zero claims draft mode multi-module preview markdown and json and storage errors", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()

		emptyStream := `{"Action":"start","Package":"example.com/empty"}` + "\n" + `{"Action":"pass","Package":"example.com/empty"}`
		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}); !errors.Is(err, report.ErrDraftRequired) || !strings.Contains(err.Error(), "zero claims executed") || strings.Contains(err.Error(), "-draft") {
			t.Fatalf("Generate(empty, non-draft) err = %v, want CLI-agnostic ErrDraftRequired", err)
		}
		if _, err := report.Check(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}); !errors.Is(err, report.ErrDraftRequired) || strings.Contains(err.Error(), "-draft") {
			t.Fatalf("Check(empty, non-draft) err = %v, want CLI-agnostic ErrDraftRequired", err)
		}
		var emptyPrev bytes.Buffer
		pres, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(emptyStream)}, report.PreviewMarkdown, &emptyPrev)
		if err != nil || pres.Total != 0 || emptyPrev.Len() != 0 {
			t.Fatalf("Preview(empty) = (%+v, %v, %q), want empty nil", pres, err, emptyPrev.String())
		}
		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Draft: true, Stdin: strings.NewReader(emptyStream)}); err != nil {
			t.Fatalf("Generate(empty, draft) unexpected error: %v", err)
		}

		// Multi-module preview includes README.md (or json/index.json), wires open-item anchors, and handles writer failure.
		multiStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/multi"}`,
			`{"Action":"run","Package":"example.com/multi","Test":"TestA"}`,
			makeClaimStreamLine("example.com/multi", "TestA", `{"base_declared_status":"implemented","claim_id":"A-1","declared_status":"implemented","id_explicit":true,"module_slug":"alpha","module_title":"Alpha","params":{},"qualname":"TestA","reason":null,"records":[],"section":null,"source":{"path":"claim_alpha_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Alpha works"}`),
			`{"Action":"pass","Package":"example.com/multi","Test":"TestA"}`,
			`{"Action":"run","Package":"example.com/multi","Test":"TestB"}`,
			makeClaimStreamLine("example.com/multi", "TestB", `{"base_declared_status":"todo","claim_id":"B-1","declared_status":"todo","id_explicit":true,"module_slug":"beta","module_title":"Beta","params":{},"qualname":"TestB","reason":"pending work","records":[],"section":null,"source":{"path":"claim_beta_test.go"},"status":"todo","steps":[],"summary":"","tags":[],"title":"Beta pending"}`),
			`{"Action":"pass","Package":"example.com/multi","Test":"TestB"}`,
			`{"Action":"pass","Package":"example.com/multi"}`,
		}, "\n")

		var multiPrev bytes.Buffer
		mres, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(multiStream)}, report.PreviewMarkdown, &multiPrev)
		if err != nil {
			t.Fatalf("Preview(multi) error: %v", err)
		}
		if mres.Modules != 2 || mres.Total != 2 {
			t.Fatalf("Preview(multi) res = %+v", mres)
		}
		for _, want := range []string{
			"--- preview: README.md ---",
			"--- preview: alpha.md ---",
			"--- preview: beta.md ---",
			"[B-1: Beta pending](beta.md#b-1-beta-pending)",
		} {
			if !strings.Contains(multiPrev.String(), want) {
				t.Fatalf("Preview(multi) missing %q:\n%s", want, multiPrev.String())
			}
		}

		// Default JSON preview mirrors Generate (markdown: true + modules[].markdown).
		var multiJSONPrev bytes.Buffer
		mjres, err := report.Preview(t.Context(), report.Options{
			Root:  repo,
			Stdin: strings.NewReader(multiStream),
		}, report.PreviewJSON, &multiJSONPrev)
		if err != nil {
			t.Fatalf("Preview(multi, JSON) error: %v", err)
		}
		if mjres.Modules != 2 || mjres.Total != 2 {
			t.Fatalf("Preview(multi, JSON) res = %+v", mjres)
		}
		for _, want := range []string{"--- preview: json/index.json ---", "--- preview: json/alpha.json ---", "--- preview: json/beta.json ---", `"markdown": true`, `"markdown": "alpha.md"`} {
			if !strings.Contains(multiJSONPrev.String(), want) {
				t.Fatalf("Preview(multi, JSON) missing %q:\n%s", want, multiJSONPrev.String())
			}
		}

		// JSON preview with NoMarkdown mirrors Generate(NoMarkdown: true).
		var multiNoMDPrev bytes.Buffer
		if _, err := report.Preview(t.Context(), report.Options{
			Root:       repo,
			NoMarkdown: true,
			Stdin:      strings.NewReader(multiStream),
		}, report.PreviewJSON, &multiNoMDPrev); err != nil {
			t.Fatalf("Preview(multi, JSON, NoMarkdown) error: %v", err)
		}
		if !strings.Contains(multiNoMDPrev.String(), `"markdown": false`) || strings.Contains(multiNoMDPrev.String(), `"markdown": "alpha.md"`) {
			t.Fatalf("Preview(multi, JSON, NoMarkdown) unexpected output:\n%s", multiNoMDPrev.String())
		}

		wantWriteErr := errors.New("preview sink closed")
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(multiStream)}, report.PreviewMarkdown, failingWriter{err: wantWriteErr}); !errors.Is(err, wantWriteErr) {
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
		if _, err := report.Generate(t.Context(), report.Options{Root: unownedRepo, Stdin: strings.NewReader(multiStream)}); err == nil {
			t.Fatal("expected Generate to fail on unowned file")
		}
		if err := os.MkdirAll(filepath.Join(unownedRepo, "claims", "json"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(unownedRepo, "claims", "json", "index.json"), []byte("{not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := report.Check(t.Context(), report.Options{Root: unownedRepo, Stdin: strings.NewReader(multiStream)}); err == nil {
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
	if _, err := report.Preview(t.Context(), report.Options{Root: t.TempDir(), Stdin: strings.NewReader(stream)}, report.PreviewMarkdown, &buf); err == nil || !strings.Contains(err.Error(), "invalid claim ID") {
		t.Fatalf("Preview(pre-event fail) err = %v, want invalid claim ID error", err)
	}
}

func TestPreviewFormatAndAllTodoErrDraftRequired(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	todoStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/todo"}`,
		`{"Action":"run","Package":"example.com/todo","Test":"TestOnlyTodo"}`,
		makeClaimStreamLine("example.com/todo", "TestOnlyTodo", `{"base_declared_status":"todo","claim_id":"TD-1","declared_status":"todo","id_explicit":true,"module_slug":"todo","module_title":"Todo","params":{},"qualname":"TestOnlyTodo","reason":"pending","records":[],"section":null,"source":{"path":"claim_todo_test.go"},"status":"todo","steps":[],"summary":"","tags":[],"title":"Todo only"}`),
		`{"Action":"pass","Package":"example.com/todo","Test":"TestOnlyTodo"}`,
		`{"Action":"pass","Package":"example.com/todo"}`,
	}, "\n")

	if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(todoStream)}); !errors.Is(err, report.ErrDraftRequired) || strings.Contains(err.Error(), "-draft") {
		t.Fatalf("Generate(all-todo) err = %v, want CLI-agnostic ErrDraftRequired", err)
	}
	if _, err := report.Check(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(todoStream)}); !errors.Is(err, report.ErrDraftRequired) || strings.Contains(err.Error(), "-draft") {
		t.Fatalf("Check(all-todo) err = %v, want CLI-agnostic ErrDraftRequired", err)
	}

	for _, ok := range []report.PreviewFormat{
		"",
		report.PreviewMarkdown,
		report.PreviewJSON,
	} {
		var buf bytes.Buffer
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(todoStream)}, ok, &buf); err != nil {
			t.Fatalf("Preview(format=%q) unexpected error: %v", ok, err)
		}
	}
}

func TestNarrowingFlagSentinelIsCLIAgnostic(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	opts := report.Options{Root: repo, TestArgs: []string{"-run", "TestFoo"}}
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{name: "Generate", fn: func() error { _, err := report.Generate(t.Context(), opts); return err }},
		{name: "Check", fn: func() error { _, err := report.Check(t.Context(), opts); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.fn()
			if !errors.Is(err, report.ErrInvalidOptions) || !errors.Is(err, report.ErrNarrowingFlag) {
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

		if _, err := report.Generate(ctx, report.Options{Root: repo, Stdin: strings.NewReader(stream)}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Generate(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims")); !os.IsNotExist(err) {
			t.Fatalf("Generate(expired ctx, Stdin) created claims/: %v", err)
		}
		if _, err := report.Check(ctx, report.Options{Root: repo, Stdin: strings.NewReader(stream)}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Check(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
		var buf bytes.Buffer
		if _, err := report.Preview(ctx, report.Options{Root: repo, Stdin: strings.NewReader(stream)}, report.PreviewMarkdown, &buf); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Preview(expired ctx, Stdin) err = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("Stdin rejects Patterns and TestArgs, Preview rejects nil writer", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		if _, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(stream), Patterns: []string{"./..."}}); !errors.Is(err, report.ErrInvalidOptions) {
			t.Fatalf("Generate(Stdin + Patterns) err = %v, want ErrInvalidOptions", err)
		}
		if _, err := report.Check(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(stream), TestArgs: []string{"-race"}}); !errors.Is(err, report.ErrInvalidOptions) {
			t.Fatalf("Check(Stdin + TestArgs) err = %v, want ErrInvalidOptions", err)
		}
		if _, err := report.Preview(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(stream)}, report.PreviewMarkdown, nil); !errors.Is(err, report.ErrInvalidOptions) {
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
		if _, err := report.Generate(t.Context(), report.Options{Root: subDir, Stdin: strings.NewReader(stream)}); !errors.Is(err, report.ErrInvalidOptions) || !strings.Contains(err.Error(), "inside Go module") {
			t.Fatalf("Generate(subdir Root) err = %v, want ErrInvalidOptions inside Go module", err)
		}
		var buf bytes.Buffer
		if _, err := report.Preview(t.Context(), report.Options{Root: subDir, Stdin: strings.NewReader(stream)}, report.PreviewMarkdown, &buf); !errors.Is(err, report.ErrInvalidOptions) || !strings.Contains(err.Error(), "inside Go module") {
			t.Fatalf("Preview(subdir Root) err = %v, want ErrInvalidOptions inside Go module", err)
		}
	})
}

func TestDiffCommittedVsLiveAndBaseHead(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_auth_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var (
	modAuth = claims.Module{Title: "Auth"}
	authAPI = claims.Boundary{
		Group:     "auth",
		Kind:      claims.Inbound,
		Name:      "Auth API",
		Peer:      "Client",
		Transport: "HTTP",
	}
)

func TestAuthOne(t *testing.T) {
	modAuth.Test(t, claims.Spec{ID: "AUTH-1", Title: "Issues token"}, func(c *claims.C) {
		authAPI.Verify(c, claims.Accept("issues token", func() {}))
	})
}
`,
	})

	// Diff against missing claims/ treats base as empty and reports added claim + boundary diagram (no synthetic requirements diagram).
	firstDiff, err := report.Diff(t.Context(), report.Options{Root: repo})
	if err != nil {
		t.Fatalf("Diff(initial) error: %v", err)
	}
	if !firstDiff.HasChanges || len(firstDiff.ClaimsAdded) != 1 || len(firstDiff.DiagramChanges) != 1 {
		t.Fatalf("unexpected initial Diff: %+v", firstDiff)
	}

	// Generate v1 baseline and copy to baseDir.
	if _, err := report.Generate(t.Context(), report.Options{Root: repo}); err != nil {
		t.Fatalf("Generate(v1) error: %v", err)
	}
	noDiff, err := report.Diff(t.Context(), report.Options{Root: repo})
	if err != nil {
		t.Fatalf("Diff(synced) error: %v", err)
	}
	if noDiff.HasChanges || !strings.Contains(noDiff.Markdown, "No semantic changes detected.") {
		t.Fatalf("expected clean synced diff, got %+v", noDiff)
	}

	// Generate v2 in a separate directory and compare via BaseDir / HeadDir.
	repoV2 := writeTempModule(t, map[string]string{
		"claim_auth_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var (
	modAuth = claims.Module{Title: "Auth"}
	authAPI = claims.Boundary{
		Group:     "auth",
		Kind:      claims.Inbound,
		Name:      "Auth API",
		Peer:      "Client",
		Transport: "HTTP",
	}
)

func TestAuthOne(t *testing.T) {
	modAuth.Test(t, claims.Spec{ID: "AUTH-1", Title: "Issues token"}, func(c *claims.C) {
		authAPI.Verify(c, claims.Accept("issues token", func() {}))
	})
}

func TestAuthTwo(t *testing.T) {
	modAuth.Test(t, claims.Spec{ID: "AUTH-2", Title: "Revokes token"}, func(c *claims.C) {
		c.Note("revoked")
	})
}
`,
	})
	if _, err := report.Generate(t.Context(), report.Options{Root: repoV2}); err != nil {
		t.Fatalf("Generate(v2) error: %v", err)
	}
	dirDiff, err := report.DiffDirs(filepath.Join(repo, "claims"), filepath.Join(repoV2, "claims"))
	if err != nil {
		t.Fatalf("DiffDirs error: %v", err)
	}
	if !dirDiff.HasChanges || len(dirDiff.ClaimsAdded) != 1 || dirDiff.ClaimsAdded[0].ID != "AUTH-2" {
		t.Fatalf("unexpected directory diff: %+v", dirDiff)
	}
	if !strings.Contains(dirDiff.Markdown, "AUTH-2") {
		t.Fatalf("dirDiff Markdown missing AUTH-2:\n%s", dirDiff.Markdown)
	}

	// Missing directory argument fails closed with ErrInvalidOptions.
	if _, err := report.DiffDirs(filepath.Join(repo, "claims"), ""); !errors.Is(err, report.ErrInvalidOptions) {
		t.Fatalf("DiffDirs(empty headDir) err = %v, want ErrInvalidOptions", err)
	}
	if _, err := report.DiffDirs("", filepath.Join(repoV2, "claims")); !errors.Is(err, report.ErrInvalidOptions) {
		t.Fatalf("DiffDirs(empty baseDir) err = %v, want ErrInvalidOptions", err)
	}
}

func TestDiffCleanOnLongMultilineDescriptionAndLargeParams(t *testing.T) {
	t.Parallel()

	longDescA := "Paragraph one.\n\n" + strings.Repeat("alpha ", 90) + "TAIL-A"
	longDescB := "Paragraph one.\n\n" + strings.Repeat("alpha ", 90) + "TAIL-B"
	makeTestSrc := func(desc string) string {
		return `package demo_test

import (
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

var modLong = claims.Module{
	Title:       "Long",
	Description: "Line one.\n\n` + strings.Repeat("module ", 80) + `end.",
}

func TestLongDescAndParams(t *testing.T) {
	modLong.Test(t, claims.Spec{
		ID:          "LONG-1",
		Title:       "Long multiline description and wide params stay diff-clean",
		Description: ` + "`" + desc + "`" + `,
	}, func(c *claims.C) {
		bigSlice := make([]int, 40)
		bigMap := make(map[string]any, 40)
		for i := range 40 {
			bigSlice[i] = i
			bigMap[fmt.Sprintf("k%02d", i)] = i
		}
		c.Case(claims.Case{
			Name:   "wide",
			Params: claims.Params{"items": bigSlice, "table": bigMap},
		}, func(sub *claims.C) {
			sub.Note("ok")
		})
	})
}
`
	}

	repo := writeTempModule(t, map[string]string{
		"claim_long_test.go": makeTestSrc(longDescA),
	})
	if _, err := report.Generate(t.Context(), report.Options{Root: repo}); err != nil {
		t.Fatalf("Generate(long) error: %v", err)
	}

	// Clean live diff must report HasChanges == false (preserving multiline >400-byte Description and 33rd truncation sentinel).
	liveDiff, err := report.Diff(t.Context(), report.Options{Root: repo})
	if err != nil {
		t.Fatalf("Diff(live clean) error: %v", err)
	}
	if liveDiff.HasChanges {
		t.Fatalf("expected clean live diff on long multiline description and >32-item params, got:\n%s", liveDiff.Markdown)
	}

	// Editing past byte 400 in Spec.Description must be detected cleanly in both live and BaseDir/HeadDir diff.
	if err := os.WriteFile(filepath.Join(repo, "claim_long_test.go"), []byte(makeTestSrc(longDescB)), 0o644); err != nil {
		t.Fatal(err)
	}
	editedDiff, err := report.Diff(t.Context(), report.Options{Root: repo})
	if err != nil {
		t.Fatalf("Diff(edited past 400 bytes) error: %v", err)
	}
	if !editedDiff.HasChanges || len(editedDiff.ClaimsChanged) != 1 || !strings.Contains(editedDiff.ClaimsChanged[0].Detail, "summary") {
		t.Fatalf("expected edit past byte 400 to trigger summary change, got: %+v", editedDiff)
	}
}

func TestReportPropagatesCoverageAndFailureDiagnostics(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"demo.go": "package demo\n\nfunc Double(n int) int { return n * 2 }\n",
		"claim_demo_test.go": `package demo_test

import (
	"testing"

	"example.com/demo"
	"github.com/fmind/go-claims"
)

var modDemo = claims.Module{Slug: "demo", Title: "Demo"}

func TestDemoDouble(t *testing.T) {
	modDemo.Test(t, claims.Spec{ID: "DEMO-1", Title: "Doubles integers"}, func(c *claims.C) {
		if got := demo.Double(3); got != 6 {
			c.Fatalf("got %d, want 6", got)
		}
	})
}
`,
	})

	genRes, err := report.Generate(t.Context(), report.Options{Root: repo, TestArgs: []string{"-cover"}})
	if err != nil {
		t.Fatalf("Generate(-cover) error: %v", err)
	}
	if len(genRes.Coverage) != 1 || !strings.Contains(genRes.Coverage[0], "coverage: 100.0% of statements") {
		t.Fatalf("Generate(-cover) Coverage = %v, want 100.0%% coverage", genRes.Coverage)
	}

	checkRes, err := report.Check(t.Context(), report.Options{Root: repo, TestArgs: []string{"-cover"}})
	if err != nil {
		t.Fatalf("Check(-cover) error: %v", err)
	}
	if len(checkRes.Coverage) != 1 || !strings.Contains(checkRes.Coverage[0], "coverage: 100.0% of statements") {
		t.Fatalf("Check(-cover) Coverage = %v, want 100.0%% coverage", checkRes.Coverage)
	}

	// Failing test propagates multi-line diagnostics on Check and Generate.
	failRepo := writeTempModule(t, map[string]string{
		"claim_fail_test.go": `package fail_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestMultiLineFail(t *testing.T) {
	(claims.Module{Title: "Fail"}).Test(t, claims.Spec{ID: "F-1", Title: "Fails with details"}, func(c *claims.C) {
		c.Log("context-line-alpha")
		c.Fatalf("mismatch:\n- want: 1\n+ got:  2")
	})
}
`,
	})
	failRes, err := report.Check(t.Context(), report.Options{Root: failRepo})
	if err == nil {
		t.Fatal("Check(failing) expected error")
	}
	for _, want := range []string{"context-line-alpha", "- want: 1", "+ got:  2"} {
		if !strings.Contains(failRes.Diagnostics, want) {
			t.Fatalf("Check(failing) Diagnostics missing %q:\n%s", want, failRes.Diagnostics)
		}
	}
}

func TestReportScalingWarningsForSizeAndOmittedDiagrams(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/big"}`,
		`{"Action":"run","Package":"example.com/big","Test":"TestBig"}`,
		makeClaimStreamLine("example.com/big", "TestBig", `{"base_declared_status":"implemented","claim_id":"BIG-1","declared_status":"implemented","id_explicit":true,"module_description":"Big module description.","module_slug":"big","module_title":"Big","params":{},"qualname":"TestBig","reason":null,"records":[],"section":null,"source":{"path":"claim_big_test.go"},"status":"implemented","steps":[{"status":"passed","title":"Verify behavior"}],"summary":"Detailed summary text for size budget warning.","tags":["big"],"title":"Big module claim"}`),
		`{"Action":"pass","Package":"example.com/big","Test":"TestBig"}`,
		`{"Action":"pass","Package":"example.com/big"}`,
	}, "\n") + "\n"

	// Default budgets stay clean on small reports.
	cleanRes, err := report.Generate(t.Context(), report.Options{Root: repo, Stdin: strings.NewReader(stream)})
	if err != nil {
		t.Fatalf("Generate(default budgets) error: %v", err)
	}
	if len(cleanRes.Warnings) != 0 {
		t.Fatalf("expected zero warnings on small report, got %v", cleanRes.Warnings)
	}

	// Custom low limits trigger deterministic non-fatal size warnings with actionable split advice.
	warnRes, err := report.Check(t.Context(), report.Options{
		Root:             repo,
		Stdin:            strings.NewReader(stream),
		MaxMarkdownBytes: 100,
		MaxJSONBytes:     100,
	})
	if err != nil {
		t.Fatalf("Check(low size budget) should stay non-fatal, got error: %v", err)
	}
	joined := strings.Join(warnRes.Warnings, "\n")
	for _, want := range []string{
		"README.md is ",
		"big.md is ",
		"json/big.json is ",
		"json/index.json is ",
		"split claims across focused claim_<domain>_test.go modules",
		"separate Go submodules",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Warnings missing %q:\n%s", want, joined)
		}
	}

	// Negative limits suppress size warnings cleanly.
	quietRes, err := report.Check(t.Context(), report.Options{
		Root:             repo,
		Stdin:            strings.NewReader(stream),
		MaxMarkdownBytes: -1,
		MaxJSONBytes:     -1,
	})
	if err != nil || len(quietRes.Warnings) != 0 {
		t.Fatalf("Check(disabled budgets) got err=%v warnings=%v", err, quietRes.Warnings)
	}

	// Omitted overview (>20 modules) and omitted module deps (>32 nodes) also emit scaling warnings.
	omittedLines := make([]string, 0, 68)
	omittedLines = append(omittedLines, `{"Action":"start","Package":"example.com/huge"}`)
	for i := range 22 {
		slug := "m" + string(rune('a'+i))
		id := "M" + string(rune('A'+i)) + "-1"
		reqJSON := ""
		if i > 0 {
			reqJSON = `,"requires":["M` + string(rune('A'+i-1)) + `-1"]`
		}
		testName := "TestMod" + string(rune('A'+i))
		omittedLines = append(omittedLines,
			`{"Action":"run","Package":"example.com/huge","Test":"`+testName+`"}`,
			makeClaimStreamLine("example.com/huge", testName, `{"base_declared_status":"implemented","claim_id":"`+id+`","declared_status":"implemented","id_explicit":true,"module_slug":"`+slug+`","module_title":"Mod `+slug+`","params":{},"qualname":"`+testName+`","reason":null,"records":[]`+reqJSON+`,"section":null,"source":{"path":"claim_`+slug+`_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Claim `+id+`"}`),
			`{"Action":"pass","Package":"example.com/huge","Test":"`+testName+`"}`,
		)
	}
	omittedLines = append(omittedLines, `{"Action":"pass","Package":"example.com/huge"}`)

	omittedRes, err := report.Generate(t.Context(), report.Options{
		Root:             t.TempDir(),
		Stdin:            strings.NewReader(strings.Join(omittedLines, "\n") + "\n"),
		MaxMarkdownBytes: -1,
		MaxJSONBytes:     -1,
	})
	if err != nil {
		t.Fatalf("Generate(22 connected modules) error: %v", err)
	}
	if !strings.Contains(strings.Join(omittedRes.Warnings, "\n"), "diagrams/requirements.md: module overview diagram omitted") {
		t.Fatalf("expected omitted overview diagram warning, got %v", omittedRes.Warnings)
	}
	if !strings.Contains(strings.Join(omittedRes.Warnings, "\n"), "go-claims generate -root <submodule>") {
		t.Fatalf("expected valid subcommand before -root in warning, got %v", omittedRes.Warnings)
	}

	// Single module exceeding 32 dependency nodes triggers per-module omitted dependency diagram warning.
	bigModLines := make([]string, 0, 108)
	bigModLines = append(bigModLines, `{"Action":"start","Package":"example.com/bigmod"}`)
	for i := range 35 {
		id := fmt.Sprintf("BM-%02d", i+1)
		reqJSON := ""
		if i > 0 {
			reqJSON = fmt.Sprintf(`,"requires":["BM-%02d"]`, i)
		}
		testName := fmt.Sprintf("TestBM%02d", i+1)
		bigModLines = append(bigModLines,
			`{"Action":"run","Package":"example.com/bigmod","Test":"`+testName+`"}`,
			makeClaimStreamLine("example.com/bigmod", testName, `{"base_declared_status":"implemented","claim_id":"`+id+`","declared_status":"implemented","id_explicit":true,"module_slug":"bigmod","module_title":"Big Mod","params":{},"qualname":"`+testName+`","reason":null,"records":[]`+reqJSON+`,"section":null,"source":{"path":"claim_bigmod_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Claim `+id+`"}`),
			`{"Action":"pass","Package":"example.com/bigmod","Test":"`+testName+`"}`,
		)
	}
	bigModLines = append(bigModLines, `{"Action":"pass","Package":"example.com/bigmod"}`)
	bigModRes, err := report.Generate(t.Context(), report.Options{
		Root:             t.TempDir(),
		Stdin:            strings.NewReader(strings.Join(bigModLines, "\n") + "\n"),
		MaxMarkdownBytes: -1,
		MaxJSONBytes:     -1,
	})
	if err != nil {
		t.Fatalf("Generate(35-node module) error: %v", err)
	}
	if !strings.Contains(strings.Join(bigModRes.Warnings, "\n"), "bigmod.md: dependency diagram omitted (35 nodes exceed 32-node limit)") {
		t.Fatalf("expected per-module omitted dependency diagram warning, got %v", bigModRes.Warnings)
	}

	// Many package-only failures cap PackagesFailed display in error message.
	pkgFailLines := make([]string, 0, 14)
	for i := range 7 {
		pkg := fmt.Sprintf("example.com/p%d", i+1)
		pkgFailLines = append(pkgFailLines,
			`{"Action":"start","Package":"`+pkg+`"}`,
			`{"Action":"fail","Package":"`+pkg+`"}`,
		)
	}
	_, err = report.Check(t.Context(), report.Options{
		Root:  repo,
		Stdin: strings.NewReader(strings.Join(pkgFailLines, "\n") + "\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "(+2 more)") {
		t.Fatalf("expected capped PackagesFailed error with (+2 more), got %v", err)
	}

	// Package-only failure containing local repoRoot path is scrubbed from error messages.
	hostPkg := filepath.ToSlash(repo) + "/secretpkg"
	hostFailStream := `{"Action":"start","Package":"` + hostPkg + `"}` + "\n" +
		`{"Action":"fail","Package":"` + hostPkg + `"}` + "\n"
	_, err = report.Check(t.Context(), report.Options{
		Root:  repo,
		Stdin: strings.NewReader(hostFailStream),
	})
	if err == nil {
		t.Fatal("expected package failure error")
	}
	if strings.Contains(err.Error(), repo) || strings.Contains(err.Error(), filepath.ToSlash(repo)) {
		t.Errorf("PackagesFailed error leaked repoRoot %q: %v", repo, err)
	}
}
