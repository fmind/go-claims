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
	"runtime"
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
	binName := "go-claims"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	cmd := exec.CommandContext(context.Background(), "go", "build", "-trimpath", "-o", bin, "./cmd/go-claims")
	if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
		errCLIBuild = fmt.Errorf("build cmd/go-claims: %w: %s", buildErr, string(out))
	} else {
		cliBinPath = bin
	}
	defer func() { _ = os.RemoveAll(dir) }()
	m.Run()
}

func repoRootDir(tb testing.TB) string {
	tb.Helper()
	wd, err := os.Getwd()
	if err != nil {
		tb.Fatalf("Getwd: %v", err)
	}
	return wd
}

func buildCLIBinary(tb testing.TB) string {
	tb.Helper()
	if errCLIBuild != nil {
		tb.Fatalf("buildCLIBinary: %v", errCLIBuild)
	}
	if cliBinPath == "" {
		tb.Fatal("buildCLIBinary: CLI binary path not initialized")
	}
	return cliBinPath
}

func buildTempGoMod(tb testing.TB, repo string) string {
	tb.Helper()
	var b strings.Builder
	b.WriteString("module example.com/demo\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n")
	if raw, err := os.ReadFile(filepath.Join(repo, "go.mod")); err == nil {
		var indirects []string
		inReq := false
		for line := range strings.SplitSeq(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "require (":
				inReq = true
				continue
			case inReq && trimmed == ")":
				inReq = false
				continue
			case inReq && trimmed != "" && !strings.HasPrefix(trimmed, "//"):
				spec, _, _ := strings.Cut(trimmed, "//")
				indirects = append(indirects, strings.TrimSpace(spec))
			case strings.HasPrefix(trimmed, "require ") && !strings.Contains(trimmed, "("):
				spec := strings.TrimSpace(strings.TrimPrefix(trimmed, "require "))
				spec, _, _ = strings.Cut(spec, "//")
				indirects = append(indirects, strings.TrimSpace(spec))
			}
		}
		if len(indirects) > 0 {
			b.WriteString("\nrequire (\n")
			for _, spec := range indirects {
				b.WriteString("\t" + spec + " // indirect\n")
			}
			b.WriteString(")\n")
		}
	}
	b.WriteString("\nreplace github.com/fmind/go-claims => " + repo + "\n")
	return b.String()
}

func writeTempModule(tb testing.TB, files map[string]string) string {
	tb.Helper()
	root := tb.TempDir()
	repo := repoRootDir(tb)

	if _, hasMod := files["go.mod"]; !hasMod {
		goMod := buildTempGoMod(tb, repo)
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o644); err != nil {
			tb.Fatal(err)
		}
		if _, hasSum := files["go.sum"]; !hasSum {
			if sumData, err := os.ReadFile(filepath.Join(repo, "go.sum")); err == nil {
				if err := os.WriteFile(filepath.Join(root, "go.sum"), sumData, 0o644); err != nil {
					tb.Fatal(err)
				}
			}
		}
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

func writeFixtureModule(tb testing.TB, fixture string, overrides map[string]string, repls ...string) string {
	tb.Helper()
	srcRoot := filepath.Join(repoRootDir(tb), "testdata", fixture)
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
		tb.Fatalf("read fixture %q: %v", fixture, err)
	}
	maps.Copy(files, overrides)
	return writeTempModule(tb, files)
}

func cleanGoEnv(tb testing.TB) []string {
	tb.Helper()
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TZ=") || strings.HasPrefix(kv, "GOPROXY=") || strings.HasPrefix(kv, "GOTOOLCHAIN=") || strings.HasPrefix(kv, "GOCOVERDIR=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "TZ=UTC", "GOPROXY=off", "GOTOOLCHAIN=local")
}

func runCLICmd(tb testing.TB, workDir string, args ...string) (stdout, stderr string, exitCode int) {
	tb.Helper()
	bin := buildCLIBinary(tb)
	cmd := exec.CommandContext(tb.Context(), bin, args...)
	cmd.Dir = workDir
	cmd.Env = cleanGoEnv(tb)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		tb.Fatalf("run %v: %v (stderr: %s)", args, err, errBuf.String())
	}
	return outBuf.String(), errBuf.String(), 0
}

func runGoTestCmd(tb testing.TB, workDir string, args ...string) (output string, exitCode int) {
	tb.Helper()
	fullArgs := append([]string{"test"}, args...)
	cmd := exec.CommandContext(tb.Context(), "go", fullArgs...)
	cmd.Dir = workDir
	cmd.Env = cleanGoEnv(tb)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return buf.String(), exitErr.ExitCode()
		}
		tb.Fatalf("go test %v: %v (out: %s)", args, err, buf.String())
	}
	return buf.String(), 0
}

func readDirTree(tb testing.TB, dir string) map[string][]byte {
	tb.Helper()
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
		tb.Fatalf("readDirTree(%q): %v", dir, err)
	}
	return out
}
