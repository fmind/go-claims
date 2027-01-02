// Package cli implements the thin command-line frontend for go-claims.
package cli

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/fmind/go-claims/report"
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
  diff            Show semantic intent changes between committed claims/ and live tests, or two dirs
  preview         Print rendered Markdown or JSON to stdout without writing to disk
  schema          Print the embedded Draft 2020-12 JSON Schema
  version         Print the go-claims version
  help            Show this help message (supports help <command>)

Exit codes:
  0    success
  1    runtime failure or report drift
  2    invalid usage or arguments
  130  interrupted by SIGINT
  143  terminated by SIGTERM
`

type errorEnvelope struct {
	Diagnostics string   `json:"diagnostics,omitzero"`
	Diffs       []string `json:"diffs,omitzero"`
	ErrorCode   string   `json:"error_code"`
	Hint        string   `json:"hint,omitzero"`
	Message     string   `json:"message"`
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v, json.Deterministic(true), jsontext.EscapeForHTML(false), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

func writeJSONError(w io.Writer, env errorEnvelope) {
	if err := writeJSON(w, env); err != nil && !isBrokenPipe(err) {
		_, _ = fmt.Fprintf(w, "go-claims: %s\n", env.Message)
	}
}

// Run executes the CLI command and returns a POSIX exit code (0 ok, 1 error/drift, 2 usage).
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stderr, usageText)
		return exitUsage
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			_, _ = fmt.Fprintf(stderr, "go-claims: unexpected argument(s): %s\n", strings.Join(rest, " "))
			return exitUsage
		}
		if _, err := io.WriteString(stdout, usageText); err != nil && !isBrokenPipe(err) {
			return exitFail
		}
		return exitOK
	case "help":
		return runHelpCmd(ctx, rest, stdin, stdout, stderr)
	case "version", "-v", "--version":
		return runVersionCmd(rest, stdout, stderr)
	case "schema":
		if code, handled := handleZeroArgMeta("schema", "Print the embedded Draft 2020-12 JSON Schema", rest, stdout, stderr); handled {
			return code
		}
		if _, err := stdout.Write(report.Schema()); err != nil {
			if isBrokenPipe(err) {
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
	case "diff":
		return runDiffCmd(ctx, rest, stdin, stdout, stderr)
	case "preview":
		return runReportCmd(ctx, "preview", rest, stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "go-claims: unknown command %q\n\n%s", cmd, usageText)
		return exitUsage
	}
}

func runHelpCmd(ctx context.Context, rest []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(rest) == 0 {
		if _, err := io.WriteString(stdout, usageText); err != nil && !isBrokenPipe(err) {
			return exitFail
		}
		return exitOK
	}
	if len(rest) == 1 {
		switch rest[0] {
		case "generate", "gen", "check", "diff", "preview", "schema", "version":
			return Run(ctx, []string{rest[0], "-h"}, stdin, stdout, stderr)
		}
	}
	_, _ = fmt.Fprintf(stderr, "go-claims help: unknown help topic %q\n\n%s", strings.Join(rest, " "), usageText)
	return exitUsage
}

func runVersionCmd(rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("go-claims version", flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)
	jsonOut := fs.Bool("json", false, "output version as JSON")
	fs.Usage = func() {
		parseBuf.WriteString("Usage: go-claims version [-json]\n\nPrint the go-claims version\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.Copy(stdout, &parseBuf)
			return exitOK
		}
		if *jsonOut {
			writeJSONError(stderr, errorEnvelope{
				ErrorCode: "usage_error",
				Hint:      "Run with -h for usage.",
				Message:   strings.TrimSpace(parseBuf.String()),
			})
			return exitUsage
		}
		_, _ = io.Copy(stderr, &parseBuf)
		return exitUsage
	}
	if fs.NArg() > 0 {
		msg := "go-claims version: unexpected argument(s): " + strings.Join(fs.Args(), " ")
		if *jsonOut {
			writeJSONError(stderr, errorEnvelope{
				ErrorCode: "usage_error",
				Hint:      "Run with -h for usage.",
				Message:   msg,
			})
			return exitUsage
		}
		_, _ = fmt.Fprintln(stderr, msg)
		return exitUsage
	}
	if *jsonOut {
		payload := struct {
			Version string `json:"version"`
		}{Version: report.Version()}
		if err := writeJSON(stdout, payload); err != nil {
			if isBrokenPipe(err) {
				return exitOK
			}
			writeJSONError(stderr, errorEnvelope{ErrorCode: "runtime_error", Message: err.Error()})
			return exitFail
		}
		return exitOK
	}
	if _, err := fmt.Fprintln(stdout, report.Version()); err != nil && !isBrokenPipe(err) {
		return exitFail
	}
	return exitOK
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

func failUsage(stderr io.Writer, mode, msg string, asJSON bool) int {
	return failUsageWithHint(stderr, mode, msg, "", "Run with -h for usage.", asJSON)
}

func failUsageWithHint(stderr io.Writer, mode, msg, plainSuffix, jsonHint string, asJSON bool) int {
	full := fmt.Sprintf("go-claims %s: %s", mode, msg)
	if asJSON {
		writeJSONError(stderr, errorEnvelope{
			ErrorCode: "usage_error",
			Hint:      jsonHint,
			Message:   full,
		})
		return exitUsage
	}
	if plainSuffix != "" {
		full += " " + plainSuffix
	}
	_, _ = fmt.Fprintln(stderr, full)
	return exitUsage
}

func validateReportInputs(fs *flag.FlagSet, stderr io.Writer, mode string, patterns []string, jsonOut, testJSON, asJSON bool) bool {
	if mode != "preview" && jsonOut && testJSON {
		_ = failUsage(stderr, mode, "-json cannot be combined with -test-json", true)
		return false
	}
	for _, p := range patterns {
		if !strings.HasPrefix(p, "-") || p == "-" {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(p, "-"), "=")
		if fs.Lookup(name) != nil {
			_ = failUsage(stderr, mode, fmt.Sprintf("flag %q must appear before package patterns", p), asJSON)
			return false
		}
	}
	return true
}

func setReportUsage(fs *flag.FlagSet, buf *bytes.Buffer, mode string) {
	fs.Usage = func() {
		var desc, example string
		switch mode {
		case "generate":
			desc = "Run go test and write deterministic claims/ reports (modifies disk)."
			example = "  go-claims generate ./...\n  go-claims generate -draft ./...\n  go-claims generate -no-markdown ./...\n  go-claims generate ./... -- -tags=acceptance"
		case "check":
			desc = "Verify committed claims/ reports match test execution (read-only)."
			example = "  go-claims check ./...\n  go-claims check -json ./...\n  go-claims check -test-json -race ./... -- -shuffle=on"
		case "preview":
			desc = "Print rendered Markdown or JSON to stdout without writing to disk (read-only, allows -run)."
			example = "  go-claims preview -run TestAdminAssignsRole ./...\n  go-claims preview -format json -run TestAdminAssignsRole ./..."
		}
		_, _ = fmt.Fprintf(buf, "Usage: go-claims %s [flags] [packages...] [-- <go test flags>]\n\n%s\n\nFlags:\n", mode, desc)
		fs.PrintDefaults()
		_, _ = fmt.Fprintf(buf, "\nExamples:\n%s\n", example)
	}
}

func runReportCmd(ctx context.Context, mode string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flagArgs, extraTestArgs := splitDashDash(args)

	fs := flag.NewFlagSet("go-claims "+mode, flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)
	setReportUsage(fs, &parseBuf, mode)

	var (
		dir           = fs.String("dir", "claims", "output directory relative to repository root")
		root          = fs.String("root", "", "repository root directory (defaults to cwd)")
		sourceLines   = fs.Bool("source-lines", false, "include #L line numbers in source links and JSON")
		useStdin      = fs.Bool("stdin", false, "read go test -json stream from stdin instead of invoking go test")
		race          = fs.Bool("race", false, "pass -race to go test")
		timeout       = fs.Duration("timeout", 0, "abort after duration (e.g. 5m)")
		noMarkdown    bool
		draft         bool
		jsonOut       bool
		testJSON      bool
		runPat        string
		previewFormat string
	)
	if mode == "preview" {
		fs.StringVar(&runPat, "run", "", "pass -run filter to go test (preview only)")
		fs.StringVar(&previewFormat, "format", "markdown", "preview output format (markdown or json)")
	} else {
		fs.BoolVar(&noMarkdown, "no-markdown", false, "omit Markdown reports (claims/json/index.json and module JSON are always written)")
		fs.BoolVar(&draft, "draft", false, "allow zero claims or all-todo suites")
		fs.BoolVar(&jsonOut, "json", false, "emit machine-readable JSON summary on stdout and error envelope on stderr")
		fs.BoolVar(&testJSON, "test-json", false, "stream raw go test -json events to stdout (omits summary on success)")
	}
	if err := fs.Parse(flagArgs); err != nil {
		return handleReportParseErr(stdout, stderr, &parseBuf, err, mode != "preview" && jsonOut)
	}
	patterns := fs.Args()

	if !validateReportInputs(fs, stderr, mode, patterns, jsonOut, testJSON, jsonOut) {
		return exitUsage
	}
	if *timeout < 0 {
		return failUsage(stderr, mode, "-timeout must be non-negative", jsonOut)
	}
	if *useStdin && (*race || runPat != "" || len(patterns) > 0 || len(extraTestArgs) > 0) {
		return failUsage(stderr, mode, "-stdin cannot be combined with -race, -run, package patterns, or extra go test flags", jsonOut)
	}
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}

	testArgs := make([]string, 0, len(extraTestArgs)+3)
	if *race {
		testArgs = append(testArgs, "-race")
	}
	if mode == "preview" && runPat != "" {
		testArgs = append(testArgs, "-run", runPat)
	}
	testArgs = append(testArgs, extraTestArgs...)

	opts := report.Options{
		Root:        *root,
		Dir:         *dir,
		Patterns:    patterns,
		TestArgs:    testArgs,
		NoMarkdown:  noMarkdown,
		SourceLines: *sourceLines,
		Draft:       draft,
	}
	if *useStdin {
		opts.Stdin = stdin
	}
	if testJSON {
		opts.TestJSON = stdout
	}

	return dispatchReport(ctx, mode, *dir, opts, report.PreviewFormat(previewFormat), jsonOut, testJSON, stdout, stderr)
}

func handleReportParseErr(stdout, stderr io.Writer, parseBuf *bytes.Buffer, err error, asJSON bool) int {
	if errors.Is(err, flag.ErrHelp) {
		_, _ = io.Copy(stdout, parseBuf)
		return exitOK
	}
	if asJSON {
		writeJSONError(stderr, errorEnvelope{
			ErrorCode: "usage_error",
			Hint:      "Run with -h for usage.",
			Message:   strings.TrimSpace(parseBuf.String()),
		})
		return exitUsage
	}
	_, _ = io.Copy(stderr, parseBuf)
	return exitUsage
}

func writeReportSummaryJSON(stdout, stderr io.Writer, mode, dir string, res report.Result) int {
	payload := struct {
		Broken      int      `json:"broken"`
		Command     string   `json:"command"`
		Coverage    []string `json:"coverage,omitzero"`
		Dir         string   `json:"dir"`
		Implemented int      `json:"implemented"`
		Modules     int      `json:"modules"`
		OK          bool     `json:"ok"`
		Skipped     int      `json:"skipped"`
		Todo        int      `json:"todo"`
		Total       int      `json:"total"`
		Warnings    []string `json:"warnings,omitzero"`
	}{
		Broken:      res.Broken,
		Command:     mode,
		Coverage:    res.Coverage,
		Dir:         dir,
		Implemented: res.Implemented,
		Modules:     res.Modules,
		OK:          true,
		Skipped:     res.Skipped,
		Todo:        res.Todo,
		Total:       res.Total,
		Warnings:    res.Warnings,
	}
	if err := writeJSON(stdout, payload); err != nil {
		if isBrokenPipe(err) {
			return exitOK
		}
		writeJSONError(stderr, errorEnvelope{ErrorCode: "runtime_error", Message: err.Error()})
		return exitFail
	}
	return exitOK
}

func writeReportFailure(stderr io.Writer, mode, dir string, res report.Result, err error, jsonOut bool) int {
	if errors.Is(err, report.ErrInvalidOptions) {
		if errors.Is(err, report.ErrNarrowingFlag) {
			return failUsageWithHint(stderr, mode, err.Error(), "(use go-claims preview for filtered runs)", "Use go-claims preview for filtered runs.", jsonOut)
		}
		return failUsage(stderr, mode, err.Error(), jsonOut)
	}
	if jsonOut {
		env := errorEnvelope{
			Diagnostics: res.Diagnostics,
			ErrorCode:   "runtime_error",
			Message:     err.Error(),
		}
		switch {
		case errors.Is(err, report.ErrDrift) || len(res.Diffs) > 0:
			env.ErrorCode = "conflict"
			env.Diffs = res.Diffs
			env.Hint = "Run go-claims generate to update committed claims."
		case errors.Is(err, report.ErrSchemaVersionMismatch):
			env.ErrorCode = "schema_version_mismatch"
			env.Hint = fmt.Sprintf("Remove generated *.md files, %s/diagrams/, and %s/json/ (keep %s/CONTEXT.md), then run go-claims generate.", dir, dir, dir)
		case errors.Is(err, report.ErrDraftRequired):
			env.Hint = "Pass -draft to allow empty, todo-only, or skipped-only suites."
		case errors.Is(err, report.ErrNarrowingFlag):
			env.Hint = "Use go-claims preview for filtered runs."
		case errors.Is(err, context.DeadlineExceeded):
			env.ErrorCode = "timeout"
		}
		writeJSONError(stderr, env)
		return exitFail
	}
	switch {
	case errors.Is(err, report.ErrDrift):
		_, _ = fmt.Fprintf(stderr, "go-claims: %v; regenerate with go-claims generate\n", err)
	case errors.Is(err, report.ErrSchemaVersionMismatch):
		_, _ = fmt.Fprintf(stderr, "go-claims: %v (remove generated *.md files, %s/diagrams/, and %s/json/, keep %s/CONTEXT.md, then run go-claims generate)\n", err, dir, dir, dir)
	case errors.Is(err, report.ErrDraftRequired):
		_, _ = fmt.Fprintf(stderr, "go-claims: %v (pass -draft for empty, todo-only, or skipped-only suites)\n", err)
	case errors.Is(err, report.ErrNarrowingFlag):
		_, _ = fmt.Fprintf(stderr, "go-claims: %v (use go-claims preview for filtered runs)\n", err)
	default:
		_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
	}
	if res.UnifiedDiff != "" {
		_, _ = fmt.Fprintln(stderr, res.UnifiedDiff)
	}
	if res.Diagnostics != "" {
		_, _ = fmt.Fprintln(stderr, res.Diagnostics)
	}
	return exitFail
}

func writeReportSuccess(stdout, stderr io.Writer, mode, dir string, res report.Result, jsonOut, testJSON bool) int {
	if jsonOut {
		return writeReportSummaryJSON(stdout, stderr, mode, dir, res)
	}
	for _, w := range res.Warnings {
		_, _ = fmt.Fprintf(stderr, "go-claims: warning: %s\n", w)
	}
	if testJSON {
		return exitOK
	}
	for _, line := range res.Coverage {
		if _, err := fmt.Fprintln(stdout, line); err != nil {
			if isBrokenPipe(err) {
				return exitOK
			}
			return exitFail
		}
	}
	verb, prep := "wrote", "to"
	if mode == "check" {
		verb, prep = "verified", "in"
	}
	if _, err := fmt.Fprintf(stdout, "go-claims: %s %d module(s) (%d claim(s): %d implemented, %d todo, %d skipped, %d broken) %s %s/\n",
		verb, res.Modules, res.Total, res.Implemented, res.Todo, res.Skipped, res.Broken, prep, dir); err != nil && !isBrokenPipe(err) {
		return exitFail
	}
	return exitOK
}

func dispatchReport(ctx context.Context, mode, dir string, opts report.Options, previewFmt report.PreviewFormat, jsonOut, testJSON bool, stdout, stderr io.Writer) int {
	switch mode {
	case "generate":
		res, err := report.Generate(ctx, opts)
		if err != nil {
			return writeReportFailure(stderr, mode, dir, res, err, jsonOut)
		}
		return writeReportSuccess(stdout, stderr, mode, dir, res, jsonOut, testJSON)
	case "check":
		res, err := report.Check(ctx, opts)
		if err != nil {
			return writeReportFailure(stderr, mode, dir, res, err, jsonOut)
		}
		return writeReportSuccess(stdout, stderr, mode, dir, res, jsonOut, testJSON)
	case "preview":
		res, err := report.Preview(ctx, opts, previewFmt, stdout)
		if err != nil {
			if isBrokenPipe(err) {
				return exitOK
			}
			if errors.Is(err, report.ErrInvalidOptions) {
				return failUsage(stderr, mode, err.Error(), false)
			}
			_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
			if res.Diagnostics != "" {
				_, _ = fmt.Fprintln(stderr, res.Diagnostics)
			}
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

func runDiffCmd(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flagArgs, extraTestArgs := splitDashDash(args)

	fs := flag.NewFlagSet("go-claims diff", flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)
	fs.Usage = func() {
		parseBuf.WriteString("Usage: go-claims diff [flags] [packages...] [-- <go test flags>]\n\n")
		parseBuf.WriteString("Show semantic intent changes between committed claims/ and live tests, or between -base and -head report directories.\n\nFlags:\n")
		fs.PrintDefaults()
		parseBuf.WriteString("\nExamples:\n  go-claims diff ./...\n  go-claims diff -json ./...\n  go-claims diff -base /tmp/base-claims -head ./claims\n")
	}

	dir := fs.String("dir", "claims", "committed claims directory relative to repository root")
	root := fs.String("root", "", "repository root directory (defaults to cwd)")
	baseDir := fs.String("base", "", "base claims directory for directory-to-directory diff")
	headDir := fs.String("head", "", "head claims directory for directory-to-directory diff")
	jsonOut := fs.Bool("json", false, "emit structured JSON diff on stdout and error envelope on stderr")
	race := fs.Bool("race", false, "pass -race to go test")
	timeout := fs.Duration("timeout", 0, "abort after duration (e.g. 5m)")
	draft := fs.Bool("draft", false, "allow zero claims or all-todo suites")
	useStdin := fs.Bool("stdin", false, "read go test -json stream from stdin instead of invoking go test")

	if err := fs.Parse(flagArgs); err != nil {
		return handleReportParseErr(stdout, stderr, &parseBuf, err, *jsonOut)
	}
	patterns := fs.Args()

	if !validateReportInputs(fs, stderr, "diff", patterns, *jsonOut, false, *jsonOut) {
		return exitUsage
	}
	if *timeout < 0 {
		return failUsage(stderr, "diff", "-timeout must be non-negative", *jsonOut)
	}
	if *baseDir != "" || *headDir != "" {
		if *baseDir == "" || *headDir == "" {
			return failUsage(stderr, "diff", "-base and -head must both be set", *jsonOut)
		}
		if *race || *useStdin || *draft || len(patterns) > 0 || len(extraTestArgs) > 0 {
			return failUsage(stderr, "diff", "-base/-head cannot be combined with -race, -stdin, -draft, package patterns, or extra go test flags", *jsonOut)
		}
	}
	if *useStdin && (*race || len(patterns) > 0 || len(extraTestArgs) > 0) {
		return failUsage(stderr, "diff", "-stdin cannot be combined with -race, package patterns, or extra go test flags", *jsonOut)
	}
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}

	var (
		res report.DiffResult
		err error
	)
	if *baseDir != "" {
		basePath := *baseDir
		headPath := *headDir
		if *root != "" {
			if !filepath.IsAbs(basePath) {
				basePath = filepath.Join(*root, basePath)
			}
			if !filepath.IsAbs(headPath) {
				headPath = filepath.Join(*root, headPath)
			}
		}
		res, err = report.DiffDirs(basePath, headPath)
	} else {
		testArgs := make([]string, 0, len(extraTestArgs)+1)
		if *race {
			testArgs = append(testArgs, "-race")
		}
		testArgs = append(testArgs, extraTestArgs...)

		opts := report.Options{
			Root:     *root,
			Dir:      *dir,
			Patterns: patterns,
			TestArgs: testArgs,
			Draft:    *draft,
		}
		if *useStdin {
			opts.Stdin = stdin
		}
		res, err = report.Diff(ctx, opts)
	}
	if err != nil {
		return writeReportFailure(stderr, "diff", *dir, report.Result{Diagnostics: res.Diagnostics}, err, *jsonOut)
	}
	if *jsonOut {
		if err := writeJSON(stdout, res); err != nil {
			if isBrokenPipe(err) {
				return exitOK
			}
			writeJSONError(stderr, errorEnvelope{ErrorCode: "runtime_error", Message: err.Error()})
			return exitFail
		}
		return exitOK
	}
	if _, err := io.WriteString(stdout, res.Markdown); err != nil && !isBrokenPipe(err) {
		_, _ = fmt.Fprintf(stderr, "go-claims: write diff: %v\n", err)
		return exitFail
	}
	return exitOK
}

func splitDashDash(args []string) (before, after []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}
