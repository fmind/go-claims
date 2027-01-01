package claims_test

import (
	"fmt"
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
				if _, stderr, code := runCLICmd(c, c.TempDir(), "version"); code != 0 {
					c.Fatalf("version exit %d: %s", code, stderr)
				}
				if _, stderr, code := runCLICmd(c, c.TempDir(), "schema"); code != 0 {
					c.Fatalf("schema exit %d: %s", code, stderr)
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
