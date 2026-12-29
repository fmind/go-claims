package runner_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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
			src := "//go:build acceptance\n\npackage " + pkg + "_test\n\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\n\nfunc Test" + strings.ToUpper(pkg) + "(t *testing.T) {\n\tclaims.Test(t, claims.Spec{Module: claims.Module{Slug: \"" + pkg + "\", Title: \"" + pkg + "\"}, ID: \"" + strings.ToUpper(pkg) + "-1\", Title: \"ok\"}, func(c *claims.C) {})\n}\n"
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
		helper := "package testutil\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\nfunc Run(t *testing.T, id string) {\n\tt.Helper()\n\tclaims.Test(t, claims.Spec{Module: claims.Module{Slug: \"h\", Title: \"H\"}, ID: id, Title: \"ok\"}, func(c *claims.C) {})\n}\n"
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
	claims.Test(t, claims.Spec{
		Module: claims.Module{Slug: "tm", Title: "TM"},
		ID:     "TM-1",
		Title:  "Works with TestMain prose",
	}, func(c *claims.C) {})
}

func TestΩ(t *testing.T) {}
`
	if err := os.WriteFile(filepath.Join(repo, "claim_tm_test.go"), []byte(src), 0o644); err != nil {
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
	claims.Test(t, claims.Spec{
		Module: claims.Module{Slug: "base", Title: "Base"},
		ID:     "BASE-1",
		Title:  "Base claim",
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
	claims.Test(t, claims.Spec{
		Module: claims.Module{Slug: "raceonly", Title: "RaceOnly"},
		ID:     "RACE-1",
		Title:  "Race-only claim",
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
		src := "package " + pkg + "_test\n\nimport (\n\t\"testing\"\n\t\"github.com/fmind/go-claims\"\n)\n\nfunc Test" + strings.ToUpper(pkg) + "(t *testing.T) {\n\tclaims.Test(t, claims.Spec{Module: claims.Module{Slug: \"" + pkg + "\", Title: \"" + pkg + "\"}, ID: \"" + strings.ToUpper(pkg) + "-1\", Title: \"ok\"}, func(c *claims.C) {})\n}\n"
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
	claims.Test(t, claims.Spec{Module: claims.Module{Slug: "tmc", Title: "TMC"}, ID: "TMC-1", Title: "Runs once"}, func(c *claims.C) {})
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
	claims.Test(t, claims.Spec{Module: claims.Module{Slug: "tms", Title: "TMS"}, ID: "TMS-1", Title: "Skipped"}, func(c *claims.C) {})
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
	claims.Test(t, claims.Spec{Module: claims.Module{Slug: "ovl", Title: "Ovl"}, ID: "OVL-1", Title: "Base"}, func(c *claims.C) {})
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
	claims.Test(t, claims.Spec{Module: claims.Module{Slug: "ovlgf", Title: "OvlGF"}, ID: "OVLGF-1", Title: "Base"}, func(c *claims.C) {})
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
