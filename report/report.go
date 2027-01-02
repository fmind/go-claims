package report

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
	"github.com/fmind/go-claims/internal/runner"
	"github.com/fmind/go-claims/internal/sanitize"
	"github.com/fmind/go-claims/internal/storage"
)

const (
	// DefaultMaxMarkdownBytes is the default non-fatal size warning ceiling (32 KiB) for each generated Markdown report.
	DefaultMaxMarkdownBytes = 32 << 10
	// DefaultMaxJSONBytes is the default non-fatal size warning ceiling (64 KiB) for each generated JSON report.
	DefaultMaxJSONBytes = 64 << 10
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
	// ErrSchemaVersionMismatch reports that an existing json/index.json uses an unsupported schema_version.
	ErrSchemaVersionMismatch = storage.ErrSchemaVersionMismatch
)

// PreviewFormat selects the output format rendered by Preview.
type PreviewFormat string

const (
	// PreviewMarkdown renders GFM Markdown reports (the default when empty).
	PreviewMarkdown PreviewFormat = "markdown"
	// PreviewJSON renders JSON reports.
	PreviewJSON PreviewFormat = "json"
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
	// NoMarkdown omits Markdown reports during Generate and Check.
	NoMarkdown bool
	// SourceLines includes 1-based line numbers in source links and JSON.
	SourceLines bool
	// Draft permits zero claims or all-todo suites during Generate and Check.
	Draft bool
	// Stdin reads an existing go test -json stream instead of running go test.
	Stdin io.Reader
	// TestJSON receives the raw go test -json event stream as it is read.
	TestJSON io.Writer
	// MaxMarkdownBytes overrides the non-fatal size warning ceiling for generated Markdown files
	// (0 uses DefaultMaxMarkdownBytes; negative disables Markdown size warnings).
	MaxMarkdownBytes int
	// MaxJSONBytes overrides the non-fatal size warning ceiling for generated JSON files
	// (0 uses DefaultMaxJSONBytes; negative disables JSON size warnings).
	MaxJSONBytes int
}

// Result summarizes the outcome of Generate, Check, or Preview.
type Result struct {
	Modules     int
	Total       int
	Implemented int
	Todo        int
	Skipped     int
	Broken      int
	Coverage    []string
	Diagnostics string
	Diffs       []string
	UnifiedDiff string
	Warnings    []string
}

func resolveOptions(opts Options) (Options, error) {
	if opts.Root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return opts, fmt.Errorf("get working directory: %w", err)
		}
		opts.Root = wd
	}
	absRoot, err := filepath.Abs(opts.Root)
	if err != nil {
		return opts, fmt.Errorf("resolve root directory: %w", err)
	}
	opts.Root = absRoot
	if opts.Dir == "" {
		opts.Dir = "claims"
	}
	if opts.Stdin != nil && (len(opts.Patterns) > 0 || len(opts.TestArgs) > 0) {
		return opts, fmt.Errorf("%w: Stdin cannot be combined with Patterns or TestArgs", ErrInvalidOptions)
	}
	if len(opts.Patterns) == 0 {
		opts.Patterns = []string{"./..."}
	}
	if err := runner.ValidatePatterns(opts.Patterns); err != nil {
		return opts, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	return opts, nil
}

func parsePreviewFormat(f PreviewFormat) (PreviewFormat, error) {
	switch PreviewFormat(strings.ToLower(strings.TrimSpace(string(f)))) {
	case "", PreviewMarkdown:
		return PreviewMarkdown, nil
	case PreviewJSON:
		return PreviewJSON, nil
	default:
		return "", fmt.Errorf("%w: invalid preview format %q; expected %q or %q", ErrInvalidOptions, f, PreviewMarkdown, PreviewJSON)
	}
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

func formatFailureError(prefix string, stream runner.StreamResult, repoRoot string) error {
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: repoRoot})
	var parts []string
	if len(stream.FailedTests) > 0 {
		shown := stream.FailedTests
		suffix := ""
		if len(shown) > 5 {
			shown = shown[:5]
			suffix = fmt.Sprintf(" (+%d more)", len(stream.FailedTests)-5)
		}
		clean := make([]string, 0, len(shown))
		for _, name := range shown {
			if s := sanitize.SanitizeSingleLine(name, scrubber, sanitize.MaxStringLen, nil); s != "" {
				clean = append(clean, s)
			}
		}
		if len(clean) > 0 {
			parts = append(parts, strings.Join(clean, ", ")+suffix)
		}
	} else if len(stream.PackagesFailed) > 0 {
		shown := stream.PackagesFailed
		suffix := ""
		if len(shown) > 5 {
			shown = shown[:5]
			suffix = fmt.Sprintf(" (+%d more)", len(stream.PackagesFailed)-5)
		}
		clean := make([]string, 0, len(shown))
		for _, pkg := range shown {
			if s := sanitize.SanitizeSingleLine(pkg, scrubber, sanitize.MaxStringLen, nil); s != "" {
				clean = append(clean, s)
			}
		}
		if len(clean) > 0 {
			parts = append(parts, strings.Join(clean, ", ")+suffix)
		}
	}
	if stream.FailureSummary != "" {
		parts = append(parts, stream.FailureSummary)
	}
	if len(parts) == 0 {
		return errors.New(prefix)
	}
	return fmt.Errorf("%s (%s)", prefix, strings.Join(parts, ": "))
}

func computeAnchorsByModule(mods []model.ModuleReport) map[string]map[string]string {
	out := make(map[string]map[string]string, len(mods))
	for _, m := range mods {
		out[m.Slug] = render.ComputeModuleClaimAnchors(m)
	}
	return out
}

func buildOutputFiles(repoRoot, claimsRelDir string, mods []model.ModuleReport, idx model.IndexReport, diagrams *model.DiagramsReport, includeMD bool) (map[string]string, error) {
	files := make(map[string]string, len(mods)*2+4)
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
	if diagrams != nil && len(diagrams.Groups) > 0 {
		diagJSON, err := render.RenderJSON(*diagrams)
		if err != nil {
			return nil, err
		}
		files[storage.DiagramsJSONRel] = diagJSON
	}
	if includeMD {
		hasContext, contextSummary := storage.ReadContextSummary(repoRoot, claimsRelDir)
		absClaimsDir := filepath.Join(repoRoot, filepath.FromSlash(claimsRelDir))
		anchorsByMod := computeAnchorsByModule(mods)
		claimDiagrams := render.ComputeClaimDiagrams(diagrams)
		claimRefs := render.ComputeClaimRefs(mods, anchorsByMod)
		reqFact := model.BuildRequirementsView(mods)
		files[storage.IndexMDRel] = render.RenderIndexMarkdownWithDiagrams(idx, diagrams, reqFact, anchorsByMod, hasContext, contextSummary)
		if diagrams != nil && len(diagrams.Groups) > 0 {
			for _, g := range diagrams.Groups {
				files[storage.DiagramsSubdir+"/"+g.Slug+".md"] = render.RenderDiagramGroupMarkdown(g, repoRoot, absClaimsDir, anchorsByMod, hasContext)
			}
		}
		if reqFact != nil {
			files[model.RequirementsMarkdownRel] = render.RenderRequirementsMarkdown(*reqFact, anchorsByMod, hasContext)
		}
		for _, m := range mods {
			files[m.Slug+".md"] = render.RenderModuleMarkdownWithLinks(m, repoRoot, absClaimsDir, anchorsByMod[m.Slug], claimDiagrams[m.Slug], claimRefs)
		}
	}
	return files, nil
}

func validateClaimFilenames(mods []model.ModuleReport) error {
	for _, m := range mods {
		for _, cl := range m.Claims {
			if cl.Source == nil || !sanitize.IsClaimTestFilename(cl.Source.Path) {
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

func findAncestorGoMod(absRoot string) string {
	if pathExists(filepath.Join(absRoot, "go.mod")) || pathExists(filepath.Join(absRoot, ".git")) {
		return ""
	}
	cur := filepath.Dir(absRoot)
	for cur != absRoot {
		if pathExists(filepath.Join(cur, "go.mod")) {
			return cur
		}
		if pathExists(filepath.Join(cur, ".git")) {
			return ""
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
	return ""
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

type preparedReports struct {
	root     string
	relDir   string
	mods     []model.ModuleReport
	idx      model.IndexReport
	diagrams *model.DiagramsReport
	res      Result
}

func prepareModelReports(ctx context.Context, opts Options, buildFailMsg, testFailMsg, partialFmt, emptyMsg string) (preparedReports, error) {
	opts, err := resolveOptions(opts)
	if err != nil {
		return preparedReports{}, err
	}
	runCfg, err := runner.ParseFullRunArgs(opts.TestArgs)
	if err != nil {
		return preparedReports{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	relDir, err := storage.ConfineSubdir(opts.Root, opts.Dir)
	if err != nil {
		return preparedReports{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	if ancestor := findAncestorGoMod(opts.Root); ancestor != "" {
		return preparedReports{}, fmt.Errorf("%w: root directory %q is inside Go module %q; run from the module root or set Root", ErrInvalidOptions, opts.Root, ancestor)
	}
	if opts.Stdin == nil {
		runCfg, err = runner.ApplyGOFLAGS(ctx, opts.Root, runCfg)
		if err != nil {
			return preparedReports{}, err
		}
	}

	stream, err := collectStream(ctx, opts)
	if err != nil {
		return preparedReports{res: Result{Coverage: stream.Coverage, Diagnostics: stream.Diagnostics}}, err
	}
	if stream.HasBuildFailure {
		return preparedReports{res: Result{Coverage: stream.Coverage, Diagnostics: stream.Diagnostics}}, formatFailureError(buildFailMsg, stream, opts.Root)
	}
	if stream.HasFailure {
		return preparedReports{res: Result{Coverage: stream.Coverage, Diagnostics: stream.Diagnostics}}, formatFailureError(testFailMsg, stream, opts.Root)
	}
	if err := runner.CheckPartialRunWithConfig(ctx, opts.Root, opts.Patterns, runCfg, stream, opts.Stdin == nil); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return preparedReports{}, err
		}
		return preparedReports{}, fmt.Errorf(partialFmt, err)
	}

	includeMD := !opts.NoMarkdown
	mods, idx, diagrams, err := model.BuildReportsWithDiagrams(stream.Events, model.BuildOptions{
		IncludeSourceLines: opts.SourceLines,
		Markdown:           includeMD,
		RepoRoot:           opts.Root,
	})
	if err != nil {
		return preparedReports{}, err
	}
	if err := validateClaimFilenames(mods); err != nil {
		return preparedReports{}, err
	}
	res := resultFromCounts(len(mods), idx.Counts)
	res.Coverage = stream.Coverage
	prep := preparedReports{
		root:     opts.Root,
		relDir:   relDir,
		mods:     mods,
		idx:      idx,
		diagrams: diagrams,
		res:      res,
	}
	if !opts.Draft && idx.Counts.Total == 0 {
		return prep, fmt.Errorf("%w: %s", ErrDraftRequired, emptyMsg)
	}
	if !opts.Draft && idx.Counts.Implemented == 0 && idx.Counts.Broken == 0 {
		return prep, fmt.Errorf("%w: zero implemented claims executed", ErrDraftRequired)
	}
	return prep, nil
}

func formatByteBudget(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n%1024 == 0 {
		return fmt.Sprintf("%d KiB", n/1024)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024)
}

func scalingAdviceForFile(name string) string {
	switch {
	case name == model.RequirementsMarkdownRel || name == storage.IndexMDRel || name == storage.IndexJSONRel || name == storage.DiagramsJSONRel:
		return "split independent domains into separate Go submodules with go-claims generate -root <submodule> or trim diagram scope"
	case strings.HasPrefix(name, storage.DiagramsSubdir+"/"):
		return "split views into smaller domain Group slugs (for example orders-checkout and orders-billing)"
	default:
		return "split claims across focused claim_<domain>_test.go modules or trim repetitive steps and records"
	}
}

func collectReportWarnings(files map[string]string, mods []model.ModuleReport, opts Options) []string {
	mdLimit := opts.MaxMarkdownBytes
	if mdLimit == 0 {
		mdLimit = DefaultMaxMarkdownBytes
	}
	jsonLimit := opts.MaxJSONBytes
	if jsonLimit == 0 {
		jsonLimit = DefaultMaxJSONBytes
	}

	var warnings []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		size := len(files[name])
		switch {
		case strings.HasSuffix(name, ".md"):
			if mdLimit > 0 && size > mdLimit {
				warnings = append(warnings, fmt.Sprintf("%s is %s (limit %s): %s", name, formatByteBudget(size), formatByteBudget(mdLimit), scalingAdviceForFile(name)))
			}
		case strings.HasSuffix(name, ".json"):
			if jsonLimit > 0 && size > jsonLimit {
				warnings = append(warnings, fmt.Sprintf("%s is %s (limit %s): %s", name, formatByteBudget(size), formatByteBudget(jsonLimit), scalingAdviceForFile(name)))
			}
		}
	}
	if !opts.NoMarkdown {
		reqFact := model.BuildRequirementsView(mods)
		claimRefs := render.ComputeClaimRefs(mods, nil)
		warnings = append(warnings, render.OmittedDiagramWarnings(mods, reqFact, claimRefs)...)
	}
	slices.Sort(warnings)
	return warnings
}

func prepareReports(ctx context.Context, opts Options, buildFailMsg, testFailMsg, partialFmt, emptyMsg string) (root, relDir string, files map[string]string, res Result, err error) {
	prep, err := prepareModelReports(ctx, opts, buildFailMsg, testFailMsg, partialFmt, emptyMsg)
	if err != nil {
		return "", "", nil, prep.res, err
	}
	files, err = buildOutputFiles(prep.root, prep.relDir, prep.mods, prep.idx, prep.diagrams, !opts.NoMarkdown)
	if err != nil {
		return "", "", nil, prep.res, err
	}
	prep.res.Warnings = collectReportWarnings(files, prep.mods, opts)
	return prep.root, prep.relDir, files, prep.res, nil
}

// Generate runs go test (or reads Stdin), enforces full-suite safety, and writes reports atomically.
func Generate(ctx context.Context, opts Options) (Result, error) {
	root, relDir, files, res, err := prepareReports(
		ctx,
		opts,
		"build failed during go test; refusing to overwrite committed claims",
		"test suite failed; refusing to overwrite committed claims",
		"refusing to write reports on partial run (%w)",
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
		"cannot verify reports on partial run (%w)",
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

func buildPreviewFiles(opts Options, relDir string, mods []model.ModuleReport, idx model.IndexReport, diagrams *model.DiagramsReport, fmtKind PreviewFormat) (map[string]string, error) {
	previewFiles := make(map[string]string, len(mods)+4)
	if fmtKind == PreviewJSON {
		if len(mods) > 1 {
			idxJSON, err := render.RenderJSON(idx)
			if err != nil {
				return nil, err
			}
			previewFiles[storage.IndexJSONRel] = idxJSON
		}
		for _, m := range mods {
			modJSON, err := render.RenderJSON(m)
			if err != nil {
				return nil, err
			}
			previewFiles[storage.JSONSubdir+"/"+m.Slug+".json"] = modJSON
		}
		if diagrams != nil && len(diagrams.Groups) > 0 {
			diagJSON, err := render.RenderJSON(*diagrams)
			if err != nil {
				return nil, err
			}
			previewFiles[storage.DiagramsJSONRel] = diagJSON
		}
		return previewFiles, nil
	}
	hasContext, contextSummary := storage.ReadContextSummary(opts.Root, relDir)
	absClaimsDir := filepath.Join(opts.Root, filepath.FromSlash(relDir))
	anchorsByMod := computeAnchorsByModule(mods)
	claimDiagrams := render.ComputeClaimDiagrams(diagrams)
	claimRefs := render.ComputeClaimRefs(mods, anchorsByMod)
	reqFact := model.BuildRequirementsView(mods)
	if len(mods) > 1 {
		previewFiles[storage.IndexMDRel] = render.RenderIndexMarkdownWithDiagrams(idx, diagrams, reqFact, anchorsByMod, hasContext, contextSummary)
	}
	if diagrams != nil && len(diagrams.Groups) > 0 {
		for _, g := range diagrams.Groups {
			previewFiles[storage.DiagramsSubdir+"/"+g.Slug+".md"] = render.RenderDiagramGroupMarkdown(g, opts.Root, absClaimsDir, anchorsByMod, hasContext)
		}
	}
	if reqFact != nil {
		previewFiles[model.RequirementsMarkdownRel] = render.RenderRequirementsMarkdown(*reqFact, anchorsByMod, hasContext)
	}
	for _, m := range mods {
		previewFiles[m.Slug+".md"] = render.RenderModuleMarkdownWithLinks(m, opts.Root, absClaimsDir, anchorsByMod[m.Slug], claimDiagrams[m.Slug], claimRefs)
	}
	return previewFiles, nil
}

// Preview renders Markdown or JSON reports to w without touching disk. Filtered runs are allowed.
// An empty format defaults to PreviewMarkdown.
func Preview(ctx context.Context, opts Options, format PreviewFormat, w io.Writer) (Result, error) {
	if w == nil {
		return Result{}, fmt.Errorf("%w: preview writer is required", ErrInvalidOptions)
	}
	fmtKind, err := parsePreviewFormat(format)
	if err != nil {
		return Result{}, err
	}
	opts, err = resolveOptions(opts)
	if err != nil {
		return Result{}, err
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
		return Result{Coverage: stream.Coverage, Diagnostics: stream.Diagnostics}, err
	}
	if stream.HasBuildFailure {
		return Result{Coverage: stream.Coverage, Diagnostics: stream.Diagnostics}, formatFailureError("build failed during go test; skipped preview", stream, opts.Root)
	}
	mods, idx, diagrams, err := model.BuildReportsWithDiagrams(stream.Events, model.BuildOptions{
		AllowPartialRequires: true,
		IncludeSourceLines:   opts.SourceLines,
		Markdown:             fmtKind == PreviewMarkdown || !opts.NoMarkdown,
		RepoRoot:             opts.Root,
	})
	if err != nil {
		return Result{}, err
	}
	if err := validateClaimFilenames(mods); err != nil {
		return Result{}, err
	}
	res := resultFromCounts(len(mods), idx.Counts)
	res.Coverage = stream.Coverage
	if len(mods) == 0 {
		if stream.HasFailure {
			res.Diagnostics = stream.Diagnostics
			return res, formatFailureError("test suite failed before emitting any claims; skipped preview", stream, opts.Root)
		}
		return res, nil
	}
	previewFiles, err := buildPreviewFiles(opts, relDir, mods, idx, diagrams, fmtKind)
	if err != nil {
		return res, err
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
