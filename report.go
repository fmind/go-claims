package claims

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
	"github.com/fmind/go-claims/internal/runner"
	"github.com/fmind/go-claims/internal/storage"
)

var (
	// ErrInvalidOptions reports invalid options, patterns, formats, full-run flags, or output directory confinement.
	ErrInvalidOptions = errors.New("invalid options")
	// ErrNarrowingFlag reports a go test flag that narrows, filters, or skips full claim execution.
	ErrNarrowingFlag = runner.ErrNarrowingFlag
	// ErrDraftRequired reports that a suite had zero claims or zero implemented claims without Draft mode.
	ErrDraftRequired = errors.New("draft mode required")
	// ErrDrift reports that committed claim reports differ from test execution.
	ErrDrift = errors.New("claims reports are out of date")
)

// Format identifies a supported living-specification output format.
type Format string

const (
	// FormatJSON emits claims/json/index.json and claims/json/<slug>.json.
	FormatJSON Format = "json"
	// FormatMarkdown emits claims/README.md and claims/<slug>.md.
	FormatMarkdown Format = "markdown"
)

// Options configures Generate, Check, and Preview operations.
type Options struct {
	// Root is the repository root directory (defaults to current working directory).
	Root string
	// Dir is the output directory relative to Root (defaults to "claims").
	Dir string
	// Patterns are go test package patterns (defaults to ["./..."]).
	Patterns []string
	// TestArgs are extra flags forwarded to go test.
	TestArgs []string
	// Formats selects output formats (defaults to FormatJSON and FormatMarkdown).
	Formats []Format
	// SourceLines includes 1-based line numbers in source links and JSON.
	SourceLines bool
	// Draft permits zero claims or all-todo suites during Generate and Check.
	Draft bool
	// Stdin reads an existing go test -json stream instead of running go test.
	Stdin io.Reader
	// TestJSON receives the raw go test -json event stream as it is read.
	TestJSON io.Writer
}

// Result summarizes the outcome of Generate, Check, or Preview.
type Result struct {
	Modules     int
	Total       int
	Implemented int
	Todo        int
	Skipped     int
	Broken      int
	Diffs       []string
	UnifiedDiff string
}

func resolveOptions(opts Options) (Options, []model.OutputFormat, error) {
	if opts.Root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return opts, nil, fmt.Errorf("get working directory: %w", err)
		}
		opts.Root = wd
	}
	absRoot, err := filepath.Abs(opts.Root)
	if err != nil {
		return opts, nil, fmt.Errorf("resolve root directory: %w", err)
	}
	opts.Root = absRoot
	if opts.Dir == "" {
		opts.Dir = "claims"
	}
	if opts.Stdin != nil && (len(opts.Patterns) > 0 || len(opts.TestArgs) > 0) {
		return opts, nil, fmt.Errorf("%w: Stdin cannot be combined with Patterns or TestArgs", ErrInvalidOptions)
	}
	if len(opts.Patterns) == 0 {
		opts.Patterns = []string{"./..."}
	}
	if err := runner.ValidatePatterns(opts.Patterns); err != nil {
		return opts, nil, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	fmts, err := model.ParseFormats(opts.Formats)
	if err != nil {
		return opts, nil, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	return opts, fmts, nil
}

func collectStream(ctx context.Context, opts Options) (runner.StreamResult, error) {
	if err := ctx.Err(); err != nil {
		return runner.StreamResult{}, err
	}
	if opts.Stdin != nil {
		r := opts.Stdin
		if opts.TestJSON != nil {
			r = io.TeeReader(r, opts.TestJSON)
		}
		return runner.ParseStream(ctx, r, opts.Root)
	}
	return runner.RunGoTest(ctx, opts.Root, opts.Patterns, opts.TestArgs, opts.TestJSON)
}

func formatFailureError(prefix string, stream runner.StreamResult) error {
	var parts []string
	if len(stream.FailedTests) > 0 {
		shown := stream.FailedTests
		suffix := ""
		if len(shown) > 5 {
			shown = shown[:5]
			suffix = fmt.Sprintf(" (+%d more)", len(stream.FailedTests)-5)
		}
		parts = append(parts, strings.Join(shown, ", ")+suffix)
	} else if len(stream.PackagesFailed) > 0 {
		parts = append(parts, strings.Join(stream.PackagesFailed, ", "))
	}
	if stream.FailureSummary != "" {
		parts = append(parts, stream.FailureSummary)
	}
	if len(parts) == 0 {
		return errors.New(prefix)
	}
	return fmt.Errorf("%s (%s)", prefix, strings.Join(parts, ": "))
}

func buildOutputFiles(repoRoot, claimsRelDir string, mods []model.ModuleReport, idx model.IndexReport, fmts []model.OutputFormat) (map[string]string, error) {
	files := make(map[string]string)
	hasContext := storage.HasContextFile(repoRoot, claimsRelDir)
	absClaimsDir := filepath.Join(repoRoot, filepath.FromSlash(claimsRelDir))

	if slices.Contains(fmts, model.FormatMarkdown) {
		files[storage.IndexMDRel] = render.RenderIndexMarkdown(idx, hasContext)
		for _, m := range mods {
			files[m.Slug+".md"] = render.RenderModuleMarkdown(m, repoRoot, absClaimsDir)
		}
	}
	if slices.Contains(fmts, model.FormatJSON) {
		idxJSON, err := render.RenderJSON(idx)
		if err != nil {
			return nil, err
		}
		files[storage.IndexJSONRel] = idxJSON
		for _, m := range mods {
			modJSON, err := render.RenderJSON(m)
			if err != nil {
				return nil, err
			}
			files[storage.JSONSubdir+"/"+m.Slug+".json"] = modJSON
		}
	}
	return files, nil
}

func validateClaimFilenames(mods []model.ModuleReport) error {
	for _, m := range mods {
		for _, cl := range m.Claims {
			if cl.Source == nil || !isClaimTestFilename(cl.Source.Path) {
				src := "<unknown>"
				if cl.Source != nil && cl.Source.Path != "" {
					src = cl.Source.Path
				}
				return fmt.Errorf("claim %q in %q violates filename convention; move claim tests into claim_<domain>_test.go", cl.ID, src)
			}
		}
	}
	return nil
}

func isClaimTestFilename(sourcePath string) bool {
	base := path.Base(sourcePath)
	rest, ok := strings.CutPrefix(base, "claim_")
	if !ok {
		return false
	}
	domain, ok := strings.CutSuffix(rest, "_test.go")
	if !ok {
		return false
	}
	return strings.Trim(domain, "_") != ""
}

func resultFromCounts(numMods int, c model.StatusCounts) Result {
	return Result{
		Modules:     numMods,
		Total:       c.Total,
		Implemented: c.Implemented,
		Todo:        c.Todo,
		Skipped:     c.Skipped,
		Broken:      c.Broken,
	}
}

func prepareReports(ctx context.Context, opts Options, buildFailMsg, testFailMsg, partialFmt, emptyMsg string) (root, relDir string, files map[string]string, res Result, err error) {
	opts, fmts, err := resolveOptions(opts)
	if err != nil {
		return "", "", nil, Result{}, err
	}
	runCfg, err := runner.ParseFullRunArgs(opts.TestArgs)
	if err != nil {
		return "", "", nil, Result{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	relDir, err = storage.ConfineSubdir(opts.Root, opts.Dir)
	if err != nil {
		return "", "", nil, Result{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	if ancestor := findAncestorGoMod(opts.Root); ancestor != "" {
		return "", "", nil, Result{}, fmt.Errorf("%w: root directory %q is inside Go module %q; run from the module root or set Root", ErrInvalidOptions, opts.Root, ancestor)
	}
	if opts.Stdin == nil {
		runCfg, err = runner.ApplyGOFLAGS(ctx, opts.Root, runCfg)
		if err != nil {
			return "", "", nil, Result{}, err
		}
	}

	stream, err := collectStream(ctx, opts)
	if err != nil {
		return "", "", nil, Result{}, err
	}
	if stream.HasBuildFailure {
		return "", "", nil, Result{}, formatFailureError(buildFailMsg, stream)
	}
	if stream.HasFailure {
		return "", "", nil, Result{}, formatFailureError(testFailMsg, stream)
	}
	if err := runner.CheckPartialRunWithConfig(ctx, opts.Root, opts.Patterns, runCfg, stream, opts.Stdin == nil); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", "", nil, Result{}, err
		}
		return "", "", nil, Result{}, fmt.Errorf(partialFmt, err)
	}

	mods, idx, err := model.BuildReports(stream.Events, fmts, model.BuildOptions{
		IncludeSourceLines: opts.SourceLines,
		RepoRoot:           opts.Root,
		AnchorFunc:         render.ComputeModuleClaimAnchors,
	})
	if err != nil {
		return "", "", nil, Result{}, err
	}
	if err := validateClaimFilenames(mods); err != nil {
		return "", "", nil, Result{}, err
	}
	res = resultFromCounts(len(mods), idx.Counts)
	if !opts.Draft && idx.Counts.Total == 0 {
		return "", "", nil, res, fmt.Errorf("%w: %s", ErrDraftRequired, emptyMsg)
	}
	if !opts.Draft && idx.Counts.Implemented == 0 && idx.Counts.Broken == 0 {
		return "", "", nil, res, fmt.Errorf("%w: zero implemented claims executed", ErrDraftRequired)
	}
	files, err = buildOutputFiles(opts.Root, relDir, mods, idx, fmts)
	if err != nil {
		return "", "", nil, res, err
	}
	return opts.Root, relDir, files, res, nil
}

// Generate runs go test (or reads Stdin), enforces full-suite safety, and writes reports atomically.
func Generate(ctx context.Context, opts Options) (Result, error) {
	root, relDir, files, res, err := prepareReports(
		ctx,
		opts,
		"build failed during go test; refusing to overwrite committed claims",
		"test suite failed; refusing to overwrite committed claims",
		"refusing to write reports on partial run (%s)",
		"zero claims executed; refusing to overwrite committed claims",
	)
	if err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if err := storage.WriteClaimsDir(root, relDir, files); err != nil {
		return res, err
	}
	return res, nil
}

// Check verifies committed reports match test execution without modifying disk.
func Check(ctx context.Context, opts Options) (Result, error) {
	root, relDir, files, res, err := prepareReports(
		ctx,
		opts,
		"build failed during go test; claims verification failed",
		"test suite failed; claims verification failed",
		"cannot verify reports on partial run (%s)",
		"zero claims executed",
	)
	if err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	diffs, unified, err := storage.CheckClaimsDir(root, relDir, files)
	if err != nil {
		return res, err
	}
	res.Diffs = diffs
	res.UnifiedDiff = unified
	if len(diffs) > 0 {
		return res, fmt.Errorf("%w (%s)", ErrDrift, strings.Join(diffs, ", "))
	}
	return res, nil
}

// Preview renders Markdown reports to w without touching disk. Filtered runs are allowed.
func Preview(ctx context.Context, opts Options, w io.Writer) (Result, error) {
	if w == nil {
		return Result{}, fmt.Errorf("%w: preview writer is required", ErrInvalidOptions)
	}
	explicitFormats := len(opts.Formats) > 0
	opts, fmts, err := resolveOptions(opts)
	if err != nil {
		return Result{}, err
	}
	if !explicitFormats {
		fmts = []model.OutputFormat{model.FormatMarkdown}
	} else if !slices.Equal(fmts, []model.OutputFormat{model.FormatMarkdown}) {
		return Result{}, fmt.Errorf("%w: preview only supports %q format", ErrInvalidOptions, FormatMarkdown)
	}
	relDir, err := storage.ConfineSubdir(opts.Root, opts.Dir)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	if ancestor := findAncestorGoMod(opts.Root); ancestor != "" {
		return Result{}, fmt.Errorf("%w: root directory %q is inside Go module %q; run from the module root or set Root", ErrInvalidOptions, opts.Root, ancestor)
	}
	stream, err := collectStream(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	if stream.HasBuildFailure {
		return Result{}, formatFailureError("build failed during go test; skipped preview", stream)
	}
	mods, idx, err := model.BuildReports(stream.Events, fmts, model.BuildOptions{
		IncludeSourceLines: opts.SourceLines,
		RepoRoot:           opts.Root,
		AnchorFunc:         render.ComputeModuleClaimAnchors,
	})
	if err != nil {
		return Result{}, err
	}
	if err := validateClaimFilenames(mods); err != nil {
		return Result{}, err
	}
	res := resultFromCounts(len(mods), idx.Counts)
	if len(mods) == 0 {
		if stream.HasFailure {
			return res, formatFailureError("test suite failed before emitting any claims; skipped preview", stream)
		}
		return res, nil
	}

	hasContext := storage.HasContextFile(opts.Root, relDir)
	absClaimsDir := filepath.Join(opts.Root, filepath.FromSlash(relDir))
	previewFiles := make(map[string]string, len(mods)+1)
	if len(mods) > 1 {
		previewFiles[storage.IndexMDRel] = render.RenderIndexMarkdown(idx, hasContext)
	}
	for _, m := range mods {
		previewFiles[m.Slug+".md"] = render.RenderModuleMarkdown(m, opts.Root, absClaimsDir)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	for _, name := range render.SortedPreviewFiles(previewFiles) {
		if _, err := fmt.Fprintf(w, "--- preview: %s ---\n%s", name, previewFiles[name]); err != nil {
			return res, fmt.Errorf("write preview: %w", err)
		}
	}
	return res, nil
}
