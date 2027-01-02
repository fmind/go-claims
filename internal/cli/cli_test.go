package cli_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/internal/cli"
)

type epipeWriter struct{}

func (epipeWriter) Write([]byte) (int, error) {
	return 0, syscall.EPIPE
}

func TestCLISIGPIPEExitsZeroSilently(t *testing.T) {
	t.Parallel()

	t.Run("schema", func(t *testing.T) {
		t.Parallel()
		var errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"schema"}, nil, epipeWriter{}, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("schema EPIPE got code=%d stderr=%q, want 0 and empty", code, errBuf.String())
		}
	})

	t.Run("preview", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		stream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/demo"}`,
			`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
			`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
			`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
			`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
		}, "\n")
		var errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"preview", "-root", repo, "-stdin"}, strings.NewReader(stream), epipeWriter{}, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("preview EPIPE got code=%d stderr=%q, want 0 and empty", code, errBuf.String())
		}
	})
}

func TestCLISchemaVersionAndHelp(t *testing.T) {
	t.Parallel()

	t.Run("version", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"version"}, nil, &out, &errBuf)
		if code != 0 {
			t.Fatalf("code = %d, want 0 (stderr: %s)", code, errBuf.String())
		}
		if got := strings.TrimSpace(out.String()); got != claims.Version() {
			t.Errorf("version output = %q, want %q", got, claims.Version())
		}
	})

	t.Run("schema", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"schema"}, nil, &out, &errBuf)
		if code != 0 {
			t.Fatalf("code = %d, want 0 (stderr: %s)", code, errBuf.String())
		}
		if !strings.Contains(out.String(), `"https://json-schema.org/draft/2020-12/schema"`) {
			t.Errorf("schema output missing Draft 2020-12 header")
		}
	})

	t.Run("help", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"help"}, nil, &out, &errBuf)
		if code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if !strings.Contains(out.String(), "go-claims") {
			t.Errorf("help output missing command name: %s", out.String())
		}
	})

	t.Run("unknown command returns exit code 2", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"bogus"}, nil, &out, &errBuf)
		if code != 2 {
			t.Errorf("code = %d, want 2", code)
		}
	})

	t.Run("run flag rejected on generate", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"generate", "-run", "TestFoo"}, nil, &out, &errBuf)
		if code != 2 {
			t.Errorf("code = %d, want 2 (stderr: %s)", code, errBuf.String())
		}
	})

	t.Run("flag-like trailing pattern rejected", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"generate", "./...", "-short"}, nil, &out, &errBuf)
		if code != 2 {
			t.Errorf("code = %d, want 2 (stderr: %s)", code, errBuf.String())
		}
	})

	t.Run("invalid preview format rejected with exit code 2", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"preview", "-format", "yaml", "./..."}, nil, &out, &errBuf)
		if code != 2 {
			t.Errorf("code = %d, want 2 (stderr: %s)", code, errBuf.String())
		}
	})

	t.Run("narrowing flag after dash-dash rejected with exit code 2", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"generate", "./...", "--", "-run", "TestFoo"}, nil, &out, &errBuf)
		if code != 2 || !strings.Contains(errBuf.String(), "(use go-claims preview for filtered runs)") {
			t.Errorf("code = %d, want 2 with preview hint (stderr: %s)", code, errBuf.String())
		}
		out.Reset()
		errBuf.Reset()
		code = cli.Run(t.Context(), []string{"generate", "-json", "./...", "--", "-run", "TestFoo"}, nil, &out, &errBuf)
		if code != 2 || out.Len() != 0 || !strings.Contains(errBuf.String(), `"error_code":"usage_error"`) || !strings.Contains(errBuf.String(), `"hint":"Use go-claims preview for filtered runs."`) {
			t.Errorf("json narrowing flag code = %d out = %q err = %q", code, out.String(), errBuf.String())
		}
	})

	for _, args := range [][]string{
		{"generate", "-h"},
		{"check", "--help"},
		{"preview", "-h"},
	} {
		t.Run("subcommand help "+strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			code := cli.Run(t.Context(), args, nil, &out, &errBuf)
			if code != 0 {
				t.Errorf("cli.Run(%v) code = %d, want 0 (stderr: %q)", args, code, errBuf.String())
			}
			if !strings.Contains(out.String(), "Usage: go-claims "+args[0]) {
				t.Errorf("cli.Run(%v) stdout missing usage: %q", args, out.String())
			}
			if errBuf.Len() != 0 {
				t.Errorf("cli.Run(%v) expected empty stderr, got %q", args, errBuf.String())
			}
		})
	}

	for _, args := range [][]string{
		{"version", "--help"},
		{"schema", "-h"},
	} {
		t.Run("metadata help "+strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			code := cli.Run(t.Context(), args, nil, &out, &errBuf)
			if code != 0 {
				t.Errorf("cli.Run(%v) code = %d, want 0 (stderr: %q)", args, code, errBuf.String())
			}
			if !strings.Contains(out.String(), "Usage:") {
				t.Errorf("cli.Run(%v) stdout missing usage: %q", args, out.String())
			}
			if errBuf.Len() != 0 {
				t.Errorf("cli.Run(%v) expected empty stderr, got %q", args, errBuf.String())
			}
		})
	}

	for _, args := range [][]string{
		{"version", "--bogus"},
		{"schema", "--bogus"},
		{"preview", "-no-markdown"},
		{"preview", "-draft"},
		{"preview", "-test-json"},
		{"generate", "-formats", "json"},
	} {
		t.Run("rejects bad args "+strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			code := cli.Run(t.Context(), args, nil, &out, &errBuf)
			if code != 2 {
				t.Errorf("cli.Run(%v) code = %d, want 2 (out: %q err: %q)", args, code, out.String(), errBuf.String())
			}
			if errBuf.Len() == 0 {
				t.Errorf("cli.Run(%v) expected error message on stderr", args)
			}
		})
	}
}

func TestCLIStdinGenerateCheckPreviewAndFormats(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n")

	var out, errBuf bytes.Buffer
	code := cli.Run(t.Context(), []string{"preview", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "CLI-1: CLI works") {
		t.Fatalf("preview -stdin code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"preview", "-format", "json", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "--- preview: json/cli.json ---") || !strings.Contains(out.String(), `"schema_version": 5`) {
		t.Fatalf("preview -format json -stdin code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"generate", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 {
		t.Fatalf("generate -stdin code=%d err=%q", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "verified 1 module") {
		t.Fatalf("check -stdin code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"generate", "-no-markdown", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 {
		t.Fatalf("generate -no-markdown -stdin code=%d err=%q", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "README.md")); !os.IsNotExist(err) {
		t.Fatalf("expected README.md pruned in -no-markdown mode, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "json", "index.json")); err != nil {
		t.Fatalf("expected json/index.json in -no-markdown mode: %v", err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-no-markdown", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 {
		t.Fatalf("check -no-markdown -stdin code=%d err=%q", code, errBuf.String())
	}

	// Failing stream reports failing test name in stderr.
	failStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestBoom"}`,
		`{"Action":"output","Package":"example.com/demo","Test":"TestBoom","OutputType":"error","Output":"    boom_test.go:10: assertion failed\n"}`,
		`{"Action":"fail","Package":"example.com/demo","Test":"TestBoom","Elapsed":0.01}`,
		`{"Action":"fail","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n")
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin"}, strings.NewReader(failStream), &out, &errBuf)
	if code != 1 || !strings.Contains(errBuf.String(), "TestBoom") {
		t.Fatalf("check -stdin (fail) code=%d err=%q (expected TestBoom)", code, errBuf.String())
	}
}

func TestCLIRejectsInvalidPreviewFormat(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"preview", "-format", "xml"},
		{"preview", "-format", "yaml"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			fullArgs := append(slices.Clone(args), "-root", t.TempDir(), "-stdin")
			code := cli.Run(t.Context(), fullArgs, strings.NewReader(""), &out, &errBuf)
			if code != 2 {
				t.Errorf("cli.Run(%v) code = %d, want 2 (stderr: %q)", args, code, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), "invalid preview format") {
				t.Errorf("cli.Run(%v) stderr = %q, want mention of invalid preview format", args, errBuf.String())
			}
		})
	}
}

func TestCLITestJSONPassthrough(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n") + "\n"

	// generate -test-json passes raw NDJSON to stdout without summary and leaves stderr empty.
	var out, errBuf bytes.Buffer
	code := cli.Run(t.Context(), []string{"generate", "-root", repo, "-stdin", "-test-json"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 || out.String() != stream || errBuf.Len() != 0 {
		t.Fatalf("generate -test-json code=%d out=%q err=%q, want code=0 exact stream and empty stderr", code, out.String(), errBuf.String())
	}

	// check -test-json synced: exit 0, exact stream, empty stderr.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin", "-test-json"}, strings.NewReader(stream), &out, &errBuf)
	if code != 0 || out.String() != stream || errBuf.Len() != 0 {
		t.Fatalf("check -test-json (synced) code=%d out=%q err=%q, want code=0 exact stream and empty stderr", code, out.String(), errBuf.String())
	}

	// check -test-json drifted: exit 1, exact stream, unified diff on stderr.
	readmePath := filepath.Join(repo, "claims", "README.md")
	if err := os.WriteFile(readmePath, []byte("# Drift\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin", "-test-json"}, strings.NewReader(stream), &out, &errBuf)
	if code != 1 || out.String() != stream || !strings.Contains(errBuf.String(), "-# Drift") {
		t.Fatalf("check -test-json (drift) code=%d out=%q err=%q, want code=1 exact stream and diff in stderr", code, out.String(), errBuf.String())
	}

	// check -test-json failing stream: exit 1, exact failing stream, failing test in stderr.
	failStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestBoom"}`,
		`{"Action":"output","Package":"example.com/demo","Test":"TestBoom","OutputType":"error","Output":"    boom_test.go:10: assertion failed\n"}`,
		`{"Action":"fail","Package":"example.com/demo","Test":"TestBoom","Elapsed":0.01}`,
		`{"Action":"fail","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n") + "\n"
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin", "-test-json"}, strings.NewReader(failStream), &out, &errBuf)
	if code != 1 || out.String() != failStream || !strings.Contains(errBuf.String(), "TestBoom") {
		t.Fatalf("check -test-json (fail) code=%d out=%q err=%q, want code=1 exact stream and TestBoom in stderr", code, out.String(), errBuf.String())
	}
}

func TestCLIJSONMode(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n") + "\n"

	t.Run("version -json", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"version", "-json"}, nil, &out, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("version -json code=%d err=%q", code, errBuf.String())
		}
		want := `{"version":"` + claims.Version() + "\"}\n"
		if out.String() != want {
			t.Fatalf("version -json out=%q, want %q", out.String(), want)
		}
	})

	t.Run("generate and check -json success", func(t *testing.T) {
		t.Parallel()
		localRepo := t.TempDir()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"generate", "-json", "-root", localRepo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("generate -json code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}
		wantGen := `{"broken":0,"command":"generate","dir":"claims","implemented":1,"modules":1,"ok":true,"skipped":0,"todo":0,"total":1}` + "\n"
		if out.String() != wantGen {
			t.Fatalf("generate -json out=%q, want %q", out.String(), wantGen)
		}

		out.Reset()
		errBuf.Reset()
		code = cli.Run(t.Context(), []string{"check", "-json", "-root", localRepo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("check -json code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}
		wantChk := `{"broken":0,"command":"check","dir":"claims","implemented":1,"modules":1,"ok":true,"skipped":0,"todo":0,"total":1}` + "\n"
		if out.String() != wantChk {
			t.Fatalf("check -json out=%q, want %q", out.String(), wantChk)
		}
	})

	t.Run("check -json drift returns conflict envelope", func(t *testing.T) {
		t.Parallel()
		localRepo := t.TempDir()
		var out, errBuf bytes.Buffer
		if code := cli.Run(t.Context(), []string{"generate", "-root", localRepo, "-stdin"}, strings.NewReader(stream), &out, &errBuf); code != 0 {
			t.Fatalf("seed generate failed: %d %s", code, errBuf.String())
		}
		if err := os.WriteFile(filepath.Join(localRepo, "claims", "README.md"), []byte("# Drift\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		errBuf.Reset()
		code := cli.Run(t.Context(), []string{"check", "-json", "-root", localRepo, "-stdin"}, strings.NewReader(stream), &out, &errBuf)
		if code != 1 || out.Len() != 0 {
			t.Fatalf("check -json (drift) code=%d out=%q, want code=1 empty stdout", code, out.String())
		}
		for _, want := range []string{`"error_code":"conflict"`, `"diffs":["outdated: README.md"]`, `"hint":"Run go-claims generate to update committed claims."`} {
			if !strings.Contains(errBuf.String(), want) {
				t.Fatalf("check -json (drift) stderr missing %q: %q", want, errBuf.String())
			}
		}
	})

	t.Run("usage errors with -json emit JSON error envelope", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{
			{"check", "-json", "-test-json"},
			{"check", "-json", "-bogus"},
			{"generate", "-json", "-dir", "../escape"},
			{"version", "-json", "extra"},
		} {
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				t.Parallel()
				var out, errBuf bytes.Buffer
				code := cli.Run(t.Context(), args, nil, &out, &errBuf)
				if code != 2 || out.Len() != 0 {
					t.Fatalf("cli.Run(%v) code=%d out=%q err=%q, want code=2 empty stdout", args, code, out.String(), errBuf.String())
				}
				if !strings.Contains(errBuf.String(), `"error_code":"usage_error"`) {
					t.Fatalf("cli.Run(%v) stderr missing usage_error: %q", args, errBuf.String())
				}
			})
		}
	})

	t.Run("help with -json stays plain text and EPIPE exits 0", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		code := cli.Run(t.Context(), []string{"check", "-json", "-h"}, nil, &out, &errBuf)
		if code != 0 || errBuf.Len() != 0 || !strings.Contains(out.String(), "Usage: go-claims check") {
			t.Fatalf("check -json -h code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}
		errBuf.Reset()
		code = cli.Run(t.Context(), []string{"version", "-json"}, nil, epipeWriter{}, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("version -json EPIPE code=%d err=%q", code, errBuf.String())
		}
		errBuf.Reset()
		code = cli.Run(t.Context(), []string{"generate", "-json", "-root", t.TempDir(), "-stdin"}, strings.NewReader(stream), epipeWriter{}, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("generate -json EPIPE code=%d err=%q", code, errBuf.String())
		}
	})

	t.Run("check -json failing stream emits runtime_error", func(t *testing.T) {
		t.Parallel()
		failStream := strings.Join([]string{
			`{"Action":"start","Package":"example.com/demo"}`,
			`{"Action":"run","Package":"example.com/demo","Test":"TestBoom"}`,
			`{"Action":"fail","Package":"example.com/demo","Test":"TestBoom"}`,
			`{"Action":"fail","Package":"example.com/demo"}`,
		}, "\n") + "\n"
		var out, errBuf bytes.Buffer
		if code := cli.Run(t.Context(), []string{"check", "-json", "-root", repo, "-stdin"}, strings.NewReader(failStream), &out, &errBuf); code != 1 || out.Len() != 0 || !strings.Contains(errBuf.String(), `"error_code":"runtime_error"`) {
			t.Fatalf("check -json (fail) code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}
	})
}

func TestCLIInvalidDirAndPrescanValueFlag(t *testing.T) {
	t.Parallel()

	var out, errBuf bytes.Buffer
	if code := cli.Run(t.Context(), []string{"generate", "-json", "-dir", "../escape", "-stdin"}, strings.NewReader(""), &out, &errBuf); code != 2 || out.Len() != 0 || !strings.Contains(errBuf.String(), `"error_code":"usage_error"`) {
		t.Fatalf("generate -dir ../escape got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	// Value flag followed by "-json" must not activate JSON error mode.
	if code := cli.Run(t.Context(), []string{"generate", "-dir", "-json", "-bogus"}, nil, &out, &errBuf); code != 2 || strings.Contains(errBuf.String(), `"error_code"`) {
		t.Fatalf("generate -dir -json should stay plain usage text: code=%d err=%q", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"cover"}, nil, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "unknown command") {
		t.Fatalf("removed cover command got code=%d err=%q, want exit 2 unknown command", code, errBuf.String())
	}
}

func TestCLIHelpTopicsFlagOrderTimeoutAndPreviewFailure(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"help", "generate"}, want: "Usage: go-claims generate"},
		{args: []string{"help", "gen"}, want: "Usage: go-claims generate"},
		{args: []string{"help", "check"}, want: "Usage: go-claims check"},
		{args: []string{"help", "preview"}, want: "Usage: go-claims preview"},
		{args: []string{"help", "version"}, want: "Usage: go-claims version [-json]"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			if code := cli.Run(t.Context(), tc.args, nil, &out, &errBuf); code != 0 || errBuf.Len() != 0 || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("cli.Run(%v) code=%d out=%q err=%q, want %q", tc.args, code, out.String(), errBuf.String(), tc.want)
			}
		})
	}

	for _, args := range [][]string{
		{"help", "--bogus"},
		{"-h", "extra"},
	} {
		t.Run("bad help "+strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			if code := cli.Run(t.Context(), args, nil, &out, &errBuf); code != 2 || errBuf.Len() == 0 {
				t.Fatalf("cli.Run(%v) code=%d out=%q err=%q, want exit 2", args, code, out.String(), errBuf.String())
			}
		})
	}

	// go-claims flags after package patterns report targeted error and do not turn on JSON mode.
	var out, errBuf bytes.Buffer
	if code := cli.Run(t.Context(), []string{"check", "./...", "-json"}, nil, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "must appear before package patterns") || strings.Contains(errBuf.String(), `"error_code"`) {
		t.Fatalf("check ./... -json got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"generate", "./...", "-draft"}, nil, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "must appear before package patterns") {
		t.Fatalf("generate ./... -draft got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Negative -timeout exits 2; expired timeout under -json emits timeout envelope.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-timeout", "-1s", "-stdin"}, strings.NewReader(""), &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "-timeout must be non-negative") {
		t.Fatalf("check -timeout -1s got code=%d err=%q", code, errBuf.String())
	}
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/tmo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tmo_test.go"), []byte("package tmo_test\nimport \"testing\"\nfunc TestOK(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-json", "-root", repo, "-timeout", "1ns", "./..."}, nil, &out, &errBuf); code != 1 || out.Len() != 0 || !strings.Contains(errBuf.String(), `"error_code":"timeout"`) {
		t.Fatalf("check -json -timeout 1ns got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Preview fails closed with exit 1 when tests fail before emitting any claim event.
	failStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/pfail"}`,
		`{"Action":"run","Package":"example.com/pfail","Test":"TestPreFail"}`,
		`{"Action":"output","Package":"example.com/pfail","Test":"TestPreFail","OutputType":"error","Output":"    bad_test.go:5: Spec.ID invalid\n"}`,
		`{"Action":"fail","Package":"example.com/pfail","Test":"TestPreFail"}`,
		`{"Action":"fail","Package":"example.com/pfail"}`,
	}, "\n")
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"preview", "-root", t.TempDir(), "-stdin"}, strings.NewReader(failStream), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "Spec.ID invalid") {
		t.Fatalf("preview pre-event fail got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

func TestCLIDriftAndDraftHints(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	emptyStream := `{"Action":"start","Package":"example.com/empty"}` + "\n" + `{"Action":"pass","Package":"example.com/empty"}` + "\n"

	var out, errBuf bytes.Buffer
	if code := cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin"}, strings.NewReader(emptyStream), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "-draft") {
		t.Fatalf("check empty plain got code=%d err=%q, want exit 1 with -draft hint", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-json", "-root", repo, "-stdin"}, strings.NewReader(emptyStream), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), `"error_code":"runtime_error"`) || !strings.Contains(errBuf.String(), `"hint":"Pass -draft to allow empty, todo-only, or skipped-only suites."`) {
		t.Fatalf("check empty json got code=%d err=%q, want runtime_error with -draft hint", code, errBuf.String())
	}

	stream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n") + "\n"
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"generate", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf); code != 0 {
		t.Fatalf("seed generate failed: %d %s", code, errBuf.String())
	}
	if err := os.WriteFile(filepath.Join(repo, "claims", "README.md"), []byte("# Drift\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "; regenerate with go-claims generate") {
		t.Fatalf("check drift plain got code=%d err=%q, want regenerate hint", code, errBuf.String())
	}

	// Schema v2 index emits schema_version_mismatch with a CONTEXT.md-preserving custom-dir hint.
	v2Dir := filepath.Join(repo, "custom-claims", "json")
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2Dir, "index.json"), []byte(`{"schema_version":2,"markdown":true,"modules":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-json", "-dir", "custom-claims", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf); code != 1 ||
		!strings.Contains(errBuf.String(), `"error_code":"schema_version_mismatch"`) ||
		!strings.Contains(errBuf.String(), "Remove generated *.md files, custom-claims/diagrams/, and custom-claims/json/") ||
		!strings.Contains(errBuf.String(), "keep custom-claims/CONTEXT.md") {
		t.Fatalf("check v2 json got code=%d err=%q, want schema_version_mismatch with safe custom-dir hint", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"check", "-dir", "custom-claims", "-root", repo, "-stdin"}, strings.NewReader(stream), &out, &errBuf); code != 1 ||
		!strings.Contains(errBuf.String(), "remove generated *.md files, custom-claims/diagrams/, and custom-claims/json/") ||
		!strings.Contains(errBuf.String(), "keep custom-claims/CONTEXT.md") ||
		strings.Count(errBuf.String(), "CONTEXT.md") != 1 {
		t.Fatalf("check v2 plain got code=%d err=%q, want single CONTEXT.md-preserving hint", code, errBuf.String())
	}
}

func TestCLIStdinIncompatibleFlagsAndTimeout(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	for _, args := range [][]string{
		{"check", "-root", repo, "-stdin", "-race"},
		{"check", "-root", repo, "-stdin", "./..."},
		{"check", "-root", repo, "-stdin", "--", "-shuffle=on"},
		{"preview", "-root", repo, "-stdin", "-run", "TestOne"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			if code := cli.Run(t.Context(), args, strings.NewReader(""), &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "-stdin cannot be combined") {
				t.Fatalf("cli.Run(%v) code=%d err=%q, want exit 2", args, code, errBuf.String())
			}
		})
	}

	t.Run("expired context emits timeout envelope", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		var out, errBuf bytes.Buffer
		if code := cli.Run(ctx, []string{"check", "-json", "-root", repo, "-stdin"}, strings.NewReader(""), &out, &errBuf); code != 1 || out.Len() != 0 || !strings.Contains(errBuf.String(), `"error_code":"timeout"`) {
			t.Fatalf("check -json -stdin (expired ctx) code=%d out=%q err=%q, want timeout envelope", code, out.String(), errBuf.String())
		}
	})
}

func TestCLIDiffCommand(t *testing.T) {
	t.Parallel()

	makeSnapDir := func(t *testing.T, claimsJSON string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "claims")
		jsonDir := filepath.Join(dir, "json")
		if err := os.MkdirAll(jsonDir, 0o755); err != nil {
			t.Fatal(err)
		}
		idx := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/auth.json","slug":"auth","title":"Auth"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
		if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(idx), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jsonDir, "auth.json"), []byte(claimsJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	baseDir := makeSnapDir(t, `{"claims":[{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"One"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"","schema_version":5,"slug":"auth","title":"Auth"}`+"\n")
	headDir := makeSnapDir(t, `{"claims":[{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"One"},{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-2","id_explicit":true,"qualname":"TestAuthTwo","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"Two"}],"counts":{"broken":0,"implemented":2,"skipped":0,"todo":0,"total":2},"description":"","schema_version":5,"slug":"auth","title":"Auth"}`+"\n")

	var out, errBuf bytes.Buffer
	if code := cli.Run(t.Context(), []string{"diff", "-base", baseDir, "-head", headDir}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("diff markdown failed: code=%d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "# Claims Diff") || !strings.Contains(out.String(), "AUTH-2") {
		t.Fatalf("diff markdown missing expected entry:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"diff", "-json", "-base", baseDir, "-head", headDir}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("diff -json failed: code=%d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"has_changes":true`) || !strings.Contains(out.String(), `"id":"AUTH-2"`) {
		t.Fatalf("diff -json missing expected fields:\n%s", out.String())
	}

	// Usage errors exit 2.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"diff", "-base", baseDir}, nil, &out, &errBuf); code != 2 {
		t.Fatalf("diff -base only code=%d, want 2", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := cli.Run(t.Context(), []string{"help", "diff"}, nil, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "go-claims diff") {
		t.Fatalf("help diff code=%d out=%q", code, out.String())
	}
}

func TestCLICoverageAndFailureDiagnosticsOutput(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	covStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestOne"}`,
		`{"Action":"attr","Package":"example.com/demo","Test":"TestOne","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"CLI-1\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_description\":\"CLI demo.\",\"module_slug\":\"cli\",\"module_title\":\"CLI\",\"params\":{},\"qualname\":\"TestOne\",\"reason\":null,\"records\":[],\"section\":null,\"source\":{\"path\":\"claim_cli_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[\"cli\"],\"title\":\"CLI works\"}"}`,
		`{"Action":"pass","Package":"example.com/demo","Test":"TestOne","Elapsed":0.01}`,
		`{"Action":"output","Package":"example.com/demo","Output":"coverage: 87.5% of statements\n"}`,
		`{"Action":"pass","Package":"example.com/demo","Elapsed":0.01}`,
	}, "\n") + "\n"

	// Plain mode prints coverage before summary.
	var out, errBuf bytes.Buffer
	code := cli.Run(t.Context(), []string{"generate", "-root", repo, "-stdin"}, strings.NewReader(covStream), &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("generate plain coverage code=%d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "example.com/demo\tcoverage: 87.5% of statements\n") || !strings.Contains(out.String(), "go-claims: wrote 1 module(s)") {
		t.Fatalf("generate plain coverage stdout mismatch:\n%s", out.String())
	}

	// -json mode includes coverage array cleanly without breaking JSON stdout.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-json", "-root", repo, "-stdin"}, strings.NewReader(covStream), &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("check -json coverage code=%d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"coverage":["example.com/demo\tcoverage: 87.5% of statements"]`) {
		t.Fatalf("check -json missing coverage field:\n%s", out.String())
	}

	// -test-json keeps stdout strictly equal to raw NDJSON stream.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-test-json", "-root", repo, "-stdin"}, strings.NewReader(covStream), &out, &errBuf)
	if code != 0 || out.String() != covStream || errBuf.Len() != 0 {
		t.Fatalf("check -test-json coverage code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Plain failure prints multi-line diagnostics to stderr.
	failStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/demo"}`,
		`{"Action":"run","Package":"example.com/demo","Test":"TestRace"}`,
		`{"Action":"output","Package":"example.com/demo","Test":"TestRace","Output":"WARNING: DATA RACE\n"}`,
		`{"Action":"output","Package":"example.com/demo","Test":"TestRace","Output":"Read at 0x00c0001 by goroutine 9\n"}`,
		`{"Action":"fail","Package":"example.com/demo","Test":"TestRace"}`,
		`{"Action":"fail","Package":"example.com/demo"}`,
	}, "\n") + "\n"
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-root", repo, "-stdin"}, strings.NewReader(failStream), &out, &errBuf)
	if code != 1 || !strings.Contains(errBuf.String(), "WARNING: DATA RACE") || !strings.Contains(errBuf.String(), "Read at 0x00c0001 by goroutine 9") {
		t.Fatalf("check failure diagnostics code=%d err=%q", code, errBuf.String())
	}

	// -json failure includes bounded diagnostics in the error envelope for check, generate, and diff.
	for _, cmd := range []string{"check", "generate", "diff"} {
		out.Reset()
		errBuf.Reset()
		code = cli.Run(t.Context(), []string{cmd, "-json", "-root", repo, "-stdin"}, strings.NewReader(failStream), &out, &errBuf)
		var env struct {
			Diagnostics string `json:"diagnostics"`
			ErrorCode   string `json:"error_code"`
			Message     string `json:"message"`
		}
		if code != 1 || json.Unmarshal(errBuf.Bytes(), &env) != nil {
			t.Fatalf("%s -json failure should emit valid JSON error envelope (code=%d err=%q)", cmd, code, errBuf.String())
		}
		if !strings.Contains(env.Diagnostics, "WARNING: DATA RACE") || !strings.Contains(env.Diagnostics, "Read at 0x00c0001 by goroutine 9") {
			t.Fatalf("%s -json error envelope missing diagnostics: %+v", cmd, env)
		}
	}

	// Scaling warning (omitted >20-module overview diagram) prints to stderr in plain mode and warnings array in -json while exiting 0.
	hugeLines := make([]string, 0, 65)
	hugeLines = append(hugeLines, `{"Action":"start","Package":"example.com/huge"}`)
	for i := range 21 {
		slug := "m" + string(rune('a'+i))
		id := "M" + string(rune('A'+i)) + "-1"
		req := ""
		if i > 0 {
			req = `,\"requires\":[\"M` + string(rune('A'+i-1)) + `-1\"]`
		}
		testName := "TestMod" + string(rune('A'+i))
		hugeLines = append(hugeLines,
			`{"Action":"run","Package":"example.com/huge","Test":"`+testName+`"}`,
			`{"Action":"attr","Package":"example.com/huge","Test":"`+testName+`","Key":"claims.event","Value":"{\"base_declared_status\":\"implemented\",\"claim_id\":\"`+id+`\",\"declared_status\":\"implemented\",\"id_explicit\":true,\"module_slug\":\"`+slug+`\",\"module_title\":\"Mod `+slug+`\",\"params\":{},\"qualname\":\"`+testName+`\",\"reason\":null,\"records\":[]`+req+`,\"section\":null,\"source\":{\"path\":\"claim_`+slug+`_test.go\"},\"status\":\"implemented\",\"steps\":[],\"summary\":\"\",\"tags\":[],\"title\":\"Claim `+id+`\"}"}`,
			`{"Action":"pass","Package":"example.com/huge","Test":"`+testName+`"}`,
		)
	}
	hugeLines = append(hugeLines, `{"Action":"pass","Package":"example.com/huge"}`)
	hugeStream := strings.Join(hugeLines, "\n") + "\n"

	hugeRepo := t.TempDir()
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"generate", "-root", hugeRepo, "-stdin"}, strings.NewReader(hugeStream), &out, &errBuf)
	if code != 0 || !strings.Contains(errBuf.String(), "go-claims: warning:") || !strings.Contains(errBuf.String(), "diagrams/requirements.md") {
		t.Fatalf("generate scaling warning plain code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-json", "-root", hugeRepo, "-stdin"}, strings.NewReader(hugeStream), &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 || !strings.Contains(out.String(), `"warnings":[`) {
		t.Fatalf("check scaling warning json code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Invalid UTF-8 in CLI error paths must still emit valid JSON in -json mode.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(t.Context(), []string{"check", "-json", "-root", hugeRepo, "-dir", "/bad\xffdir", "-stdin"}, strings.NewReader(""), &out, &errBuf)
	var env map[string]any
	if code == 0 || json.Unmarshal(errBuf.Bytes(), &env) != nil || env["error_code"] == "" {
		t.Fatalf("invalid UTF-8 -json error should stay valid JSON (code=%d err=%q)", code, errBuf.String())
	}
}
