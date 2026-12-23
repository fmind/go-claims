// Package cli implements the thin command-line frontend for go-claims.
package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"syscall"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/runner"
)

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

const usageText = `Usage: go-claims <command> [flags] [packages...] [-- <go test flags>]

Commands:
  generate (gen)  Run go test and write deterministic claims/ reports
  check           Verify committed claims/ reports match test execution
  preview         Print rendered Markdown to stdout without writing disk
  schema          Print the embedded Draft 2020-12 JSON Schema v1
  version         Print the go-claims version
  help            Show this help message
`

// Run executes the CLI command and returns a POSIX exit code (0 ok, 1 error/drift, 2 usage).
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stderr, usageText)
		return exitUsage
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "help", "-h", "--help":
		_, _ = io.WriteString(stdout, usageText)
		return exitOK
	case "version", "-v", "--version":
		if code, handled := handleZeroArgMeta("version", "Print the go-claims version", rest, stdout, stderr); handled {
			return code
		}
		_, _ = fmt.Fprintln(stdout, claims.Version())
		return exitOK
	case "schema":
		if code, handled := handleZeroArgMeta("schema", "Print the embedded Draft 2020-12 JSON Schema v1", rest, stdout, stderr); handled {
			return code
		}
		if _, err := stdout.Write(claims.Schema()); err != nil {
			if errors.Is(err, syscall.EPIPE) {
				return exitOK
			}
			_, _ = fmt.Fprintf(stderr, "go-claims: write schema: %v\n", err)
			return exitFail
		}
		return exitOK
	case "generate", "gen":
		return runReportCmd(ctx, "generate", rest, stdin, stdout, stderr)
	case "check":
		return runReportCmd(ctx, "check", rest, stdin, stdout, stderr)
	case "preview":
		return runReportCmd(ctx, "preview", rest, stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "go-claims: unknown command %q\n\n%s", cmd, usageText)
		return exitUsage
	}
}

func handleZeroArgMeta(name, desc string, rest []string, stdout, stderr io.Writer) (int, bool) {
	if len(rest) == 0 {
		return 0, false
	}
	if len(rest) == 1 && (rest[0] == "-h" || rest[0] == "--help") {
		_, _ = fmt.Fprintf(stdout, "Usage: go-claims %s\n\n%s\n", name, desc)
		return exitOK, true
	}
	_, _ = fmt.Fprintf(stderr, "go-claims %s: unexpected argument(s): %s\n", name, strings.Join(rest, " "))
	return exitUsage, true
}

func runReportCmd(ctx context.Context, mode string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("go-claims "+mode, flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)

	var (
		dir         = fs.String("dir", "claims", "output directory relative to repository root")
		root        = fs.String("root", "", "repository root directory (defaults to cwd)")
		sourceLines = fs.Bool("source-lines", false, "include #L line numbers in source links and JSON")
		useStdin    = fs.Bool("stdin", false, "read go test -json stream from stdin instead of invoking go test")
		race        = fs.Bool("race", false, "pass -race to go test")
		formatsRaw  string
		draft       bool
		testJSON    bool
		runPat      string
	)
	if mode == "preview" {
		fs.StringVar(&runPat, "run", "", "pass -run filter to go test (preview only)")
	} else {
		fs.StringVar(&formatsRaw, "formats", "json,markdown", "comma-separated output formats (json,markdown)")
		fs.BoolVar(&draft, "draft", false, "allow zero claims or all-todo suites")
		fs.BoolVar(&testJSON, "test-json", false, "stream raw go test -json events to stdout (omits summary on success)")
	}

	flagArgs, extraTestArgs := splitDashDash(args)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.Copy(stdout, &parseBuf)
			return exitOK
		}
		_, _ = io.Copy(stderr, &parseBuf)
		return exitUsage
	}
	patterns := fs.Args()

	var fmts []claims.Format
	if mode != "preview" {
		fmts = parseFormatsFlag(formatsRaw)
		if len(fmts) == 0 {
			_, _ = fmt.Fprintf(stderr, "go-claims %s: -formats must specify at least one format (json, markdown)\n", mode)
			return exitUsage
		}
		if _, err := model.ParseFormats(fmts); err != nil {
			_, _ = fmt.Fprintf(stderr, "go-claims %s: %v\n", mode, err)
			return exitUsage
		}
	}
	if len(patterns) > 0 {
		if err := runner.ValidatePatterns(patterns); err != nil {
			_, _ = fmt.Fprintf(stderr, "go-claims %s: %v\n", mode, err)
			return exitUsage
		}
	}

	testArgs := make([]string, 0, len(extraTestArgs)+3)
	if *race {
		testArgs = append(testArgs, "-race")
	}
	if mode == "preview" && runPat != "" {
		testArgs = append(testArgs, "-run", runPat)
	}
	testArgs = append(testArgs, extraTestArgs...)
	if mode != "preview" {
		if err := runner.ValidateFullRunArgs(testArgs); err != nil {
			_, _ = fmt.Fprintf(stderr, "go-claims %s: %v\n", mode, err)
			return exitUsage
		}
	}

	opts := claims.Options{
		Root:        *root,
		Dir:         *dir,
		Patterns:    patterns,
		TestArgs:    testArgs,
		Formats:     fmts,
		SourceLines: *sourceLines,
		Draft:       draft,
	}
	if *useStdin {
		opts.Stdin = stdin
	}
	if testJSON {
		opts.TestJSON = stdout
	}

	return dispatchReport(ctx, mode, *dir, opts, testJSON, stdout, stderr)
}

func dispatchReport(ctx context.Context, mode, dir string, opts claims.Options, testJSON bool, stdout, stderr io.Writer) int {
	switch mode {
	case "generate":
		res, err := claims.Generate(ctx, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
			return exitFail
		}
		if !testJSON {
			_, _ = fmt.Fprintf(stdout, "go-claims: wrote %d module(s) (%d claim(s): %d implemented, %d todo, %d skipped, %d broken) to %s/\n",
				res.Modules, res.Total, res.Implemented, res.Todo, res.Skipped, res.Broken, dir)
		}
		return exitOK

	case "check":
		res, err := claims.Check(ctx, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
			if res.UnifiedDiff != "" {
				_, _ = fmt.Fprintln(stderr, res.UnifiedDiff)
			}
			return exitFail
		}
		if !testJSON {
			_, _ = fmt.Fprintf(stdout, "go-claims: verified %d module(s) (%d claim(s): %d implemented, %d todo, %d skipped, %d broken) in %s/\n",
				res.Modules, res.Total, res.Implemented, res.Todo, res.Skipped, res.Broken, dir)
		}
		return exitOK

	case "preview":
		res, err := claims.Preview(ctx, opts, stdout)
		if err != nil {
			if errors.Is(err, syscall.EPIPE) {
				return exitOK
			}
			_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
			return exitFail
		}
		if res.Total == 0 {
			_, _ = fmt.Fprintln(stderr, "go-claims: preview: no claim tests executed (no files written).")
		}
		return exitOK
	default:
		return exitUsage
	}
}

func parseFormatsFlag(raw string) []claims.Format {
	var fmts []claims.Format
	for part := range strings.SplitSeq(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			fmts = append(fmts, claims.Format(p))
		}
	}
	return fmts
}

func splitDashDash(args []string) (before, after []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}
