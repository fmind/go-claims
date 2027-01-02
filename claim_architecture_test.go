package claims_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
	"github.com/fmind/go-claims/report"
)

var modArchitecture = claims.Module{
	Title:       "Architecture",
	Description: "System I/O boundaries, zero-dependency package layers, and confined runtime execution.",
}

var sysGoClaims = claims.System{
	Group: "system",
	Name:  "go-claims",
}

var (
	cliBoundary     = sysGoClaims.Inbound("CLI", "Developer / CI", "CLI")
	goTestBoundary  = sysGoClaims.Outbound("Go Toolchain", "go test / list / mod", "subprocess")
	storageBoundary = sysGoClaims.Store("Claims Storage", "Local Repository", "os.Root")
)

func parseHelpCommands(helpOut string) []string {
	var cmds []string
	inCommands := false
	for line := range strings.SplitSeq(helpOut, "\n") {
		if !inCommands {
			if strings.TrimSpace(line) == "Commands:" {
				inCommands = true
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			break
		}
		fields := strings.Fields(line)
		if len(fields) > 0 {
			cmds = append(cmds, fields[0])
		}
	}
	return cmds
}

func TestArchPackageLayersAndPolicy(t *testing.T) {
	t.Parallel()

	modArchitecture.Test(t, claims.Spec{
		ID:          "ARCH-LAYERS",
		Title:       "Packages follow a one-way stdlib-only layer DAG",
		Description: "All production packages stay strictly acyclic from `cmd/go-claims` down to `internal/sanitize` with zero external dependencies, keeping the root SDK transitively free of `os/exec`, `net/http`, and `go/parser`, and keeping `httpseq` free of `internal/` imports.",
		Tags:        []string{"architecture"},
		Requires:    []string{"ARCH-PKG-POLICY"},
	}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Group:          "packages",
			Title:          "Package Architecture",
			ForbidExternal: []string{"./..."},
			ForbidDeps: []packages.EdgeRule{
				{From: ".", To: "os/exec"},
				{From: ".", To: "net/http"},
				{From: ".", To: "go/parser"},
			},
			ForbidImports: []packages.EdgeRule{
				{From: "httpseq", To: "internal/..."},
			},
			Layers: []packages.Layer{
				{Level: 5, Name: "CLI Entrypoint", Packages: []string{"cmd/go-claims"}},
				{Level: 4, Name: "CLI Frontend", Packages: []string{"internal/cli"}},
				{Level: 3, Name: "Public Adapters", Packages: []string{"report", "packages", "httpseq"}},
				{Level: 2, Name: "SDK and Engines", Packages: []string{".", "internal/render", "internal/runner", "internal/storage"}},
				{Level: 1, Name: "Data Model", Packages: []string{"internal/model"}},
				{Level: 0, Name: "Sanitization", Packages: []string{"internal/sanitize"}},
			},
		})
	})
}

func TestArchSystemBoundaries(t *testing.T) {
	t.Parallel()

	modArchitecture.Test(t, claims.Spec{
		ID:          "ARCH-BOUNDARIES",
		Title:       "CLI, Go toolchain, and storage boundaries enforce contracts",
		Description: "Every inbound, outbound, and storage boundary of `go-claims` is proved through live accept and reject rules against real temp repositories.",
		Tags:        []string{"architecture", "cli", "storage"},
	}, func(c *claims.C) {
		cliBoundary.Discover(c,
			func() ([]string, error) {
				out, stderr, code := runCLICmd(c, c.TempDir(), "help")
				if code != 0 {
					return nil, fmt.Errorf("help exit %d: %s", code, stderr)
				}
				cmds := parseHelpCommands(out)
				if len(cmds) == 0 {
					return nil, fmt.Errorf("no commands parsed from help output: %q", out)
				}
				return cmds, nil
			},
			claims.Accept("prints schema and version cleanly", func() {
				verOut, stderr, code := runCLICmd(c, c.TempDir(), "version")
				if code != 0 || strings.TrimSpace(verOut) == "" {
					c.Fatalf("version exit %d out=%q stderr=%q", code, verOut, stderr)
				}
				schemaOut, stderr, code := runCLICmd(c, c.TempDir(), "schema")
				if code != 0 || !strings.Contains(schemaOut, `"title": "go-claims v5 report"`) {
					c.Fatalf("schema exit %d out=%q stderr=%q", code, schemaOut, stderr)
				}
			}),
			claims.Reject("unknown command exits with usage code 2", func() {
				_, stderr, code := runCLICmd(c, c.TempDir(), "nonexistent")
				if code != 2 || !strings.Contains(stderr, "unknown command") {
					c.Fatalf("expected exit 2 unknown command, got code=%d stderr=%q", code, stderr)
				}
			}),
		)

		goTestBoundary.Verify(c,
			claims.AcceptErr("runs go list scope and streams go test -json events", func() error {
				repo := writeFixtureModule(c, "reporting_multipkg", nil)
				res, err := report.Generate(c.Context(), report.Options{Root: repo})
				if err != nil {
					return err
				}
				if res.Modules != 2 || res.Total != 2 {
					return fmt.Errorf("unexpected result: %+v", res)
				}
				return nil
			}),
		)

		storageBoundary.Verify(c,
			claims.AcceptErr("writes reports atomically and reads claims/json/ on check", func() error {
				repo := writeFixtureModule(c, "reporting_paired", nil)
				if _, err := report.Generate(c.Context(), report.Options{Root: repo}); err != nil {
					return err
				}
				_, err := report.Check(c.Context(), report.Options{Root: repo})
				return err
			}),
		)
	})
}

func TestArchPackagesPolicyGuards(t *testing.T) {
	t.Parallel()

	modArchitecture.Test(t, claims.Spec{
		ID:          "ARCH-PKG-POLICY",
		Title:       "Package checks reject layer violations, forbidden deps, and external imports",
		Description: "Package architecture checks fail closed on upward or unclassified layer imports, forbidden direct or transitive dependencies, and unapproved external packages while supporting explicit peer imports.",
		Tags:        []string{"architecture", "diagrams"},
	}, func(c *claims.C) {
		c.Rules(
			claims.Reject("upward layer imports and unclassified packages", func() {
				repo := writeTempModule(c, map[string]string{
					"internal/app/app.go": "package app\nfunc Name() string { return \"app\" }\n",
					"internal/domain/domain.go": `package domain
import "example.com/demo/internal/app"
func Value() string { return app.Name() }
`,
					"internal/orphan/orphan.go": "package orphan\nfunc X() {}\n",
					"claim_layers_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)
func TestLayers(t *testing.T) {
	(claims.Module{Title: "Layers"}).Test(t, claims.Spec{ID: "LAY-1", Title: "Check layers"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Layers: []packages.Layer{
				{Level: 1, Name: "App", Packages: []string{"internal/app"}},
				{Level: 0, Name: "Domain", Packages: []string{"internal/domain"}},
			},
		})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "forbidden layer edge internal/domain -> internal/app") || !strings.Contains(out, "unclassified") {
					c.Fatalf("expected layer and unclassified package rejection, got code=%d out=%q", code, out)
				}
			}),
			claims.Reject("forbidden direct imports and transitive dependencies", func() {
				repo := writeTempModule(c, map[string]string{
					"internal/low/low.go": "package low\nimport \"os/exec\"\nfunc Cmd() *exec.Cmd { return nil }\n",
					"internal/mid/mid.go": "package mid\nimport \"example.com/demo/internal/low\"\nfunc Run() any { return low.Cmd() }\n",
					"claim_deps_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)
func TestDeps(t *testing.T) {
	(claims.Module{Title: "Deps"}).Test(t, claims.Spec{ID: "DEP-1", Title: "Check deps"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidImports: []packages.EdgeRule{{From: "internal/low", To: "os/exec"}},
			ForbidDeps:    []packages.EdgeRule{{From: "internal/mid", To: "os/exec"}},
			Layers: []packages.Layer{
				{Level: 1, Name: "Mid", Packages: []string{"internal/mid"}},
				{Level: 0, Name: "Low", Packages: []string{"internal/low"}},
			},
		})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "forbidden import") || !strings.Contains(out, "forbidden transitive") {
					c.Fatalf("expected direct and transitive import rejection, got code=%d out=%q", code, out)
				}
			}),
			claims.Reject("unapproved external dependencies", func() {
				repo := writeTempModule(c, map[string]string{
					"internal/ext/ext.go": "package ext\nimport _ \"example.org/thirdparty/pkg\"\n",
					"claim_ext_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)
func TestExt(t *testing.T) {
	(claims.Module{Title: "Ext"}).Test(t, claims.Spec{ID: "EXT-1", Title: "Check external"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			ForbidExternal: []string{"./..."},
			Layers:         []packages.Layer{{Level: 0, Name: "Ext", Packages: []string{"internal/ext"}}},
		})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 || !strings.Contains(out, "forbidden external") {
					c.Fatalf("expected external dependency rejection, got code=%d out=%q", code, out)
				}
			}),
			claims.Accept("explicit peer imports, layer exceptions, and Except rules pass cleanly", func() {
				repo := writeTempModule(c, map[string]string{
					"internal/domain/domain.go": "package domain\ntype Item struct{ ID string }\n",
					"internal/a/a.go":           "package a\nimport \"example.com/demo/internal/domain\"\nfunc Wrap(it domain.Item) string { return it.ID }\n",
					"internal/b/b.go":           "package b\nimport (\n\t\"example.com/demo/internal/a\"\n\t\"example.com/demo/internal/domain\"\n)\nfunc Handle(it domain.Item) string { return a.Wrap(it) }\n",
					"internal/legacy/legacy.go": "package legacy\nimport \"example.com/demo/internal/a\"\nimport \"example.com/demo/internal/domain\"\nimport _ \"os/exec\"\nfunc Bridge(it domain.Item) string { return a.Wrap(it) }\n",
					"claim_peer_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)
func TestPeerPolicy(t *testing.T) {
	(claims.Module{Title: "Peer"}).Test(t, claims.Spec{ID: "PEER-1", Title: "Allow peer imports, layer exceptions, and Except rules"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			Group:            "packages",
			AllowPeerImports: true,
			ForbidExternal:   []string{"./..."},
			ForbidImports: []packages.EdgeRule{
				{From: "*", Except: []string{"internal/legacy"}, To: "os/exec"},
			},
			LayerExceptions: []packages.EdgeRule{
				{From: "internal/legacy", To: "internal/a"},
			},
			Layers: []packages.Layer{
				{Level: 1, Name: "Adapters", Packages: []string{"internal/a", "internal/b"}},
				{Level: 0, Name: "Domain", Packages: []string{"internal/domain", "internal/legacy"}},
			},
		})
	})
}
`,
				})
				if _, stderr, code := runCLICmd(c, repo, "generate", "./..."); code != 0 {
					c.Fatalf("peer and exception policy generate failed: %s", stderr)
				}
				pkgMD, err := os.ReadFile(filepath.Join(repo, "claims", "diagrams", "packages.md"))
				if err != nil {
					c.Fatal(err)
				}
				mdStr := string(pkgMD)
				if !strings.Contains(mdStr, "Allowed edge exceptions: `internal/legacy -> internal/a`") ||
					!strings.Contains(mdStr, "`forbid * (except internal/legacy) -> os/exec`") {
					c.Fatalf("diagrams/packages.md missing exception or Except policy:\n%s", mdStr)
				}
			}),
			claims.Reject("unused IgnorePackages and unmatched Except patterns", func() {
				repo := writeTempModule(c, map[string]string{
					"internal/core/core.go": "package core\nconst OK = true\n",
					"claim_dead_test.go": `package demo_test
import (
	"testing"
	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/packages"
)
func TestDeadRules(t *testing.T) {
	(claims.Module{Title: "Dead"}).Test(t, claims.Spec{ID: "DEAD-1", Title: "Reject unused IgnorePackages and Except"}, func(c *claims.C) {
		packages.Check(c, packages.Spec{
			IgnorePackages: []string{"."},
			ForbidImports: []packages.EdgeRule{
				{From: "*", Except: []string{"internal/missing"}, To: "os/exec"},
			},
			Layers: []packages.Layer{{Level: 0, Name: "Core", Packages: []string{"internal/core"}}},
		})
	})
}
`,
				})
				out, code := runGoTestCmd(c, repo, "./...")
				if code == 0 ||
					!strings.Contains(out, `IgnorePackages entry "." matched zero packages`) ||
					!strings.Contains(out, `ForbidImports Except pattern "internal/missing" matched zero packages`) {
					c.Fatalf("expected unused IgnorePackages and unmatched Except rejections, got code=%d out=%q", code, out)
				}
			}),
		)
	})
}
