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
	"syscall"
	"testing"
	"time"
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
	buildArgs := []string{"build", "-trimpath"}
	if os.Getenv("GO_CLAIMS_TEST_GOCOVERDIR") != "" {
		buildArgs = append(buildArgs, "-cover", "-covermode=atomic", "-coverpkg=github.com/fmind/go-claims/...")
	}
	buildArgs = append(buildArgs, "-o", bin, ".")
	cmd := exec.CommandContext(context.Background(), "go", buildArgs...)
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
	if covDir := os.Getenv("GO_CLAIMS_TEST_GOCOVERDIR"); covDir != "" {
		cmd.Env = append(os.Environ(), "GOCOVERDIR="+covDir)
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
	if covDir := os.Getenv("GO_CLAIMS_TEST_GOCOVERDIR"); covDir != "" {
		cmd.Env = append(os.Environ(), "GOCOVERDIR="+covDir)
	}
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

func TestBinarySignalsAndNoSIGPIPEIgnoreLeak(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signals SIGPIPE/SIGINT/SIGTERM are Unix-only")
	}
	if errBuild != nil {
		t.Fatalf("%v", errBuild)
	}

	t.Run("child process does not inherit SIG_IGN for SIGPIPE", func(t *testing.T) {
		t.Parallel()
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))
		repo := t.TempDir()
		goMod := "module example.com/sigpipechild\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repoRoot + "\n"
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package sigpipechild_test

import (
	"os/signal"
	"syscall"
	"testing"

	"github.com/fmind/go-claims"
)

var modSIGPIPE = claims.Module{Slug: "sigpipe", Title: "SIGPIPE"}

func TestSIGPIPENotIgnored(t *testing.T) {
	modSIGPIPE.Test(t, claims.Spec{
		ID:    "SIG-1",
		Title: "Child test process does not inherit SIG_IGN for SIGPIPE",
	}, func(c *claims.C) {
		if signal.Ignored(syscall.SIGPIPE) {
			c.Fatal("child test process inherited SIG_IGN for SIGPIPE")
		}
	})
}
`
		if err := os.WriteFile(filepath.Join(repo, "claim_sigpipe_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		_, errOut, code := runBin(t, repo, "generate", "./...")
		if code != 0 {
			t.Fatalf("generate failed (code %d): %s", code, errOut)
		}
		_, errOut, code = runBin(t, repo, "check", "./...")
		if code != 0 {
			t.Fatalf("check failed (code %d): %s", code, errOut)
		}
	})

	for _, tc := range []struct {
		name string
		sig  syscall.Signal
		want int
	}{
		{name: "SIGINT", sig: syscall.SIGINT, want: 130},
		{name: "SIGTERM", sig: syscall.SIGTERM, want: 143},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sleepRepo := t.TempDir()
			if err := os.WriteFile(filepath.Join(sleepRepo, "go.mod"), []byte("module example.com/sigsleep\n\ngo 1.27\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			readyFile := filepath.Join(sleepRepo, "ready")
			sleepSrc := `package sigsleep_test

import (
	"os"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	if err := os.WriteFile(` + fmt.Sprintf("%q", readyFile) + `, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Second)
}
`
			if err := os.WriteFile(filepath.Join(sleepRepo, "sleep_test.go"), []byte(sleepSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binPath, "preview", "./...")
			cmd.Dir = sleepRepo
			if covDir := os.Getenv("GO_CLAIMS_TEST_GOCOVERDIR"); covDir != "" {
				cmd.Env = append(os.Environ(), "GOCOVERDIR="+covDir)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(readyFile); err == nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if _, err := os.Stat(readyFile); err != nil {
				t.Fatalf("sleeping child test did not start in time: %v", err)
			}
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatal(err)
			}
			waitErr := cmd.Wait()
			exitErr, ok := errors.AsType[*exec.ExitError](waitErr)
			if !ok {
				t.Fatalf("expected ExitError(%d) for %s, got %v", tc.want, tc.name, waitErr)
			}
			if got := exitErr.ExitCode(); got != tc.want {
				t.Fatalf("%s exit code = %d, want %d", tc.name, got, tc.want)
			}
		})
	}
}
