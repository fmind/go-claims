// Package cover runs Go tests with unit and optional black-box GOCOVERDIR
// coverage, optional single-pass claims drift checks, and coverage floor gates.
package cover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fmind/go-claims"
)

const (
	// DefaultMinTotal is the default minimum total statement coverage percentage.
	DefaultMinTotal = 80.0
	// DefaultMinPackage is the default minimum per-package statement coverage percentage.
	DefaultMinPackage = 70.0
)

var (
	covPctLineRe = regexp.MustCompile(`^(\S+)\s+coverage:\s+([0-9]+(?:\.[0-9]+)?)% of statements$`)
	covTotalRe   = regexp.MustCompile(`^total\s+\(statements\)\s+([0-9]+(?:\.[0-9]+)?)%$`)
)

// Options configures a coverage gate execution.
type Options struct {
	Root        string
	PkgPatterns []string
	Exclude     []string
	BlackboxEnv string
	CheckClaims bool
	ClaimsDir   string
	UseGotest   bool
	Race        bool
	MinTotal    float64
	MinPackage  float64
	Stdout      io.Writer
	Stderr      io.Writer
}

// PackageCoverage stores merged statement coverage for one package.
type PackageCoverage struct {
	Package string  `json:"package"`
	Percent float64 `json:"percent"`
}

// Report is the deterministic summary produced by Run.
type Report struct {
	Total      float64           `json:"total"`
	MinTotal   float64           `json:"min_total"`
	MinPackage float64           `json:"min_package"`
	Lowest     PackageCoverage   `json:"lowest"`
	Packages   []PackageCoverage `json:"packages"`
	Missing    []string          `json:"missing,omitempty"`
	Passed     bool              `json:"passed"`
}

// Validate checks numeric bounds and flag hygiene on Options.
func (o Options) Validate() error {
	if o.MinTotal < 0 || o.MinTotal > 100 {
		return fmt.Errorf("-min must be between 0 and 100, got %.1f", o.MinTotal)
	}
	if o.MinPackage < 0 || o.MinPackage > 100 {
		return fmt.Errorf("-min-pkg must be between 0 and 100, got %.1f", o.MinPackage)
	}
	if o.BlackboxEnv != "" && !validEnvName(o.BlackboxEnv) {
		return fmt.Errorf("-blackbox-env must be a valid environment variable name, got %q", o.BlackboxEnv)
	}
	return nil
}

func validEnvName(name string) bool {
	for i := range len(name) {
		c := name[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return len(name) > 0
}

// CollectCovDirs walks root and returns sorted unique directories containing files.
func CollectCovDirs(root string) ([]string, error) {
	seen := make(map[string]bool)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		seen[filepath.Dir(p)] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return dirs, nil
}

// ParseCovdataPercent parses `go tool covdata percent` output.
func ParseCovdataPercent(raw string) ([]PackageCoverage, error) {
	var out []PackageCoverage
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		m := covPctLineRe.FindStringSubmatch(trimmed)
		if m == nil {
			return nil, fmt.Errorf("unexpected covdata percent line: %q", trimmed)
		}
		pct, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return nil, fmt.Errorf("invalid coverage percentage %q: %w", m[2], err)
		}
		out = append(out, PackageCoverage{Package: m[1], Percent: pct})
	}
	if len(out) == 0 {
		return nil, errors.New("covdata percent returned no package coverage data")
	}
	slices.SortFunc(out, func(a, b PackageCoverage) int {
		return strings.Compare(a.Package, b.Package)
	})
	return out, nil
}

// ParseCovdataTotal parses the total statement coverage line from `go tool covdata func`.
func ParseCovdataTotal(raw string) (float64, error) {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for _, line := range slices.Backward(lines) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		m := covTotalRe.FindStringSubmatch(trimmed)
		if m == nil {
			return 0, fmt.Errorf("unexpected covdata func total line: %q", trimmed)
		}
		return strconv.ParseFloat(m[1], 64)
	}
	return 0, errors.New("covdata func returned no total coverage line")
}

// Evaluate builds a Report and checks missing packages, total floor, and per-package floors.
func Evaluate(prodPkgs []string, pkgs []PackageCoverage, total, minTotal, minPkg float64, modPrefix string) Report {
	seen := make(map[string]bool, len(pkgs))
	for _, pc := range pkgs {
		seen[pc.Package] = true
	}
	var missing []string
	for _, pkg := range prodPkgs {
		if !seen[pkg] {
			missing = append(missing, shortPkg(pkg, modPrefix))
		}
	}
	slices.Sort(missing)
	lowest := PackageCoverage{}
	if len(pkgs) > 0 {
		lowest = pkgs[0]
		for _, pc := range pkgs {
			if pc.Percent < lowest.Percent {
				lowest = pc
			}
		}
	}
	passed := len(missing) == 0 && len(pkgs) > 0 && total >= minTotal
	for _, pc := range pkgs {
		if pc.Percent < minPkg {
			passed = false
		}
	}
	normalized := make([]PackageCoverage, len(pkgs))
	for i, pc := range pkgs {
		normalized[i] = PackageCoverage{
			Package: shortPkg(pc.Package, modPrefix),
			Percent: pc.Percent,
		}
	}
	lowest.Package = shortPkg(lowest.Package, modPrefix)
	return Report{
		Total:      total,
		MinTotal:   minTotal,
		MinPackage: minPkg,
		Lowest:     lowest,
		Packages:   normalized,
		Missing:    missing,
		Passed:     passed,
	}
}

func shortPkg(pkg, prefix string) string {
	if prefix == "" {
		return pkg
	}
	if pkg == prefix {
		return "."
	}
	return strings.TrimPrefix(pkg, prefix+"/")
}

func runGoOutput(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // invokes the local Go toolchain with fixed subcommands
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

func defaultPkgPatterns(root string) []string {
	var patterns []string
	for _, dir := range []string{"cmd", "internal"} {
		if info, err := os.Stat(filepath.Join(root, dir)); err == nil && info.IsDir() {
			patterns = append(patterns, "./"+dir+"/...")
		}
	}
	if len(patterns) == 0 {
		return []string{"./..."}
	}
	return patterns
}

func listProductionPackages(ctx context.Context, root string, patterns, exclude []string) ([]string, error) {
	if len(patterns) == 0 {
		patterns = defaultPkgPatterns(root)
	}
	args := append([]string{"list"}, patterns...)
	raw, err := runGoOutput(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	var pkgs []string
	for line := range strings.SplitSeq(raw, "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		skip := false
		for _, suffix := range exclude {
			if suffix != "" && strings.HasSuffix(pkg, suffix) {
				skip = true
				break
			}
		}
		if !skip {
			pkgs = append(pkgs, pkg)
		}
	}
	if len(pkgs) == 0 {
		return nil, errors.New("no production packages discovered")
	}
	slices.Sort(pkgs)
	return pkgs, nil
}

func modulePath(ctx context.Context, root string) string {
	raw, err := runGoOutput(ctx, root, "list", "-m")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(raw)
}

func buildTestCmd(ctx context.Context, opts Options, pkgCSV, unitDir, eventsPath string) *exec.Cmd {
	testFlags := make([]string, 0, 10)
	if opts.Race {
		testFlags = append(testFlags, "-race")
	}
	testFlags = append(testFlags, "-count=1", "-shuffle=on", "-cover", "-covermode=atomic", "-coverpkg="+pkgCSV, "./...", "-args", "-test.gocoverdir="+unitDir)

	if opts.UseGotest {
		args := []string{"--format", "pkgname", "--format-hide-empty-pkg"}
		if eventsPath != "" {
			args = append(args, "--jsonfile", eventsPath)
		}
		args = append(args, "--")
		args = append(args, testFlags...)
		return exec.CommandContext(ctx, "gotestsum", args...)
	}
	goArgs := []string{"test"}
	if eventsPath != "" {
		goArgs = append(goArgs, "-json")
	}
	goArgs = append(goArgs, testFlags...)
	return exec.CommandContext(ctx, "go", goArgs...)
}

func runClaimsCheck(ctx context.Context, root, claimsDir, eventsPath string) error {
	evFile, err := os.Open(eventsPath) //nolint:gosec // reads temp event stream written in this function
	if err != nil {
		return err
	}
	defer func() { _ = evFile.Close() }()
	_, err = claims.Check(ctx, claims.Options{
		Root:  root,
		Dir:   claimsDir,
		Stdin: evFile,
	})
	return err
}

func writeReportText(out, errOut io.Writer, rep Report) error {
	if _, err := fmt.Fprintf(out, "Coverage: %.1f%% total (floor: %.1f%%, min package: %.1f%%, lowest: %s %.1f%%)\n",
		rep.Total, rep.MinTotal, rep.MinPackage, rep.Lowest.Package, rep.Lowest.Percent); err != nil {
		return err
	}
	for _, m := range rep.Missing {
		_, _ = fmt.Fprintf(errOut, "coverage missing for package: %s\n", m)
	}
	for _, pc := range rep.Packages {
		if pc.Percent < rep.MinPackage {
			_, _ = fmt.Fprintf(errOut, "coverage below floor: %s is %.1f%% (< %.1f%%)\n", pc.Package, pc.Percent, rep.MinPackage)
		}
	}
	if rep.Total < rep.MinTotal {
		_, _ = fmt.Fprintf(errOut, "coverage below floor: total is %.1f%% (< %.1f%%)\n", rep.Total, rep.MinTotal)
	}
	return nil
}

func executeTestRun(ctx context.Context, opts Options, root, pkgCSV, unitDir, blackboxDir, eventsPath string, stdout, stderr io.Writer) error {
	cmd := buildTestCmd(ctx, opts, pkgCSV, unitDir, eventsPath)
	cmd.Dir = root
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(), "TZ=UTC")
	if opts.BlackboxEnv != "" {
		cmd.Env = append(cmd.Env, opts.BlackboxEnv+"="+blackboxDir)
	}
	var evBuf *os.File
	if opts.CheckClaims && !opts.UseGotest {
		var err error
		evBuf, err = os.Create(eventsPath) //nolint:gosec // temp file inside private MkdirTemp
		if err != nil {
			return err
		}
		cmd.Stdout = evBuf
	} else {
		cmd.Stdout = stdout
	}
	runErr := cmd.Run()
	if evBuf != nil {
		_ = evBuf.Close()
	}
	if runErr != nil {
		return fmt.Errorf("coverage test run failed: %w", runErr)
	}
	return nil
}

func collectAllCovDirs(unitDir, blackboxDir, blackboxEnv string) ([]string, error) {
	unitDirs, err := CollectCovDirs(unitDir)
	if err != nil {
		return nil, err
	}
	if len(unitDirs) == 0 {
		return nil, errors.New("unit coverage directory is empty; expected test covdata files")
	}
	if blackboxEnv == "" {
		return unitDirs, nil
	}
	bbDirs, err := CollectCovDirs(blackboxDir)
	if err != nil {
		return nil, err
	}
	if len(bbDirs) == 0 {
		return nil, fmt.Errorf("black-box GOCOVERDIR (%s) is empty; expected instrumented binary covdata files", blackboxEnv)
	}
	return append(slices.Clone(unitDirs), bbDirs...), nil
}

func prepareCovDirs(tmp, blackboxEnv string, checkClaims bool) (unitDir, blackboxDir, eventsPath string, err error) {
	unitDir = filepath.Join(tmp, "unit")
	blackboxDir = filepath.Join(tmp, "blackbox")
	if err := os.MkdirAll(unitDir, 0o700); err != nil {
		return "", "", "", err
	}
	if blackboxEnv != "" {
		if err := os.MkdirAll(blackboxDir, 0o700); err != nil {
			return "", "", "", err
		}
	}
	if checkClaims {
		eventsPath = filepath.Join(tmp, "events.jsonl")
	}
	return unitDir, blackboxDir, eventsPath, nil
}

func resolveRootAndStreams(opts Options) (root string, stdout, stderr io.Writer, err error) {
	root = opts.Root
	if root == "" {
		root, err = os.Getwd()
		if err != nil {
			return "", nil, nil, err
		}
	}
	stdout, stderr = opts.Stdout, opts.Stderr
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	return root, stdout, stderr, nil
}

// Run executes Go tests with merged GOCOVERDIR coverage, optional claims verification, and floor enforcement.
func Run(ctx context.Context, opts Options) (Report, error) {
	if err := opts.Validate(); err != nil {
		return Report{}, err
	}
	root, stdout, stderr, err := resolveRootAndStreams(opts)
	if err != nil {
		return Report{}, err
	}
	prodPkgs, err := listProductionPackages(ctx, root, opts.PkgPatterns, opts.Exclude)
	if err != nil {
		return Report{}, err
	}
	modPrefix := modulePath(ctx, root)

	tmp, err := os.MkdirTemp("", "go-claims-cover-*")
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	unitDir, blackboxDir, eventsPath, err := prepareCovDirs(tmp, opts.BlackboxEnv, opts.CheckClaims)
	if err != nil {
		return Report{}, err
	}
	pkgCSV := strings.Join(prodPkgs, ",")
	if err := executeTestRun(ctx, opts, root, pkgCSV, unitDir, blackboxDir, eventsPath, stdout, stderr); err != nil {
		return Report{}, err
	}
	if opts.CheckClaims {
		if err := runClaimsCheck(ctx, root, opts.ClaimsDir, eventsPath); err != nil {
			return Report{}, err
		}
	}
	allDirs, err := collectAllCovDirs(unitDir, blackboxDir, opts.BlackboxEnv)
	if err != nil {
		return Report{}, err
	}
	pkgArg := "-pkg=" + pkgCSV
	inArg := "-i=" + strings.Join(allDirs, ",")
	pctRaw, err := runGoOutput(ctx, root, "tool", "covdata", "percent", pkgArg, inArg)
	if err != nil {
		return Report{}, err
	}
	funcRaw, err := runGoOutput(ctx, root, "tool", "covdata", "func", pkgArg, inArg)
	if err != nil {
		return Report{}, err
	}
	pkgs, err := ParseCovdataPercent(pctRaw)
	if err != nil {
		return Report{}, err
	}
	total, err := ParseCovdataTotal(funcRaw)
	if err != nil {
		return Report{}, err
	}
	rep := Evaluate(prodPkgs, pkgs, total, opts.MinTotal, opts.MinPackage, modPrefix)
	if opts.Stdout != nil {
		_ = writeReportText(stdout, stderr, rep)
	}
	if !rep.Passed {
		return rep, errors.New("coverage gate failed")
	}
	return rep, nil
}
