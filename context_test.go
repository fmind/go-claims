package claims_test

import (
	"encoding/json/v2"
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
	mod.Test(t, claims.Spec{ID: "TMP-1", Title: "Temp paths stay deterministic"}, func(c *claims.C) {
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
	mod.Test(t, claims.Spec{ID: "BP-1", Title: "Reject opaque param"}, func(c *claims.C) {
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
	mod.Test(t, claims.Spec{ID: "MS-1", Title: "Two failing steps"}, func(c *claims.C) {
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
	mod.Test(t, claims.Spec{ID: "TC-1", Title: "Todo case misuse", Status: claims.Todo}, func(c *claims.C) {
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
	mod.Test(t, claims.Spec{ID: "CL-1", Title: "Cleanup drain", Status: claims.Todo}, func(c *claims.C) {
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
	mod.Test(t, claims.Spec{
		ID:     "TBS-1",
		Title:  "TB outputs and case names scrub harvested secrets",
	}, func(c *claims.C) {
		c.Redact(claims.Mask(sec))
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
	mod.Test(t, claims.Spec{
		ID:     "CV-STATUS",
		Title:  "Invalid status emits event with reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Status: "bogus"}, func(sub *claims.C) {})
	})
}

func TestUnsupportedParamOnFirstCase(t *testing.T) {
	type opaque struct{ X int }
	mod.Test(t, claims.Spec{
		ID:     "CV-PARAM",
		Title:  "Unsupported param emits event with reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "bad", Params: claims.Params{"obj": opaque{X: 1}}}, func(sub *claims.C) {})
	})
}

func TestNestedCaseEmitsMisuseReason(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "CV-NESTED",
		Title:  "Nested case emits misuse reason",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "outer"}, func(sub *claims.C) {
			sub.Case(claims.Case{Name: "inner"}, func(sub2 *claims.C) {})
		})
	})
}

func TestInvalidStatusOnSecondCase(t *testing.T) {
	mod.Test(t, claims.Spec{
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
	mod.Test(t, claims.Spec{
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
	mod.Test(t, claims.Spec{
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
	started := make(chan struct{})
	var markStarted sync.Once
	mod.Test(t, claims.Spec{
		ID:     "TR-1",
		Title:  "Todo mode flag is race-free on early exit",
		Status: claims.Todo,
		Reason: "pending implementation",
	}, func(c *claims.C) {
		captured = c
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					_ = captured.Failed()
					captured.Log("bg tick")
					captured.Error("bg error")
					markStarted.Do(func() { close(started) })
					time.Sleep(time.Millisecond)
				}
			}
		})
		<-started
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
	mod.Test(t, claims.Spec{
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
	mod.Test(t, claims.Spec{
		ID:     "DSN-1",
		Title:  "Unmasked DSN credentials scrubbed everywhere",
	}, func(c *claims.C) {
		c.Note("connected to postgres://app:` + dsnPass + `@db.example/prod")
		c.Record("database_url", "postgres://app:` + dsnPass + `@db.example/prod")
		c.Note("error: ` + dsnPass + `")
	})
}

func TestEmptyParamKeyHarvestsSecret(t *testing.T) {
	mod.Test(t, claims.Spec{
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
	mod.Test(t, claims.Spec{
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
	mod.Test(t, claims.Spec{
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

func TestDynamicSkipAndStepSkipScrubsSecrets(t *testing.T) {
	t.Parallel()

	t.Run("implemented claim dynamic Skip Skipf SkipNow and skipped Step", func(t *testing.T) {
		t.Parallel()
		sec := "synth-dyn-skip-secret-44109"
		repo := writeTempModule(t, map[string]string{
			"claim_skip_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "skip", Title: "Skip", Description: "Dynamic skip."}

func TestSkipWithStep(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SK-1", Title: "Skip inside step"}, func(c *claims.C) {
		sec := "` + sec + `"
		c.Record("tok", claims.Mask(sec))
		c.Step("skip step", func() {
			c.Skip("blocked " + sec)
		})
	})
}

func TestSkipf(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SK-2", Title: "Skipf scrubs secret"}, func(c *claims.C) {
		sec := "` + sec + `"
		c.Record("tok", claims.Mask(sec))
		c.Skipf("env %s missing", sec)
	})
}

func TestSkipNow(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SK-3", Title: "SkipNow sets default reason"}, func(c *claims.C) {
		c.SkipNow()
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code != 0 {
			t.Fatalf("go test -json failed (code %d):\n%s", code, out)
		}
		if strings.Contains(out, sec) {
			t.Fatalf("raw secret leaked in go test -json output:\n%s", out)
		}
		if !strings.Contains(out, `\"status\":\"skipped\",\"title\":\"skip step\"`) {
			t.Fatalf("expected skipped step in claims.event:\n%s", out)
		}

		if _, stderr, genCode := runCLICmd(t, repo, "generate", "-draft", "./..."); genCode != 0 {
			t.Fatalf("generate -draft failed: %s", stderr)
		}
		tree := readDirTree(t, filepath.Join(repo, "claims"))
		for name, data := range tree {
			if strings.Contains(string(data), sec) {
				t.Fatalf("raw secret leaked in %s:\n%s", name, data)
			}
		}

		var report struct {
			Claims []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Cases  []struct {
					Reason string `json:"reason"`
					Steps  []struct {
						Status string `json:"status"`
						Title  string `json:"title"`
					} `json:"steps"`
				} `json:"cases"`
			} `json:"claims"`
		}
		if err := json.Unmarshal(tree["json/skip.json"], &report); err != nil {
			t.Fatalf("unmarshal json/skip.json: %v", err)
		}
		byID := make(map[string]int, len(report.Claims))
		for i, cl := range report.Claims {
			byID[cl.ID] = i
		}
		for _, want := range []struct {
			id     string
			reason string
		}{
			{id: "SK-1", reason: "blocked ***"},
			{id: "SK-2", reason: "env *** missing"},
			{id: "SK-3", reason: "skipped"},
		} {
			idx, ok := byID[want.id]
			if !ok {
				t.Fatalf("missing claim %s in skip.json: %s", want.id, tree["json/skip.json"])
			}
			cl := report.Claims[idx]
			if cl.Status != "skipped" {
				t.Errorf("%s status = %q, want %q", want.id, cl.Status, "skipped")
			}
			if len(cl.Cases) != 1 || cl.Cases[0].Reason != want.reason {
				t.Errorf("%s cases = %+v, want reason %q", want.id, cl.Cases, want.reason)
			}
			if want.id == "SK-1" {
				if len(cl.Cases[0].Steps) != 1 || cl.Cases[0].Steps[0].Title != "skip step" || cl.Cases[0].Steps[0].Status != "skipped" {
					t.Errorf("SK-1 steps = %+v, want skip step marked skipped", cl.Cases[0].Steps)
				}
			}
		}
	})

	t.Run("todo claim calling Skip Skipf or SkipNow fails loudly as broken", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_todoskip_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todoskip", Title: "TodoSkip", Description: "Todo skip misuse."}

func TestTodoSkip(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TS-1", Title: "Todo Skip", Status: claims.Todo}, func(c *claims.C) {
		c.Skip("nope")
	})
}

func TestTodoSkipf(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TS-2", Title: "Todo Skipf", Status: claims.Todo}, func(c *claims.C) {
		c.Skipf("nope %d", 1)
	})
}

func TestTodoSkipNow(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TS-3", Title: "Todo SkipNow", Status: claims.Todo}, func(c *claims.C) {
		c.SkipNow()
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code for todo Skip misuse, got 0:\n%s", out)
		}
		if strings.Contains(out, "unexpectedly passed") {
			t.Fatalf("unexpected XPASS message in output:\n%s", out)
		}
		for _, want := range []string{"TestTodoSkip", "TestTodoSkipf", "TestTodoSkipNow"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing test %s in output:\n%s", want, out)
			}
		}
		if count := strings.Count(out, "todo claim must not call Skip"); count < 3 {
			t.Fatalf("expected at least 3 'todo claim must not call Skip' diagnostics, got %d:\n%s", count, out)
		}
	})
}

func TestFailFailNowErrorfAndPanicIsolation(t *testing.T) {
	t.Parallel()

	t.Run("normal Fail FailNow Errorf scrub secrets and emit broken events", func(t *testing.T) {
		t.Parallel()
		sec := "synth-normal-fail-secret-55201"
		repo := writeTempModule(t, map[string]string{
			"claim_fail_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "fail", Title: "Fail", Description: "Normal fail methods."}

func TestNormalFail(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "NF-1", Title: "Fail marks broken"}, func(c *claims.C) {
		c.Fail()
	})
}

func TestNormalFailNow(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "NF-2", Title: "FailNow aborts body"}, func(c *claims.C) {
		c.FailNow()
		c.Record("after", true)
	})
}

func TestNormalErrorf(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "NF-3", Title: "Errorf scrubs secret"}, func(c *claims.C) {
		sec := "` + sec + `"
		c.Record("tok", claims.Mask(sec))
		c.Errorf("bad %s", sec)
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit code, got 0:\n%s", out)
		}
		if strings.Contains(out, sec) {
			t.Fatalf("raw secret leaked in go test -json output:\n%s", out)
		}
		if strings.Contains(out, `"after"`) || strings.Contains(out, `\"after\"`) {
			t.Fatalf("code after FailNow executed:\n%s", out)
		}

		stdout, stderr, pcode := runCLICmd(t, repo, "preview", "./...")
		if pcode != 0 {
			t.Fatalf("preview failed (code %d): %s", pcode, stderr)
		}
		if strings.Contains(stdout, sec) {
			t.Fatalf("raw secret leaked in preview output:\n%s", stdout)
		}
		for _, want := range []string{"claim failed", `bad \*\*\*`} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("preview output missing %q:\n%s", want, stdout)
			}
		}
	})

	t.Run("todo Fail FailNow Errorf and body or cleanup panic stay green", func(t *testing.T) {
		t.Parallel()
		sec := "synth-todo-fail-secret-66312"
		repo := writeTempModule(t, map[string]string{
			"claim_todofail_test.go": `package demo_test

import (
	"os"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todofail", Title: "TodoFail", Description: "Todo fail methods."}

func TestTodoFail(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TD-FAIL", Title: "Todo Fail", Status: claims.Todo}, func(c *claims.C) {
		c.Fail()
		if !c.Failed() {
			panic("expected Failed() == true")
		}
		c.Record("after_fail", true)
	})
}

func TestTodoFailNow(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TD-FAILNOW", Title: "Todo FailNow", Status: claims.Todo}, func(c *claims.C) {
		c.FailNow()
		c.Record("after_failnow", true)
	})
}

func TestTodoErrorf(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TD-ERRORF", Title: "Todo Errorf", Status: claims.Todo}, func(c *claims.C) {
		sec := "` + sec + `"
		c.Record("tok", claims.Mask(sec))
		c.Errorf("err %s", sec)
	})
}

func TestTodoPanic(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "clean.log")
	mod.Test(t, claims.Spec{ID: "TD-PANIC", Title: "Todo Panic", Status: claims.Todo}, func(c *claims.C) {
		appendLog := func(s string) {
			f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				panic(err)
			}
			_, _ = f.WriteString(s + "\n")
			_ = f.Close()
		}
		c.Cleanup(func() { appendLog("outer") })
		c.Cleanup(func() {
			appendLog("inner")
			panic("cleanup-boom")
		})
		c.Step("panic step", func() {
			panic("boom-todo")
		})
	})
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "inner\nouter\n"; got != want {
		t.Fatalf("cleanup order = %q, want %q", got, want)
	}
}
`,
		})

		if _, stderr, code := runCLICmd(t, repo, "generate", "-draft", "./..."); code != 0 {
			t.Fatalf("generate -draft failed (code %d): %s", code, stderr)
		}
		tree := readDirTree(t, filepath.Join(repo, "claims"))
		for name, data := range tree {
			if strings.Contains(string(data), sec) {
				t.Fatalf("raw secret leaked in %s:\n%s", name, data)
			}
		}

		var report struct {
			Claims []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Cases  []struct {
					Reason  string `json:"reason"`
					Records []struct {
						Key string `json:"key"`
					} `json:"records"`
					Steps []struct {
						Status string `json:"status"`
						Title  string `json:"title"`
					} `json:"steps"`
				} `json:"cases"`
			} `json:"claims"`
		}
		if err := json.Unmarshal(tree["json/todofail.json"], &report); err != nil {
			t.Fatalf("unmarshal json/todofail.json: %v", err)
		}
		byID := make(map[string]int, len(report.Claims))
		for i, cl := range report.Claims {
			byID[cl.ID] = i
		}
		for _, id := range []string{"TD-FAIL", "TD-FAILNOW", "TD-ERRORF", "TD-PANIC"} {
			idx, ok := byID[id]
			if !ok {
				t.Fatalf("missing claim %s in todofail.json: %s", id, tree["json/todofail.json"])
			}
			cl := report.Claims[idx]
			if cl.Status != "todo" {
				t.Errorf("%s status = %q, want %q", id, cl.Status, "todo")
			}
		}
		tdFail := report.Claims[byID["TD-FAIL"]].Cases[0]
		if len(tdFail.Records) != 1 || tdFail.Records[0].Key != "after_fail" {
			t.Errorf("TD-FAIL records = %+v, want after_fail", tdFail.Records)
		}
		tdFailNow := report.Claims[byID["TD-FAILNOW"]].Cases[0]
		if len(tdFailNow.Records) != 0 {
			t.Errorf("TD-FAILNOW records = %+v, want none after FailNow", tdFailNow.Records)
		}
		tdPanic := report.Claims[byID["TD-PANIC"]].Cases[0]
		if tdPanic.Reason != "boom-todo" {
			t.Errorf("TD-PANIC reason = %q, want %q", tdPanic.Reason, "boom-todo")
		}
		if len(tdPanic.Steps) != 1 || tdPanic.Steps[0].Title != "panic step" || tdPanic.Steps[0].Status != "failed" {
			t.Errorf("TD-PANIC steps = %+v, want panic step marked failed", tdPanic.Steps)
		}
	})

	t.Run("implemented Step panic marks step failed and re-panics", func(t *testing.T) {
		t.Parallel()
		repo := writeTempModule(t, map[string]string{
			"claim_steppanic_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "steppanic", Title: "StepPanic", Description: "Step panic re-panic."}

func TestStepPanic(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SP-1", Title: "Step panic marks failed"}, func(c *claims.C) {
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			c.Step("boom", func() {
				panic("step-boom")
			})
		}()
		if recovered != "step-boom" {
			c.Fatalf("recovered = %v, want %q", recovered, "step-boom")
		}
	})
}
`,
		})

		out, code := runGoTestCmd(t, repo, "-json", "./...")
		if code != 0 {
			t.Fatalf("go test -json failed (code %d):\n%s", code, out)
		}
		if !strings.Contains(out, `\"status\":\"failed\",\"title\":\"boom\"`) {
			t.Fatalf("expected failed step 'boom' in claims.event:\n%s", out)
		}
	})
}

func TestOutputAndArtifactDirScrubSecretsAndPaths(t *testing.T) {
	t.Parallel()

	sec := "synth-output-writer-secret-83920"
	repo := writeTempModule(t, map[string]string{
		"claim_tb127_test.go": `package demo_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "tb127", Title: "TB127", Description: "Go 1.27 Output and ArtifactDir scrubbing."}

func TestOutputAndArtifactDir(t *testing.T) {
	sec := "` + sec + `"
	mod.Test(t, claims.Spec{
		ID:     "TB127-1",
		Title:  "Output scrubs secrets and ArtifactDir scrubs local path",
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(sec))
		if _, err := fmt.Fprintf(c.Output(), "streamed %s\n", sec); err != nil {
			c.Fatalf("Output write failed: %v", err)
		}
		artDir := c.ArtifactDir()
		c.Record("artifact", filepath.Join(artDir, "trace.txt"))
		if _, err := fmt.Fprintf(c.Output(), "artifact %s\n", filepath.Join(artDir, "trace.txt")); err != nil {
			c.Fatalf("Output path write failed: %v", err)
		}
	})
}

func TestTodoOutputScrubsSecret(t *testing.T) {
	sec := "` + sec + `"
	mod.Test(t, claims.Spec{
		ID:     "TB127-2",
		Title:  "Todo Output scrubs secrets without leaking",
		Status: claims.Todo,
		Reason: "pending",
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(sec))
		if _, err := fmt.Fprintf(c.Output(), "todo %s\n", sec); err != nil {
			c.Fatalf("Todo Output write failed: %v", err)
		}
		c.Fatal("expected todo failure")
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	if strings.Contains(out, sec) {
		t.Fatalf("raw secret leaked via c.Output() in go test -json:\n%s", out)
	}
	if !strings.Contains(out, "streamed ***") || !strings.Contains(out, "todo ***") || !strings.Contains(out, `artifact \u003ctmp\u003e/trace.txt`) {
		t.Fatalf("expected scrubbed c.Output() messages in go test -json:\n%s", out)
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "./..."); genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, "claims", "json", "tb127.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"value": "<tmp>/trace.txt"`) {
		t.Fatalf("expected deterministic <tmp>/trace.txt from ArtifactDir(), got:\n%s", string(data))
	}
	if _, stderr, checkCode := runCLICmd(t, repo, "check", "./..."); checkCode != 0 {
		t.Fatalf("check failed due to ArtifactDir drift: %s", stderr)
	}
}

func TestOutputWriterScrubsAcrossChunkBoundaries(t *testing.T) {
	t.Parallel()

	sec := "synth-chunk-secret-4815162342"
	repo := writeTempModule(t, map[string]string{
		"claim_chunk_test.go": `package demo_test

import (
	"io"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "chunk", Title: "Chunk", Description: "Chunked Output scrubbing."}

func TestChunkedOutput(t *testing.T) {
	sec := "` + sec + `"
	mod.Test(t, claims.Spec{
		ID:     "CHK-1",
		Title:  "Split writes across secret, DSN, and temp path never leak",
	}, func(c *claims.C) {
		c.Record("tok", claims.Mask(sec))
		w := c.Output()
		// Split secret across writes shorter than 16 bytes.
		_, _ = io.WriteString(w, "sec "+sec[:10])
		_, _ = io.WriteString(w, sec[10:]+"\n")
		// Split DSN across "://" and "@".
		_, _ = io.WriteString(w, "dsn https://user:synth-pw-77")
		_, _ = io.WriteString(w, "@db.example.invalid/app\n")
		// Split temp dir path across writes without trailing newline (must flush on cleanup).
		dir := c.TempDir()
		full := filepath.Join(dir, "tail.txt")
		mid := len(dir) / 2
		_, _ = io.WriteString(w, "tail "+full[:mid])
		_, _ = io.WriteString(w, full[mid:])
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	for _, leak := range []string{sec, sec[:10], "synth-pw-77"} {
		if strings.Contains(out, leak) {
			t.Fatalf("chunked c.Output() leaked %q:\n%s", leak, out)
		}
	}
	for _, want := range []string{"sec ***", "dsn https://***@db.example.invalid/app", `tail \u003ctmp\u003e/tail.txt`} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected scrubbed chunked output %q:\n%s", want, out)
		}
	}

	t.Run("newline-free line over 8192 bytes never splits secret DSN or temp path", func(t *testing.T) {
		t.Parallel()
		longSec := "synth-secret-value-1"
		splitSec := "synth-long-split-secret-22"
		longRepo := writeTempModule(t, map[string]string{
			"claim_longline_test.go": `package demo_test

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "longline", Title: "LongLine", Description: "Over-limit Output scrubbing."}

func TestLongLineOutput(t *testing.T) {
	sec := "` + longSec + `"
	splitSec := "` + splitSec + `"
	mod.Test(t, claims.Spec{
		ID:     "LL-1",
		Title:  "Long newline-free Output writes never leak across flush cuts",
	}, func(c *claims.C) {
		c.Record("tok1", claims.Mask(sec))
		c.Record("tok2", claims.Mask(splitSec))
		w := c.Output()
		// Place complete secret straddling len-256 (7954 in an 8210-byte write).
		_, _ = io.WriteString(w, strings.Repeat("a", 7940)+sec+strings.Repeat("b", 250))
		// Place complete DSN straddling cut.
		_, _ = io.WriteString(w, strings.Repeat("c", 7935)+"https://u:"+"synth-pw-77"+"@db.example.invalid/app"+strings.Repeat("d", 231))
		// Place temp path straddling cut.
		dir := c.TempDir()
		full := filepath.Join(dir, "long.txt")
		_, _ = io.WriteString(w, strings.Repeat("e", 8000-len(dir)/2)+full+strings.Repeat("f", 240))
		// Split 26-byte secret across two writes: 18 bytes in write 1 (>16) and 8 bytes in write 2.
		_, _ = io.WriteString(w, strings.Repeat("g", 8200)+splitSec[:18])
		_, _ = io.WriteString(w, splitSec[18:]+"\n")
	})
}
`,
		})
		longOut, longCode := runGoTestCmd(t, longRepo, "-json", "./...")
		if longCode != 0 {
			t.Fatalf("go test -json failed (code %d):\n%s", longCode, longOut)
		}
		for _, leak := range []string{longSec, "synth-secret-v", "alue-1", "synth-pw-77", splitSec, splitSec[:18], splitSec[18:]} { // typos: ignore-line
			if strings.Contains(longOut, leak) {
				t.Fatalf("long-line c.Output() leaked %q", leak)
			}
		}
	})
}

func TestParentPanicPreservesReasonAndEmitsBrokenAfterCase(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_ppanic_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "ppanic", Title: "PPanic", Description: "Parent panic handling."}

func TestSinglePanicReason(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PP-SINGLE",
		Title:  "Single-case panic preserves panic reason",
	}, func(c *claims.C) {
		panic("single-panic-sentinel")
	})
}

func TestPanicAfterPassingCase(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PP-AFTER",
		Title:  "Panic after passing case emits broken event",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "ok"}, func(sub *claims.C) {
			sub.Record("ok", true)
		})
		panic("after-case-panic-sentinel")
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 {
		t.Fatalf("expected failing exit code for panicking claims, got 0:\n%s", out)
	}

	// Run each panicking test independently because an unrecovered panic terminates its test binary.
	for _, tc := range []struct {
		testName string
		want     string
	}{
		{testName: "TestSinglePanicReason", want: "single-panic-sentinel"},
		{testName: "TestPanicAfterPassingCase", want: "after-case-panic-sentinel"},
	} {
		prevOut, prevErr, prevCode := runCLICmd(t, repo, "preview", "-run", "^"+tc.testName+"$", "./...")
		if prevCode != 0 {
			t.Fatalf("preview(%s) failed (code %d): %s", tc.testName, prevCode, prevErr)
		}
		if !strings.Contains(prevOut, tc.want) {
			t.Fatalf("preview(%s) output missing %q:\n%s", tc.testName, tc.want, prevOut)
		}
	}
}

func TestCapsAndEdgeRecordsBlackBox(t *testing.T) {
	t.Parallel()

	lateRecSec := "synth-cap-rec-secret-11223"
	lateNoteSec := "synth-cap-note-secret-33445"
	emptyKeySec := "synth-empty-key-secret-55667"
	repo := writeTempModule(t, map[string]string{
		"claim_caps_test.go": `package demo_test

import (
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "caps", Title: "Caps", Description: "Record and step caps."}

func TestRecordAndStepCaps(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "CAP-1",
		Title:  "Records and steps cap cleanly while still harvesting secrets",
	}, func(c *claims.C) {
		c.Note("   \t ")
		c.Record("   ", claims.Mask("` + emptyKeySec + `"))
		for i := range 52 {
			c.Record(fmt.Sprintf("k%02d", i), i)
		}
		c.Record("after_cap", claims.Mask("` + lateRecSec + `"))
		c.Note("late dsn postgres://u:` + lateNoteSec + `@db.example.invalid/app")
		c.Note("leaked ` + emptyKeySec + ` and ` + lateRecSec + `")
		c.Step("   ", func() {})
		c.Step("   ", func() {
			c.Step("inner child", func() {})
		})
		for i := range 101 {
			c.Step(fmt.Sprintf("s%03d", i), func() {})
		}
		var recurse func(d int)
		deepCalled := false
		recurse = func(d int) {
			if d == 10 {
				deepCalled = true
				return
			}
			c.Step(fmt.Sprintf("d%d", d), func() { recurse(d + 1) })
		}
		recurse(0)
		if !deepCalled {
			c.Fatal("callback beyond maxStepDepth was not called")
		}
	})
}

func TestNoteCap(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "CAP-2",
		Title:  "Notes cap with truncation marker",
	}, func(c *claims.C) {
		for i := range 52 {
			c.Note(fmt.Sprintf("note-%02d", i))
		}
	})
}
`,
	})

	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	tree := readDirTree(t, filepath.Join(repo, "claims"))
	for name, data := range tree {
		for _, sec := range []string{lateRecSec, lateNoteSec, emptyKeySec} {
			if strings.Contains(string(data), sec) {
				t.Fatalf("past-cap or empty-key secret %q leaked in %s:\n%s", sec, name, data)
			}
		}
	}
	js := string(tree["json/caps.json"])
	if !strings.Contains(js, "... [truncated]") {
		t.Fatalf("expected truncation marker in caps.json:\n%s", js)
	}
	if !strings.Contains(js, "(unnamed step)") {
		t.Fatalf("expected (unnamed step) for unnamed parent step in caps.json:\n%s", js)
	}
}

func TestCAttrScrubsAndRejectsReservedKeys(t *testing.T) {
	t.Parallel()

	sec := "synth-attr-val-77321"
	rawSensitiveVal := "synth-raw-key-masked-99104"
	repo := writeTempModule(t, map[string]string{
		"claim_attr_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "attr", Title: "Attr", Description: "Attr scrubbing."}

func TestAttrScrub(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ATTR-1", Title: "Attr scrubs secrets"}, func(c *claims.C) {
		sec := "` + sec + `"
		c.Record("tok", claims.Mask(sec))
		c.Attr("k-"+sec, "v-"+sec)
		c.Redact("secret")
		c.Attr("my_secret", "` + rawSensitiveVal + `")
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	if strings.Contains(out, sec) || strings.Contains(out, rawSensitiveVal) {
		t.Fatalf("c.Attr leaked secret:\n%s", out)
	}
	if !strings.Contains(out, `"Key":"k-***"`) || !strings.Contains(out, `"Value":"v-***"`) {
		t.Fatalf("expected scrubbed attr key/value in output:\n%s", out)
	}
	if !strings.Contains(out, `"Key":"my_***","Value":"***"`) {
		t.Fatalf("expected sensitive raw key to mask attr value even after key scrubbing:\n%s", out)
	}

	reservedRepo := writeTempModule(t, map[string]string{
		"claim_attr_res_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "attrres", Title: "AttrRes", Description: "Reserved attr."}

func TestAttrReserved(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "ATTR-2", Title: "Reject reserved attr key"}, func(c *claims.C) {
		c.Attr("claims.event", "{}")
	})
}
`,
	})
	resOut, resCode := runGoTestCmd(t, reservedRepo, "-json", "./...")
	if resCode == 0 || !strings.Contains(resOut, "reserved attribute key") {
		t.Fatalf("expected reserved attr rejection (code=%d):\n%s", resCode, resOut)
	}
}

func TestCOutputLongDSNAndSplitWrite(t *testing.T) {
	t.Parallel()

	midSecret := "synth-mid-dsn-secret-" + strings.Repeat("a", 320)
	longSecret := "synth-long-dsn-secret-" + strings.Repeat("b", 9500)
	repo := writeTempModule(t, map[string]string{
		"claim_outdsn_test.go": `package demo_test

import (
	"io"
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "outdsn", Title: "OutDSN", Description: "Long DSN output."}

func TestLongDSNSplit(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "DSN-1", Title: "Long split DSN stays redacted"}, func(c *claims.C) {
		w := c.Output()
		buf := make([]byte, 8200)
		for i := range buf {
			buf[i] = 'x'
		}
		_, _ = w.Write(append(buf, []byte(" https://u:` + midSecret + `")...))
		_, _ = io.WriteString(w, "@db.internal/app\n")
		_, _ = io.WriteString(w, "next https://u:` + longSecret + `")
		_, _ = io.WriteString(w, "@other.internal/done\n")
		// Split right inside "://" (len 8193, overlap 256, cut 7937).
		_, _ = io.WriteString(w, strings.Repeat("x", 7931)+"https://u:"+strings.Repeat("p", 249))
		_, _ = io.WriteString(w, "@split.internal/a\n")
		// Non-letter before scheme ("1https://") and digit in scheme ("s3://").
		_, _ = io.WriteString(w, strings.Repeat("x", 8200)+"1https://u:"+strings.Repeat("q", 300))
		_, _ = io.WriteString(w, "@digitpref.internal/b\n")
		_, _ = io.WriteString(w, strings.Repeat("x", 7934)+"s3://u:"+strings.Repeat("r", 249))
		_, _ = io.WriteString(w, "@s3.internal/c\n")
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code != 0 {
		t.Fatalf("go test -json failed (code %d):\n%s", code, out)
	}
	for _, needle := range []string{
		"synth-mid-dsn-secret",
		"synth-long-dsn-secret",
		strings.Repeat("p", 20),
		strings.Repeat("q", 20),
		strings.Repeat("r", 20),
	} {
		if strings.Contains(out, needle) {
			t.Fatalf("c.Output() leaked %q across chunk boundary", needle)
		}
	}
	for _, want := range []string{
		"https://***@db.internal/app",
		"https://***@other.internal/done",
		"https://***@split.internal/a",
		"1https://***@digitpref.internal/b",
		"s3://***@s3.internal/c",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected redacted DSN %q preserved in output", want)
		}
	}
}

func TestAttrRejectsPathPrefixedReservedKey(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_attrspoof_test.go": `package demo_test

import (
	"os"
	"path/filepath"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "attrspoof", Title: "AttrSpoof", Description: "Attr spoofing guard."}

func TestSpoofedAttr(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "SP-1", Title: "Reject path-prefixed reserved attr key"}, func(c *claims.C) {
		wd, _ := os.Getwd()
		c.Attr(filepath.Join(wd, "claims.event"), "{}")
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 || !strings.Contains(out, "reserved attribute key") {
		t.Fatalf("expected path-prefixed reserved attr rejection (code=%d):\n%s", code, out)
	}
}

func TestNoteAndStepCollapsiblePrefixDSN(t *testing.T) {
	t.Parallel()

	dsnPw := "synth-step-note-dsn-55119"
	sec := "synth-step-note-sec-66228"
	lateSec := "synth-late-prefix-sec-77339"
	repo := writeTempModule(t, map[string]string{
		"claim_clip_test.go": `package demo_test

import (
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "clip", Title: "Clip", Description: "Scrub before clip."}

func TestScrubBeforeClip(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "CLIP-1", Title: "Note and Step scrub before clipping"}, func(c *claims.C) {
		prefix := strings.Repeat(" ", 4090)
		dsn := "postgres://admin:` + dsnPw + `@db.example.invalid/prod"
		c.Record("tok", claims.Mask("` + sec + `"))
		c.Note(prefix + dsn + " ` + sec + `")
		c.Step(prefix+dsn+" ` + sec + ` ` + lateSec + `", func() {
			c.Record("late_tok", claims.Mask("` + lateSec + `"))
		})
	})
}
`,
	})
	if _, stderr, code := runCLICmd(t, repo, "generate", "./..."); code != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	tree := readDirTree(t, filepath.Join(repo, "claims"))
	for name, data := range tree {
		text := string(data)
		if strings.Contains(text, dsnPw) || strings.Contains(text, sec) || strings.Contains(text, lateSec) || strings.Contains(text, "synth-step-note") || strings.Contains(text, "synth-late-prefix") {
			t.Fatalf("leaked secret or DSN prefix in %s:\n%s", name, text)
		}
	}
	if !strings.Contains(string(tree["clip.md"]), `postgres://\*\*\*@db.example.invalid/prod`) {
		t.Fatalf("expected scrubbed DSN to survive collapsible prefix in clip.md:\n%s", tree["clip.md"])
	}
	if !strings.Contains(string(tree["json/clip.json"]), "postgres://***@db.example.invalid/prod *** ***") {
		t.Fatalf("expected scrubbed DSN and late secret in json/clip.json:\n%s", tree["json/clip.json"])
	}
}

func TestTodoChdirAndSetenvMisuse(t *testing.T) {
	t.Parallel()

	repo := writeTempModule(t, map[string]string{
		"claim_todotb_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "todotb", Title: "TodoTB", Description: "Todo Chdir/Setenv guards."}

func TestTodoChdir(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TTB-1", Title: "Todo Chdir fails loudly", Status: claims.Todo}, func(c *claims.C) {
		c.Chdir(c.TempDir())
	})
}

func TestTodoSetenv(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "TTB-2", Title: "Todo Setenv fails loudly", Status: claims.Todo}, func(c *claims.C) {
		c.Setenv("GO_CLAIMS_TEST_VAR", "1")
	})
}
`,
	})
	out, code := runGoTestCmd(t, repo, "-json", "./...")
	if code == 0 {
		t.Fatalf("expected Todo Chdir/Setenv to fail loudly, got code 0:\n%s", out)
	}
	for _, want := range []string{"cannot call Chdir inside a Todo claim", "cannot call Setenv inside a Todo claim"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing misuse diagnostic %q:\n%s", want, out)
		}
	}

	okRepo := writeTempModule(t, map[string]string{
		"claim_oktb_test.go": `package demo_test

import (
	"os"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "oktb", Title: "OkTB", Description: "Implemented Chdir/Setenv."}

func TestImplementedChdirSetenv(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "OTB-1", Title: "Implemented Chdir and Setenv work"}, func(c *claims.C) {
		c.Chdir(c.TempDir())
		c.Setenv("GO_CLAIMS_OK_VAR", "yes")
		if os.Getenv("GO_CLAIMS_OK_VAR") != "yes" {
			c.Fatal("setenv did not take effect")
		}
	})
}
`,
	})
	if out, okCode := runGoTestCmd(t, okRepo, "./..."); okCode != 0 {
		t.Fatalf("implemented Chdir/Setenv failed (code %d):\n%s", okCode, out)
	}
}

func TestParentCallsAfterCaseFailClosed(t *testing.T) {
	t.Parallel()

	sec := "synth-parent-after-case-77123"
	for _, tc := range []struct {
		name string
		call string
		want string
	}{
		{name: "Record", call: `c.Record("late", claims.Mask("` + sec + `"))`, want: "claims.Record: called on parent *claims.C after c.Case"},
		{name: "Note", call: `c.Note("postgres://" + "u:" + "` + sec + `@db.example.invalid/app")`, want: "claims.Note: called on parent *claims.C after c.Case"},
		{name: "Step", call: `c.Step("postgres://" + "u:" + "` + sec + `@db.example.invalid/app", func() {})`, want: "claims.Step: called on parent *claims.C after c.Case"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := writeTempModule(t, map[string]string{
				"claim_parafter_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "parafter", Title: "ParAfter", Description: "Parent after Case guard."}

func TestParentAfterCase(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "PA-1", Title: "Reject parent call after Case"}, func(c *claims.C) {
		c.Case(claims.Case{Name: "sub"}, func(sub *claims.C) {
			` + tc.call + `
		})
		c.Log("after ` + sec + `")
	})
}
`,
			})
			out, code := runGoTestCmd(t, repo, "-race", "-json", "./...")
			if code == 0 {
				t.Fatalf("expected failure for parent %s after c.Case, got code 0:\n%s", tc.name, out)
			}
			if strings.Contains(out, sec) {
				t.Fatalf("secret leaked on parent %s misuse:\n%s", tc.name, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("expected %q in output:\n%s", tc.want, out)
			}
		})
	}
}

func TestRedactScrubsWithoutEmittingRecord(t *testing.T) {
	t.Parallel()

	s1 := "synth-redact-str-1010"
	s2 := "synth-redact-bytes-2020"
	s3 := "synth-redact-mask-3030"
	s4 := "synth-redact-err-4040"
	repo := writeTempModule(t, map[string]string{
		"claim_redact_test.go": `package demo_test

import (
	"errors"
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "redact", Title: "Redact", Description: "Explicit redaction."}

func TestRedactSingle(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "RED-1", Title: "Redact scrubs without emitting record entries"}, func(c *claims.C) {
		c.Redact("` + s1 + `", []byte("` + s2 + `"), claims.Mask("` + s3 + `"), errors.New("` + s4 + `"))
		c.Step("step ` + s1 + ` ` + s2 + `", func() {
			c.Note("note ` + s3 + ` ` + s4 + `")
			c.Log("log ` + s1 + `")
			_, _ = fmt.Fprintln(c.Output(), "out ` + s2 + `")
			c.Record("summary", "saw ` + s4 + `")
		})
	})
}

func TestRedactTodoReason(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "RED-TODO", Title: "Redact scrubs todo failure message", Status: claims.Todo}, func(c *claims.C) {
		c.Redact("` + s1 + `")
		c.Fatal("boom ` + s1 + `")
	})
}

func TestRedactParentPropagatesToCase(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "RED-CASE", Title: "Parent Redact propagates into sub-cases"}, func(c *claims.C) {
		c.Redact("` + s1 + `", claims.Mask("` + s3 + `"))
		c.Case(claims.Case{
			Name:   "case-` + s1 + `",
			Params: claims.Params{"echo": "val-` + s3 + `"},
			Tags:   []string{"tag-` + s1 + `"},
		}, func(sub *claims.C) {
			sub.Note("note ` + s1 + `")
			sub.Record("ctx", "seen ` + s3 + `")
		})
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-race", "-json", "./...")
	if code != 0 {
		t.Fatalf("go test failed (code %d):\n%s", code, out)
	}
	for _, leak := range []string{s1, s2, s3, s4} {
		if strings.Contains(out, leak) {
			t.Fatalf("secret %q leaked in go test -json:\n%s", leak, out)
		}
	}
	if _, stderr, genCode := runCLICmd(t, repo, "generate", "-race", "./..."); genCode != 0 {
		t.Fatalf("generate failed: %s", stderr)
	}
	rawJSON, err := os.ReadFile(filepath.Join(repo, "claims", "json", "redact.json"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(rawJSON)
	for _, leak := range []string{s1, s2, s3, s4} {
		if strings.Contains(js, leak) {
			t.Fatalf("secret %q leaked in redact.json:\n%s", leak, js)
		}
	}
	var report struct {
		Claims []struct {
			ID    string `json:"id"`
			Cases []struct {
				Records []map[string]any `json:"records"`
			} `json:"cases"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(rawJSON, &report); err != nil {
		t.Fatal(err)
	}
	for _, cl := range report.Claims {
		if cl.ID == "RED-1" {
			// Only the explicit Note and Record("summary", ...) should appear.
			if len(cl.Cases[0].Records) != 2 {
				t.Fatalf("RED-1 emitted extra records from c.Redact: %#v", cl.Cases[0].Records)
			}
		}
		if cl.ID == "RED-TODO" && len(cl.Cases[0].Records) != 0 {
			t.Fatalf("RED-TODO emitted records from c.Redact: %#v", cl.Cases[0].Records)
		}
	}
}

func TestCaseAfterParentEvidenceFailsClosed(t *testing.T) {
	t.Parallel()

	paramSec := "synth-precase-param-8877"
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "after parent Step", body: `c.Step("before", func() {}); c.Case(claims.Case{Name: "sub", Params: claims.Params{"api_key": "` + paramSec + `"}}, func(sub *claims.C) {})`},
		{name: "after parent Note", body: `c.Note("before"); c.Case(claims.Case{Name: "sub", Params: claims.Params{"api_key": "` + paramSec + `"}}, func(sub *claims.C) {})`},
		{name: "after parent Record", body: `c.Record("k", "v"); c.Case(claims.Case{Name: "sub", Params: claims.Params{"api_key": "` + paramSec + `"}}, func(sub *claims.C) {})`},
		{name: "inside parent Step", body: `c.Step("wrap", func() { c.Case(claims.Case{Name: "sub", Params: claims.Params{"api_key": "` + paramSec + `"}}, func(sub *claims.C) {}) })`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := writeTempModule(t, map[string]string{
				"claim_precase_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "precase", Title: "PreCase", Description: "Fail closed before Case."}

func TestPreCase(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "PC-1", Title: "Reject Case after parent evidence"}, func(c *claims.C) {
		c.Cleanup(func() { c.Log("cleanup ` + paramSec + `") })
		` + tc.body + `
	})
}
`,
			})
			out, code := runGoTestCmd(t, repo, "-race", "-json", "./...")
			if code == 0 {
				t.Fatalf("expected failure for Case %s, got code 0:\n%s", tc.name, out)
			}
			if !strings.Contains(out, "c.Redact") || !strings.Contains(out, "cannot call Case after parent Step, Note, or Record") {
				t.Fatalf("expected c.Redact guidance for Case %s:\n%s", tc.name, out)
			}
			if strings.Contains(out, paramSec) {
				t.Fatalf("param secret leaked on rejected Case %s:\n%s", tc.name, out)
			}
		})
	}
}

func TestRedactFailsClosedOnDepthNodeByteAndLineLimits(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		setup string
	}{
		{
			name: "node budget exceeded",
			setup: `items := make([]string, 260)
		for i := range items { items[i] = fmt.Sprintf("synth-%03d", i) }
		c.Redact(items)`,
		},
		{
			name: "depth limit exceeded",
			setup: `type node struct{ Next *node }
		var root *node
		for range 8 { root = &node{Next: root} }
		c.Redact(root)`,
		},
		{
			name:  "line limit exceeded",
			setup: `c.Redact(strings.Repeat("secret-row\n", 70))`,
		},
		{
			name:  "byte limit exceeded",
			setup: `c.Redact(make([]byte, 65537))`,
		},
		{
			name: "todo mode fails loudly as misuse",
			setup: `items := make([]string, 260)
		c.Redact(items)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			statusLine := ""
			if strings.Contains(tc.name, "todo") {
				statusLine = "Status: claims.Todo,"
			}
			repo := writeTempModule(t, map[string]string{
				"claim_redlim_test.go": `package demo_test

import (
	"fmt"
	"strings"
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "redlim", Title: "RedLim", Description: "Redact limit checks."}

func TestRedLim(t *testing.T) {
	_ = fmt.Sprintf
	_ = strings.Repeat
	mod.Test(t, claims.Spec{ID: "RL-1", Title: "Fail closed on Redact bounds", ` + statusLine + `}, func(c *claims.C) {
		` + tc.setup + `
	})
}
`,
			})
			out, code := runGoTestCmd(t, repo, "-json", "./...")
			if code == 0 {
				t.Fatalf("expected failure for %s, got code 0:\n%s", tc.name, out)
			}
			if !strings.Contains(out, "claims.Redact: value exceeded secret-harvesting depth, node, byte, or line limit") {
				t.Fatalf("missing fail-closed Redact limit diagnostic for %s:\n%s", tc.name, out)
			}
		})
	}
}

func TestPanicAndCleanupPanicScrubSecrets(t *testing.T) {
	t.Parallel()

	bodySec := "synth-body-panic-secret-71928"
	cleanupSec := "synth-cleanup-panic-secret-63819"
	repo := writeTempModule(t, map[string]string{
		"claim_panicscrub_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "panicscrub", Title: "PanicScrub", Description: "Panic redaction."}

func TestBodyPanicScrubsSecret(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PS-BODY",
		Title:  "Body panic scrubs registered secrets",
	}, func(c *claims.C) {
		sec := "` + bodySec + `"
		c.Redact(sec)
		panic("boom " + sec)
	})
}

func TestCleanupPanicScrubsSecret(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PS-CLEANUP",
		Title:  "Cleanup panic scrubs registered secrets",
	}, func(c *claims.C) {
		sec := "` + cleanupSec + `"
		c.Redact(sec)
		c.Cleanup(func() {
			panic("cleanup boom " + sec)
		})
	})
}
`,
	})

	for _, tc := range []struct {
		testName string
		secret   string
	}{
		{testName: "TestBodyPanicScrubsSecret", secret: bodySec},
		{testName: "TestCleanupPanicScrubsSecret", secret: cleanupSec},
	} {
		out, code := runGoTestCmd(t, repo, "-json", "-run", "^"+tc.testName+"$", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit for %s, got 0", tc.testName)
		}
		if strings.Contains(out, tc.secret) {
			t.Fatalf("%s leaked raw secret in go test -json:\n%s", tc.testName, out)
		}
		if !strings.Contains(out, "***") {
			t.Fatalf("%s missing redacted placeholder in output:\n%s", tc.testName, out)
		}

		prevOut, prevErr, prevCode := runCLICmd(t, repo, "preview", "-run", "^"+tc.testName+"$", "./...")
		if prevCode != 0 {
			t.Fatalf("preview(%s) failed (code %d): %s", tc.testName, prevCode, prevErr)
		}
		if strings.Contains(prevOut, tc.secret) || strings.Contains(prevErr, tc.secret) {
			t.Fatalf("preview(%s) leaked secret:\nout=%s\nerr=%s", tc.testName, prevOut, prevErr)
		}
		if !strings.Contains(prevOut, `Error:`) {
			t.Fatalf("preview(%s) missing Error line:\n%s", tc.testName, prevOut)
		}
	}
}

func TestUnredactedPanicAndLogArgsHarvestStructuredSecrets(t *testing.T) {
	t.Parallel()

	panicSec := "synth-unredacted-panic-field-51923"
	logSec := "synth-unredacted-log-field-62834"
	repo := writeTempModule(t, map[string]string{
		"claim_harvest_test.go": `package demo_test

import (
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

type credsErr struct {
	APIKey string
	Msg    string
}

func (e credsErr) Error() string { return e.Msg + " " + e.APIKey }

var mod = claims.Module{Slug: "harvest", Title: "Harvest", Description: "Automatic secret harvesting."}

func TestLogAndFatalHarvestStructuredArgs(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "HRV-LOG",
		Title: "Log and Fatal harvest structured secrets without prior Redact",
	}, func(c *claims.C) {
		e := credsErr{APIKey: "` + logSec + `", Msg: "denied"}
		c.Log("auth failed", e)
		c.Fatalf("boom %v", e)
	})
}

func TestPanicHarvestsStructuredSecret(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "HRV-PANIC",
		Title: "Panic harvests structured secret value without prior Redact",
	}, func(c *claims.C) {
		panic(fmt.Errorf("wrapped: %w", credsErr{APIKey: "` + panicSec + `", Msg: "kaboom"}))
	})
}
`,
	})

	for _, tc := range []struct {
		testName string
		secret   string
	}{
		{testName: "TestLogAndFatalHarvestStructuredArgs", secret: logSec},
		{testName: "TestPanicHarvestsStructuredSecret", secret: panicSec},
	} {
		out, code := runGoTestCmd(t, repo, "-json", "-run", "^"+tc.testName+"$", "./...")
		if code == 0 {
			t.Fatalf("expected non-zero exit for %s, got 0", tc.testName)
		}
		if strings.Contains(out, tc.secret) {
			t.Fatalf("%s leaked unredacted structured secret %q:\n%s", tc.testName, tc.secret, out)
		}
		if !strings.Contains(out, "***") {
			t.Fatalf("%s missing redacted placeholder:\n%s", tc.testName, out)
		}
	}
}

func TestContextIdentityAttrMaskingAndSequenceRedactFailClosed(t *testing.T) {
	t.Parallel()

	attrSec := "synth-attr-token-77412"
	dsnSec := "synth-attr-dsn-88523"
	repo := writeTempModule(t, map[string]string{
		"claim_ctxattr_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "ctxattr", Title: "CtxAttr"}

func TestContextIdentityAndAttrMasking(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "CA-1",
		Title: "Context identity holds and Attr masks sensitive keys and harvests DSNs",
	}, func(c *claims.C) {
		if c.Context() != c.Context() {
			c.Fatal("c.Context() returned distinct context instances")
		}
		c.Attr("api_token", "` + attrSec + `")
		c.Attr("endpoint", "postgres://"+"svc:"+"` + dsnSec + `"+"@db.example.invalid/app")
		c.Note("echo ` + attrSec + ` ` + dsnSec + `")
	})
}

func TestSequenceRedactBoundsFailClosed(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:    "CA-2",
		Title: "Sequence.Redact fails closed on oversized value",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "s", Title: "Seq"})
		seq.Redact(make([]byte, 70000))
	})
}
`,
	})

	out, code := runGoTestCmd(t, repo, "-json", "-run", "^TestContextIdentityAndAttrMasking$", "./...")
	if code != 0 {
		t.Fatalf("TestContextIdentityAndAttrMasking failed (code %d):\n%s", code, out)
	}
	for _, secret := range []string{attrSec, dsnSec} {
		if strings.Contains(out, secret) {
			t.Fatalf("c.Attr leaked secret %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, `"Key":"api_token","Value":"***"`) {
		t.Fatalf("c.Attr did not mask api_token value:\n%s", out)
	}

	seqOut, seqCode := runGoTestCmd(t, repo, "-json", "-run", "^TestSequenceRedactBoundsFailClosed$", "./...")
	if seqCode == 0 || !strings.Contains(seqOut, "claims.Sequence.Redact: value exceeded") {
		t.Fatalf("expected Sequence.Redact bounds failure (code=%d):\n%s", seqCode, seqOut)
	}
}
