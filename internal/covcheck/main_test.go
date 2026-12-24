package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortPackageName(t *testing.T) {
	t.Parallel()

	if got := shortPackageName("github.com/fmind/go-claims"); got != "." {
		t.Errorf("shortPackageName(root) = %q, want .", got)
	}
	if got := shortPackageName("github.com/fmind/go-claims/internal/cli"); got != "internal/cli" {
		t.Errorf("shortPackageName(cli) = %q, want internal/cli", got)
	}
}

func TestHasCovData(t *testing.T) {
	t.Parallel()

	empty := t.TempDir()
	ok, err := hasCovData(empty)
	if err != nil || ok {
		t.Fatalf("hasCovData(empty) = (%v, %v), want (false, nil)", ok, err)
	}
	if err := os.Mkdir(filepath.Join(empty, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok, err = hasCovData(empty)
	if err != nil || ok {
		t.Fatalf("hasCovData(dir-only) = (%v, %v), want (false, nil)", ok, err)
	}
	if err := os.WriteFile(filepath.Join(empty, "covmeta.1"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok, err = hasCovData(empty)
	if err != nil || !ok {
		t.Fatalf("hasCovData(file) = (%v, %v), want (true, nil)", ok, err)
	}
	if _, err := hasCovData(filepath.Join(empty, "missing")); err == nil {
		t.Fatal("hasCovData(missing) expected error")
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

	prod := []string{
		"github.com/fmind/go-claims",
		"github.com/fmind/go-claims/internal/cli",
	}

	t.Run("passes when all floors met", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		pkgs := []packageCoverage{
			{pkg: prod[0], pct: 85.0},
			{pkg: prod[1], pct: 75.0},
		}
		if err := checkCoverageFloors(prod, pkgs, 82.0, &out, &errBuf); err != nil {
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
		if err := checkCoverageFloors(prod, pkgs, 65.0, &out, &errBuf); err == nil {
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
		if err := checkCoverageFloors(prod, nil, 0, &out, &errBuf); err == nil {
			t.Fatal("expected error for empty package list")
		}
	})
}

func TestListProductionPackagesAndRunGoOutput(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/covdemo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "demo.go"), []byte("package covdemo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgs, err := listProductionPackages(t.Context(), repo)
	if err != nil || len(pkgs) != 1 || pkgs[0] != "example.com/covdemo" {
		t.Fatalf("listProductionPackages() = (%v, %v), want [example.com/covdemo]", pkgs, err)
	}
	if _, err := runGoOutput(t.Context(), repo, "nonexistent-subcommand"); err == nil {
		t.Fatal("expected error for nonexistent go subcommand")
	}
	if _, err := listProductionPackages(t.Context(), t.TempDir()); err == nil {
		t.Fatal("expected error when go.mod is missing")
	}
	// Run end-to-end failure path when go.mod is missing.
	var out, errBuf bytes.Buffer
	if err := run(t.Context(), t.TempDir(), &out, &errBuf); err == nil {
		t.Fatal("expected run() error without go.mod")
	}

	// Run end-to-end fail-closed path when tests emit no unit covdata files.
	if err := os.WriteFile(filepath.Join(repo, "demo_test.go"), []byte("package covdemo_test\nimport \"testing\"\nfunc TestOK(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if err := run(t.Context(), repo, &out, &errBuf); err == nil || !strings.Contains(err.Error(), "unit coverage directory is empty") {
		t.Fatalf("run(no unit covdata) err = %v, want empty unit coverage directory error", err)
	}
}
