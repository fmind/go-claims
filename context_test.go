package claims_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
)

func TestMaskRedactsFormatting(t *testing.T) {
	t.Parallel()

	secret := "synth-mask-only-98765"
	m := claims.Mask(secret)
	if got := m.String(); got != "***" {
		t.Errorf("MaskedValue.String() = %q, want \"***\"", got)
	}
	if strings.Contains(m.GoString(), secret) {
		t.Errorf("MaskedValue.GoString() leaked secret: %q", m.GoString())
	}
}

func TestTempDirScrubbedDeterministically(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_tmp_test.go": `package demo_test

import (
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "tmp", Title: "Tmp", Description: "TempDir scrubbing."}

func TestTemp(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "TMP-1", Title: "Temp paths stay deterministic"}, func(c *claims.C) {
		dir := c.TempDir()
		c.Record("out", filepath.Join(dir, "out.txt"))
	})
}
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "tmp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"value": "<tmp>/out.txt"`) {
		t.Fatalf("expected deterministic <tmp>/out.txt, got:\n%s", string(data))
	}
	if _, stderr, code := runCLICmd(t, repo, "check", "./..."); code != 0 {
		t.Fatalf("check failed due to TempDir drift: %s", stderr)
	}
}

func TestCaseRejectsUnsupportedParamType(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"badparam_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

type opaque struct{ X int }
var mod = claims.Module{Slug: "bp", Title: "BadParam", Description: "Bad param."}

func TestBadParam(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "BP-1", Title: "Reject opaque param"}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Params: claims.Params{"obj": opaque{X: 1}}}, func(sub *claims.C) {})
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "./...")
	if code == 0 {
		t.Fatalf("expected c.Case to fail on unsupported struct param, got code 0:\n%s", out)
	}
}

func TestStepMarksSecondFailingStepFailed(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"multistep_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "ms", Title: "MultiStep", Description: "Multi step errors."}

func TestMultiStepErr(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "MS-1", Title: "Two failing steps"}, func(c *claims.C) {
		c.Step("step one", func() { c.Error("err 1") })
		c.Step("step two", func() { c.Error("err 2") })
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 {
		t.Fatalf("expected test failure, got code 0:\n%s", out)
	}
	if !strings.Contains(out, `\"status\":\"failed\",\"title\":\"step two\"`) {
		t.Fatalf("expected step two to be marked failed in attr event:\n%s", out)
	}
}

func TestTodoCaseMisuseAndCleanupDrain(t *testing.T) {
	t.Parallel()

	t.Run("Case inside Todo reports misuse instead of unexpected pass", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"todocase_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "tc", Title: "TC", Description: "TC."}

func TestTodoCase(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "TC-1", Title: "Todo case misuse", Status: claims.Todo}, func(c *claims.C) {
		c.Case(claims.Case{Name: "nested"}, func(sub *claims.C) {})
	})
}
`,
		})
		out, code := runGoTestCmd(t, repo, "./...")
		if code == 0 {
			t.Fatalf("expected failure, got code 0:\n%s", out)
		}
		if strings.Contains(out, "unexpectedly passed") || !strings.Contains(out, "cannot call Case inside a top-level Todo claim") {
			t.Fatalf("wrong misuse message:\n%s", out)
		}
	})

	t.Run("Todo cleanups drain LIFO even on Fatal and include nested cleanups", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"todoclean_test.go": `package demo_test

import (
	"os"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "cl", Title: "CL", Description: "CL."}

func TestTodoClean(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "clean.log")
	claims.Test(t, claims.Spec{Module: mod, ID: "CL-1", Title: "Cleanup drain", Status: claims.Todo}, func(c *claims.C) {
		appendLog := func(s string) {
			f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				panic(err)
			}
			_, _ = f.WriteString(s + "\n")
			_ = f.Close()
		}
		c.Cleanup(func() { appendLog("first") })
		c.Cleanup(func() {
			c.Cleanup(func() { appendLog("nested") })
			appendLog("second")
			c.Fatal("fatal in cleanup")
		})
		c.Fatal("expected todo fail")
	})
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "second\nnested\nfirst\n"
	if string(data) != want {
		t.Fatalf("cleanup order = %q, want %q", string(data), want)
	}
}
`,
		})
		if out, code := runGoTestCmd(t, repo, "./..."); code != 0 {
			t.Fatalf("todo cleanup test failed (code %d):\n%s", code, out)
		}
	})
}

func TestTBOutputAndCaseNameScrubSecrets(t *testing.T) {
	t.Parallel()

	sec := "synth-tb-output-secret-77312"
	repo := writeTempModule(t, map[string]string{
		"claim_tbscrub_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "tbscrub", Title: "TBScrub", Description: "TB output scrubbing."}

func TestTBScrub(t *testing.T) {
	sec := "` + sec + `"
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "TBS-1",
		Title:  "TB outputs and case names scrub harvested secrets",
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(sec))
		c.Log("log " + sec)
		c.Error("err " + sec)
		c.Case(claims.Case{Name: "case-" + sec}, func(sub *claims.C) {
			sub.Logf("sublog %s", sec)
		})
		c.Fatalf("boom %s", sec)
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 {
		t.Fatalf("expected go test -json failure, got code 0:\n%s", out)
	}
	if strings.Contains(out, sec) {
		t.Fatalf("raw secret leaked in go test -json output:\n%s", out)
	}

	_, stderr, checkCode := runCLICmd(t, repo, "check", "./...")
	if checkCode == 0 {
		t.Fatalf("expected go-claims check failure, got code 0")
	}
	if strings.Contains(stderr, sec) {
		t.Fatalf("raw secret leaked in go-claims check stderr:\n%s", stderr)
	}
}

func TestCaseValidationEmitsFailureReason(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_caseval_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "caseval", Title: "CaseVal", Description: "Case validation."}

func TestInvalidStatusOnFirstCase(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-STATUS",
		Title:  "Invalid status emits event with reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Status: "bogus"}, func(sub *claims.C) {})
	})
}

func TestUnsupportedParamOnFirstCase(t *testing.T) {
	type opaque struct{ X int }
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-PARAM",
		Title:  "Unsupported param emits event with reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Params: claims.Params{"obj": opaque{X: 1}}}, func(sub *claims.C) {})
	})
}

func TestNestedCaseEmitsMisuseReason(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-NESTED",
		Title:  "Nested case emits misuse reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "outer"}, func(sub *claims.C) {
			sub.Case(claims.Case{Name: "inner"}, func(sub2 *claims.C) {})
		})
	})
}

func TestInvalidStatusOnSecondCase(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-SECOND-STATUS",
		Title:  "Invalid status on second case emits broken event",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "ok"}, func(sub *claims.C) {
			sub.Record("step", 1)
		})
		c.Case(claims.Case{Name: "bad", Status: "bogus2"}, func(sub *claims.C) {})
	})
}

func TestUnsupportedParamOnSecondCase(t *testing.T) {
	type opaque struct{ X int }
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-SECOND-PARAM",
		Title:  "Unsupported param on second case emits broken event",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "ok"}, func(sub *claims.C) {
			sub.Record("step", 1)
		})
		c.Case(claims.Case{Name: "bad", Params: claims.Params{"obj": opaque{X: 1}}}, func(sub *claims.C) {})
	})
}

func TestParentFatalAfterFirstCase(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "CV-PARENT-FATAL",
		Title:  "Parent fatal after first case emits broken event",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "ok"}, func(sub *claims.C) {
			sub.Record("step", 1)
		})
		c.Fatal("parent exploded after case")
	})
}
`,
	})

	stdout, _, code := runCLICmd(t, repo, "preview", "./...")
	if code != 0 {
		t.Fatalf("preview failed with code %d", code)
	}
	for _, want := range []string{
		"CV-STATUS",
		`invalid claim status \"bogus\"`,
		"CV-PARAM",
		"record accepts JSON-safe scalars",
		"CV-NESTED",
		"nested cases are not supported",
		"CV-SECOND-STATUS",
		`invalid claim status \"bogus2\"`,
		"CV-SECOND-PARAM",
		"CV-PARENT-FATAL",
		"parent exploded after case",
	} {
		// Preview escapes markdown characters in Error lines, so check unescaped core substrings.
		needle := strings.ReplaceAll(want, `\"`, `"`)
		if !strings.Contains(stdout, needle) {
			t.Fatalf("preview output missing %q:\n%s", needle, stdout)
		}
	}
}

func TestTodoBackgroundGoroutineRaceFree(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_todorace_test.go": `package demo_test

import (
	"sync"
	"testing"
	"time"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todorace", Title: "TodoRace", Description: "Todo concurrency."}

func TestTodoConcurrentReadOnExit(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	var captured *claims.C
	done := make(chan struct{})
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "TR-1",
		Title:  "Todo mode flag is race-free on early exit",
		Status: claims.Todo,
		Reason: "pending implementation",
	}, func(c *claims.C) {
		captured = c
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
					_ = captured.Failed()
					captured.Log("bg tick")
					captured.Error("bg error")
					time.Sleep(time.Millisecond)
				}
			}
		}()
		time.Sleep(5 * time.Millisecond)
		c.Fatal("expected todo failure")
	})
	close(done)
	wg.Wait()
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "-draft", "-race", "./..."); code != 0 {
		t.Fatalf("generate -draft -race failed: %s", stderr)
	}
}

func TestParallelSubCasesRaceFree(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_parcase_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "parcase", Title: "ParCase", Description: "Parallel sub-cases."}

func TestParallelCases(t *testing.T) {
	t.Parallel()
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "PARC-1",
		Title:  "Parallel sub-cases record isolated facts",
	}, func(c *claims.C) {
		for _, name := range []string{"alpha", "beta", "gamma"} {
			c.Case(claims.Case{
				Name:   name,
				Params: claims.Params{"item": name},
			}, func(sub *claims.C) {
				sub.Parallel()
				sub.Record("seen", name)
			})
		}
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "-race", "./..."); code != 0 {
		t.Fatalf("generate -race failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "parcase.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"alpha"`, `"beta"`, `"gamma"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("parallel sub-case %s missing in parcase.json:\n%s", want, text)
		}
	}
}

func TestUnmaskedDSNAndEmptyParamKeyRedaction(t *testing.T) {
	t.Parallel()

	dsnPass := "synth-unmasked-dsn-8844"
	emptyKeySec := "synth-empty-key-9955"
	repo := writeTempModule(t, map[string]string{
		"claim_dsn_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "dsn", Title: "DSN", Description: "DSN scrubbing."}

func TestDSNNoteAndRecord(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "DSN-1",
		Title:  "Unmasked DSN credentials scrubbed everywhere",
	}, func(c *claims.C) {
		c.Note("connected to postgres://app:` + dsnPass + `@db.example/prod")
		c.Record("database_url", "postgres://app:` + dsnPass + `@db.example/prod")
		c.Note("error: ` + dsnPass + `")
	})
}

func TestEmptyParamKeyHarvestsSecret(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "DSN-2",
		Title:  "Empty param key harvests masked secret",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Name: "empty-key",
			Params: claims.Params{
				"":    claims.Mask("` + emptyKeySec + `"),
				"ctx": "used ` + emptyKeySec + `",
			},
		}, func(sub *claims.C) {
			sub.Record("ok", true)
		})
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	for _, rel := range []string{"dsn.md", "json/dsn.json"} {
		data, err := os.ReadFile(filepath.Join(repo, "claims", rel))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.Contains(text, dsnPass) {
			t.Fatalf("%s leaked unmasked DSN password %q:\n%s", rel, dsnPass, text)
		}
		if strings.Contains(text, emptyKeySec) {
			t.Fatalf("%s leaked empty-key param secret %q:\n%s", rel, emptyKeySec, text)
		}
	}
}

func TestCaseErrorStillRedactsParamSecrets(t *testing.T) {
	t.Parallel()

	sec1 := "synth-case-err-before-1122"
	sec2 := "synth-case-err-after-3344"
	sec3 := "synth-case-status-err-5566"

	t.Run("unsupported param type", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_err_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "err", Title: "Err", Description: "Param error redaction."}

func TestCaseUnsupportedParam(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "ERR-1",
		Title:  "Unsupported param still redacts secrets",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Name: "case-` + sec1 + `-` + sec2 + `",
			Params: claims.Params{
				"api_key": claims.Mask("` + sec1 + `"),
				"bad":     struct{}{},
				"z_token": claims.Mask("` + sec2 + `"),
			},
		}, func(sub *claims.C) {
			sub.Record("ok", true)
		})
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code for unsupported param, output:\n%s", out)
		}
		if strings.Contains(out, sec1) || strings.Contains(out, sec2) {
			t.Fatalf("secret leaked in go test -json output:\n%s", out)
		}
	})

	t.Run("invalid case status", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_err_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "err", Title: "Err", Description: "Status error redaction."}

func TestCaseInvalidStatus(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "ERR-2",
		Title:  "Invalid status still redacts secrets",
	}, func(c *claims.C) {
		c.Case(claims.Case{
			Name:   "status-` + sec3 + `",
			Status: claims.Status("bogus"),
			Params: claims.Params{
				"api_key": claims.Mask("` + sec3 + `"),
			},
		}, func(sub *claims.C) {
			sub.Record("ok", true)
		})
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code for invalid status, output:\n%s", out)
		}
		if strings.Contains(out, sec3) {
			t.Fatalf("secret leaked in go test -json output:\n%s", out)
		}
	})
}
