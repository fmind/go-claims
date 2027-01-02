package runner_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/runner"
)

func TestValidateTestArgsRejectsNarrowingFlags(t *testing.T) {
	t.Parallel()

	narrowing := [][]string{
		{"-run", "TestFoo"},
		{"-run=TestFoo"},
		{"-test.run=TestFoo"},
		{"-skip", "TestBar"},
		{"-test.skip=TestBar"},
		{"-short"},
		{"-test.short"},
		{"-failfast"},
		{"-test.failfast"},
		{"-bench=."},
		{"-fuzz=FuzzA"},
		{"-list=."},
		{"-count=0"},
		{"-count", "0"},
		{"-count=00"},
		{"-count=2"},
		{"-count=-1"},
		{"-test.count=0"},
		{"-args"},
		{"--args"},
		{"--"},
		{"--", "-test.count=2"},
		{"-exec=echo"},
		{"-toolexec=echo"},
		{"-C=/tmp"},
		{"-c"},
		{"-test.c"},
		{"-o=out.test"},
		{"-o", "out.test"},
		{"-n"},
		{"-json"},
		{"-cpu=1,2"},
		{"-cpu", "1,2"},
		{"-test.cpu=1,2"},
		{"--cpu=1,2"},
		{"-cpu=0"},
		{"-cpu=-1"},
		{"-cpu=1,"},
		{"-cpu="},
		{"-cpu"},
		{"-cpu=abc"},
	}
	for _, args := range narrowing {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if err := runner.ValidateFullRunArgs(args); err == nil {
				t.Errorf("ValidateFullRunArgs(%v) expected error", args)
			}
		})
	}

	allowed := [][]string{
		{},
		{"-race"},
		{"-count=1"},
		{"-cpu=1"},
		{"-cpu", "2"},
		{"-test.cpu=4"},
		{"-shuffle=on"},
		{"-timeout=2m"},
	}
	for _, args := range allowed {
		t.Run("ok/"+strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if err := runner.ValidateFullRunArgs(args); err != nil {
				t.Errorf("ValidateFullRunArgs(%v) unexpected error: %v", args, err)
			}
		})
	}
}

func TestParseStreamExtractsClaimsAndFailures(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/app"}`,
		`{"Action":"run","Package":"example.com/app","Test":"TestAuth"}`,
		`{"Action":"attr","Package":"example.com/app","Test":"TestAuth","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"AUTH-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_slug\":\"auth\",\"module_title\":\"Auth\",\"params\":{},\"qualname\":\"TestAuth\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"auth_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"auth\"],\"title\":\"Login works\"}"}`,
		`{"Action":"pass","Package":"example.com/app","Test":"TestAuth","Elapsed":0.01}`,
		`{"Action":"run","Package":"example.com/app","Test":"TestBroken"}`,
		`{"Action":"output","Package":"example.com/app","Test":"TestBroken","OutputType":"error","Output":"    broken_test.go:12: boom\n"}`,
		`{"Action":"fail","Package":"example.com/app","Test":"TestBroken","Elapsed":0.01}`,
		`{"Action":"fail","Package":"example.com/app","Elapsed":0.02}`,
	}, "\n")

	res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
	if err != nil {
		t.Fatalf("ParseStream() unexpected error: %v", err)
	}
	if len(res.Events) != 1 || res.Events[0].ClaimID != "AUTH-1" {
		t.Fatalf("Events = %+v, want [AUTH-1]", res.Events)
	}
	if !res.HasFailure {
		t.Error("expected HasFailure to be true")
	}
	if len(res.PackagesFailed) != 1 || res.PackagesFailed[0] != "example.com/app" {
		t.Errorf("PackagesFailed = %v", res.PackagesFailed)
	}
	if len(res.ExecutedTopTests["example.com/app"]) != 2 {
		t.Errorf("ExecutedTopTests = %v", res.ExecutedTopTests)
	}
}

func TestParseStreamDetectsBuildFailureAndIncompletePackage(t *testing.T) {
	t.Parallel()

	t.Run("build failure", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"ImportPath":"example.com/bad [example.com/bad.test]","Action":"build-output","Output":"# example.com/bad [example.com/bad.test]\n"}`,
			`{"ImportPath":"example.com/bad [example.com/bad.test]","Action":"build-output","Output":"bad_test.go:3:2: undefined: missingSym\n"}`,
			`{"ImportPath":"example.com/bad [example.com/bad.test]","Action":"build-fail"}`,
			`{"Action":"fail","Package":"example.com/bad","FailedBuild":"example.com/bad"}`,
		}, "\n") + "\n"
		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		if !res.HasBuildFailure || !res.HasFailure {
			t.Errorf("expected build failure, got %+v", res)
		}
		if !strings.Contains(res.FailureSummary, "undefined: missingSym") {
			t.Errorf("FailureSummary = %q, want compiler diagnostic %q", res.FailureSummary, "undefined: missingSym")
		}
	})

	t.Run("incomplete package without terminal event", func(t *testing.T) {
		t.Parallel()
		stream := `{"Action":"start","Package":"example.com/crash"}` + "\n"
		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		if len(res.IncompletePackages) != 1 || res.IncompletePackages[0] != "example.com/crash" {
			t.Errorf("IncompletePackages = %v, want [example.com/crash]", res.IncompletePackages)
		}
	})
}

func TestParseStreamOverridesStatusWhenTestFailedOutsideClaimWrapper(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/app"}`,
		`{"Action":"run","Package":"example.com/app","Test":"TestPanic"}`,
		`{"Action":"attr","Package":"example.com/app","Test":"TestPanic","Key":"` + model.AttrName + `","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"PAN-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_slug\":\"pan\",\"module_title\":\"Pan\",\"params\":{},\"qualname\":\"TestPanic\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"pan_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[],\"title\":\"Panic claim\"}"}`,
		`{"Action":"output","Package":"example.com/app","Test":"TestPanic","OutputType":"error","Output":"    pan_test.go:8: kaboom\n"}`,
		`{"Action":"fail","Package":"example.com/app","Test":"TestPanic","Elapsed":0.01}`,
		`{"Action":"fail","Package":"example.com/app","Elapsed":0.02}`,
	}, "\n")

	res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
	if err != nil {
		t.Fatalf("ParseStream() error: %v", err)
	}
	if got := res.Events[0].Status; got != model.StatusBroken {
		t.Errorf("event status = %q, want %q", got, model.StatusBroken)
	}
	if res.Events[0].Reason == nil || !strings.Contains(*res.Events[0].Reason, "kaboom") {
		t.Errorf("event reason = %v, want substring \"kaboom\"", res.Events[0].Reason)
	}
}

func checkPartialRun(ctx context.Context, repoRoot string, patterns, extraArgs []string, res runner.StreamResult, checkModuleScope bool) error {
	if !checkModuleScope {
		return runner.CheckPartialRunWithConfig(ctx, repoRoot, patterns, runner.FullRunConfig{}, res, false)
	}
	cfg, err := runner.ResolveFullRunConfig(ctx, repoRoot, extraArgs, true)
	if err != nil {
		return err
	}
	return runner.CheckPartialRunWithConfig(ctx, repoRoot, patterns, cfg, res, true)
}

func TestCheckPartialRunStdinNeverInvokesGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	res := runner.StreamResult{
		PackagesStarted: []string{"-toolexec=echo"},
		PackagesPassed:  []string{"-toolexec=echo"},
	}
	if err := checkPartialRun(t.Context(), t.TempDir(), []string{"./..."}, nil, res, false); err != nil {
		t.Fatalf("CheckPartialRun(checkModuleScope=false) returned %v, want nil", err)
	}
}

func TestCheckPartialRunFailsClosedOnSiblingError(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/partial\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "a", "a_test.go"), []byte("package a_test\nimport \"testing\"\nfunc TestA(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "b", "bad.go"), []byte("package b\nimport \"broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := runner.StreamResult{
		PackagesStarted: []string{"example.com/partial/pkg/a"},
		PackagesPassed:  []string{"example.com/partial/pkg/a"},
	}
	if err := checkPartialRun(t.Context(), repo, []string{"./pkg/a"}, nil, res, true); err == nil {
		t.Fatal("CheckPartialRun failed open when sibling package had a syntax error")
	}
}

func TestCheckPartialRunBuildTagsAndTransitiveHelper(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))

	t.Run("forwards build tags", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		goMod := "module example.com/tagged\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, pkg := range []string{"a", "b"} {
			dir := filepath.Join(repo, "pkg", pkg)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			src := "//go:build acceptance\n\npackage " + pkg + "_test\n\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\n\nfunc Test" + strings.ToUpper(pkg) + "(t *testing.T) {\n\t(claims.Module{Slug: \"" + pkg + "\", Title: \"" + pkg + "\"}).Test(t, claims.Spec{ID: \"" + strings.ToUpper(pkg) + "-1\", Title: \"ok\"}, func(c *claims.C) {})\n}\n"
			if err := os.WriteFile(filepath.Join(dir, pkg+"_test.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// Run only ./pkg/a with -tags=acceptance.
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./pkg/a"}, []string{"-tags=acceptance"}, nil)
		if err != nil {
			t.Fatalf("RunGoTest(./pkg/a) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./pkg/a"}, []string{"-tags=acceptance"}, res, true); err == nil || !strings.Contains(err.Error(), "example.com/tagged/pkg/b") {
			t.Fatalf("expected CheckPartialRun to report missing pkg/b, got %v", err)
		}
		allRes, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, []string{"-tags=acceptance"}, nil)
		if err != nil {
			t.Fatalf("RunGoTest(./...) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, []string{"-tags=acceptance"}, allRes, true); err != nil {
			t.Fatalf("expected CheckPartialRun(./...) with -tags=acceptance to pass, got %v", err)
		}
	})

	t.Run("detects transitive test helper package", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		goMod := "module example.com/trans\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, d := range []string{"internal/testutil", "pkg/a", "pkg/b"} {
			if err := os.MkdirAll(filepath.Join(repo, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		helper := "package testutil\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\nfunc Run(t *testing.T, id string) {\n\tt.Helper()\n\t(claims.Module{Slug: \"h\", Title: \"H\"}).Test(t, claims.Spec{ID: id, Title: \"ok\"}, func(c *claims.C) {})\n}\n"
		if err := os.WriteFile(filepath.Join(repo, "internal/testutil/helper.go"), []byte(helper), 0o644); err != nil {
			t.Fatal(err)
		}
		aTest := "package a_test\nimport (\n\t\"testing\"\n\t\"example.com/trans/internal/testutil\"\n)\nfunc TestA(t *testing.T) { testutil.Run(t, \"A-1\") }\n"
		bTest := "package b_test\nimport (\n\t\"testing\"\n\t\"example.com/trans/internal/testutil\"\n)\nfunc TestB(t *testing.T) { testutil.Run(t, \"B-1\") }\n"
		if err := os.WriteFile(filepath.Join(repo, "pkg/a/a_test.go"), []byte(aTest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "pkg/b/b_test.go"), []byte(bTest), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./pkg/a"}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest(./pkg/a) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./pkg/a"}, nil, res, true); err == nil {
			t.Fatal("expected CheckPartialRun to reject ./pkg/a omitting transitive-helper package ./pkg/b")
		}
	})
}

func TestValidatePatterns(t *testing.T) {
	t.Parallel()

	if err := runner.ValidatePatterns([]string{"./...", "./pkg/a"}); err != nil {
		t.Fatalf("unexpected error on valid patterns: %v", err)
	}
	for _, bad := range [][]string{{""}, {"./...", "-short"}, {"-tags=acc"}} {
		if err := runner.ValidatePatterns(bad); err == nil {
			t.Fatalf("ValidatePatterns(%v) expected error", bad)
		}
	}
}

func TestValidateGOFLAGS(t *testing.T) {
	repoDir := t.TempDir()
	for _, bad := range []string{
		"-short",
		"-count=2",
		"-cpu=1,2",
		"-exec=echo",
		"-toolexec=sh",
		"-c",
		"-o=out.test",
		"-json",
		"'-short'",
		`"-short"`,
		"'-skip=/case'",
		"'-count=2'",
		"'unterminated",
		"not-a-flag",
	} {
		t.Setenv("GOFLAGS", bad)
		if err := runner.ValidateGOFLAGS(t.Context(), repoDir); err == nil {
			t.Fatalf("ValidateGOFLAGS(%q) expected error", bad)
		}
	}
	t.Setenv("GOFLAGS", "-race -count=1")
	if err := runner.ValidateGOFLAGS(t.Context(), repoDir); err != nil {
		t.Fatalf("ValidateGOFLAGS(-race -count=1) unexpected error: %v", err)
	}

	// GOFLAGS persisted in GOENV (as created by `go env -w`) must also be validated.
	goEnvFile := filepath.Join(repoDir, "go.env")
	if err := os.WriteFile(goEnvFile, []byte("GOFLAGS=-short\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", goEnvFile)
	t.Setenv("GOFLAGS", "")
	if err := runner.ValidateGOFLAGS(t.Context(), repoDir); err == nil {
		t.Fatal("ValidateGOFLAGS() failed to reject disallowed GOFLAGS from GOENV")
	}

	t.Setenv("GOENV", filepath.Join(repoDir, "empty.env"))
	t.Setenv("GOFLAGS", "")
	if err := runner.ValidateGOFLAGS(t.Context(), filepath.Join(repoDir, "nonexistent")); err == nil {
		t.Fatal("ValidateGOFLAGS() ignored nonexistent repoRoot when running go env GOFLAGS")
	}
}

func TestCheckPartialRunIgnoresTestMainProse(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	repo := t.TempDir()
	goMod := "module example.com/testmain\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `package main_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/fmind/go-claims"
)

func TestMain(m *testing.M) {
	fmt.Println("Test DB ready")
	fmt.Println("Testä")
	os.Exit(m.Run())
}

func TestRealClaim(t *testing.T) {
	(claims.Module{Slug: "tm", Title: "TM"}).Test(t, claims.Spec{
		ID:    "TM-1",
		Title: "Works with TestMain prose",
	}, func(c *claims.C) {})
}
`
	if err := os.WriteFile(filepath.Join(repo, "claim_tm_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	unitSrc := `package main_test

import "testing"

func TestΩ(t *testing.T) {}
`
	if err := os.WriteFile(filepath.Join(repo, "tm_test.go"), []byte(unitSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
	if err != nil {
		t.Fatalf("RunGoTest error: %v", err)
	}
	if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err != nil {
		t.Fatalf("CheckPartialRun falsely rejected TestMain prose: %v", err)
	}
}

type triggerWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	needle  string
	onMatch func()
	fired   bool
}

func (w *triggerWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if !w.fired && strings.Contains(w.buf.String(), w.needle) {
		w.fired = true
		w.onMatch()
	}
	return len(p), nil
}

func TestRunGoTestReturnsCanceledContextEvenAfterFailure(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/cancel\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `package cancel_test

import (
	"testing"
	"time"
)

func TestAFailFirst(t *testing.T) {
	t.Fatal("boom before cancel")
}

func TestBBlockForever(t *testing.T) {
	time.Sleep(30 * time.Second)
}
`
	if err := os.WriteFile(filepath.Join(repo, "cancel_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tw := &triggerWriter{
		needle:  `"Action":"fail"`,
		onMatch: cancel,
	}
	res, err := runner.RunGoTest(ctx, repo, []string{"./..."}, nil, tw)
	if !res.HasFailure {
		t.Fatalf("expected res.HasFailure == true before cancel")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled error after failure, got: %v", err)
	}
}

func TestParseStreamAndRunGoTestCaptureGo127Panic(t *testing.T) {
	t.Parallel()

	t.Run("ParseStream captures panic without OutputType", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/panicprobe"}`,
			`{"Action":"run","Package":"example.com/panicprobe","Test":"TestBoom"}`,
			`{"Action":"attr","Package":"example.com/panicprobe","Test":"TestBoom","Key":"` + model.AttrName + `","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"PAN-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_slug\":\"pan\",\"module_title\":\"Pan\",\"params\":{},\"qualname\":\"TestBoom\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_pan_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[],\"title\":\"Panic claim\"}"}`,
			`{"Action":"output","Package":"example.com/panicprobe","Test":"TestBoom","Output":"=== RUN   TestBoom\n","OutputType":"frame"}`,
			`{"Action":"output","Package":"example.com/panicprobe","Test":"TestBoom","Output":"--- FAIL: TestBoom (0.00s)\n","OutputType":"frame"}`,
			`{"Action":"output","Package":"example.com/panicprobe","Test":"TestBoom","Output":"panic: kaboom-sentinel [recovered, repanicked]\n"}`,
			`{"Action":"fail","Package":"example.com/panicprobe","Test":"TestBoom","Elapsed":0}`,
			`{"Action":"fail","Package":"example.com/panicprobe","Elapsed":0.007}`,
		}, "\n") + "\n"

		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		if !res.HasFailure {
			t.Fatalf("HasFailure = false, want true")
		}
		if !strings.Contains(res.FailureSummary, "panic: kaboom-sentinel") {
			t.Errorf("FailureSummary = %q, want substring %q", res.FailureSummary, "panic: kaboom-sentinel")
		}
		if len(res.Events) != 1 || res.Events[0].Status != model.StatusBroken {
			t.Fatalf("events = %+v, want 1 broken event", res.Events)
		}
		if res.Events[0].Reason == nil || !strings.Contains(*res.Events[0].Reason, "panic: kaboom-sentinel") {
			t.Errorf("event reason = %v, want substring %q", res.Events[0].Reason, "panic: kaboom-sentinel")
		}
	})

	t.Run("RunGoTest captures live Go 1.27 panic", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/paniclive\n\ngo 1.27\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package paniclive_test

import "testing"

func TestBoom(t *testing.T) {
	panic("live-kaboom-sentinel")
}
`
		if err := os.WriteFile(filepath.Join(repo, "panic_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest() error: %v", err)
		}
		if !res.HasFailure {
			t.Fatalf("HasFailure = false, want true")
		}
		if !strings.Contains(res.FailureSummary, "panic: live-kaboom-sentinel") {
			t.Errorf("FailureSummary = %q, want substring %q", res.FailureSummary, "panic: live-kaboom-sentinel")
		}
	})
}

func TestParseStreamPreserves64BitIntegers(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/intprobe"}`,
		`{"Action":"run","Package":"example.com/intprobe","Test":"TestBigInt"}`,
		`{"Action":"attr","Package":"example.com/intprobe","Test":"TestBigInt","Key":"` + model.AttrName + `","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"INT-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_slug\":\"ints\",\"module_title\":\"Ints\",\"params\":{\"p_lo\":9007199254740992,\"p_hi\":9007199254740993,\"p_max\":18446744073709551615},\"qualname\":\"TestBigInt\",\"reason\":null,\"records\":[{\"key\":\"i64\",\"value\":9007199254740993},{\"key\":\"u64\",\"value\":18446744073709551615}],\"section\":null,\"source\":{\"path\":\"claim_ints_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[],\"title\":\"Big integers\"}"}`,
		`{"Action":"pass","Package":"example.com/intprobe","Test":"TestBigInt","Elapsed":0}`,
		`{"Action":"pass","Package":"example.com/intprobe","Elapsed":0.001}`,
	}, "\n") + "\n"

	res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
	if err != nil {
		t.Fatalf("ParseStream() error: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(res.Events))
	}
	ev := res.Events[0]
	if got, ok := ev.Params["p_lo"].(int64); !ok || got != 9007199254740992 {
		t.Errorf("Params[p_lo] = %#v (%T), want int64(9007199254740992)", ev.Params["p_lo"], ev.Params["p_lo"])
	}
	if got, ok := ev.Params["p_hi"].(int64); !ok || got != 9007199254740993 {
		t.Errorf("Params[p_hi] = %#v (%T), want int64(9007199254740993)", ev.Params["p_hi"], ev.Params["p_hi"])
	}
	if got, ok := ev.Params["p_max"].(uint64); !ok || got != 18446744073709551615 {
		t.Errorf("Params[p_max] = %#v (%T), want uint64(18446744073709551615)", ev.Params["p_max"], ev.Params["p_max"])
	}
	if got, ok := ev.Records[0].Value.(int64); !ok || got != 9007199254740993 {
		t.Errorf("Records[0].Value = %#v (%T), want int64(9007199254740993)", ev.Records[0].Value, ev.Records[0].Value)
	}
	if got, ok := ev.Records[1].Value.(uint64); !ok || got != 18446744073709551615 {
		t.Errorf("Records[1].Value = %#v (%T), want uint64(18446744073709551615)", ev.Records[1].Value, ev.Records[1].Value)
	}
}

func TestCheckPartialRunForwardsRaceBuildFlagWithoutConsumingNextArg(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	repo := t.TempDir()
	goMod := "module example.com/raceflags\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	claimSrc := `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestClaimBase(t *testing.T) {
	(claims.Module{Slug: "base", Title: "Base"}).Test(t, claims.Spec{
		ID:    "BASE-1",
		Title: "Base claim",
	}, func(c *claims.C) {})
}
`
	noRaceSrc := `//go:build !race

package demo_test

import "testing"

func TestSkippedUnderRace(t *testing.T) {}
`
	raceOnlyDir := filepath.Join(repo, "pkg", "raceonly")
	if err := os.MkdirAll(raceOnlyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raceOnlySrc := `//go:build race

package raceonly_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestRaceOnlyClaim(t *testing.T) {
	(claims.Module{Slug: "raceonly", Title: "RaceOnly"}).Test(t, claims.Spec{
		ID:    "RACE-1",
		Title: "Race-only claim",
	}, func(c *claims.C) {})
}
`
	if err := os.WriteFile(filepath.Join(repo, "claim_base_test.go"), []byte(claimSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "norace_test.go"), []byte(noRaceSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(raceOnlyDir, "claim_race_test.go"), []byte(raceOnlySrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pass -race immediately before -shuffle=on and -tags=custom to prove boolean -race does NOT swallow the next flag.
	extra := []string{"-race", "-shuffle=on"}
	res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, extra, nil)
	if err != nil {
		t.Fatalf("RunGoTest(-race -shuffle=on) error: %v", err)
	}
	if err := checkPartialRun(t.Context(), repo, []string{"./..."}, extra, res, true); err != nil {
		t.Fatalf("CheckPartialRun(-race -shuffle=on) falsely rejected full run: %v", err)
	}

	// Running only root package under -race must detect missing //go:build race claim package.
	partialRes, err := runner.RunGoTest(t.Context(), repo, []string{"."}, []string{"-race"}, nil)
	if err != nil {
		t.Fatalf("RunGoTest(. -race) error: %v", err)
	}
	if err := checkPartialRun(t.Context(), repo, []string{"."}, []string{"-race"}, partialRes, true); err == nil || !strings.Contains(err.Error(), "example.com/raceflags/pkg/raceonly") {
		t.Fatalf("CheckPartialRun(. -race) err = %v, want missing pkg/raceonly", err)
	}

	// Running root package WITHOUT -race must succeed (pkg/raceonly excluded by build tag).
	noRaceRes, err := runner.RunGoTest(t.Context(), repo, []string{"."}, nil, nil)
	if err != nil {
		t.Fatalf("RunGoTest(.) error: %v", err)
	}
	if err := checkPartialRun(t.Context(), repo, []string{"."}, nil, noRaceRes, true); err != nil {
		t.Fatalf("CheckPartialRun(.) without -race unexpected err: %v", err)
	}
}

func TestCheckPartialRunForwardsModfileBuildFlag(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	repo := t.TempDir()

	// Default go.mod lacks the github.com/fmind/go-claims requirement/replace,
	// so scope checks fail unless -modfile is forwarded to go list and go test -list.
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/modfile\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	altMod := filepath.Join(repo, "alt.mod")
	altModContent := "module example.com/modfile\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
	if err := os.WriteFile(altMod, []byte(altModContent), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, pkg := range []string{"a", "b"} {
		dir := filepath.Join(repo, "pkg", pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package " + pkg + "_test\n\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\n\nfunc Test" + strings.ToUpper(pkg) + "(t *testing.T) {\n\t(claims.Module{Slug: \"" + pkg + "\", Title: \"" + pkg + "\"}).Test(t, claims.Spec{ID: \"" + strings.ToUpper(pkg) + "-1\", Title: \"ok\"}, func(c *claims.C) {})\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "claim_"+pkg+"_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name  string
		extra []string
	}{
		{name: "equals", extra: []string{"-modfile=" + altMod}},
		{name: "separate", extra: []string{"-modfile", altMod}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			allRes, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, tc.extra, nil)
			if err != nil {
				t.Fatalf("RunGoTest(./..., %v) error: %v", tc.extra, err)
			}
			if err := checkPartialRun(t.Context(), repo, []string{"./..."}, tc.extra, allRes, true); err != nil {
				t.Fatalf("CheckPartialRun(./..., %v) unexpected err: %v", tc.extra, err)
			}

			partialRes, err := runner.RunGoTest(t.Context(), repo, []string{"./pkg/a"}, tc.extra, nil)
			if err != nil {
				t.Fatalf("RunGoTest(./pkg/a, %v) error: %v", tc.extra, err)
			}
			if err := checkPartialRun(t.Context(), repo, []string{"./pkg/a"}, tc.extra, partialRes, true); err == nil || !strings.Contains(err.Error(), "example.com/modfile/pkg/b") {
				t.Fatalf("CheckPartialRun(./pkg/a, %v) err = %v, want missing pkg/b", tc.extra, err)
			}
		})
	}
}

func TestValidateFullRunArgsRejectsFlagArityDesync(t *testing.T) {
	t.Parallel()

	cases := [][]string{
		{"-tags"},
		{"-modfile"},
		{"-overlay"},
		{"-mod"},
		{"-cpuprofile"},
		{"-unknownflag", "-modfile=empty.mod"},
		{"-unknownflag", "-tags=acceptance"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if err := runner.ValidateFullRunArgs(args); err == nil {
				t.Errorf("ValidateFullRunArgs(%v) expected error", args)
			}
		})
	}

	// Valid space-separated value flag followed by a build-flag-shaped value is parsed cleanly
	// without causing CheckPartialRun to misinterpret the value as a build flag.
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/arity\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a_test.go"), []byte("package arity_test\nimport \"testing\"\nfunc TestA(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := runner.StreamResult{
		PackagesStarted: []string{"example.com/arity"},
		PackagesPassed:  []string{"example.com/arity"},
	}
	if err := checkPartialRun(t.Context(), repo, []string{"./..."}, []string{"-cpuprofile", "-modfile=missing.mod"}, res, true); err != nil {
		t.Fatalf("CheckPartialRun treated -cpuprofile value as -modfile: %v", err)
	}
}

func TestParseStreamCapturesPackageLevelPanicSummary(t *testing.T) {
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/initpanic"}`,
		`{"Action":"output","Package":"example.com/initpanic","Output":"panic: init-boom-sentinel\n"}`,
		`{"Action":"fail","Package":"example.com/initpanic","Elapsed":0.001}`,
	}, "\n") + "\n"

	res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
	if err != nil {
		t.Fatalf("ParseStream() error: %v", err)
	}
	if !res.HasFailure || !strings.Contains(res.FailureSummary, "panic: init-boom-sentinel") {
		t.Fatalf("expected package-level panic in FailureSummary, got HasFailure=%v summary=%q", res.HasFailure, res.FailureSummary)
	}
}

func TestRunGoTestCancelsChildOnParseError(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/parseerr\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `package parseerr_test

import (
	"testing"
	"time"
)

func TestEmitBadAttrThenSleep(t *testing.T) {
	t.Attr("claims.event", "{bad json")
	time.Sleep(30 * time.Second)
}
`
	if err := os.WriteFile(filepath.Join(repo, "bad_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "decode claims.event") {
		t.Fatalf("RunGoTest() err = %v, want decode claims.event error", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("RunGoTest waited %v after parse error instead of canceling child", elapsed)
	}
}

func TestParseStreamChunkedAttrParts(t *testing.T) {
	t.Parallel()

	payload := `{"base_declared_status":"implemented","claim_id":"PART-1","declared_status":"implemented","id_explicit":true,"module_slug":"part","module_title":"Part","params":{},"qualname":"TestPart","reason":null,"records":[],"section":null,"source":{"path":"claim_part_test.go"},"status":"implemented","steps":[],"summary":"","tags":[],"title":"Chunked claim"}`
	mid := len(payload) / 2
	p1 := "1/2:" + payload[:mid]
	p2 := "2/2:" + payload[mid:]
	attrLine := func(val string) string {
		esc := strings.ReplaceAll(strings.ReplaceAll(val, `\`, `\\`), `"`, `\"`)
		return `{"Action":"attr","Package":"example.com/part","Test":"TestPart","Key":"` + model.AttrPartName + `","Value":"` + esc + `"}`
	}

	t.Run("valid multi-part event reassembles", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/part"}`,
			`{"Action":"run","Package":"example.com/part","Test":"TestPart"}`,
			attrLine(p1),
			attrLine(p2),
			`{"Action":"pass","Package":"example.com/part","Test":"TestPart"}`,
			`{"Action":"pass","Package":"example.com/part"}`,
		}, "\n") + "\n"
		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream(chunked) error: %v", err)
		}
		if len(res.Events) != 1 || res.Events[0].ClaimID != "PART-1" {
			t.Fatalf("Events = %+v, want [PART-1]", res.Events)
		}
	})

	for _, tc := range []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "out of order", parts: []string{p2, p1}, want: "without part 1"},
		{name: "wrong next index", parts: []string{p1, "3/2:x"}, want: "out-of-range"},
		{name: "mismatched total", parts: []string{p1, "2/3:x"}, want: "mismatched"},
		{name: "overlapping stream", parts: []string{p1, p1}, want: "overlapping"},
		{name: "incomplete stream", parts: []string{p1}, want: "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lines := make([]string, 0, len(tc.parts)+4)
			lines = append(lines,
				`{"Action":"start","Package":"example.com/part"}`,
				`{"Action":"run","Package":"example.com/part","Test":"TestPart"}`,
			)
			for _, pt := range tc.parts {
				lines = append(lines, attrLine(pt))
			}
			lines = append(lines,
				`{"Action":"pass","Package":"example.com/part","Test":"TestPart"}`,
				`{"Action":"pass","Package":"example.com/part"}`,
			)
			_, err := runner.ParseStream(t.Context(), strings.NewReader(strings.Join(lines, "\n")), "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseStream(%s) err = %v, want %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestParseStreamEventAndAttrBounds(t *testing.T) {
	t.Parallel()

	t.Run("rejects excessive concurrent attr part streams", func(t *testing.T) {
		t.Parallel()
		var b strings.Builder
		b.WriteString(`{"Action":"start","Package":"example.com/flood"}` + "\n")
		for i := range 1026 {
			b.WriteString(`{"Action":"attr","Package":"example.com/flood","Test":"T`)
			b.WriteString(strconv.Itoa(i))
			b.WriteString(`","Key":"` + model.AttrPartName + `","Value":"1/2:x"}` + "\n")
		}
		if _, err := runner.ParseStream(t.Context(), strings.NewReader(b.String()), ""); err == nil || !strings.Contains(err.Error(), "too many concurrent") {
			t.Fatalf("expected concurrent attrPart limit error, got %v", err)
		}
	})

	t.Run("rejects excessive total stream events", func(t *testing.T) {
		t.Parallel()
		line := []byte(`{"Action":"output","Package":"example.com/flood","Output":"x\n"}` + "\n")
		r := &repeatLineReader{line: line, remaining: 500_005}
		if _, err := runner.ParseStream(t.Context(), r, ""); err == nil || !strings.Contains(err.Error(), "exceeded") {
			t.Fatalf("expected stream event cap error, got %v", err)
		}
	})
}

type repeatLineReader struct {
	line      []byte
	offset    int
	remaining int
}

func (r *repeatLineReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && r.remaining > 0 {
		copied := copy(p[n:], r.line[r.offset:])
		n += copied
		r.offset += copied
		if r.offset == len(r.line) {
			r.offset = 0
			r.remaining--
		}
	}
	return n, nil
}

func TestRunGoTestArgOrderCustomFlagAndPreviewArgs(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/argorder\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"a", "b"} {
		dir := filepath.Join(repo, "pkg", pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package " + pkg + "_test\n\nimport (\n\t\"flag\"\n\t\"testing\"\n)\n\nvar customFlag = flag.String(\"custom\", \"\", \"custom flag\")\n\nfunc Test" + strings.ToUpper(pkg) + "(t *testing.T) {\n\tif *customFlag != \"ok\" {\n\t\tt.Fatalf(\"custom=%q, want ok\", *customFlag)\n\t}\n}\n"
		if err := os.WriteFile(filepath.Join(dir, pkg+"_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, []string{"-custom=ok"}, nil)
	if err != nil {
		t.Fatalf("RunGoTest(custom flag) error: %v", err)
	}
	if res.HasFailure || len(res.PackagesPassed) != 2 {
		t.Fatalf("expected both packages to pass with -custom=ok, got HasFailure=%v passed=%v failed=%v", res.HasFailure, res.PackagesPassed, res.PackagesFailed)
	}

	// Preview-style -args after package pattern must deliver trailing args to the test binary.
	argsDir := filepath.Join(repo, "pkg", "args")
	if err := os.MkdirAll(argsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsSrc := "package args_test\n\nimport (\n\t\"flag\"\n\t\"slices\"\n\t\"testing\"\n)\n\nfunc TestArgs(t *testing.T) {\n\tif !slices.Equal(flag.Args(), []string{\"foo\"}) {\n\t\tt.Fatalf(\"args=%v, want [foo]\", flag.Args())\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(argsDir, "args_test.go"), []byte(argsSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	argsRes, err := runner.RunGoTest(t.Context(), repo, []string{"./pkg/args"}, []string{"-args", "foo"}, nil)
	if err != nil {
		t.Fatalf("RunGoTest(-args foo) error: %v", err)
	}
	if argsRes.HasFailure || len(argsRes.PackagesPassed) != 1 {
		t.Fatalf("expected ./pkg/args to pass with -args foo, got HasFailure=%v passed=%v", argsRes.HasFailure, argsRes.PackagesPassed)
	}
}

func TestCheckPartialRunTestMainAndOverlay(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))

	t.Run("does not re-run TestMain during scope check", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		goMod := "module example.com/tmcount\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		counter := filepath.Join(repo, "runs.log")
		src := `package tmcount_test

import (
	"os"
	"testing"
	"github.com/fmind/go-claims"
)

func TestMain(m *testing.M) {
	f, err := os.OpenFile(` + "`" + counter + "`" + `, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	_, _ = f.WriteString("run\n")
	_ = f.Close()
	os.Exit(m.Run())
}

func TestClaim(t *testing.T) {
	(claims.Module{Slug: "tmc", Title: "TMC"}).Test(t, claims.Spec{ID: "TMC-1", Title: "Runs once"}, func(c *claims.C) {})
}
`
		if err := os.WriteFile(filepath.Join(repo, "claim_tmc_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err != nil {
			t.Fatalf("CheckPartialRun unexpected err: %v", err)
		}
		data, err := os.ReadFile(counter)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(data), "run\n"); got != 1 {
			t.Fatalf("TestMain executed %d times, want 1", got)
		}
	})

	t.Run("catches TestMain exiting zero before m.Run", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		goMod := "module example.com/tmskip\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package tmskip_test

import (
	"os"
	"testing"
	"github.com/fmind/go-claims"
)

func TestMain(m *testing.M) {
	os.Exit(0)
}

func TestSkippedClaim(t *testing.T) {
	(claims.Module{Slug: "tms", Title: "TMS"}).Test(t, claims.Spec{ID: "TMS-1", Title: "Skipped"}, func(c *claims.C) {})
}
`
		if err := os.WriteFile(filepath.Join(repo, "claim_tms_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), "TestSkippedClaim") {
			t.Fatalf("expected CheckPartialRun to catch skipped TestSkippedClaim, got %v", err)
		}
	})

	t.Run("honors relative -overlay file", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		goMod := "module example.com/ovl\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		orig := `package ovl_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBase(t *testing.T) {
	(claims.Module{Slug: "ovl", Title: "Ovl"}).Test(t, claims.Spec{ID: "OVL-1", Title: "Base"}, func(c *claims.C) {})
}
`
		alt := orig + "\nfunc TestOverlayAdded(t *testing.T) {}\n"
		if err := os.WriteFile(filepath.Join(repo, "claim_ovl_test.go"), []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		altPath := filepath.Join(repo, "alt_test.go.ovl")
		if err := os.WriteFile(altPath, []byte(alt), 0o644); err != nil {
			t.Fatal(err)
		}
		overlayJSON := `{"Replace":{"claim_ovl_test.go":"alt_test.go.ovl"}}`
		if err := os.WriteFile(filepath.Join(repo, "overlay.json"), []byte(overlayJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, []string{"-overlay=overlay.json"}, res, true); err == nil || !strings.Contains(err.Error(), "TestOverlayAdded") {
			t.Fatalf("expected CheckPartialRun with relative -overlay value to detect missing TestOverlayAdded, got %v", err)
		}
	})
}

func TestCheckPartialRunOverlayFromGOFLAGS(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	repo := t.TempDir()
	goMod := "module example.com/ovlgf\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := `package ovlgf_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBase(t *testing.T) {
	(claims.Module{Slug: "ovlgf", Title: "OvlGF"}).Test(t, claims.Spec{ID: "OVLGF-1", Title: "Base"}, func(c *claims.C) {})
}
`
	if err := os.WriteFile(filepath.Join(repo, "claim_ovlgf_test.go"), []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "alt_test.go.ovl"), []byte(orig+"\nfunc TestGFAdded(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "overlay.json"), []byte(`{"Replace":{"claim_ovlgf_test.go":"alt_test.go.ovl"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
	if err != nil {
		t.Fatalf("RunGoTest error: %v", err)
	}
	t.Setenv("GOFLAGS", "-overlay=overlay.json")
	if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), "TestGFAdded") {
		t.Fatalf("expected CheckPartialRun with GOFLAGS=-overlay to detect missing TestGFAdded, got %v", err)
	}
}

func TestValidateGOFLAGSPreservesDeadlineExceeded(t *testing.T) {
	t.Setenv("GOFLAGS", "")
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	err := runner.ValidateGOFLAGS(ctx, t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ValidateGOFLAGS(expired ctx) err = %v, want context.DeadlineExceeded", err)
	}
}

func TestCheckPartialRunAndParseStreamPreserveContextErrors(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	stream := `{"Action":"start","Package":"example.com/ctx"}` + "\n" + `{"Action":"pass","Package":"example.com/ctx"}` + "\n"
	if _, err := runner.ParseStream(ctx, strings.NewReader(stream), ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ParseStream(expired ctx) err = %v, want context.DeadlineExceeded", err)
	}

	res := runner.StreamResult{
		PackagesStarted: []string{"example.com/ctx"},
		PackagesPassed:  []string{"example.com/ctx"},
	}
	if err := runner.CheckPartialRunWithConfig(ctx, t.TempDir(), []string{"./..."}, runner.FullRunConfig{}, res, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CheckPartialRunWithConfig(expired ctx) err = %v, want context.DeadlineExceeded", err)
	}
}

func TestCheckPartialRunClaimTestHygiene(t *testing.T) {
	t.Parallel()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	writeRepo := func(t *testing.T, files map[string]string) string {
		t.Helper()
		repo := t.TempDir()
		goMod := "module example.com/hygiene\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		for rel, content := range files {
			full := filepath.Join(repo, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return repo
	}

	t.Run("rejects direct outer t.TempDir and aliased tb.Fatal inside claim body", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			body    string
			wantErr string
		}{
			{
				name:    "outer t.TempDir",
				body:    `_ = t.TempDir()`,
				wantErr: "direct outer t.TempDir",
			},
			{
				name:    "aliased tb.Log",
				body:    `tb := t; tb.Log("bypass")`,
				wantErr: "outer t reference",
			},
			{
				name:    "nested case outer t.Cleanup",
				body:    `c.Case(claims.Case{Name: "sub"}, func(sub *claims.C) { t.Cleanup(func() {}) })`,
				wantErr: "direct outer t.Cleanup",
			},
			{
				name:    "outer t.Output",
				body:    `_ = t.Output()`,
				wantErr: "direct outer t.Output",
			},
			{
				name:    "outer t.Run",
				body:    `t.Run("bypass", func(t *testing.T) {})`,
				wantErr: "direct outer t.Run",
			},
			{
				name:    "outer t method value",
				body:    `fn := t.Logf; fn("bypass")`,
				wantErr: "direct outer t.Logf",
			},
			{
				name:    "dereferenced outer (*t).TempDir",
				body:    `_ = (*t).TempDir()`,
				wantErr: "outer t reference",
			},
			{
				name:    "nested func(tt *testing.T) bypass",
				body:    `func(tt *testing.T) { tt.Attr("claims.event", "{}") }(t)`,
				wantErr: "outer t reference",
			},
			{
				name:    "testing.TB(t).Attr bypass",
				body:    `testing.TB(t).Attr("claims.event", "{}")`,
				wantErr: "outer t reference",
			},
			{
				name:    "captured t.Output writer",
				body:    `w := t.Output(); _, _ = w.Write([]byte("leak"))`,
				wantErr: "direct outer t.Output",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeRepo(t, map[string]string{
					"claim_bad_test.go": `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBad(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-1", Title: "Bad"}, func(c *claims.C) {
		` + tc.body + `
	})
}
`,
				})
				res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
				if err != nil {
					t.Fatalf("RunGoTest error: %v", err)
				}
				if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("CheckPartialRun err = %v, want %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("allows helper(c), local testing.TB and inner *testing.T closures, and lexical shadowing of t inside claim body", func(t *testing.T) {
		t.Parallel()
		repo := writeRepo(t, map[string]string{
			"claim_ok_test.go": `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type fakeT struct{}

func (fakeT) Fatal(string) {}

func touchHelper(tb testing.TB) {
	tb.Helper()
}

func runInnerT(fn func(*testing.T)) {
	_ = fn
}

var pkgTBHelper = func(tb testing.TB) string {
	return tb.TempDir()
}

func TestGood(t *testing.T) {
	t.Parallel()
	makeRepo := func(tb testing.TB) string {
		return tb.TempDir()
	}
	(claims.Module{Title: "Good"}).Test(t, claims.Spec{ID: "OK-1", Title: "Good"}, func(c *claims.C) {
		touchHelper(c)
		_ = makeRepo(c)
		_ = pkgTBHelper(c)
		runInnerT(func(t *testing.T) { t.Log("inner synctest-style closure is fine") })
		t := fakeT{}
		t.Fatal("shadowed local is fine")
		_ = c.TempDir()
	})
}
`,
		})
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err != nil {
			t.Fatalf("CheckPartialRun rejected valid helper/closure/shadowing: %v", err)
		}
	})

	t.Run("blocks c.TB access at compile time via unexported testingTB embedding", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			src  string
		}{
			{
				name: "converted (*claims.C)(c).TB",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestBadTB(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-TB", Title: "Bad"}, func(c *claims.C) {
		(*claims.C)(c).TB.Log("bypass")
	})
}
`,
			},
			{
				name: "struct helper c.TB",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type box struct{ c *claims.C }

func (b box) leak() { b.c.TB.Log("leak") }

func TestBadBoxTB(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-BOX", Title: "Bad"}, func(c *claims.C) {
		box{c: c}.leak()
	})
}
`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeRepo(t, map[string]string{"claim_bad_test.go": tc.src})
				res, _ := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
				if !res.HasBuildFailure || !strings.Contains(res.FailureSummary, "TB undefined") {
					t.Fatalf("expected compile-time TB undefined build failure, got hasBuild=%v summary=%q", res.HasBuildFailure, res.FailureSummary)
				}
			})
		}
	})

	t.Run("rejects plain Test* in claim_*_test.go even in non-importing subpackage", func(t *testing.T) {
		t.Parallel()
		repo := writeRepo(t, map[string]string{
			"claim_root_test.go": `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestRootClaim(t *testing.T) {
	(claims.Module{Title: "Root"}).Test(t, claims.Spec{ID: "ROOT-1", Title: "Root"}, func(c *claims.C) {})
}
`,
			"sub/sub.go": `package sub

func One() int { return 1 }
`,
			"sub/claim_plain_test.go": `package sub_test

import "testing"

func TestPlainUnclaimed(t *testing.T) {}
`,
		})
		res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest error: %v", err)
		}
		if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), "TestPlainUnclaimed") {
			t.Fatalf("CheckPartialRun err = %v, want TestPlainUnclaimed unclaimed error", err)
		}
	})

	t.Run("rejects simple aliases, LHS/map-key outer t calls, and aliased or parenthesized unclaimed Test* functions", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			src     string
			wantErr string
		}{
			{
				name: "chained local alias and paren-wrapped method value",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestAlias(t *testing.T) {
	f1 := (t.TempDir)
	f2 := f1
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-AL", Title: "Bad"}, func(c *claims.C) {
		_ = f2()
	})
}
`,
				wantErr: "captured outer testing.TempDir",
			},
			{
				name: "pre-claim t.Output() handle captured and written inside claim",
				src: `package hygiene_test

import (
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

func TestOutputCapture(t *testing.T) {
	w := t.Output()
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-OUT", Title: "Bad"}, func(c *claims.C) {
		_, _ = fmt.Fprintln(w, "secret")
	})
}
`,
				wantErr: "captured outer testing.Output",
			},
			{
				name: "assignment LHS index expression using outer t.TempDir",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestLHSOuterT(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-LHS", Title: "Bad"}, func(c *claims.C) {
		files := map[string]string{}
		files[t.TempDir()] = "cfg"
	})
}
`,
				wantErr: "direct outer t.TempDir",
			},
			{
				name: "named map literal (claims.Params) key using outer t.TempDir",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestParamsKeyOuterT(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-KEY", Title: "Bad"}, func(c *claims.C) {
		_ = claims.Params{t.TempDir(): "ok"}
	})
}
`,
				wantErr: "direct outer t.TempDir",
			},
			{
				name: "range LHS index expression using outer t.TempDir",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestRangeLHSOuterT(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-RNG", Title: "Bad"}, func(c *claims.C) {
		seen := map[string]int{}
		for seen[t.TempDir()] = range []int{1} {
		}
	})
}
`,
				wantErr: "direct outer t.TempDir",
			},
			{
				name: "elided nested map literal key using outer t.TempDir",
				src: `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestElidedMapKeyOuterT(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "BAD-ELIDED", Title: "Bad"}, func(c *claims.C) {
		_ = map[string]map[string]int{"a": {t.TempDir(): 1}}
	})
}
`,
				wantErr: "direct outer t.TempDir",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeRepo(t, map[string]string{
					"claim_bad_test.go": tc.src,
				})
				res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
				if err != nil {
					t.Fatalf("RunGoTest error: %v", err)
				}
				if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("CheckPartialRun err = %v, want %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("audits non-test helper packages importing go-claims and accepts lowercase overlay replace plus -workfile", func(t *testing.T) {
		t.Parallel()
		// 1. Non-test helper package importing go-claims is audited for outer t bypasses.
		helperRepo := writeRepo(t, map[string]string{
			"testutil/helper.go": `package testutil

import (
	"testing"
	"github.com/fmind/go-claims"
)

func RunBad(t *testing.T) {
	(claims.Module{Title: "Helper"}).Test(t, claims.Spec{ID: "HLP-1", Title: "Helper bypass"}, func(c *claims.C) {
		_ = t.TempDir()
	})
}
`,
			"claim_use_test.go": `package hygiene_test

import (
	"testing"
	"example.com/hygiene/testutil"
)

func TestUseHelper(t *testing.T) {
	testutil.RunBad(t)
}
`,
		})
		res, err := runner.RunGoTest(t.Context(), helperRepo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest(helperRepo) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), helperRepo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), "direct outer t.TempDir") {
			t.Fatalf("expected non-test helper package bypass error, got: %v", err)
		}

		// 2. Lowercase "replace" key in -overlay JSON works cleanly.
		ovRepo := writeRepo(t, map[string]string{
			"claim_ov_test.go": `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestOv(t *testing.T) {
	(claims.Module{Title: "Ov"}).Test(t, claims.Spec{ID: "OV-1", Title: "Overlay"}, func(c *claims.C) {})
}
`,
		})
		replacementSrc := filepath.Join(ovRepo, "overlay_bad.go.txt")
		badContent := `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

func TestOv(t *testing.T) {
	(claims.Module{Title: "Ov"}).Test(t, claims.Spec{ID: "OV-1", Title: "Overlay"}, func(c *claims.C) {
		_ = t.TempDir()
	})
}
`
		if err := os.WriteFile(replacementSrc, []byte(badContent), 0o644); err != nil {
			t.Fatal(err)
		}
		overlayJSON := filepath.Join(ovRepo, "overlay.json")
		ovPayload := `{"replace":{` + strconv.Quote(filepath.Join(ovRepo, "claim_ov_test.go")) + `:` + strconv.Quote(replacementSrc) + `}}`
		if err := os.WriteFile(overlayJSON, []byte(ovPayload), 0o644); err != nil {
			t.Fatal(err)
		}
		extra := []string{"-overlay=" + overlayJSON}
		ovRes, err := runner.RunGoTest(t.Context(), ovRepo, []string{"./..."}, extra, nil)
		if err != nil {
			t.Fatalf("RunGoTest(overlay) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), ovRepo, []string{"./..."}, extra, ovRes, true); err == nil || !strings.Contains(err.Error(), "direct outer t.TempDir") {
			t.Fatalf("expected lowercase replace overlay hygiene failure, got: %v", err)
		}

		// 3. -workfile is accepted and forwarded cleanly by ParseFullRunArgs.
		parsed, err := runner.ParseFullRunArgs([]string{"-workfile=custom.work", "-tags=integration"})
		if err != nil {
			t.Fatalf("ParseFullRunArgs(-workfile) error: %v", err)
		}
		if !slices.Contains(parsed.BuildFlags, "-workfile=custom.work") {
			t.Fatalf("expected -workfile forwarded in BuildFlags, got %v", parsed.BuildFlags)
		}
	})

	t.Run("avoids false positives on unrelated unit-test .Case/.Test helpers and call args while catching claims.C alias, comma-ok, and type-switch", func(t *testing.T) {
		t.Parallel()
		okRepo := writeRepo(t, map[string]string{
			"unit_test.go": `package hygiene_test

import "testing"

type fakeSuite struct{}
type fakeEnv struct{ URL string }

func (fakeSuite) Case(_ string, fn func(*fakeEnv)) { fn(&fakeEnv{URL: "http://example.invalid"}) }
func startServer(_ func(string, ...any)) fakeEnv   { return fakeEnv{URL: "http://example.invalid"} }

func TestNormalUnitSuiteCaseAllowed(t *testing.T) {
	var suite fakeSuite
	suite.Case("empty", func(env *fakeEnv) {
		if env.URL == "" {
			t.Fatal("missing url")
		}
	})
}
`,
			"claim_r2_ok_test.go": `package hygiene_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type task struct{ out int }
func (task) Run() {}
func newTask() (task, error) { return task{out: 1}, nil }

func TestR2Allowed(t *testing.T) {
	out := t.Output()
	_ = out
	srv := startServer(t.Logf)
	(claims.Module{Title: "R2OK"}).Test(t, claims.Spec{ID: "R2-OK", Title: "Allowed idioms"}, func(c *claims.C) {
		_ = srv.URL
		t, err := newTask()
		if err != nil {
			c.Fatal(err)
		}
		t.Run()
		_ = t.out
		_ = task{out: 2}
		assertOK := func(tb testing.TB, e error) {
			tb.Helper()
			if e != nil {
				tb.Fatal(e)
			}
		}
		assertOK(c, nil)
	})
}
`,
		})
		okRes, err := runner.RunGoTest(t.Context(), okRepo, []string{"./..."}, nil, nil)
		if err != nil {
			t.Fatalf("RunGoTest(okRepo) error: %v", err)
		}
		if err := checkPartialRun(t.Context(), okRepo, []string{"./..."}, nil, okRes, true); err != nil {
			t.Fatalf("CheckPartialRun falsely rejected valid idioms: %v", err)
		}

		for _, tc := range []struct {
			name    string
			src     string
			wantErr string
		}{
			{
				name: "testing.T type alias bypass",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type myT = *testing.T
func runAliasClaim(t myT) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-0", Title: "Bad"}, func(c *claims.C) { t.Log("leak") })
}
func TestAliasT(t *testing.T) { runAliasClaim(t) }
`,
				wantErr: "direct outer t.Log",
			},
			{
				name: "passing outer t to helper",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func leakHelper(tb testing.TB) { tb.Log("leak") }
func TestHelperPass(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-H", Title: "Bad"}, func(c *claims.C) { leakHelper(t) })
}
`,
				wantErr: "outer t reference",
			},
			{
				name: "claims.C type alias bypass",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type myC = claims.C
func TestAliasC(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-1", Title: "Bad"}, func(c *myC) { t.Log("leak") })
}
`,
				wantErr: "direct outer t.Log",
			},
			{
				name: "comma-ok type assertion bypass",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCommaOK(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-2", Title: "Bad"}, func(c *claims.C) {
		tb, _ := any(t).(*testing.T)
		tb.Log("leak")
	})
}
`,
				wantErr: "outer t reference",
			},
			{
				name: "nested block reassignment of outer capture var",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestBlockAssign(t *testing.T) {
	var leak func(...any)
	{
		leak = t.Log
	}
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-3", Title: "Bad"}, func(c *claims.C) { leak("x") })
}
`,
				wantErr: "captured outer testing.Log",
			},
			{
				name: "type switch binding testing.T",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestTypeSwitchT(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-9", Title: "Bad"}, func(c *claims.C) {
		switch tb := any(t).(type) {
		case *testing.T:
			tb.Log("leak")
		}
	})
}
`,
				wantErr: "outer t reference",
			},
			{
				name: "local func(*testing.T) closure wrapper bypass",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestLocalClosureWrap(t *testing.T) {
	run := func(tt *testing.T) {
		(claims.Module{Title: "Bad"}).Test(tt, claims.Spec{ID: "B-10", Title: "Bad"}, func(c *claims.C) {
			_ = tt.TempDir()
		})
	}
	run(t)
}
`,
				wantErr: "direct outer tt.TempDir",
			},
			{
				name: "package-level var func(*testing.T) bypass",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
var runPkgClaim = func(tt *testing.T) {
	(claims.Module{Title: "Bad"}).Test(tt, claims.Spec{ID: "B-11", Title: "Bad"}, func(c *claims.C) {
		tt.Log("leak")
	})
}
func TestPkgVarWrap(t *testing.T) { runPkgClaim(t) }
`,
				wantErr: "direct outer tt.Log",
			},
			{
				name: "pre-claim closure capturing outer t",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedClosure(t *testing.T) {
	leak := func() { t.Log("secret") }
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-12", Title: "Bad"}, func(c *claims.C) {
		leak()
	})
}
`,
				wantErr: "captured outer testing.Log",
			},
			{
				name: "pre-claim testing.TB(t) conversion",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestTBConversion(t *testing.T) {
	tb := testing.TB(t)
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-13", Title: "Bad"}, func(c *claims.C) {
		tb.Log("secret")
	})
}
`,
				wantErr: "direct outer tb.Log",
			},
			{
				name: "pre-claim closure with if-init shadowing followed by outer t leak",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestIfInitShadowLeak(t *testing.T) {
	leak := func() {
		if t := 1; t > 0 {
			_ = t
		}
		t.Log("bypass")
	}
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-14", Title: "Bad"}, func(c *claims.C) {
		leak()
	})
}
`,
				wantErr: "captured outer testing.Log",
			},
			{
				name: "pre-claim type assertion and comma-ok assertion",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestTypeAssertBypass(t *testing.T) {
	tb := any(t)
	tt, ok := tb.(*testing.T)
	_ = ok
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-15", Title: "Bad"}, func(c *claims.C) {
		tt.Log("bypass")
	})
}
`,
				wantErr: "direct outer tt.Log",
			},
			{
				name: "pre-claim captured method and writer interface conversions",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedInterfaceConversion(t *testing.T) {
	w := interface{ Write([]byte) (int, error) }(t.Output())
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-16", Title: "Bad"}, func(c *claims.C) {
		_, _ = w.Write([]byte("bypass"))
	})
}
`,
				wantErr: "captured outer testing.Output",
			},
			{
				name: "pre-claim struct literal capturing outer t",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedStructLit(t *testing.T) {
	env := &struct{ tb testing.TB }{tb: t}
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-17", Title: "Bad"}, func(c *claims.C) {
		env.tb.Log("bypass")
	})
}
`,
				wantErr: "value capturing outer testing handle",
			},
			{
				name: "pre-claim slice literal capturing outer t",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedSliceLit(t *testing.T) {
	ts := []*testing.T{t}
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-18", Title: "Bad"}, func(c *claims.C) {
		ts[0].Log("bypass")
	})
}
`,
				wantErr: "value capturing outer testing handle",
			},
			{
				name: "pre-claim pointer to outer t",
				src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedPtrToT(t *testing.T) {
	tp := &t
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-19", Title: "Bad"}, func(c *claims.C) {
		_ = (*tp).TempDir()
	})
}
`,
				wantErr: "value capturing outer testing handle",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				repo := writeRepo(t, map[string]string{"claim_r2_bad_test.go": tc.src})
				res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
				if err != nil {
					t.Fatalf("RunGoTest(%s) error: %v", tc.name, err)
				}
				if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("CheckPartialRun(%s) err = %v, want %q", tc.name, err, tc.wantErr)
				}
			})
		}

		// Pre-claim closure that shadows t via range variable or named return must NOT false-positive.
		t.Run("range and named-return shadowed pre-claim closures accepted", func(t *testing.T) {
			t.Parallel()
			src := `package hygiene_test
import ("testing"; "time"; "github.com/fmind/go-claims")
func TestRangeShadowClosureOK(t *testing.T) {
	tags := []string{"a", "b"}
	checkTags := func() int {
		n := 0
		for _, t := range tags {
			n += len(t)
		}
		return n
	}
	namedRet := func() (t string) {
		t = "ok"
		return t
	}
	cfg := struct{ t string }{t: "ok"}
	preRows := func() int {
		rows := []struct{ name string; t time.Duration }{{name: "fast", t: time.Second}}
		return len(rows)
	}
	(claims.Module{Title: "Good"}).Test(t, claims.Spec{ID: "G-1", Title: "Good"}, func(c *claims.C) {
		cases := []struct {
			name string
			t    time.Duration
		}{
			{name: "fast", t: time.Second},
		}
		byName := map[string]struct{ t int }{"a": {t: 1}}
		type namedBox struct{ t int }
		nb := namedBox{t: 2}
		type item struct{ t string }
		items := func(xs []item) int { return len(xs) }
		_ = items([]item{{t: "ok"}})
		type list[T any] []T
		genericItems := list[item]{{t: "ok"}}
		type box[T any] struct{ t T }
		genericBoxes := []box[int]{{t: 1}}
		buf := make([]struct{ t int }, 1)
		var checker any = struct{}{}
		_, _ = checker.(interface{ M(t int) })
		var fn func(t int)
		_ = fn
		if checkTags() != 2 || namedRet() != "ok" || cfg.t != "ok" || preRows() != 1 || len(cases) != 1 || byName["a"].t != 1 || nb.t != 2 || len(genericItems) != 1 || len(genericBoxes) != 1 || len(buf) != 1 {
			c.Fatal("unexpected")
		}
	})
}
`
			repo := writeRepo(t, map[string]string{"claim_r2_good_test.go": src})
			res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
			if err != nil {
				t.Fatalf("RunGoTest error: %v", err)
			}
			if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err != nil {
				t.Fatalf("CheckPartialRun false positive on range/named-return/composite-type shadowed cases: %v", err)
			}
		})

		t.Run("dead-branch reassignment cannot clear outer t taint", func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name    string
				src     string
				wantErr string
			}{
				{
					name: "dead branch clears outer t inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestClearInsideClaim(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-CLR1", Title: "Bad"}, func(c *claims.C) {
		if false {
			t = nil
		}
		t.Log("raw")
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "dead branch clears alias before claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestClearAliasBeforeClaim(t *testing.T) {
	tt := t
	if false {
		tt = nil
	}
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-CLR2", Title: "Bad"}, func(c *claims.C) {
		tt.Log("raw")
	})
}
`,
					wantErr: "direct outer tt.Log",
				},
				{
					name: "range assign clears outer t inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestRangeAssignInsideClaim(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-CLR3", Title: "Bad"}, func(c *claims.C) {
		var items []*testing.T
		for _, t = range items {
			_ = t
		}
		t.Log("raw")
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "elided map composite literal key inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestElidedMapKeyInsideClaim(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-MAP1", Title: "Bad"}, func(c *claims.C) {
		for k := range ([]map[*testing.T]int{{t: 1}})[0] {
			k.Log("raw")
		}
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "elided generic map slice key inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type gm[K comparable, V any] map[K]V
func TestElidedGenericMapSliceKey(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-GMAP1", Title: "Bad"}, func(c *claims.C) {
		_ = []gm[*testing.T, string]{{t: "raw"}}
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "elided generic slice of map key inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type list[T any] []T
func TestElidedGenericSliceMapKey(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-GMAP2", Title: "Bad"}, func(c *claims.C) {
		_ = list[map[*testing.T]int]{{t: 1}}
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "direct generic map key inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type gm[K comparable, V any] map[K]V
func TestDirectGenericMapKey(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-GMAP3", Title: "Bad"}, func(c *claims.C) {
		_ = gm[*testing.T, int]{t: 1}
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "named map composite literal key inside claim",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
type tMap map[*testing.T]int
func TestNamedMapKeyInsideClaim(t *testing.T) {
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-MAP2", Title: "Bad"}, func(c *claims.C) {
		for k := range (tMap{t: 1}) {
			k.Log("raw")
		}
	})
}
`,
					wantErr: "outer t reference",
				},
				{
					name: "captured upgraded to testing.T preserves method tracking",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestCapturedUpgradeToTesting(t *testing.T) {
	var x any = t.Log
	x = t
	fn := x.(*testing.T).Log
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-UPG", Title: "Bad"}, func(c *claims.C) {
		fn("raw")
	})
}
`,
					wantErr: "captured outer testing.Log",
				},
				{
					name: "same-scope comma-ok redeclaration cannot clear outer t",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestSameScopeRedeclareCannotClear(t *testing.T) {
	m := map[int]*testing.T{0: t}
	t, ok := m[0]
	_ = ok
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-REDECL", Title: "Bad"}, func(c *claims.C) {
		t.Log("raw")
	})
}
`,
					wantErr: "direct outer t.Log",
				},
				{
					name: "range loop over tainted slice propagates taint",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestRangeSlicePropagatesTaint(t *testing.T) {
	for _, tt := range []*testing.T{t} {
		(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-RNG", Title: "Bad"}, func(c *claims.C) {
			tt.Log("raw")
		})
	}
}
`,
					wantErr: "capturing outer testing handle",
				},
				{
					name: "struct field assignment and channel send propagate taint",
					src: `package hygiene_test
import ("testing"; "github.com/fmind/go-claims")
func TestFieldAndChanPropagateTaint(t *testing.T) {
	var box struct{ h *testing.T }
	box.h = t
	ch := make(chan *testing.T, 1)
	ch <- box.h
	tt := <-ch
	(claims.Module{Title: "Bad"}).Test(t, claims.Spec{ID: "B-CHAN", Title: "Bad"}, func(c *claims.C) {
		tt.Log("raw")
	})
}
`,
					wantErr: "capturing outer testing handle",
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					repo := writeRepo(t, map[string]string{"claim_taint_bad_test.go": tc.src})
					res, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, nil, nil)
					if err != nil {
						t.Fatalf("RunGoTest(%s) error: %v", tc.name, err)
					}
					if err := checkPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("CheckPartialRun(%s) err = %v, want %q", tc.name, err, tc.wantErr)
					}
				})
			}
		})
	})
}

func TestParseStreamCapturesCoverageAndBoundedScrubbedDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("extracts deterministic sorted coverage lines from standalone and ok-summary events", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/z"}`,
			`{"Action":"output","Package":"example.com/z","Output":"coverage: 91.5% of statements\n"}`,
			`{"Action":"pass","Package":"example.com/z","Elapsed":0.01}`,
			`{"Action":"start","Package":"example.com/a"}`,
			`{"Action":"output","Package":"example.com/a","Output":"ok  \texample.com/a\t0.02s\tcoverage: 64.0% of statements\n"}`,
			`{"Action":"pass","Package":"example.com/a","Elapsed":0.02}`,
		}, "\n") + "\n"

		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		want := []string{
			"example.com/a\tcoverage: 64.0% of statements",
			"example.com/z\tcoverage: 91.5% of statements",
		}
		if !slices.Equal(res.Coverage, want) {
			t.Fatalf("Coverage = %v, want %v", res.Coverage, want)
		}
		if res.Diagnostics != "" {
			t.Fatalf("expected empty Diagnostics on passing run, got %q", res.Diagnostics)
		}
	})

	t.Run("captures failing test logs, race detector output, and build errors while excluding passing tests and scrubbing paths/DSNs", func(t *testing.T) {
		t.Parallel()
		repoRoot := filepath.Join(t.TempDir(), "myrepo")
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/app"}`,
			`{"Action":"run","Package":"example.com/app","Test":"TestPass"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestPass","Output":"    pass_test.go:10: secret-passing-noise\n"}`,
			`{"Action":"pass","Package":"example.com/app","Test":"TestPass"}`,
			`{"Action":"run","Package":"example.com/app","Test":"TestRaceAndDiff"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"=== ATTR  TestRaceAndDiff claims.event {\"secret\":\"ignore\","}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"\"continuation\":\"attr-payload-chunk\"}\n"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"==================\n"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"WARNING: DATA RACE\n"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"Write at 0x00c0001 by goroutine 7:\n"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"  ` + filepath.ToSlash(filepath.Join(repoRoot, "race_test.go")) + `:42\n"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"    diff_test.go:18: connect postgres://user:synth-pw@db.example/app failed\n","OutputType":"error"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestRaceAndDiff","Output":"    --- want\n    +++ got\n","OutputType":"error"}`,
			`{"Action":"fail","Package":"example.com/app","Test":"TestRaceAndDiff"}`,
			`{"Action":"fail","Package":"example.com/app"}`,
		}, "\n") + "\n"

		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), repoRoot)
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		if !res.HasFailure {
			t.Fatal("expected HasFailure")
		}
		if !strings.Contains(res.FailureSummary, "WARNING: DATA RACE") {
			t.Errorf("FailureSummary = %q, want WARNING: DATA RACE", res.FailureSummary)
		}
		for _, want := range []string{
			"WARNING: DATA RACE",
			"Write at 0x00c0001 by goroutine 7:",
			"race_test.go:42",
			"postgres://***@db.example/app",
			"--- want",
			"+++ got",
		} {
			if !strings.Contains(res.Diagnostics, want) {
				t.Errorf("Diagnostics missing %q:\n%s", want, res.Diagnostics)
			}
		}
		for _, forbid := range []string{"secret-passing-noise", "=== ATTR", "attr-payload-chunk", "synth-pw", repoRoot} {
			if strings.Contains(res.Diagnostics, forbid) {
				t.Errorf("Diagnostics unexpectedly contains %q:\n%s", forbid, res.Diagnostics)
			}
		}
	})

	t.Run("captures build-output errors and crash/timeout stacks with package-only fail", func(t *testing.T) {
		t.Parallel()
		repoRoot := filepath.Join(t.TempDir(), "myrepo")
		buildStream := strings.Join([]string{
			`{"Action":"build-output","ImportPath":"example.com/broken","Output":"# example.com/broken\n"}`,
			`{"Action":"build-output","ImportPath":"example.com/broken","Output":"` + filepath.ToSlash(filepath.Join(repoRoot, "broken.go")) + `:7:2: undefined: MissingSym\n"}`,
			`{"Action":"build-fail","ImportPath":"example.com/broken"}`,
		}, "\n") + "\n"
		buildRes, err := runner.ParseStream(t.Context(), strings.NewReader(buildStream), repoRoot)
		if err != nil {
			t.Fatalf("ParseStream(build-fail) error: %v", err)
		}
		if !buildRes.HasBuildFailure || !strings.Contains(buildRes.Diagnostics, "broken.go:7:2: undefined: MissingSym") || strings.Contains(buildRes.Diagnostics, repoRoot) {
			t.Fatalf("unexpected build Diagnostics (HasBuildFailure=%v):\n%s", buildRes.HasBuildFailure, buildRes.Diagnostics)
		}

		// Goroutine panic or timeout emits test-scoped stack lines with only package-level fail.
		crashStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/crash"}`,
			`{"Action":"run","Package":"example.com/crash","Test":"TestGoroutinePanic"}`,
			`{"Action":"output","Package":"example.com/crash","Test":"TestGoroutinePanic","Output":"panic: test timed out after 5s\n"}`,
			`{"Action":"output","Package":"example.com/crash","Test":"TestGoroutinePanic","Output":"goroutine 19 [running]:\n"}`,
			`{"Action":"fail","Package":"example.com/crash"}`,
		}, "\n") + "\n"
		crashRes, err := runner.ParseStream(t.Context(), strings.NewReader(crashStream), repoRoot)
		if err != nil {
			t.Fatalf("ParseStream(crash) error: %v", err)
		}
		for _, want := range []string{"--- FAIL: example.com/crash.TestGoroutinePanic", "panic: test timed out after 5s", "goroutine 19 [running]:"} {
			if !strings.Contains(crashRes.Diagnostics, want) {
				t.Fatalf("crash Diagnostics missing %q:\n%s", want, crashRes.Diagnostics)
			}
		}
	})

	t.Run("handles newline-only attr terminators, mixed multi-line chunks, and hostile identifiers", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/edge"}`,
			`{"Action":"run","Package":"example.com/edge","Test":"TestAttrEdge"}`,
			// Split immediately before trailing newline: chunk 2 is solely "\n".
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"=== ATTR TestAttrEdge claims.event {\"a\":1}"}`,
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"\n"}`,
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"    after_nl_test.go:11: real failure after newline terminator\n","OutputType":"error"}`,
			// Mixed multi-line chunk ending with unterminated === ATTR followed by continuation containing fake panic.
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"    before_attr_test.go:12: kept log line\n=== ATTR TestAttrEdge claims.event {\"x\":\""}`,
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"panic: leaked-attr-continuation\"}\n"}`,
			// Mixed multi-line chunk starting with === ATTR followed by real error line.
			`{"Action":"output","Package":"example.com/edge","Test":"TestAttrEdge","Output":"=== ATTR TestAttrEdge claims.event {}\n    after_attr_test.go:13: kept trailing error\n"}`,
			`{"Action":"fail","Package":"example.com/edge","Test":"TestAttrEdge"}`,
			// Hostile ANSI + DSN in package/test identifiers must be scrubbed in Coverage, FailedTests, and Diagnostics.
			`{"Action":"output","Package":"example.com/\u001b[31mhttps://u:pw@host/pkg","Output":"coverage: 50.0% of statements\n"}`,
			`{"Action":"run","Package":"example.com/\u001b[31mhttps://u:pw@host/pkg","Test":"Test\u001b[32mBad"}`,
			`{"Action":"output","Package":"example.com/\u001b[31mhttps://u:pw@host/pkg","Test":"Test\u001b[32mBad","Output":"    bad_test.go:5: boom\n","OutputType":"error"}`,
			`{"Action":"fail","Package":"example.com/\u001b[31mhttps://u:pw@host/pkg","Test":"Test\u001b[32mBad"}`,
			`{"Action":"fail","Package":"example.com/edge"}`,
		}, "\n") + "\n"
		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream(attr edge) error: %v", err)
		}
		for _, want := range []string{
			"after_nl_test.go:11: real failure after newline terminator",
			"before_attr_test.go:12: kept log line",
			"after_attr_test.go:13: kept trailing error",
			"https://***@host/pkg",
		} {
			if !strings.Contains(res.Diagnostics, want) {
				t.Errorf("Diagnostics missing %q:\n%s", want, res.Diagnostics)
			}
		}
		for _, forbid := range []string{"leaked-attr-continuation", "=== ATTR", "\x1b[", "u:pw"} {
			if strings.Contains(res.Diagnostics, forbid) || strings.Contains(strings.Join(res.Coverage, "\n"), forbid) || strings.Contains(strings.Join(res.FailedTests, "\n"), forbid) {
				t.Errorf("output unexpectedly contains %q (diag=%q cov=%v failed=%v)", forbid, res.Diagnostics, res.Coverage, res.FailedTests)
			}
		}
	})

	t.Run("retains multi-line error and log lines starting with package summary prefixes", func(t *testing.T) {
		t.Parallel()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/app"}`,
			`{"Action":"run","Package":"example.com/app","Test":"TestMultiLineDiff"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestMultiLineDiff","Output":"    diff_test.go:20: unexpected output:\n","OutputType":"error"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestMultiLineDiff","Output":"    ok   example.com/sub\n    ?\texample.com/notest\n    coverage: 80.0% of statements\n    PASS\n    === RUN   TestInner\n    --- PASS: TestInner (0.00s)\n","OutputType":"error-continue"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestMultiLineDiff","Output":"    diff_test.go:21: log context:\n","OutputType":"log"}`,
			`{"Action":"output","Package":"example.com/app","Test":"TestMultiLineDiff","Output":"    ok\texample.com/logged\n    --- SKIP: TestSkippedInner (0.00s)\n","OutputType":"log-continue"}`,
			`{"Action":"fail","Package":"example.com/app","Test":"TestMultiLineDiff"}`,
			`{"Action":"output","Package":"example.com/app","Output":"coverage: 12.0% of statements\n"}`,
			`{"Action":"fail","Package":"example.com/app"}`,
		}, "\n") + "\n"
		res, err := runner.ParseStream(t.Context(), strings.NewReader(stream), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		for _, want := range []string{
			"ok   example.com/sub",
			"? example.com/notest",
			"coverage: 80.0% of statements",
			"PASS",
			"=== RUN   TestInner",
			"--- PASS: TestInner (0.00s)",
			"ok example.com/logged",
			"--- SKIP: TestSkippedInner (0.00s)",
		} {
			if !strings.Contains(res.Diagnostics, want) {
				t.Errorf("Diagnostics dropped real error/log line %q:\n%s", want, res.Diagnostics)
			}
		}
		if strings.Contains(res.Diagnostics, "coverage: 12.0% of statements") {
			t.Errorf("Diagnostics should still exclude package-level coverage noise:\n%s", res.Diagnostics)
		}
	})

	t.Run("sanitizes hostile identifiers in IncompletePackages and ParseStream errors and scrubs runGoCmd stderr", func(t *testing.T) {
		t.Parallel()
		hostilePkg := `example.com/\u001b[31mhttps://u:pw@host.invalid/` + strings.Repeat("p", 500)
		hostileTest := `Test\u001b[32m` + strings.Repeat("t", 500)

		incStream := `{"Action":"start","Package":"` + hostilePkg + `"}` + "\n"
		incRes, err := runner.ParseStream(t.Context(), strings.NewReader(incStream), "")
		if err != nil {
			t.Fatalf("ParseStream(incomplete) error: %v", err)
		}
		if len(incRes.IncompletePackages) != 1 {
			t.Fatalf("IncompletePackages = %v, want 1 entry", incRes.IncompletePackages)
		}
		checkErr := runner.CheckPartialRunWithConfig(t.Context(), "", nil, runner.FullRunConfig{}, incRes, false)
		if checkErr == nil {
			t.Fatal("expected incomplete package error")
		}
		for _, got := range []string{incRes.IncompletePackages[0], checkErr.Error()} {
			if strings.Contains(got, "\x1b[") || strings.Contains(got, "u:pw") || len(got) > 512 {
				t.Errorf("unsanitized incomplete package leaked: %q", got)
			}
		}

		// ANSI-only or whitespace-only unfinished packages must still fail closed (never drop from IncompletePackages).
		emptySanitizedStream := `{"Action":"start","Package":"\u001b[31m"}` + "\n" + `{"Action":"start","Package":"   "}` + "\n"
		emptyIncRes, err := runner.ParseStream(t.Context(), strings.NewReader(emptySanitizedStream), "")
		if err != nil {
			t.Fatalf("ParseStream(empty-sanitized incomplete) error: %v", err)
		}
		if len(emptyIncRes.IncompletePackages) == 0 {
			t.Fatal("expected non-empty IncompletePackages for ANSI/whitespace-only unfinished package")
		}
		if err := runner.CheckPartialRunWithConfig(t.Context(), "", nil, runner.FullRunConfig{}, emptyIncRes, false); err == nil {
			t.Fatal("expected CheckPartialRunWithConfig to fail closed on ANSI/whitespace-only unfinished package")
		}

		// More than 5 incomplete packages must be bounded with a (+N more) suffix.
		manyInc := make([]string, 0, 8)
		for i := range 8 {
			manyInc = append(manyInc, "example.com/p"+strconv.Itoa(i))
		}
		manyErr := runner.CheckPartialRunWithConfig(t.Context(), "", nil, runner.FullRunConfig{}, runner.StreamResult{
			PackagesStarted:    manyInc,
			IncompletePackages: manyInc,
		}, false)
		if manyErr == nil || !strings.Contains(manyErr.Error(), "(+3 more)") || strings.Contains(manyErr.Error(), "example.com/p7") {
			t.Fatalf("expected bounded (+3 more) incomplete packages error, got %v", manyErr)
		}

		badPartStream := `{"Action":"attr","Package":"` + hostilePkg + `","Test":"` + hostileTest + `","Key":"claims.event.part","Value":"badheader"}` + "\n"
		if _, err := runner.ParseStream(t.Context(), strings.NewReader(badPartStream), ""); err == nil {
			t.Fatal("expected malformed attr part error")
		} else if strings.Contains(err.Error(), "\x1b[") || strings.Contains(err.Error(), "u:pw") || len(err.Error()) > 1024 {
			t.Errorf("unsanitized attr part error leaked: %q", err.Error())
		}

		badAttrStream := `{"Action":"attr","Package":"` + hostilePkg + `","Test":"` + hostileTest + `","Key":"claims.event","Value":"{badjson"}` + "\n"
		if _, err := runner.ParseStream(t.Context(), strings.NewReader(badAttrStream), ""); err == nil {
			t.Fatal("expected invalid attr json error")
		} else if strings.Contains(err.Error(), "\x1b[") || strings.Contains(err.Error(), "u:pw") || len(err.Error()) > 1024 {
			t.Errorf("unsanitized attr decode error leaked: %q", err.Error())
		}

		// Empty Package or Test in formatTestRef omits stray dots and falls back to <unknown>.
		for _, tc := range []struct {
			name, pkg, test, want, forbid string
		}{
			{"test only", "", "TestOnly", "on TestOnly", "on .TestOnly"},
			{"pkg only", "example.com/only", "", "on example.com/only", "example.com/only."},
			{"both empty", "", "", "on <unknown>", "on ."},
		} {
			s := `{"Action":"attr","Package":"` + tc.pkg + `","Test":"` + tc.test + `","Key":"claims.event.part","Value":"badheader"}` + "\n"
			_, err := runner.ParseStream(t.Context(), strings.NewReader(s), "")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.forbid) {
				t.Errorf("formatTestRef(%s): got %v, want %q without %q", tc.name, err, tc.want, tc.forbid)
			}
		}

		// Hostile multi-KiB duplicate JSON key / unknown record field carrying DSN + repoRoot is scrubbed and bounded.
		secretRoot := t.TempDir()
		hugeKey := "https://" + "admin" + ":" + "synth-wire-pw" + "@db.invalid/" + filepath.ToSlash(secretRoot) + "/" + strings.Repeat("k", 2048)
		for _, payload := range []string{
			`{"params":{"` + hugeKey + `":1,"` + hugeKey + `":2}}`,
			`{"records":[{"` + hugeKey + `":"x"}]}`,
		} {
			escaped := strings.ReplaceAll(payload, `"`, `\"`)
			s := `{"Action":"attr","Package":"example.com/p","Test":"TestWire","Key":"claims.event","Value":"` + escaped + `"}` + "\n"
			_, err := runner.ParseStream(t.Context(), strings.NewReader(s), secretRoot)
			if err == nil {
				t.Fatalf("expected decode error for hostile payload %s", payload[:40])
			}
			if strings.Contains(err.Error(), "synth-wire-pw") || strings.Contains(err.Error(), secretRoot) || len(err.Error()) > 1024 {
				t.Errorf("hostile wire decode error leaked or unbounded (len=%d): %q", len(err.Error()), err.Error())
			}
		}

		brokenRepo := t.TempDir()
		badURI := "https://" + "user" + ":" + "synth-pw" + "@private.invalid/mod"
		if err := os.WriteFile(filepath.Join(brokenRepo, "go.mod"), []byte("module example.com/broken\n\nrequire "+badURI+" v1.0.0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		goErr := runner.CheckPartialRunWithConfig(t.Context(), brokenRepo, []string{"./..."}, runner.FullRunConfig{}, runner.StreamResult{
			PackagesStarted: []string{"example.com/broken"},
			PackagesPassed:  []string{"example.com/broken"},
		}, true)
		if goErr == nil {
			t.Fatal("expected go list error on broken go.mod")
		}
		if strings.Contains(goErr.Error(), "synth-pw") || strings.Contains(goErr.Error(), brokenRepo) {
			t.Errorf("runGoCmd error leaked credentials or host path: %q", goErr.Error())
		}
	})

	t.Run("bounds massive failing test output with truncation marker", func(t *testing.T) {
		t.Parallel()
		lines := make([]string, 0, 204)
		lines = append(lines, `{"Action":"start","Package":"example.com/flood"}`, `{"Action":"run","Package":"example.com/flood","Test":"TestFlood"}`)
		for range 200 {
			lines = append(lines, `{"Action":"output","Package":"example.com/flood","Test":"TestFlood","Output":"    flood_test.go:9: `+strings.Repeat("x", 150)+`\n","OutputType":"error"}`)
		}
		lines = append(lines, `{"Action":"fail","Package":"example.com/flood","Test":"TestFlood"}`, `{"Action":"fail","Package":"example.com/flood"}`)
		res, err := runner.ParseStream(t.Context(), strings.NewReader(strings.Join(lines, "\n")+"\n"), "")
		if err != nil {
			t.Fatalf("ParseStream() error: %v", err)
		}
		if !strings.Contains(res.Diagnostics, "... [truncated]") || len(res.Diagnostics) > 20<<10 {
			t.Fatalf("expected bounded Diagnostics with truncation marker (len=%d):\n%s", len(res.Diagnostics), res.Diagnostics)
		}
	})

	t.Run("scrubs repo root and DSN creds from pre-event go test stderr failures", func(t *testing.T) {
		t.Parallel()
		repoRoot := filepath.Join(t.TempDir(), "secret-workspace-root")
		if err := os.MkdirAll(repoRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoRoot, "go.mod"), []byte("bad_directive https://user:synth-pass@git.example/mod\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := runner.RunGoTest(t.Context(), repoRoot, []string{"./..."}, nil, nil)
		if err == nil {
			t.Fatal("expected pre-event go test failure on malformed go.mod")
		}
		if !strings.Contains(err.Error(), "go.mod:1") {
			t.Fatalf("expected scrubbed go.mod:1 error detail, got: %v", err)
		}
		for _, forbid := range []string{repoRoot, "synth-pass"} {
			if strings.Contains(err.Error(), forbid) {
				t.Fatalf("expected pre-event go test error to scrub %q, got: %v", forbid, err)
			}
		}
	})
}
