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
	"os"
	"strings"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/internal/cover"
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
  cover           Run merged unit + black-box GOCOVERDIR coverage gate
  preview         Print rendered Markdown to stdout without writing disk
  schema          Print the embedded Draft 2020-12 JSON Schema v1
  version         Print the go-claims version
  help            Show this help message
`

type errorEnvelope struct {
	Diffs     []string `json:"diffs,omitzero"`
	ErrorCode string   `json:"error_code"`
	Hint      string   `json:"hint,omitzero"`
	Message   string   `json:"message"`
}

var reportValueFlags = map[string]bool{
	"-dir":      true,
	"--dir":     true,
	"-root":     true,
	"--root":    true,
	"-formats":  true,
	"--formats": true,
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func writeJSON(w io.Writer, v any) error {
	var err error
	if isTTY(w) && os.Getenv("TERM") != "dumb" {
		err = json.MarshalWrite(w, v, json.Deterministic(true), jsontext.WithIndent("  "), jsontext.EscapeForHTML(false))
	} else {
		err = json.MarshalWrite(w, v, json.Deterministic(true), jsontext.EscapeForHTML(false))
	}
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	_, err = io.WriteString(w, "\n")
	return err
}

func writeJSONError(w io.Writer, env errorEnvelope) {
	if err := writeJSON(w, env); err != nil && !isBrokenPipe(err) {
		_, _ = fmt.Fprintf(w, "go-claims: %s\n", env.Message)
	}
}

func parseBoolToken(v string) (val, ok bool) {
	switch strings.ToLower(v) {
	case "1", "true", "t":
		return true, true
	case "0", "false", "f":
		return false, true
	default:
		return false, false
	}
}

func prescanJSONFlag(args []string, valueFlags map[string]bool) bool {
	seenJSON := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "-h" || a == "--help" {
			return false
		}
		if valueFlags[a] {
			i++
			continue
		}
		switch {
		case a == "-json" || a == "--json":
			seenJSON = true
		case strings.HasPrefix(a, "-json="):
			if b, ok := parseBoolToken(strings.TrimPrefix(a, "-json=")); ok {
				seenJSON = b
			}
		case strings.HasPrefix(a, "--json="):
			if b, ok := parseBoolToken(strings.TrimPrefix(a, "--json=")); ok {
				seenJSON = b
			}
		}
	}
	return seenJSON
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
	case "help", "-h", "--help":
		if _, err := io.WriteString(stdout, usageText); err != nil && !isBrokenPipe(err) {
			return exitFail
		}
		return exitOK
	case "version", "-v", "--version":
		return runVersionCmd(rest, stdout, stderr)
	case "schema":
		if code, handled := handleZeroArgMeta("schema", "Print the embedded Draft 2020-12 JSON Schema v1", rest, stdout, stderr); handled {
			return code
		}
		if _, err := stdout.Write(claims.Schema()); err != nil {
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
	case "cover":
		return runCoverCmd(ctx, rest, stdout, stderr)
	case "preview":
		return runReportCmd(ctx, "preview", rest, stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "go-claims: unknown command %q\n\n%s", cmd, usageText)
		return exitUsage
	}
}

func runVersionCmd(rest []string, stdout, stderr io.Writer) int {
	asJSON := prescanJSONFlag(rest, nil)
	fs := flag.NewFlagSet("go-claims version", flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)
	jsonOut := fs.Bool("json", false, "output version as JSON")
	fs.Usage = func() {
		parseBuf.WriteString("Usage: go-claims version\n\nPrint the go-claims version\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.Copy(stdout, &parseBuf)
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
		_, _ = io.Copy(stderr, &parseBuf)
		return exitUsage
	}
	if fs.NArg() > 0 {
		msg := "go-claims version: unexpected argument(s): " + strings.Join(fs.Args(), " ")
		if *jsonOut || asJSON {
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
		}{Version: claims.Version()}
		if err := writeJSON(stdout, payload); err != nil {
			if isBrokenPipe(err) {
				return exitOK
			}
			writeJSONError(stderr, errorEnvelope{ErrorCode: "runtime_error", Message: err.Error()})
			return exitFail
		}
		return exitOK
	}
	if _, err := fmt.Fprintln(stdout, claims.Version()); err != nil && !isBrokenPipe(err) {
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
	full := fmt.Sprintf("go-claims %s: %s", mode, msg)
	if asJSON {
		writeJSONError(stderr, errorEnvelope{
			ErrorCode: "usage_error",
			Hint:      "Run with -h for usage.",
			Message:   full,
		})
		return exitUsage
	}
	_, _ = fmt.Fprintln(stderr, full)
	return exitUsage
}

func validateReportInputs(stderr io.Writer, mode string, patterns []string, formatsRaw string, jsonOut, testJSON, asJSON bool) ([]claims.Format, bool) {
	var fmts []claims.Format
	if mode != "preview" {
		if jsonOut && testJSON {
			_ = failUsage(stderr, mode, "-json cannot be combined with -test-json", true)
			return nil, false
		}
		fmts = parseFormatsFlag(formatsRaw)
		if len(fmts) == 0 {
			_ = failUsage(stderr, mode, "-formats must specify at least one format (json, markdown)", asJSON)
			return nil, false
		}
		if _, err := model.ParseFormats(fmts); err != nil {
			_ = failUsage(stderr, mode, err.Error(), asJSON)
			return nil, false
		}
	}
	if len(patterns) > 0 {
		if err := runner.ValidatePatterns(patterns); err != nil {
			_ = failUsage(stderr, mode, err.Error(), asJSON)
			return nil, false
		}
	}
	return fmts, true
}

func runReportCmd(ctx context.Context, mode string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flagArgs, extraTestArgs := splitDashDash(args)
	asJSON := mode != "preview" && prescanJSONFlag(flagArgs, reportValueFlags)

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
		jsonOut     bool
		testJSON    bool
		runPat      string
	)
	if mode == "preview" {
		fs.StringVar(&runPat, "run", "", "pass -run filter to go test (preview only)")
	} else {
		fs.StringVar(&formatsRaw, "formats", "json,markdown", "comma-separated output formats (json,markdown)")
		fs.BoolVar(&draft, "draft", false, "allow zero claims or all-todo suites")
		fs.BoolVar(&jsonOut, "json", false, "emit machine-readable JSON summary on stdout and error envelope on stderr")
		fs.BoolVar(&testJSON, "test-json", false, "stream raw go test -json events to stdout (omits summary on success)")
	}

	if err := fs.Parse(flagArgs); err != nil {
		return handleReportParseErr(stdout, stderr, &parseBuf, err, asJSON)
	}
	asJSON = jsonOut || asJSON
	patterns := fs.Args()

	fmts, ok := validateReportInputs(stderr, mode, patterns, formatsRaw, jsonOut, testJSON, asJSON)
	if !ok {
		return exitUsage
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
			return failUsage(stderr, mode, err.Error(), asJSON)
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

	return dispatchReport(ctx, mode, *dir, opts, jsonOut, testJSON, stdout, stderr)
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

func writeReportSummaryJSON(stdout, stderr io.Writer, mode, dir string, res claims.Result) int {
	payload := struct {
		Broken      int    `json:"broken"`
		Command     string `json:"command"`
		Dir         string `json:"dir"`
		Implemented int    `json:"implemented"`
		Modules     int    `json:"modules"`
		OK          bool   `json:"ok"`
		Skipped     int    `json:"skipped"`
		Todo        int    `json:"todo"`
		Total       int    `json:"total"`
	}{
		Broken:      res.Broken,
		Command:     mode,
		Dir:         dir,
		Implemented: res.Implemented,
		Modules:     res.Modules,
		OK:          true,
		Skipped:     res.Skipped,
		Todo:        res.Todo,
		Total:       res.Total,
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

func writeReportFailure(stderr io.Writer, res claims.Result, err error, jsonOut bool) int {
	if jsonOut {
		env := errorEnvelope{
			ErrorCode: "runtime_error",
			Message:   err.Error(),
		}
		switch {
		case len(res.Diffs) > 0:
			env.ErrorCode = "conflict"
			env.Diffs = res.Diffs
			env.Hint = "Run go-claims generate to update committed claims."
		case errors.Is(err, context.DeadlineExceeded):
			env.ErrorCode = "timeout"
		}
		writeJSONError(stderr, env)
		return exitFail
	}
	_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
	if res.UnifiedDiff != "" {
		_, _ = fmt.Fprintln(stderr, res.UnifiedDiff)
	}
	return exitFail
}

func writeReportSuccess(stdout, stderr io.Writer, mode, dir string, res claims.Result, jsonOut, testJSON bool) int {
	if jsonOut {
		return writeReportSummaryJSON(stdout, stderr, mode, dir, res)
	}
	if testJSON {
		return exitOK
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

func dispatchReport(ctx context.Context, mode, dir string, opts claims.Options, jsonOut, testJSON bool, stdout, stderr io.Writer) int {
	switch mode {
	case "generate":
		res, err := claims.Generate(ctx, opts)
		if err != nil {
			return writeReportFailure(stderr, res, err, jsonOut)
		}
		return writeReportSuccess(stdout, stderr, mode, dir, res, jsonOut, testJSON)
	case "check":
		res, err := claims.Check(ctx, opts)
		if err != nil {
			return writeReportFailure(stderr, res, err, jsonOut)
		}
		return writeReportSuccess(stdout, stderr, mode, dir, res, jsonOut, testJSON)
	case "preview":
		res, err := claims.Preview(ctx, opts, stdout)
		if err != nil {
			if isBrokenPipe(err) {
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

func splitCommaList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var coverValueFlags = map[string]bool{
	"-root":          true,
	"--root":         true,
	"-pkg-patterns":  true,
	"--pkg-patterns": true,
	"-exclude":       true,
	"--exclude":      true,
	"-blackbox-env":  true,
	"--blackbox-env": true,
	"-claims-dir":    true,
	"--claims-dir":   true,
	"-min":           true,
	"--min":          true,
	"-min-pkg":       true,
	"--min-pkg":      true,
}

func runCoverCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	asJSON := prescanJSONFlag(args, coverValueFlags)
	fs := flag.NewFlagSet("go-claims cover", flag.ContinueOnError)
	var parseBuf bytes.Buffer
	fs.SetOutput(&parseBuf)

	root := fs.String("root", "", "repository root directory (defaults to cwd)")
	pkgPatterns := fs.String("pkg-patterns", "", "comma-separated go list package patterns (default: ./cmd/...,./internal/... or ./...")
	exclude := fs.String("exclude", "", "comma-separated package suffixes to exclude from coverage floors")
	blackboxEnv := fs.String("blackbox-env", "", "env var passed a temp GOCOVERDIR for black-box binary coverage")
	checkClaims := fs.Bool("check-claims", false, "verify committed claims/ drift in the same test pass")
	claimsDir := fs.String("claims-dir", "claims", "claims directory when -check-claims is set")
	useGotest := fs.Bool("gotestsum", false, "run tests via gotestsum instead of plain go test")
	race := fs.Bool("race", true, "pass -race to go test")
	minTotal := fs.Float64("min", cover.DefaultMinTotal, "minimum total statement coverage percentage")
	minPkg := fs.Float64("min-pkg", cover.DefaultMinPackage, "minimum per-package statement coverage percentage")
	jsonOut := fs.Bool("json", false, "emit deterministic JSON summary on stdout and error envelope on stderr")

	if err := fs.Parse(args); err != nil {
		return handleReportParseErr(stdout, stderr, &parseBuf, err, asJSON)
	}
	asJSON = *jsonOut || asJSON
	if fs.NArg() > 0 {
		return failUsage(stderr, "cover", "unexpected argument(s): "+strings.Join(fs.Args(), " "), asJSON)
	}
	opts := cover.Options{
		Root:        *root,
		PkgPatterns: splitCommaList(*pkgPatterns),
		Exclude:     splitCommaList(*exclude),
		BlackboxEnv: strings.TrimSpace(*blackboxEnv),
		CheckClaims: *checkClaims,
		ClaimsDir:   *claimsDir,
		UseGotest:   *useGotest,
		Race:        *race,
		MinTotal:    *minTotal,
		MinPackage:  *minPkg,
		Stdout:      stdout,
		Stderr:      stderr,
	}
	if err := opts.Validate(); err != nil {
		return failUsage(stderr, "cover", err.Error(), asJSON)
	}
	if asJSON {
		opts.Stdout = io.Discard
		if *useGotest {
			opts.Stderr = io.Discard
		}
	}
	rep, err := cover.Run(ctx, opts)
	if asJSON {
		return emitCoverJSON(stdout, stderr, rep, err)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "go-claims: %v\n", err)
		return exitFail
	}
	return exitOK
}

func emitCoverJSON(stdout, stderr io.Writer, rep cover.Report, err error) int {
	if len(rep.Packages) > 0 {
		if werr := writeJSON(stdout, rep); werr != nil && !isBrokenPipe(werr) {
			writeJSONError(stderr, errorEnvelope{ErrorCode: "runtime_error", Message: werr.Error()})
			return exitFail
		}
		if err != nil {
			return exitFail
		}
		return exitOK
	}
	if err != nil {
		code := "runtime_error"
		if errors.Is(err, context.DeadlineExceeded) {
			code = "timeout"
		}
		writeJSONError(stderr, errorEnvelope{ErrorCode: code, Message: err.Error()})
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
