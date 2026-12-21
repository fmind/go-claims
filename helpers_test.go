package claims_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var (
	cliBinPath  string
	errCLIBuild error
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "go-claims-cli-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir for go-claims CLI: %v\n", err)
		os.Exit(1)
	}
	bin := filepath.Join(dir, "go-claims")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-trimpath", "-o", bin, "./cmd/go-claims")
	if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
		errCLIBuild = fmt.Errorf("build cmd/go-claims: %w: %s", buildErr, string(out))
	} else {
		cliBinPath = bin
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func repoRootDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return wd
}

func buildCLIBinary(t *testing.T) string {
	t.Helper()
	if errCLIBuild != nil {
		t.Fatalf("buildCLIBinary: %v", errCLIBuild)
	}
	if cliBinPath == "" {
		t.Fatal("buildCLIBinary: CLI binary path not initialized")
	}
	return cliBinPath
}

func writeTempModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	repo := repoRootDir(t)

	if _, hasMod := files["go.mod"]; !hasMod {
		goMod := "module example.com/demo\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repo + "\n"
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func writeFixtureModule(t *testing.T, fixture string, overrides map[string]string, repls ...string) string {
	t.Helper()
	srcRoot := filepath.Join(repoRootDir(t), "testdata", fixture)
	files := make(map[string]string, len(overrides))
	replacer := strings.NewReplacer(repls...)
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = replacer.Replace(string(data))
		return nil
	})
	if err != nil {
		t.Fatalf("read fixture %q: %v", fixture, err)
	}
	maps.Copy(files, overrides)
	return writeTempModule(t, files)
}

func cleanGoEnv(t *testing.T) []string {
	t.Helper()
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TZ=") || strings.HasPrefix(kv, "GOPROXY=") || strings.HasPrefix(kv, "GOTOOLCHAIN=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "TZ=UTC", "GOPROXY=off", "GOTOOLCHAIN=local")
}

func runCLICmd(t *testing.T, workDir string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	bin := buildCLIBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = workDir
	cmd.Env = cleanGoEnv(t)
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

func runGoTestCmd(t *testing.T, workDir string, args ...string) (output string, exitCode int) {
	t.Helper()
	fullArgs := append([]string{"test"}, args...)
	cmd := exec.CommandContext(t.Context(), "go", fullArgs...)
	cmd.Dir = workDir
	cmd.Env = cleanGoEnv(t)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return buf.String(), exitErr.ExitCode()
		}
		t.Fatalf("go test %v: %v (out: %s)", args, err, buf.String())
	}
	return buf.String(), 0
}

func readDirTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatalf("readDirTree(%q): %v", dir, err)
	}
	return out
}
