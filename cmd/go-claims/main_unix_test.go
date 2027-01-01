//go:build unix

package main_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestBinarySignalsAndNoSIGPIPEIgnoreLeak(t *testing.T) {
	t.Parallel()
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
			readyFIFO := filepath.Join(sleepRepo, "ready.fifo")
			if err := syscall.Mkfifo(readyFIFO, 0o600); err != nil {
				t.Fatal(err)
			}
			fifo, err := os.OpenFile(readyFIFO, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fifo.Close() }()
			sleepSrc := `package sigsleep_test

import (
	"os"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	f, err := os.OpenFile(` + fmt.Sprintf("%q", readyFIFO) + `, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("ok"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Second)
}
`
			if err := os.WriteFile(filepath.Join(sleepRepo, "sleep_test.go"), []byte(sleepSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binPath, "preview", "./...")
			cmd.Dir = sleepRepo
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			readDone := make(chan error, 1)
			go func() {
				var ready [2]byte
				_, rerr := io.ReadFull(fifo, ready[:])
				readDone <- rerr
			}()
			waitTimer := time.NewTimer(45 * time.Second)
			defer waitTimer.Stop()
			select {
			case rerr := <-readDone:
				if rerr != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					t.Fatalf("sleeping child test did not start in time: %v", rerr)
				}
			case <-waitTimer.C:
				_ = fifo.Close()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal("sleeping child test did not start in time: timed out waiting for fifo")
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
