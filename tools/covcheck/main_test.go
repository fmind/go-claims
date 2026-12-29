package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortPackageName(t *testing.T) {
	t.Parallel()

	mod := "github.com/fmind/go-claims"
	if got := shortPackageName(mod, mod); got != "." {
		t.Errorf("shortPackageName(root) = %q, want .", got)
	}
	if got := shortPackageName(mod, mod+"/internal/cli"); got != "internal/cli" {
		t.Errorf("shortPackageName(cli) = %q, want internal/cli", got)
	}
}

func TestCollectCovDirs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dirs, err := collectCovDirs(root)
	if err != nil || len(dirs) != 0 {
		t.Fatalf("collectCovDirs(empty) = (%v, %v), want empty", dirs, err)
	}
	subA := filepath.Join(root, "run-a")
	subB := filepath.Join(root, "nested", "main-b")
	for _, dir := range []string{subA, subB} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "covmeta.1"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "empty-dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := collectCovDirs(root)
	want := []string{subA, subB}
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("collectCovDirs() = (%v, %v), want (%v, nil)", got, err, want)
	}
	if _, err := collectCovDirs(filepath.Join(root, "missing")); err == nil {
		t.Fatal("collectCovDirs(missing) expected error")
	}
}

func TestSummarizeTestJSON(t *testing.T) {
	t.Parallel()

	mod := "github.com/fmind/go-claims"
	raw := []byte(strings.Join([]string{
		`{"Action":"pass","Package":"github.com/fmind/go-claims","Test":"TestA","Elapsed":0.01}`,
		`{"Action":"pass","Package":"github.com/fmind/go-claims","Elapsed":0.12}`,
		`{"Action":"output","Package":"github.com/fmind/go-claims/internal/cli","Output":"boom\n"}`,
		`{"Action":"fail","Package":"github.com/fmind/go-claims/internal/cli","Elapsed":0.25}`,
	}, "\n"))
	var out, errBuf bytes.Buffer
	summarizeTestJSON(mod, raw, false, &out, &errBuf)
	if !strings.Contains(out.String(), "Tests: 1 passed across 1 packages") || !strings.Contains(out.String(), "ok  \t.") {
		t.Fatalf("pass summary unexpected: %q", out.String())
	}
	out.Reset()
	errBuf.Reset()
	summarizeTestJSON(mod, raw, true, &out, &errBuf)
	if !strings.Contains(errBuf.String(), "FAIL\tinternal/cli") || !strings.Contains(errBuf.String(), "boom") {
		t.Fatalf("fail summary unexpected: %q", errBuf.String())
	}
}

func TestParseCovdataOutputs(t *testing.T) {
	t.Parallel()

	pctRaw := "github.com/fmind/go-claims\tcoverage: 88.5% of statements\n\ngithub.com/fmind/go-claims/internal/cli\tcoverage: 91.0% of statements\n"
	pkgs, err := parseCovdataPercent(pctRaw)
	if err != nil || len(pkgs) != 2 || pkgs[0].pct != 88.5 || pkgs[1].pct != 91.0 {
		t.Fatalf("parseCovdataPercent() = (%+v, %v)", pkgs, err)
	}
	for _, bad := range []string{"", "   \n", "not a valid line\n"} {
		if _, err := parseCovdataPercent(bad); err == nil {
			t.Errorf("parseCovdataPercent(%q) expected error", bad)
		}
	}

	funcRaw := "pkg/a.go:1:\tfoo\t100.0%\ntotal\t(statements)\t87.4%\n"
	total, err := parseCovdataTotal(funcRaw)
	if err != nil || total != 87.4 {
		t.Fatalf("parseCovdataTotal() = (%v, %v), want (87.4, nil)", total, err)
	}
	for _, bad := range []string{"", "   \n", "invalid total\n"} {
		if _, err := parseCovdataTotal(bad); err == nil {
			t.Errorf("parseCovdataTotal(%q) expected error", bad)
		}
	}
}

func TestCheckCoverageFloors(t *testing.T) {
	t.Parallel()

	mod := "github.com/fmind/go-claims"
	prod := []string{mod, mod + "/internal/cli"}

	t.Run("passes when all floors met", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		pkgs := []packageCoverage{
			{pkg: prod[0], pct: 85.0},
			{pkg: prod[1], pct: 75.0},
		}
		if err := checkCoverageFloors(mod, prod, pkgs, 82.0, &out, &errBuf); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), "Coverage: 82.0% total") || errBuf.Len() != 0 {
			t.Fatalf("out=%q err=%q", out.String(), errBuf.String())
		}
	})

	t.Run("fails on missing package and low floors", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		pkgs := []packageCoverage{
			{pkg: prod[0], pct: 65.0},
		}
		if err := checkCoverageFloors(mod, prod, pkgs, 65.0, &out, &errBuf); err == nil {
			t.Fatal("expected coverage gate failure")
		}
		for _, want := range []string{"missing for package: internal/cli", "below floor: . is 65.0%", "below floor: total is 65.0%"} {
			if !strings.Contains(errBuf.String(), want) {
				t.Errorf("stderr missing %q: %s", want, errBuf.String())
			}
		}
	})

	t.Run("fails on empty package list", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		if err := checkCoverageFloors(mod, prod, nil, 0, &out, &errBuf); err == nil {
			t.Fatal("expected error for empty package list")
		}
	})
}

func TestListProductionPackagesAndRunErrors(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/covdemo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "demo.go"), []byte("package covdemo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modPath, pkgs, err := listProductionPackages(t.Context(), repo)
	if err != nil || modPath != "example.com/covdemo" || len(pkgs) != 1 || pkgs[0] != "example.com/covdemo" {
		t.Fatalf("listProductionPackages() = (%q, %v, %v)", modPath, pkgs, err)
	}
	if _, err := runGoOutput(t.Context(), repo, "nonexistent-subcommand"); err == nil {
		t.Fatal("expected error for nonexistent go subcommand")
	}
	if _, _, err := listProductionPackages(t.Context(), t.TempDir()); err == nil {
		t.Fatal("expected error when go.mod is missing")
	}
	var out, errBuf bytes.Buffer
	if err := run(t.Context(), t.TempDir(), false, &out, &errBuf); err == nil {
		t.Fatal("expected run() error without go.mod")
	}
	if err := os.WriteFile(filepath.Join(repo, "demo_test.go"), []byte("package covdemo_test\nimport \"testing\"\nfunc TestOK(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if err := run(t.Context(), repo, false, &out, &errBuf); err == nil || !strings.Contains(err.Error(), "black-box GOCOVERDIR is empty") {
		t.Fatalf("run(no blackbox covdata) err = %v, want empty black-box GOCOVERDIR error", err)
	}
}
