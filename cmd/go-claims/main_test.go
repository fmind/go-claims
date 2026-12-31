package main_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var (
	binPath  string
	errBuild error
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "go-claims-main-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}
	name := "go-claims"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(dir, name)
	cmd := exec.CommandContext(context.Background(), "go", "build", "-trimpath", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		errBuild = fmt.Errorf("build go-claims binary: %w: %s", err, out)
	} else {
		binPath = bin
	}
	defer func() { _ = os.RemoveAll(dir) }()
	m.Run()
}

func runBin(t *testing.T, workDir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	if errBuild != nil {
		t.Fatalf("%v", errBuild)
	}
	cmd := exec.CommandContext(t.Context(), binPath, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		t.Fatalf("run %v: %v (stderr: %s)", args, err, errBuf.String())
	}
	return outBuf.String(), errBuf.String(), 0
}

func TestBinaryBasics(t *testing.T) {
	t.Parallel()

	out, errOut, code := runBin(t, "", "--version")
	if code != 0 || errOut != "" || strings.TrimSpace(out) == "" {
		t.Fatalf("--version got code=%d out=%q err=%q", code, out, errOut)
	}

	out, errOut, code = runBin(t, "", "version", "-json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"version":"`) {
		t.Fatalf("version -json got code=%d out=%q err=%q", code, out, errOut)
	}

	out, errOut, code = runBin(t, "", "--help")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: go-claims") {
		t.Fatalf("--help got code=%d out=%q err=%q", code, out, errOut)
	}

	out, errOut, code = runBin(t, "", "schema")
	if code != 0 || errOut != "" || !strings.Contains(out, "draft/2020-12/schema") {
		t.Fatalf("schema got code=%d err=%q", code, errOut)
	}

	_, errOut, code = runBin(t, "", "no-such-command")
	if code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("bad cmd got code=%d err=%q, want 2", code, errOut)
	}
}

func TestBinarySIGPIPEExitsZeroSilently(t *testing.T) {
	t.Parallel()
	if errBuild != nil {
		t.Fatalf("%v", errBuild)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Close the read end so writing the schema triggers EPIPE/SIGPIPE.
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	cmd := exec.CommandContext(t.Context(), binPath, "schema")
	var errBuf bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &errBuf
	if runErr := cmd.Run(); runErr != nil {
		t.Fatalf("schema with closed stdout pipe failed: %v (stderr: %q)", runErr, errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("expected empty stderr on EPIPE, got %q", errBuf.String())
	}
}
