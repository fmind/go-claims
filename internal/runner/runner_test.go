package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
		{"-exec=echo"},
		{"-toolexec=echo"},
		{"-C=/tmp"},
		{"-c"},
		{"-test.c"},
		{"-o=out.test"},
		{"-o", "out.test"},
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

	res, err := runner.ParseStream(strings.NewReader(stream), "")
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
		res, err := runner.ParseStream(strings.NewReader(stream), "")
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
		res, err := runner.ParseStream(strings.NewReader(stream), "")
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

	res, err := runner.ParseStream(strings.NewReader(stream), "")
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

func TestCheckPartialRunStdinNeverInvokesGo(t *testing.T) {
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "go-invoked.log")
	fakeGo := filepath.Join(binDir, "go")
	script := "#!/bin/sh\necho \"$@\" >> " + logFile + "\nexit 99\n"
	if err := os.WriteFile(fakeGo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	res := runner.StreamResult{
		PackagesStarted: []string{"-toolexec=echo"},
		PackagesPassed:  []string{"-toolexec=echo"},
	}
	if reason := runner.CheckPartialRun(t.Context(), t.TempDir(), []string{"./..."}, nil, res, false); reason != "" {
		t.Fatalf("CheckPartialRun(checkModuleScope=false) returned %q, want empty", reason)
	}
	if data, err := os.ReadFile(logFile); err == nil {
		t.Fatalf("CheckPartialRun(stdin mode) invoked go subprocess: %s", string(data))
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
	if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./pkg/a"}, nil, res, true); reason == "" {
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
		if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./pkg/a"}, []string{"-tags=acceptance"}, res, true); !strings.Contains(reason, "example.com/tagged/pkg/b") {
			t.Fatalf("expected CheckPartialRun to report missing pkg/b, got %q", reason)
		}
		allRes, err := runner.RunGoTest(t.Context(), repo, []string{"./..."}, []string{"-tags=acceptance"}, nil)
		if err != nil {
			t.Fatalf("RunGoTest(./...) error: %v", err)
		}
		if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./..."}, []string{"-tags=acceptance"}, allRes, true); reason != "" {
			t.Fatalf("expected CheckPartialRun(./...) with -tags=acceptance to pass, got %q", reason)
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
		if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./pkg/a"}, nil, res, true); reason == "" {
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
	if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./..."}, nil, res, true); reason != "" {
		t.Fatalf("CheckPartialRun falsely rejected TestMain prose: %q", reason)
	}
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
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	_, err := runner.RunGoTest(ctx, repo, []string{"./..."}, nil, nil)
	if err == nil {
		t.Fatal("expected context cancellation error after failure, got nil")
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

		res, err := runner.ParseStream(strings.NewReader(stream), "")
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

	res, err := runner.ParseStream(strings.NewReader(stream), "")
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
	if reason := runner.CheckPartialRun(t.Context(), repo, []string{"./..."}, extra, res, true); reason != "" {
		t.Fatalf("CheckPartialRun(-race -shuffle=on) falsely rejected full run: %q", reason)
	}

	// Running only root package under -race must detect missing //go:build race claim package.
	partialRes, err := runner.RunGoTest(t.Context(), repo, []string{"."}, []string{"-race"}, nil)
	if err != nil {
		t.Fatalf("RunGoTest(. -race) error: %v", err)
	}
	if reason := runner.CheckPartialRun(t.Context(), repo, []string{"."}, []string{"-race"}, partialRes, true); !strings.Contains(reason, "example.com/raceflags/pkg/raceonly") {
		t.Fatalf("CheckPartialRun(. -race) reason = %q, want missing pkg/raceonly", reason)
	}

	// Running root package WITHOUT -race must succeed (pkg/raceonly excluded by build tag).
	noRaceRes, err := runner.RunGoTest(t.Context(), repo, []string{"."}, nil, nil)
	if err != nil {
		t.Fatalf("RunGoTest(.) error: %v", err)
	}
	if reason := runner.CheckPartialRun(t.Context(), repo, []string{"."}, nil, noRaceRes, true); reason != "" {
		t.Fatalf("CheckPartialRun(.) without -race unexpected reason: %q", reason)
	}
}
