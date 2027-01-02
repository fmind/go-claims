package packages_test

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fmind/go-claims/packages"
)

func TestCheckNilContextPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected packages.Check(nil, ...) to panic")
		}
	}()
	packages.Check(nil, packages.Spec{ForbidExternal: []string{"./..."}})
}

func buildOfflineGoMod(tb testing.TB, repo string) string {
	tb.Helper()
	var b strings.Builder
	b.WriteString("module example.com/pkgtest\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n")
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

func runTempPackageTest(tb testing.TB, extraGoMod string, files map[string]string) (output string, exitCode int) {
	tb.Helper()
	wd, err := os.Getwd()
	if err != nil {
		tb.Fatal(err)
	}
	repo := filepath.Clean(filepath.Join(wd, ".."))
	root := tb.TempDir()

	goMod := buildOfflineGoMod(tb, repo) + extraGoMod
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o644); err != nil {
		tb.Fatal(err)
	}
	if sumData, err := os.ReadFile(filepath.Join(repo, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(root, "go.sum"), sumData, 0o644); err != nil {
			tb.Fatal(err)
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

	cmd := exec.CommandContext(tb.Context(), "go", "test", "-v", "-count=1", "./...")
	cmd.Dir = root
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return buf.String(), exitErr.ExitCode()
		}
		tb.Fatalf("go test failed: %v\n%s", err, buf.String())
	}
	return buf.String(), 0
}

func TestPackagesCheckSucceedsOnAcyclicLayersAndGoModIgnore(t *testing.T) {
	t.Parallel()

	out, code := runTempPackageTest(t, "\nignore ./ignored\nignore nested_ignored\n", map[string]string{
		"internal/core/core.go": `// Package core holds leaf helpers.
package core

func OK() bool { return true }
`,
		"internal/app/app.go": `// Package app depends on core.
package app

import "example.com/pkgtest/internal/core"

func Run() bool { return core.OK() }
`,
		"internal/core/comment_not_ignored.go": `/* //go:build ignore */
package core

func StillCompiled() int { return 1 }
`,
		"internal/core/gen_ignore.go": `//go:build ignore

package main

import _ "example.com/nonexistent/ext"

func main() {}
`,
		"ignored/tool.go": `package ignored

func Tool() {}
`,
		"web/nested_ignored/tool.go": `package nestedignored

func IgnoredNested() {}
`,
		"nested/go.mod": "module example.com/nested\n\ngo 1.27\n",
		"nested/nested.go": `package nested

func Nested() {}
`,
		"claim_pkg_test.go": `package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestAcyclicLayers(t *testing.T) {
	(claims.Module{Slug: "pkg", Title: "Pkg"}).Test(t, claims.Spec{
		ID:    "PKG-1",
		Title: "Acyclic layers with rooted and unrooted go.mod ignore pass",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Group:          "packages",
			Title:          "Test Layers",
			ForbidExternal: []string{"./..."},
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"internal/app"}},
				{Level: 0, Name: "Core", Packages: []string{"internal/core"}},
			},
		})
	})
}
`,
	})
	if code != 0 {
		t.Fatalf("expected acyclic layers test to pass (code %d):\n%s", code, out)
	}
}

func TestPackagesCheckFailClosedGuards(t *testing.T) {
	t.Parallel()

	t.Run("zero production packages fails closed", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"claim_zero_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestZero(t *testing.T) {
	(claims.Module{Slug: "z", Title: "Z"}).Test(t, claims.Spec{ID: "Z-1", Title: "Zero"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{ForbidExternal: []string{"./..."}})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "discovered zero Go packages") {
			t.Fatalf("expected zero packages error (code=%d):\n%s", code, out)
		}
	})

	t.Run("ForbidExternal rejects actual external dependency", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/ext/ext.go": `package ext

import "github.com/fmind/go-claims"

var _ = claims.Implemented
`,
			"claim_ext_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestForbidExt(t *testing.T) {
	(claims.Module{Slug: "ext", Title: "Ext"}).Test(t, claims.Spec{ID: "E-1", Title: "Ext"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			Layers:         []packages.Layer{{Level: 0, Packages: []string{"internal/ext"}}},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "forbidden external import github.com/fmind/go-claims") {
			t.Fatalf("expected ForbidExternal rejection (code=%d):\n%s", code, out)
		}
	})

	t.Run("AllowExternal permits subtree and rejects disallowed external import", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/ok/ok.go": `package ok

import "github.com/fmind/go-claims/httpseq"

var _ = httpseq.WrapHandler
`,
			"internal/bad/bad.go": `package bad

import "github.com/fmind/go-claims"

var _ = claims.Implemented
`,
			"claim_allowext_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestAllowExt(t *testing.T) {
	(claims.Module{Slug: "aext", Title: "AExt"}).Test(t, claims.Spec{ID: "AE-1", Title: "AExt"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			AllowExternal: []packages.EdgeRule{
				{From: "internal/ok", To: "github.com/fmind/go-claims/..."},
			},
			Layers: []packages.Layer{{Level: 0, Packages: []string{"internal/ok", "internal/bad"}}},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "disallowed external import internal/bad -> github.com/fmind/go-claims") {
			t.Fatalf("expected AllowExternal rejection on internal/bad (code=%d):\n%s", code, out)
		}
		if strings.Contains(out, "internal/ok ->") {
			t.Fatalf("AllowExternal falsely rejected allowed subtree in internal/ok:\n%s", out)
		}
	})

	t.Run("ForbidImports supports segment-boundary /... subtree matching", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/sub/sub.go": `package sub
const X = 1
`,
			"api/api.go": `package api
import "example.com/pkgtest/internal/sub"
var _ = sub.X
`,
			"claim_sub_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestSubtreeForbid(t *testing.T) {
	(claims.Module{Slug: "sub", Title: "Sub"}).Test(t, claims.Spec{ID: "S-1", Title: "Sub"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidImports: []packages.EdgeRule{{From: "api", To: "internal/..."}},
			Layers: []packages.Layer{
				{Level: 1, Packages: []string{"api"}},
				{Level: 0, Packages: []string{"internal/sub"}},
			},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "forbidden import api -> internal/sub") {
			t.Fatalf("expected /... subtree ForbidImports rejection (code=%d):\n%s", code, out)
		}
	})

	t.Run("broken package with ListError fails closed even without Layers", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/ok/ok.go": `package ok
const X = 1
`,
			"internal/broken/a.go": `package alpha
const A = 1
`,
			"internal/broken/b.go": `package beta
const B = 2
`,
			"claim_broken_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestBrokenPkg(t *testing.T) {
	(claims.Module{Slug: "brk", Title: "Brk"}).Test(t, claims.Spec{ID: "BRK-1", Title: "Brk"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{ForbidExternal: []string{"./..."}})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "load error:") {
			t.Fatalf("expected ListError fail-closed violation (code=%d):\n%s", code, out)
		}
	})

	t.Run("importing unrooted go.mod ignored dir or hidden _dir fails closed", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "\nignore nested_ignored\n", map[string]string{
			"web/nested_ignored/x.go": `package nestedignored
const X = 1
`,
			"_hidden/h.go": `package hidden
const H = 1
`,
			"internal/app/app.go": `package app
import (
	"example.com/pkgtest/_hidden"
	"example.com/pkgtest/web/nested_ignored"
)
var _ = nestedignored.X + hidden.H
`,
			"claim_omitted_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestOmittedImports(t *testing.T) {
	(claims.Module{Slug: "omit", Title: "Omit"}).Test(t, claims.Spec{ID: "OM-1", Title: "Omit"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidImports: []packages.EdgeRule{{From: "*", To: "os/exec"}},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "imports skipped/ignored package web/nested_ignored") || !strings.Contains(out, "imports unaudited package _hidden") {
			t.Fatalf("expected omitted/ignored package import violations (code=%d):\n%s", code, out)
		}
	})

	t.Run("commented fake build ignore still enforces ForbidImports", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/core/bad.go": `/* //go:build ignore */
package core

import "net/http"

var _ = http.MethodGet
`,
			"claim_comment_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestCommentedBuildTag(t *testing.T) {
	(claims.Module{Slug: "cmt", Title: "Cmt"}).Test(t, claims.Spec{ID: "C-1", Title: "Cmt"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidImports: []packages.EdgeRule{{From: "internal/core", To: "net/http"}},
			Layers:        []packages.Layer{{Level: 0, Packages: []string{"internal/core"}}},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "forbidden import internal/core -> net/http") {
			t.Fatalf("expected forbidden import error (code=%d):\n%s", code, out)
		}
	})

	t.Run("upward layer violation fails closed", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/core/core.go": `package core
import "example.com/pkgtest/internal/app"
var _ = app.X
`,
			"internal/app/app.go": `package app
const X = 1
`,
			"claim_up_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestUpward(t *testing.T) {
	(claims.Module{Slug: "up", Title: "Up"}).Test(t, claims.Spec{ID: "U-1", Title: "Up"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"internal/app"}},
				{Level: 0, Name: "Core", Packages: []string{"internal/core"}},
			},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "forbidden layer edge internal/core -> internal/app") {
			t.Fatalf("expected upward layer error (code=%d):\n%s", code, out)
		}
	})

	t.Run("blank layer package pattern fails closed", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/core/core.go": "package core\n",
			"claim_blank_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestBlank(t *testing.T) {
	(claims.Module{Slug: "blk", Title: "Blk"}).Test(t, claims.Spec{ID: "B-1", Title: "Blk"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Layers: []packages.Layer{{Level: 0, Packages: []string{"   "}}},
		})
	})
}
`,
		})
		if code == 0 || !strings.Contains(out, "blank package path") {
			t.Fatalf("expected blank package path error (code=%d):\n%s", code, out)
		}
	})

	t.Run("rejects wildcard bypasses in AllowExternal, LayerExceptions, and IgnorePackages", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			spec string
			want string
		}{
			{
				name: "AllowExternal ./...",
				spec: `AllowExternal: []packages.EdgeRule{{From: "*", To: "./..."}}`,
				want: "cannot match all external imports",
			},
			{
				name: "AllowExternal dot",
				spec: `AllowExternal: []packages.EdgeRule{{From: "*", To: "."}}`,
				want: "must be an external import path",
			},
			{
				name: "AllowOnlyEdges ././...",
				spec: `AllowOnlyEdges: []packages.EdgeRule{{From: "*", To: "././..."}}`,
				want: "cannot use wildcard",
			},
			{
				name: "LayerExceptions without Layers",
				spec: `LayerExceptions: []packages.EdgeRule{{From: "a", To: "b"}}`,
				want: "LayerExceptions requires Layers",
			},
			{
				name: "IgnorePackages wildcard",
				spec: `ForbidExternal: []string{"./..."}, IgnorePackages: []string{"internal/..."}`,
				want: "exact package path",
			},
			{
				name: "IgnorePackages blank",
				spec: `ForbidExternal: []string{"./..."}, IgnorePackages: []string{" "}`,
				want: "blank package path",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				out, code := runTempPackageTest(t, "", map[string]string{
					"internal/core/core.go": "package core\n",
					"claim_badrule_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestBadRule(t *testing.T) {
	(claims.Module{Slug: "bad", Title: "Bad"}).Test(t, claims.Spec{ID: "BR-1", Title: "Bad rule"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{` + tc.spec + `})
	})
}
`,
				})
				if code == 0 || !strings.Contains(out, tc.want) {
					t.Fatalf("%s: expected %q (code=%d):\n%s", tc.name, tc.want, code, out)
				}
			})
		}
	})

	t.Run("enforces ForbidDeps transitively while ForbidImports stays direct", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{
			"internal/leaf/leaf.go": `package leaf

import "os/exec"

var _ = exec.LookPath
`,
			"internal/mid/mid.go": `package mid

import _ "example.com/pkgtest/internal/leaf"
`,
			"root.go": `package pkgtest

import _ "example.com/pkgtest/internal/mid"
`,
			"claim_deps_test.go": `package pkgtest_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestDirectOnlyPasses(t *testing.T) {
	(claims.Module{Slug: "dir", Title: "Dir"}).Test(t, claims.Spec{ID: "D-1", Title: "Direct only"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			ForbidImports:  []packages.EdgeRule{{From: ".", To: "os/exec"}},
		})
	})
}

func TestTransitiveForbidDepsFails(t *testing.T) {
	(claims.Module{Slug: "dep", Title: "Dep"}).Test(t, claims.Spec{ID: "D-2", Title: "Transitive ban"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			ForbidDeps:     []packages.EdgeRule{{From: ".", To: "os/exec"}},
		})
	})
}
`,
		}
		out, code := runTempPackageTest(t, "", files)
		if code == 0 || !strings.Contains(out, "--- PASS: TestDirectOnlyPasses") || !strings.Contains(out, "forbidden transitive dependency . -> os/exec") {
			t.Fatalf("unexpected ForbidImports vs ForbidDeps output (code=%d):\n%s", code, out)
		}
	})

	t.Run("enforces non-active build-tagged files and build-tag-only directories", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/core/core.go": "package core\n",
			"internal/core/core_customtag.go": `//go:build customtag

package core

import "os/exec"

var _ = exec.LookPath
`,
			"internal/taggedonly/only_customtag.go": `//go:build customtag

package taggedonly

import "net/http"

var _ = http.MethodGet
`,
			"internal/fakeignore1/fake_customtag.go": `// +build ignore
package fakeignore1

import "os/exec"

var _ = exec.LookPath
`,
			"internal/fakeignore2/fake_customtag.go": `/* */ //go:build ignore

package fakeignore2

import "net/http"

var _ = http.MethodGet
`,
			"claim_tags_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestBuildTaggedFiles(t *testing.T) {
	(claims.Module{Slug: "tags", Title: "Tags"}).Test(t, claims.Spec{ID: "BT-1", Title: "Build tags"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			ForbidImports: []packages.EdgeRule{
				{From: "internal/core", To: "os/exec"},
				{From: "internal/taggedonly", To: "net/http"},
				{From: "internal/fakeignore1", To: "os/exec"},
				{From: "internal/fakeignore2", To: "net/http"},
			},
			Layers: []packages.Layer{
				{Level: 0, Name: "Core", Packages: []string{"internal/core", "internal/taggedonly", "internal/fakeignore1", "internal/fakeignore2"}},
			},
		})
	})
}
`,
		})
		for _, want := range []string{
			"forbidden import internal/core -> os/exec",
			"forbidden import internal/taggedonly -> net/http",
			"forbidden import internal/fakeignore1 -> os/exec",
			"forbidden import internal/fakeignore2 -> net/http",
		} {
			if code == 0 || !strings.Contains(out, want) {
				t.Fatalf("expected non-active build-tagged violation %q (code=%d):\n%s", want, code, out)
			}
		}
	})

	t.Run("layered repo importing same-prefix nested module enforces AllowExternal", func(t *testing.T) {
		t.Parallel()
		extraMod := "\nrequire example.com/pkgtest/submod v0.0.0\nreplace example.com/pkgtest/submod => ./submod\n"
		baseFiles := map[string]string{
			"submod/go.mod": "module example.com/pkgtest/submod\n\ngo 1.27\n",
			"submod/sub.go": "package submod\nconst V = 1\n",
			"internal/app/app.go": `package app

import "example.com/pkgtest/submod"

var _ = submod.V
`,
		}
		allowFiles := map[string]string{
			"submod/go.mod":       baseFiles["submod/go.mod"],
			"submod/sub.go":       baseFiles["submod/sub.go"],
			"internal/app/app.go": baseFiles["internal/app/app.go"],
			"claim_submod_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestNestedSubmodAllowed(t *testing.T) {
	(claims.Module{Slug: "subok", Title: "SubOK"}).Test(t, claims.Spec{ID: "SM-1", Title: "Submod allowed"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			AllowExternal: []packages.EdgeRule{{From: "internal/app", To: "example.com/pkgtest/submod"}},
			Layers:        []packages.Layer{{Level: 0, Name: "App", Packages: []string{"internal/app"}}},
		})
	})
}
`,
		}
		if out, code := runTempPackageTest(t, extraMod, allowFiles); code != 0 {
			t.Fatalf("expected layered repo importing nested module with AllowExternal to pass (code=%d):\n%s", code, out)
		}

		forbidFiles := map[string]string{
			"submod/go.mod":       baseFiles["submod/go.mod"],
			"submod/sub.go":       baseFiles["submod/sub.go"],
			"internal/app/app.go": baseFiles["internal/app/app.go"],
			"claim_submod_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestNestedSubmodForbidden(t *testing.T) {
	(claims.Module{Slug: "subbad", Title: "SubBad"}).Test(t, claims.Spec{ID: "SM-2", Title: "Submod forbidden"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			Layers:         []packages.Layer{{Level: 0, Name: "App", Packages: []string{"internal/app"}}},
		})
	})
}
`,
		}
		if out, code := runTempPackageTest(t, extraMod, forbidFiles); code == 0 || !strings.Contains(out, "forbidden nested-module import example.com/pkgtest/submod") {
			t.Fatalf("expected ForbidExternal rejection on nested module import (code=%d):\n%s", code, out)
		}
	})

	t.Run("empty Group defaults to Module.Slug, Go doc links clean up, and inactive build-tag ForbidDeps fails closed", func(t *testing.T) {
		t.Parallel()

		docAndGroupFiles := map[string]string{
			"internal/core/core.go": `// Package core maps map[string]string and Page[T] on top of [claims.Sequence.Call].
package core

func OK() bool { return true }
`,
			"claim_arch_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestDefaultGroupAndDocClean(t *testing.T) {
	(claims.Module{Slug: "myarch", Title: "MyArch"}).Test(t, claims.Spec{
		ID:    "ARCH-DEF",
		Title: "Defaults group to module slug and formats Go doc links",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			Layers:         []packages.Layer{{Level: 0, Name: "Core", Packages: []string{"internal/core"}}},
		})
	})
}
`,
		}
		out, code := runTempPackageTest(t, "", docAndGroupFiles)
		if code != 0 {
			t.Fatalf("expected default group test to pass (code=%d):\n%s", code, out)
		}
		if !strings.Contains(out, `"group":"myarch"`) {
			t.Fatalf("expected empty Spec.Group to default to module slug myarch:\n%s", out)
		}
		if !strings.Contains(out, "`claims.Sequence.Call`") || strings.Contains(out, "[claims.Sequence.Call]") || !strings.Contains(out, "map[string]string") || !strings.Contains(out, "Page[T]") {
			t.Fatalf("expected Go doc link cleaned while preserving Go type brackets:\n%s", out)
		}

		// Inactive build-tag file importing net/http/cgi must fail ForbidDeps on os/exec on Linux too.
		inactiveDepsFiles := map[string]string{
			"pkg.go": `package rootpkg

func OK() bool { return true }
`,
			"pkg_alt_plan9.go": `//go:build plan9

package rootpkg

import _ "net/http/cgi"
`,
			"claim_forbid_test.go": `package rootpkg_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestInactiveBuildTagTransitiveForbidDeps(t *testing.T) {
	(claims.Module{Slug: "forbid", Title: "Forbid"}).Test(t, claims.Spec{
		ID:    "ARCH-TAG",
		Title: "Inactive build tag transitive dependency rejected",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Name: "Root", Packages: []string{"."}}},
		})
	})
}
`,
		}
		if out, code := runTempPackageTest(t, "", inactiveDepsFiles); code == 0 || !strings.Contains(out, "forbidden transitive dependency . -> os/exec") {
			t.Fatalf("expected ForbidDeps to catch transitive os/exec behind inactive plan9 build tag (code=%d):\n%s", code, out)
		}

		// Inactive cgo file importing pseudo-package "C" must not fail go list when ForbidDeps targets unrelated os/exec.
		cgoFiles := map[string]string{
			"pkg.go": `package rootpkg

func OK() bool { return true }
`,
			"pkg_cgo.go": `//go:build cgo && customcgotag

package rootpkg

import "C"
`,
			"claim_cgo_test.go": `package rootpkg_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestInactiveCgoPseudoPkgAllowed(t *testing.T) {
	(claims.Module{Slug: "cgo", Title: "Cgo"}).Test(t, claims.Spec{
		ID:    "ARCH-CGO",
		Title: "Inactive cgo import C does not break unrelated ForbidDeps",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Name: "Root", Packages: []string{"."}}},
		})
	})
}
`,
		}
		if out, code := runTempPackageTest(t, "", cgoFiles); code != 0 {
			t.Fatalf("expected inactive cgo pseudo-package C not to break unrelated ForbidDeps (code=%d):\n%s", code, out)
		}

		// Inactive build-tag import using Go meta-pattern ("all") must fail closed instead of expanding std/all.
		metaPatternFiles := map[string]string{
			"pkg.go": `package rootpkg

func OK() bool { return true }
`,
			"pkg_bad_windows.go": `//go:build windows && neveractive

package rootpkg

import _ "all"
`,
			"claim_meta_test.go": `package rootpkg_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestMetaPatternImportRejected(t *testing.T) {
	(claims.Module{Slug: "meta", Title: "Meta"}).Test(t, claims.Spec{
		ID:    "ARCH-META",
		Title: "Invalid meta-pattern build-tag import fails closed",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Name: "Root", Packages: []string{"."}}},
		})
	})
}
`,
		}
		if out, code := runTempPackageTest(t, "", metaPatternFiles); code == 0 || !strings.Contains(out, "invalid build-tag import path") {
			t.Fatalf("expected meta-pattern inactive import to fail closed (code=%d):\n%s", code, out)
		}
	})
}

func TestScopedForbidExternal(t *testing.T) {
	t.Parallel()

	extraGoMod := "require example.com/extlib v0.1.0\nreplace example.com/extlib => ./third_party/extlib\n"
	extModFiles := func(extra map[string]string) map[string]string {
		files := map[string]string{
			"third_party/extlib/go.mod": "module example.com/extlib\n\ngo 1.27\n",
			"third_party/extlib/ext.go": "package extlib\n\nfunc Tag() string { return \"ext\" }\n",
			"cmd/app/main.go": `package main

import (
	"fmt"
	"example.com/extlib"
)

func main() { fmt.Println(extlib.Tag()) }
`,
			"cmd/tasks/main.go": `package main

import "fmt"

func main() { fmt.Println("stdlib only") }
`,
			"internal/core/core.go": `package core

func OK() bool { return true }
`,
		}
		maps.Copy(files, extra)
		return files
	}

	t.Run("allows external imports outside scoped ForbidExternal and emits policy", func(t *testing.T) {
		t.Parallel()
		files := extModFiles(map[string]string{
			"claim_arch_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestStdlibSubpackages(t *testing.T) {
	(claims.Module{Slug: "arch", Title: "Arch"}).Test(t, claims.Spec{
		ID:    "ARCH-EXTIN",
		Title: "cmd/tasks and internal/core stay stdlib-only in a mixed repo",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			SkipDirs:         []string{"third_party"},
			ForbidExternal: []string{"cmd/tasks", "internal/core/..."},
			Layers: []packages.Layer{
				{Level: 1, Name: "Entry", Packages: []string{"cmd/app", "cmd/tasks"}},
				{Level: 0, Name: "Core", Packages: []string{"internal/core"}},
			},
		})
	})
}
`,
		})
		out, code := runTempPackageTest(t, extraGoMod, files)
		if code != 0 {
			t.Fatalf("expected scoped ForbidExternal check to pass (code=%d):\n%s", code, out)
		}
		for _, want := range []string{"forbid external in cmd/tasks", "forbid external in internal/core/..."} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing policy %q in output:\n%s", want, out)
			}
		}
	})

	t.Run("rejects direct external import even when AllowExternal matches", func(t *testing.T) {
		t.Parallel()
		files := extModFiles(map[string]string{
			"cmd/tasks/main.go": `package main

import (
	"fmt"
	"example.com/extlib"
)

func main() { fmt.Println(extlib.Tag()) }
`,
			"claim_arch_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestDirectExternalRejected(t *testing.T) {
	(claims.Module{Slug: "arch", Title: "Arch"}).Test(t, claims.Spec{
		ID:    "ARCH-EXTIN-DIR",
		Title: "Scoped ForbidExternal overrides AllowExternal",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			SkipDirs:       []string{"third_party"},
			AllowExternal:  []packages.EdgeRule{{From: "*", To: "example.com/extlib"}},
			ForbidExternal: []string{"cmd/tasks"},
		})
	})
}
`,
		})
		out, code := runTempPackageTest(t, extraGoMod, files)
		if code == 0 || !strings.Contains(out, "cmd/tasks: forbidden external import example.com/extlib") {
			t.Fatalf("expected direct external import in cmd/tasks to fail (code=%d):\n%s", code, out)
		}
	})

	t.Run("rejects transitive external dependency through internal helper", func(t *testing.T) {
		t.Parallel()
		files := extModFiles(map[string]string{
			"internal/core/core.go": `package core

import "example.com/extlib"

func OK() bool { return extlib.Tag() != "" }
`,
			"cmd/tasks/main.go": `package main

import (
	"fmt"
	"example.com/pkgtest/internal/core"
)

func main() { fmt.Println(core.OK()) }
`,
			"claim_arch_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestTransitiveExternalRejected(t *testing.T) {
	(claims.Module{Slug: "arch", Title: "Arch"}).Test(t, claims.Spec{
		ID:    "ARCH-EXTIN-TRANS",
		Title: "Scoped ForbidExternal blocks transitive external deps",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			SkipDirs:       []string{"third_party"},
			ForbidExternal: []string{"cmd/tasks"},
		})
	})
}
`,
		})
		out, code := runTempPackageTest(t, extraGoMod, files)
		if code == 0 || !strings.Contains(out, "cmd/tasks: forbidden transitive external dependency cmd/tasks -> example.com/extlib") {
			t.Fatalf("expected transitive external dependency in cmd/tasks to fail (code=%d):\n%s", code, out)
		}
	})

	t.Run("fails closed on invalid patterns, conflicts, and unmatched typos", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			spec    string
			wantErr string
		}{
			{
				name:    "whole module combines with AllowExternal",
				spec:    `ForbidExternal: []string{"./..."}, AllowExternal: []packages.EdgeRule{{From: "*", To: "example.com/extlib"}}`,
				wantErr: "cannot combine whole-module ForbidExternal with AllowExternal",
			},
			{
				name:    "unmatched typo rejected",
				spec:    `SkipDirs: []string{"third_party"}, ForbidExternal: []string{"cmd/task"}`,
				wantErr: `ForbidExternal pattern "cmd/task" matched zero packages`,
			},
			{
				name:    "ignored-only pattern fails closed",
				spec:    `SkipDirs: []string{"third_party"}, IgnorePackages: []string{"cmd/tasks"}, ForbidExternal: []string{"cmd/tasks"}`,
				wantErr: `ForbidExternal pattern "cmd/tasks" matched zero packages`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				files := extModFiles(map[string]string{
					"claim_bad_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestBadSpec(t *testing.T) {
	(claims.Module{Slug: "bad", Title: "Bad"}).Test(t, claims.Spec{
		ID:    "ARCH-BAD",
		Title: "Bad ForbidExternal fails closed",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{` + tc.spec + `})
	})
}
`,
				})
				out, code := runTempPackageTest(t, extraGoMod, files)
				if code == 0 || !strings.Contains(out, tc.wantErr) {
					t.Fatalf("case %s: want error %q (code=%d):\n%s", tc.name, tc.wantErr, code, out)
				}
			})
		}
	})

	t.Run("ForbidExternal rejects transitive external dep through IgnorePackages bridge", func(t *testing.T) {
		t.Parallel()
		files := extModFiles(map[string]string{
			"cmd/app/main.go": `package main

import (
	"fmt"
	"example.com/pkgtest/internal/core"
)

func main() { fmt.Println(core.OK()) }
`,
			"internal/core/core.go": `package core

import "example.com/extlib"

func OK() bool { return extlib.Tag() != "" }
`,
			"claim_arch_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestForbidExternalTransitiveBridge(t *testing.T) {
	(claims.Module{Slug: "arch", Title: "Arch"}).Test(t, claims.Spec{
		ID:    "ARCH-EXT-BRIDGE",
		Title: "ForbidExternal blocks transitive external dep through ignored pkg",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			SkipDirs:       []string{"third_party"},
			IgnorePackages: []string{"internal/core"},
			ForbidExternal: []string{"./..."},
		})
	})
}
`,
		})
		out, code := runTempPackageTest(t, extraGoMod, files)
		if code == 0 || !strings.Contains(out, "cmd/app: forbidden transitive external dependency cmd/app -> example.com/extlib") {
			t.Fatalf("expected ForbidExternal to reject transitive external dep via IgnorePackages (code=%d):\n%s", code, out)
		}
	})

	t.Run("scoped ForbidExternal ignores inactive cross-OS external import in unrelated package", func(t *testing.T) {
		t.Parallel()
		files := extModFiles(map[string]string{
			"cmd/app/windows_only.go": `//go:build windows && neveractive

package main

import _ "example.com/nonexistent/winonly"
`,
			"claim_arch_test.go": `package root_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestCrossOSUnrelatedPackageAllowed(t *testing.T) {
	(claims.Module{Slug: "arch", Title: "Arch"}).Test(t, claims.Spec{
		ID:    "ARCH-EXTIN-OS",
		Title: "Unrelated inactive cross-OS external import does not break scoped ForbidExternal",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			SkipDirs:       []string{"third_party"},
			ForbidExternal: []string{"cmd/tasks"},
		})
	})
}
`,
		})
		if out, code := runTempPackageTest(t, extraGoMod, files); code != 0 {
			t.Fatalf("expected unrelated inactive cross-OS import not to break scoped ForbidExternal (code=%d):\n%s", code, out)
		}
	})
}

func TestPackagesSubtreeLayersAnalyzeStdlibVendorAndMetaPatterns(t *testing.T) {
	t.Parallel()

	t.Run("Layer.Packages supports /... subtrees with longest-prefix override and Analyze works standalone", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/sublayers\n\ngo 1.27\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for rel, src := range map[string]string{
			"internal/ops/a/a.go":   "package a\nconst A = 1\n",
			"internal/ops/b/b.go":   "package b\nimport \"example.com/sublayers/internal/ops/a\"\nvar _ = a.A\n",
			"internal/ops/top/t.go": "package top\nimport \"example.com/sublayers/internal/ops/b\"\nvar _ = b.A\n",
		} {
			full := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// Fix reference in top/t.go so it compiles cleanly.
		if err := os.WriteFile(filepath.Join(root, "internal/ops/top/t.go"), []byte("package top\nimport _ \"example.com/sublayers/internal/ops/b\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:          root,
			AllowPeerImports: true,
			ForbidExternal:   []string{"./..."},
			Layers: []packages.Layer{
				{Level: 1, Name: "Top", Packages: []string{"internal/ops/top"}},
				{Level: 0, Name: "Ops", Packages: []string{"internal/ops/..."}},
			},
		})
		if err != nil {
			t.Fatalf("Analyze() error: %v", err)
		}
		if len(res.Packages) != 3 || len(res.DirectEdges) != 2 {
			t.Fatalf("unexpected Analyze result: %+v", res)
		}
	})

	t.Run("inactive build-tag net/http and net do not break stdlib-only ForbidDeps and ForbidExternal", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"pkg.go": "package rootpkg\n\nfunc OK() bool { return true }\n",
			"pkg_win.go": `//go:build windows && neveractive

package rootpkg

import (
	_ "net"
	_ "net/http"
)
`,
			"claim_vendor_test.go": `package rootpkg_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestInactiveStdlibVendorClean(t *testing.T) {
	(claims.Module{Slug: "v", Title: "V"}).Test(t, claims.Spec{
		ID:    "ARCH-STDVEND",
		Title: "Inactive build-tagged net and net/http stay stdlib without false vendor external errors",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			ForbidDeps:     []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:         []packages.Layer{{Level: 0, Name: "Root", Packages: []string{"."}}},
		})
	})
}
`,
		})
		if code != 0 {
			t.Fatalf("expected inactive net/http and net to stay stdlib-only (code=%d):\n%s", code, out)
		}
	})

	t.Run("AllowOnlyEdges honors IgnorePackages and goMetaPatterns blocks tool/work", func(t *testing.T) {
		t.Parallel()
		out, code := runTempPackageTest(t, "", map[string]string{
			"internal/ign/ign.go": "package ign\nconst X = 1\n",
			"internal/app/app.go": "package app\nimport \"example.com/pkgtest/internal/ign\"\nvar _ = ign.X\n",
			"claim_allowonly_test.go": `package demo_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestAllowOnlyIgnoresIgnoredPkg(t *testing.T) {
	(claims.Module{Slug: "ao", Title: "AO"}).Test(t, claims.Spec{
		ID:    "ARCH-AO-IGN",
		Title: "AllowOnlyEdges honors IgnorePackages",
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			IgnorePackages: []string{"internal/ign"},
			AllowOnlyEdges: []packages.EdgeRule{{From: "internal/app", To: "internal/app"}},
		})
	})
}
`,
		})
		if code != 0 {
			t.Fatalf("expected AllowOnlyEdges to honor IgnorePackages (code=%d):\n%s", code, out)
		}

		for _, meta := range []string{"tool", "work"} {
			metaOut, metaCode := runTempPackageTest(t, "", map[string]string{
				"pkg.go":     "package rootpkg\n",
				"pkg_bad.go": "//go:build windows && neveractive\n\npackage rootpkg\n\nimport _ \"" + meta + "\"\n",
				"claim_meta_test.go": `package rootpkg_test

import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)

func TestRejectMeta(t *testing.T) {
	(claims.Module{Slug: "m", Title: "M"}).Test(t, claims.Spec{ID: "M-1", Title: "Meta"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Name: "Root", Packages: []string{"."}}},
		})
	})
}
`,
			})
			if metaCode == 0 || !strings.Contains(metaOut, "invalid build-tag import path") {
				t.Fatalf("expected meta-pattern %q to fail closed (code=%d):\n%s", meta, metaCode, metaOut)
			}
		}
	})

	t.Run("Analyze supports multi-module go.work workspaces across root and submodules", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		write := func(rel, content string) {
			t.Helper()
			full := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("go.work", "go 1.27\n\nuse (\n\t.\n\t./surfaces\n\t./cmd/app\n)\n")
		write("go.mod", "module example.com/ws\n\ngo 1.27\n")
		write("core.go", "// Package ws renders map[string]string and Page[T] values on top of [ws.Core].\npackage ws\n\nfunc Core() string { return \"ok\" }\n")
		write("surfaces/go.mod", "module example.com/ws/surfaces\n\ngo 1.27\n\nrequire example.com/ws v0.0.0\n")
		write("surfaces/cli/cli.go", "package cli\n\nimport \"example.com/ws\"\n\nfunc Run() string { return ws.Core() }\n")
		write("cmd/app/go.mod", "module example.com/ws/cmd/app\n\ngo 1.27\n\nrequire example.com/ws/surfaces v0.0.0\n")
		write("cmd/app/main.go", "package main\n\nimport \"example.com/ws/surfaces/cli\"\n\nfunc main() { _ = cli.Run() }\n")

		res, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        root,
			Title:          "Workspace DAG",
			ForbidExternal: []string{"./..."},
			Layers: []packages.Layer{
				{Level: 2, Name: "CLI", Packages: []string{"cmd/app"}},
				{Level: 1, Name: "Surfaces", Packages: []string{"surfaces/..."}},
				{Level: 0, Name: "Core", Packages: []string{"."}},
			},
		})
		if err != nil {
			t.Fatalf("Analyze(go.work) failed: %v", err)
		}
		wantPkgs := []string{"cmd/app", "surfaces/cli", "."}
		if !slices.Equal(res.Packages, wantPkgs) {
			t.Fatalf("Packages = %v, want %v", res.Packages, wantPkgs)
		}
		if len(res.DirectEdges) != 2 || len(res.NestedModules) != 0 {
			t.Fatalf("unexpected workspace edges/nested: %+v", res)
		}
		// Accessing a go.work workspace through a symlinked ancestor (like macOS /var -> /private/var)
		// must canonicalize RootDir so go list matches GOWORK cleanly.
		symRoot := filepath.Join(t.TempDir(), "ws-link")
		if err := os.Symlink(root, symRoot); err != nil {
			t.Fatal(err)
		}
		symRes, serr := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        symRoot,
			Title:          "Workspace DAG",
			ForbidExternal: []string{"./..."},
			Layers: []packages.Layer{
				{Level: 2, Name: "CLI", Packages: []string{"cmd/app"}},
				{Level: 1, Name: "Surfaces", Packages: []string{"surfaces/..."}},
				{Level: 0, Name: "Core", Packages: []string{"."}},
			},
		})
		if serr != nil {
			t.Fatalf("Analyze(go.work via symlinked root) failed: %v", serr)
		}
		if !slices.Equal(symRes.Packages, wantPkgs) {
			t.Fatalf("symlinked go.work Packages = %v, want %v", symRes.Packages, wantPkgs)
		}
		// Repeated Analyze calls must return deterministic DirectEdges order.
		for range 10 {
			again, aerr := packages.Analyze(t.Context(), packages.Spec{
				RootDir:        root,
				Title:          "Workspace DAG",
				ForbidExternal: []string{"./..."},
				Layers: []packages.Layer{
					{Level: 2, Name: "CLI", Packages: []string{"cmd/app"}},
					{Level: 1, Name: "Surfaces", Packages: []string{"surfaces/..."}},
					{Level: 0, Name: "Core", Packages: []string{"."}},
				},
			})
			if aerr != nil {
				t.Fatalf("Analyze repeat failed: %v", aerr)
			}
			if !slices.EqualFunc(res.DirectEdges, again.DirectEdges, func(a, b packages.EdgeRule) bool {
				return a.From == b.From && a.To == b.To && slices.Equal(a.Except, b.Except)
			}) || !slices.EqualFunc(res.ExternalDeps, again.ExternalDeps, func(a, b packages.EdgeRule) bool {
				return a.From == b.From && a.To == b.To && slices.Equal(a.Except, b.Except)
			}) {
				t.Fatalf("Analyze edges nondeterministic: first=%+v repeat=%+v", res.DirectEdges, again.DirectEdges)
			}
		}
	})

	t.Run("rejects symlinked go.work and expands cross-OS IgnoredGoFiles on actively imported ignored packages", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		write := func(rel, content string) {
			t.Helper()
			full := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("go.mod", "module example.com/activeign\n\ngo 1.27\n")
		write("internal/ign/active.go", "package ign\n\nfunc OK() int { return 1 }\n")
		write("internal/ign/win.go", "//go:build windows && neveractive\n\npackage ign\n\nimport _ \"os/exec\"\n")
		write("internal/app/app.go", "package app\n\nimport \"example.com/activeign/internal/ign\"\n\nfunc Run() int { return ign.OK() }\n")

		_, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        root,
			IgnorePackages: []string{"internal/ign"},
			ForbidDeps:     []packages.EdgeRule{{From: "internal/app", To: "os/exec"}},
			Layers:         []packages.Layer{{Level: 0, Packages: []string{"internal/app"}}},
		})
		if err == nil || !strings.Contains(err.Error(), "forbidden transitive dependency internal/app -> os/exec") {
			t.Fatalf("expected active-import ignored-package cross-OS ForbidDeps violation, got %v", err)
		}

		// Symlinked go.work must fail closed instead of falling back silently.
		other := filepath.Join(t.TempDir(), "real.work")
		if err := os.WriteFile(other, []byte("go 1.27\nuse .\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, filepath.Join(root, "go.work")); err != nil {
			t.Fatal(err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        root,
			IgnorePackages: []string{"internal/ign"},
			Layers:         []packages.Layer{{Level: 0, Packages: []string{"internal/app"}}},
		}); err == nil || !strings.Contains(err.Error(), "go.work must be a regular non-symlink file") {
			t.Fatalf("expected symlinked go.work failure, got %v", err)
		}
	})

	t.Run("scoped ForbidDeps ignores unrelated packages and third-party custom feature tags while failing closed on symlinks", func(t *testing.T) {
		t.Parallel()
		writeMod := func(files map[string]string) string {
			t.Helper()
			dir := t.TempDir()
			if _, hasMod := files["go.mod"]; !hasMod {
				files["go.mod"] = "module example.com/demo\n\ngo 1.27\n"
			}
			for rel, content := range files {
				full := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			return dir
		}

		// External dependency outside rootDir shipping both an optional custom-tag adapter (missing module)
		// and a normal active file.
		extDir := writeMod(map[string]string{
			"go.mod":           "module example.com/extlib\n\ngo 1.27\n",
			"ext.go":           "package extlib\n\nfunc Value() int { return 1 }\n",
			"jsoniter.go":      "//go:build jsoniter\n\npackage extlib\n\nimport _ \"example.com/missing/jsoniter\"\n",
			"plan9_default.go": "//go:build plan9\n\npackage extlib\n\nimport \"strings\"\n\nvar _ = strings.TrimSpace\n",
		})

		root := writeMod(map[string]string{
			"go.mod": "module example.com/scoped\n\ngo 1.27\n\nrequire example.com/extlib v0.0.0\n\nreplace example.com/extlib => " + filepath.ToSlash(extDir) + "\n",
			"internal/core/core.go": `package core

import "example.com/extlib"

func Core() int { return extlib.Value() }
`,
			"cmd/other/other.go": `package other

func Other() {}
`,
			"cmd/other/other_plan9.go": `//go:build plan9

package other

import "example.com/unlisted/plan9pkg"

var _ = plan9pkg.X
`,
		})

		// Core is constrained by ForbidDeps and imports extlib (which has //go:build jsoniter missing dep);
		// cmd/other is NOT constrained by ForbidDeps. Both must succeed cleanly!
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:    root,
			ForbidDeps: []packages.EdgeRule{{From: "internal/core", To: "os/exec"}},
			Layers: []packages.Layer{
				{Level: 0, Name: "Core", Packages: []string{"internal/core"}},
				{Level: 1, Name: "Other", Packages: []string{"cmd/other"}},
			},
		}); err != nil {
			t.Fatalf("scoped ForbidDeps failed on third-party custom tag or unrelated package: %v", err)
		}

		// Adding a cross-OS //go:build plan9 forbidden import inside extlib IS still caught on all hosts.
		if err := os.WriteFile(filepath.Join(extDir, "plan9_default.go"), []byte("//go:build plan9\n\npackage extlib\n\nimport _ \"os/exec\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:    root,
			ForbidDeps: []packages.EdgeRule{{From: "internal/core", To: "os/exec"}},
			Layers: []packages.Layer{
				{Level: 0, Name: "Core", Packages: []string{"internal/core"}},
				{Level: 1, Name: "Other", Packages: []string{"cmd/other"}},
			},
		}); err == nil || !strings.Contains(err.Error(), "forbidden transitive dependency internal/core -> os/exec") {
			t.Fatalf("expected external cross-OS ForbidDeps violation, got %v", err)
		}

		// Symlinked cross-OS IgnoredGoFiles inside an ignored internal package must fail closed.
		symRoot := writeMod(map[string]string{
			"internal/app/app.go": "package app\n\nimport \"example.com/demo/internal/ign\"\n\nfunc Run() { ign.Do() }\n",
			"internal/ign/ign.go": "package ign\n\nfunc Do() {}\n",
		})
		extPlan9File := filepath.Join(t.TempDir(), "plan9_exec.go")
		if err := os.WriteFile(extPlan9File, []byte("//go:build plan9\n\npackage ign\n\nimport _ \"os/exec\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(extPlan9File, filepath.Join(symRoot, "internal", "ign", "plan9_sym.go")); err != nil {
			t.Fatal(err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        symRoot,
			SkipDirs:       []string{"internal/ign"},
			IgnorePackages: []string{"internal/ign"},
			ForbidDeps:     []packages.EdgeRule{{From: "internal/app", To: "os/exec"}},
			Layers:         []packages.Layer{{Level: 0, Packages: []string{"internal/app"}}},
		}); err == nil || !strings.Contains(err.Error(), "symlinked Go file") {
			t.Fatalf("expected fail-closed symlink error for IgnoredGoFiles, got %v", err)
		}

		// LayerExceptions permits an explicit upward edge while continuing to reject unlisted upward edges.
		excRoot := writeMod(map[string]string{
			"internal/app/app.go":       "package app\n\nfunc Name() string { return \"app\" }\n",
			"internal/legacy/legacy.go": "package legacy\n\nimport \"example.com/demo/internal/app\"\n\nfunc Bridge() string { return app.Name() }\n",
		})
		excSpec := packages.Spec{
			RootDir: excRoot,
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"internal/app"}},
				{Level: 0, Name: "Legacy", Packages: []string{"internal/legacy"}},
			},
		}
		if _, err := packages.Analyze(t.Context(), excSpec); err == nil || !strings.Contains(err.Error(), "forbidden layer edge internal/legacy -> internal/app") {
			t.Fatalf("expected upward layer edge failure without LayerExceptions, got %v", err)
		}
		excSpec.LayerExceptions = []packages.EdgeRule{{From: "internal/legacy", To: "internal/app"}}
		if res, err := packages.Analyze(t.Context(), excSpec); err != nil {
			t.Fatalf("Analyze(with LayerExceptions) failed: %v", err)
		} else if !slices.ContainsFunc(res.DirectEdges, func(e packages.EdgeRule) bool {
			return e.From == "internal/legacy" && e.To == "internal/app"
		}) {
			t.Fatalf("Analyze(with LayerExceptions) missing excepted edge: %+v", res.DirectEdges)
		}

		// Analyze validation errors report packages.Analyze prefix.
		if _, err := packages.Analyze(t.Context(), packages.Spec{RootDir: excRoot}); err == nil || !strings.Contains(err.Error(), "packages.Analyze:") {
			t.Fatalf("expected packages.Analyze error prefix, got %v", err)
		}

		// Out-of-repo go.work use entries and symlinked go.work use directories must fail closed.
		outsideMod := writeMod(map[string]string{
			"go.mod": "module example.com/outside\n\ngo 1.27\n",
			"out.go": "package outside\n\nfunc V() int { return 1 }\n",
		})
		escWS := writeMod(map[string]string{
			"go.work": "go 1.27\n\nuse (\n\t.\n\t" + outsideMod + "\n)\n",
			"a.go":    "package demo\n\nfunc A() int { return 1 }\n",
		})
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir: escWS,
			Layers:  []packages.Layer{{Level: 0, Packages: []string{"."}}},
		}); err == nil || !strings.Contains(err.Error(), "escapes root directory") {
			t.Fatalf("expected out-of-repo go.work use failure, got %v", err)
		}

		symTargetMod := writeMod(map[string]string{
			"go.mod": "module example.com/symmod\n\ngo 1.27\n",
			"s.go":   "package symmod\n\nfunc S() int { return 1 }\n",
		})
		symWS := writeMod(map[string]string{
			"go.work": "go 1.27\n\nuse (\n\t.\n\t./sublink\n)\n",
			"a.go":    "package demo\n\nfunc A() int { return 1 }\n",
		})
		if err := os.Symlink(symTargetMod, filepath.Join(symWS, "sublink")); err != nil {
			t.Fatal(err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:  symWS,
			SkipDirs: []string{"sublink"},
			Layers:   []packages.Layer{{Level: 0, Packages: []string{"."}}},
		}); err == nil || !strings.Contains(err.Error(), "regular non-symlink directory") {
			t.Fatalf("expected symlinked go.work use dir failure, got %v", err)
		}

		// Dotless non-stdlib local modules must not bypass ForbidExternal or cross-OS ForbidDeps.
		dotlessDir := writeMod(map[string]string{
			"go.mod":       "module mydep\n\ngo 1.27\n",
			"dep.go":       "package mydep\n\nfunc OK() int { return 1 }\n",
			"dep_plan9.go": "//go:build plan9\n\npackage mydep\n\nimport _ \"os/exec\"\n",
		})
		dotlessRoot := writeMod(map[string]string{
			"go.mod": "module example.com/dotlessapp\n\ngo 1.27\n\nrequire mydep v0.0.0\n\nreplace mydep => " + dotlessDir + "\n",
			"app.go": "package app\n\nimport \"mydep\"\n\nfunc Run() int { return mydep.OK() }\n",
		})
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:        dotlessRoot,
			ForbidExternal: []string{"./..."},
			Layers:         []packages.Layer{{Level: 0, Packages: []string{"."}}},
		}); err == nil || !strings.Contains(err.Error(), "forbidden external import mydep") {
			t.Fatalf("expected dotless non-stdlib module rejected by ForbidExternal, got %v", err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:    dotlessRoot,
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Packages: []string{"."}}},
		}); err == nil || !strings.Contains(err.Error(), "forbidden transitive dependency . -> os/exec") {
			t.Fatalf("expected dotless non-stdlib module cross-OS ForbidDeps violation, got %v", err)
		}

		// OS-only external subpackage with an optional custom build-tag file (missing module) must not spuriously fail ForbidDeps.
		osOnlyExtDir := writeMod(map[string]string{
			"go.mod":                 "module example.com/osonlyext\n\ngo 1.27\n",
			"sub/plan9_only.go":      "//go:build plan9\n\npackage sub\n\nimport \"strings\"\n\nvar _ = strings.TrimSpace\n",
			"sub/custom_jsoniter.go": "//go:build jsoniter\n\npackage sub\n\nimport _ \"example.com/missing/jsoniter\"\n",
		})
		osOnlyRoot := writeMod(map[string]string{
			"go.mod":       "module example.com/osonlyapp\n\ngo 1.27\n\nrequire example.com/osonlyext v0.0.0\n\nreplace example.com/osonlyext => " + osOnlyExtDir + "\n",
			"app.go":       "package app\n\nfunc Run() int { return 1 }\n",
			"app_plan9.go": "//go:build plan9\n\npackage app\n\nimport _ \"example.com/osonlyext/sub\"\n",
		})
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:    osOnlyRoot,
			ForbidDeps: []packages.EdgeRule{{From: ".", To: "os/exec"}},
			Layers:     []packages.Layer{{Level: 0, Name: "App", Packages: []string{"."}}},
		}); err != nil {
			t.Fatalf("OS-only external subpackage with optional custom tag failed ForbidDeps: %v", err)
		}

		// Local package matching a stdlib name (e.g. ./log importing stdlib "log") must still trip ForbidDeps.
		stdlibShadowRoot := writeMod(map[string]string{
			"go.mod":     "module example.com/shadowstd\n\ngo 1.27\n",
			"log/log.go": "package log\n\nimport stdlog \"log\"\n\nfunc Print(s string) { stdlog.Print(s) }\n",
			"app/app.go": "package app\n\nimport \"example.com/shadowstd/log\"\n\nfunc Run() { log.Print(\"hi\") }\n",
		})
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir:    stdlibShadowRoot,
			ForbidDeps: []packages.EdgeRule{{From: "*", To: "log"}},
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"app"}},
				{Level: 0, Name: "Log", Packages: []string{"log"}},
			},
		}); err == nil || !strings.Contains(err.Error(), "log: forbidden transitive dependency log -> log") {
			t.Fatalf("expected ForbidDeps to catch ./log importing stdlib log, got %v", err)
		}
	})
}

func TestPackagesEdgeRuleExceptAndUnusedIgnorePackages(t *testing.T) {
	t.Parallel()

	writeMod := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		if _, hasMod := files["go.mod"]; !hasMod {
			files["go.mod"] = "module example.com/exceptdemo\n\ngo 1.27\n"
		}
		for rel, content := range files {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	t.Run("ForbidImports and ForbidDeps honor Except and emit compact policy labels", func(t *testing.T) {
		t.Parallel()
		root := writeMod(t, map[string]string{
			"cmd/www/main.go":            "package main\nimport _ \"example.com/exceptdemo/internal/server\"\nfunc main() {}\n",
			"cmd/ops/main.go":            "package main\nimport _ \"example.com/exceptdemo/internal/ops/deploy\"\nfunc main() {}\n",
			"internal/server/server.go":  "package server\nfunc Serve() {}\n",
			"internal/ops/ops.go":        "package ops\nimport _ \"os/exec\"\nfunc Run() {}\n",
			"internal/ops/deploy/dep.go": "package deploy\nimport _ \"example.com/exceptdemo/internal/ops\"\nfunc Deploy() {}\n",
			"claim_unused_root_test.go":  "package demo_test\n",
		})

		res, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir: root,
			ForbidImports: []packages.EdgeRule{
				{From: "*", Except: []string{"internal/ops/..."}, To: "os/exec"},
			},
			ForbidDeps: []packages.EdgeRule{
				{From: "*", Except: []string{"cmd/ops", "internal/ops/..."}, To: "internal/ops/..."},
			},
			Layers: []packages.Layer{
				{Level: 2, Name: "Entrypoints", Packages: []string{"cmd/www", "cmd/ops"}},
				{Level: 1, Name: "App", Packages: []string{"internal/server", "internal/ops/deploy"}},
				{Level: 0, Name: "Core", Packages: []string{"internal/ops"}},
			},
		})
		if err != nil {
			t.Fatalf("Analyze(Except) unexpected error: %v", err)
		}
		wantPolicies := []string{
			"forbid * (except internal/ops/...) -> os/exec",
			"forbid deps * (except cmd/ops, internal/ops/...) -> internal/ops/...",
			"strict acyclic layers",
		}
		if !slices.Equal(res.Policies, wantPolicies) {
			t.Fatalf("Policies = %v, want %v", res.Policies, wantPolicies)
		}

		// Non-excluded package importing os/exec still fails closed.
		if err := os.WriteFile(filepath.Join(root, "internal/server/server.go"), []byte("package server\nimport _ \"os/exec\"\nfunc Serve() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir: root,
			ForbidImports: []packages.EdgeRule{
				{From: "*", Except: []string{"internal/ops/..."}, To: "os/exec"},
			},
			Layers: []packages.Layer{
				{Level: 2, Name: "Entrypoints", Packages: []string{"cmd/www", "cmd/ops"}},
				{Level: 1, Name: "App", Packages: []string{"internal/server", "internal/ops/deploy"}},
				{Level: 0, Name: "Core", Packages: []string{"internal/ops"}},
			},
		}); err == nil || !strings.Contains(err.Error(), "forbidden import internal/server -> os/exec") {
			t.Fatalf("expected non-excluded os/exec import failure, got %v", err)
		}
	})

	t.Run("AllowExternal honors Except", func(t *testing.T) {
		t.Parallel()
		extDir := writeMod(t, map[string]string{
			"go.mod": "module example.com/extpkg\n\ngo 1.27\n",
			"ext.go": "package extpkg\nconst OK = 1\n",
		})
		root := writeMod(t, map[string]string{
			"go.mod":              "module example.com/aex\n\ngo 1.27\n\nrequire example.com/extpkg v0.0.0\n\nreplace example.com/extpkg => " + filepath.ToSlash(extDir) + "\n",
			"internal/ok/ok.go":   "package ok\nimport _ \"example.com/extpkg\"\n",
			"internal/bad/bad.go": "package bad\nimport _ \"example.com/extpkg\"\n",
		})
		if _, err := packages.Analyze(t.Context(), packages.Spec{
			RootDir: root,
			AllowExternal: []packages.EdgeRule{
				{From: "internal/...", Except: []string{"internal/bad"}, To: "example.com/extpkg"},
			},
			Layers: []packages.Layer{{Level: 0, Packages: []string{"internal/..."}}},
		}); err == nil || !strings.Contains(err.Error(), "disallowed external import internal/bad -> example.com/extpkg") {
			t.Fatalf("expected AllowExternal Except to reject internal/bad, got %v", err)
		}
	})

	t.Run("rejects invalid, unmatched, or unsupported Except and unused IgnorePackages", func(t *testing.T) {
		t.Parallel()
		root := writeMod(t, map[string]string{
			"internal/app/app.go": "package app\nfunc Run() {}\n",
		})
		for _, tc := range []struct {
			name string
			spec packages.Spec
			want string
		}{
			{
				name: "Except wildcard star",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "*", Except: []string{"*"}, To: "os/exec"}},
				},
				want: "must be an exact path or end in '/...'",
			},
			{
				name: "Except whole module ./...",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "*", Except: []string{"./..."}, To: "os/exec"}},
				},
				want: "cannot exclude the entire module",
			},
			{
				name: "Except on exact package rejected",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "internal/app", Except: []string{"internal/app/..."}, To: "os/exec"}},
				},
				want: "Except requires wildcard or '/...' From pattern",
			},
			{
				name: "Except leading slash rejected",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "*", Except: []string{"/internal/app"}, To: "os/exec"}},
				},
				want: "invalid ForbidImports Except path",
			},
			{
				name: "Except equals From",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "internal/...", Except: []string{"internal/..."}, To: "os/exec"}},
				},
				want: "cannot equal or cover From",
			},
			{
				name: "Except outside From",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "internal/...", Except: []string{"cmd/ops"}, To: "os/exec"}},
				},
				want: "not within From",
			},
			{
				name: "Except on LayerExceptions unsupported",
				spec: packages.Spec{
					RootDir:         root,
					Layers:          []packages.Layer{{Level: 0, Packages: []string{"internal/app"}}},
					LayerExceptions: []packages.EdgeRule{{From: "*", Except: []string{"internal/app"}, To: "internal/app"}},
				},
				want: "LayerExceptions does not support Except",
			},
			{
				name: "Except typo matches zero packages",
				spec: packages.Spec{
					RootDir:       root,
					ForbidImports: []packages.EdgeRule{{From: "*", Except: []string{"internal/typo"}, To: "os/exec"}},
				},
				want: `ForbidImports Except pattern "internal/typo" matched zero packages`,
			},
			{
				name: "unused IgnorePackages fails closed",
				spec: packages.Spec{
					RootDir:        root,
					IgnorePackages: []string{"."},
					Layers:         []packages.Layer{{Level: 0, Packages: []string{"internal/app"}}},
				},
				want: `IgnorePackages entry "." matched zero packages`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if _, err := packages.Analyze(t.Context(), tc.spec); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%s: err = %v, want substring %q", tc.name, err, tc.want)
				}
			})
		}
	})
}
