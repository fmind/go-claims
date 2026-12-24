package cover_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/fmind/go-claims/internal/cover"
)

func TestValidateOptions(t *testing.T) {
	t.Parallel()
	cases := []cover.Options{
		{MinTotal: -1, MinPackage: 70},
		{MinTotal: 101, MinPackage: 70},
		{MinTotal: 80, MinPackage: -1},
		{MinTotal: 80, MinPackage: 101},
		{MinTotal: 80, MinPackage: 70, BlackboxEnv: "1BAD"},
		{MinTotal: 80, MinPackage: 70, BlackboxEnv: "BAD-NAME"},
	}
	for _, tc := range cases {
		if err := tc.Validate(); err == nil {
			t.Fatalf("expected error for %+v", tc)
		}
	}
	if err := (cover.Options{MinTotal: 80, MinPackage: 70, BlackboxEnv: "GO_CLAIMS_TEST_GOCOVERDIR"}).Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseAndEvaluate(t *testing.T) {
	t.Parallel()
	pkgs, err := cover.ParseCovdataPercent("example.com/mod/b coverage: 90.5% of statements\nexample.com/mod/a coverage: 75.0% of statements\n")
	if err != nil {
		t.Fatal(err)
	}
	total, err := cover.ParseCovdataTotal("example.com/mod/a:1: fn 75.0%\ntotal (statements) 82.8%\n")
	if err != nil {
		t.Fatal(err)
	}
	rep := cover.Evaluate([]string{"example.com/mod/a", "example.com/mod/b"}, pkgs, total, 80, 70, "example.com/mod")
	if !rep.Passed || rep.Lowest.Package != "a" || rep.Total != 82.8 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	failRep := cover.Evaluate([]string{"example.com/mod/a", "example.com/mod/b", "example.com/mod/c"}, pkgs, 79.0, 80, 80, "example.com/mod")
	if failRep.Passed {
		t.Fatalf("expected failing report: %+v", failRep)
	}
	if diff := cmp.Diff([]string{"c"}, failRep.Missing); diff != "" {
		t.Fatalf("missing mismatch (-want +got):\n%s", diff)
	}

	if _, err := cover.ParseCovdataPercent("garbage"); err == nil {
		t.Fatal("expected error for malformed percent line")
	}
	if _, err := cover.ParseCovdataTotal("garbage"); err == nil {
		t.Fatal("expected error for malformed total line")
	}
}

func TestCollectCovDirsNested(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	nested := filepath.Join(root, "sub", "deep")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "covmeta.1"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "covcounters.1"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := cover.CollectCovDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{root, nested}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("CollectCovDirs mismatch (-want +got):\n%s", diff)
	}
}

func TestRunEndToEndOnTempModule(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.go"), []byte("package demo\nfunc Add(a, b int) int { return a + b }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo_test.go"), []byte("package demo\nimport \"testing\"\nfunc TestAdd(t *testing.T) { if Add(1,2) != 3 { t.Fatal() } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	rep, err := cover.Run(t.Context(), cover.Options{
		Root:       dir,
		MinTotal:   80,
		MinPackage: 70,
		Stdout:     &out,
		Stderr:     &errBuf,
	})
	if err != nil {
		t.Fatalf("cover.Run failed: %v (stderr: %s)", err, errBuf.String())
	}
	if !rep.Passed || rep.Total < 100 || !strings.Contains(out.String(), "Coverage: 100.0%") {
		t.Fatalf("unexpected report: %+v out=%q", rep, out.String())
	}
	// Trigger floor failure cleanly to cover failure reporting lines.
	out.Reset()
	errBuf.Reset()
	if _, err := cover.Run(t.Context(), cover.Options{
		Root:       dir,
		MinTotal:   100,
		MinPackage: 100,
		Exclude:    []string{"/nope"},
		Stdout:     &out,
		Stderr:     &errBuf,
	}); err != nil {
		t.Fatalf("expected 100%% coverage to pass, got %v", err)
	}
	if _, err := cover.Run(t.Context(), cover.Options{
		Root:        dir,
		BlackboxEnv: "DEMO_BB_COV",
		MinTotal:    80,
		MinPackage:  70,
	}); err == nil || !strings.Contains(err.Error(), "black-box GOCOVERDIR") {
		t.Fatalf("expected empty blackbox error, got %v", err)
	}
}
