package runner

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var narrowingFlags = map[string]struct{}{
	"C":        {},
	"args":     {},
	"bench":    {},
	"c":        {},
	"exec":     {},
	"failfast": {},
	"fuzz":     {},
	"json":     {},
	"list":     {},
	"o":        {},
	"run":      {},
	"short":    {},
	"skip":     {},
	"toolexec": {},
}

var buildFlagNames = map[string]struct{}{
	"tags":    {},
	"mod":     {},
	"modfile": {},
	"overlay": {},
}

var boolBuildFlagNames = map[string]struct{}{
	"race": {},
	"msan": {},
	"asan": {},
}

var knownValueFlags = map[string]struct{}{
	"asmflags":             {},
	"benchtime":            {},
	"blockprofile":         {},
	"blockprofilerate":     {},
	"buildmode":            {},
	"compiler":             {},
	"covermode":            {},
	"coverpkg":             {},
	"coverprofile":         {},
	"cpuprofile":           {},
	"fuzzminimizetime":     {},
	"fuzztime":             {},
	"gccgoflags":           {},
	"gcflags":              {},
	"installsuffix":        {},
	"ldflags":              {},
	"memprofile":           {},
	"memprofilerate":       {},
	"mutexprofile":         {},
	"mutexprofilefraction": {},
	"outputdir":            {},
	"p":                    {},
	"parallel":             {},
	"pgo":                  {},
	"pkgdir":               {},
	"shuffle":              {},
	"timeout":              {},
	"trace":                {},
	"vet":                  {},
}

var knownBoolFlags = map[string]struct{}{
	"a":          {},
	"artifacts":  {},
	"benchmem":   {},
	"buildvcs":   {},
	"cover":      {},
	"fullpath":   {},
	"linkshared": {},
	"modcacherw": {},
	"n":          {},
	"trimpath":   {},
	"v":          {},
	"work":       {},
	"x":          {},
}

// ValidatePatterns rejects empty or flag-prefixed Go package patterns.
func ValidatePatterns(patterns []string) error {
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			return errors.New("package pattern must not be empty")
		}
		if strings.HasPrefix(p, "-") {
			return fmt.Errorf("invalid package pattern %q: flags must follow '--'", p)
		}
	}
	return nil
}

// readGOFLAGS reads effective GOFLAGS from env or `go env GOFLAGS`.
func readGOFLAGS(ctx context.Context, repoRoot string) (string, error) {
	if raw := strings.TrimSpace(os.Getenv("GOFLAGS")); raw != "" {
		return raw, nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := runGoCmd(cmdCtx, repoRoot, []string{"env", "GOFLAGS"})
	if err != nil {
		return "", fmt.Errorf("read GOFLAGS via go env: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// ValidateGOFLAGS rejects GOFLAGS entries (from env or go env) that would narrow, redirect, or alter full claim runs.
func ValidateGOFLAGS(ctx context.Context, repoRoot string) error {
	raw, err := readGOFLAGS(ctx, repoRoot)
	if err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	fields, err := splitGOFLAGS(raw)
	if err != nil {
		return fmt.Errorf("invalid GOFLAGS: %w", err)
	}
	for _, f := range fields {
		if !strings.HasPrefix(f, "-") || f == "-" {
			return fmt.Errorf("GOFLAGS contains non-flag token %q", f)
		}
	}
	if err := ValidateFullRunArgs(fields); err != nil {
		return fmt.Errorf("GOFLAGS contains disallowed flag: %w", err)
	}
	return nil
}

// splitGOFLAGS matches Go's cmd/go/internal/quoted.Split rules (whitespace-separated,
// single or double quotes, no backslash escapes).
func splitGOFLAGS(s string) ([]string, error) {
	var args []string
	i := 0
	for i < len(s) {
		for i < len(s) {
			r, sz := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		if i >= len(s) {
			break
		}
		tok, next, err := readQuotedToken(s, i)
		if err != nil {
			return nil, err
		}
		i = next
		args = append(args, tok)
	}
	return args, nil
}

func readQuotedToken(s string, start int) (string, int, error) {
	var buf strings.Builder
	var quote byte
	i := start
	for i < len(s) {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
				i++
				continue
			}
			buf.WriteByte(ch)
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			break
		}
		buf.WriteString(s[i : i+sz])
		i += sz
	}
	if quote != 0 {
		return "", i, fmt.Errorf("unterminated %c quote", quote)
	}
	return buf.String(), i, nil
}

// ValidateFullRunArgs rejects go test flags that narrow, skip, redirect, or repeat claim execution.
func ValidateFullRunArgs(args []string) error {
	_, err := scanFullRunArgs(args)
	return err
}

func scanFullRunArgs(args []string) ([]string, error) {
	var buildFlags []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		nextIdx, forwarded, err := scanOneFullRunFlag(args, i)
		if err != nil {
			return nil, err
		}
		buildFlags = append(buildFlags, forwarded...)
		i = nextIdx
	}
	return buildFlags, nil
}

func scanOneFullRunFlag(args []string, i int) (int, []string, error) {
	trimmed := strings.TrimLeft(args[i], "-")
	rawName, val, hasEq := strings.Cut(trimmed, "=")
	name := strings.TrimPrefix(rawName, "test.")
	if _, bad := narrowingFlags[name]; bad {
		return i, nil, fmt.Errorf("narrowing flag -%s is not allowed for full claim runs (use preview for filtered runs)", rawName)
	}
	if name == "count" || name == "cpu" {
		nextIdx, err := validateScalarTestFlag(name, rawName, val, hasEq, args, i)
		return nextIdx, nil, err
	}
	if _, ok := boolBuildFlagNames[name]; ok {
		return i, []string{formatBuildFlag(name, val, hasEq)}, nil
	}
	if _, ok := buildFlagNames[name]; ok {
		return scanValueBuildFlag(name, rawName, val, hasEq, args, i)
	}
	if _, ok := knownValueFlags[name]; ok {
		return scanKnownValueFlag(rawName, hasEq, args, i)
	}
	if _, ok := knownBoolFlags[name]; ok {
		return i, nil, nil
	}
	if !hasEq && i+1 < len(args) && strings.HasPrefix(args[i+1], "-") && args[i+1] != "-" {
		return i, nil, fmt.Errorf("ambiguous unknown flag -%s before %q; use -%s=<value> syntax", rawName, args[i+1], rawName)
	}
	return i, nil, nil
}

func formatBuildFlag(name, val string, hasEq bool) string {
	if hasEq {
		return "-" + name + "=" + val
	}
	return "-" + name
}

func scanValueBuildFlag(name, rawName, val string, hasEq bool, args []string, i int) (int, []string, error) {
	if hasEq {
		return i, []string{"-" + name + "=" + val}, nil
	}
	if i+1 >= len(args) {
		return i, nil, fmt.Errorf("flag -%s requires a value", rawName)
	}
	return i + 1, []string{"-" + name, args[i+1]}, nil
}

func scanKnownValueFlag(rawName string, hasEq bool, args []string, i int) (int, []string, error) {
	if hasEq {
		return i, nil, nil
	}
	if i+1 >= len(args) {
		return i, nil, fmt.Errorf("flag -%s requires a value", rawName)
	}
	return i + 1, nil, nil
}

func validateScalarTestFlag(name, rawName, val string, hasEq bool, args []string, i int) (int, error) {
	flagVal := val
	if !hasEq {
		if i+1 >= len(args) {
			return i, fmt.Errorf("flag -%s requires an integer value", rawName)
		}
		flagVal = args[i+1]
		i++
	}
	n, err := strconv.Atoi(flagVal)
	if name == "count" {
		if err != nil || n != 1 {
			return i, fmt.Errorf("flag -%s=%s is not allowed for full claim runs (only -count=1 is permitted)", rawName, flagVal)
		}
		return i, nil
	}
	if err != nil || n < 1 {
		return i, fmt.Errorf("flag -%s=%s is not allowed for full claim runs (only a single positive -cpu value is permitted)", rawName, flagVal)
	}
	return i, nil
}

func isValidGoImportPath(pkg string) bool {
	if pkg == "" || strings.HasPrefix(pkg, "-") || strings.HasPrefix(pkg, "/") || strings.HasSuffix(pkg, "/") {
		return false
	}
	if strings.ContainsAny(pkg, `\:`) || strings.Contains(pkg, "//") {
		return false
	}
	for _, r := range pkg {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for seg := range strings.SplitSeq(pkg, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// CheckPartialRun verifies res represents a complete full-suite run, forwarding build flags from extraArgs.
// When checkModuleScope is false (stdin mode), no go subprocesses are spawned.
func CheckPartialRun(ctx context.Context, repoRoot string, patterns, extraArgs []string, res StreamResult, checkModuleScope bool) string {
	if res.HasBuildFailure {
		return "build failed during go test"
	}
	if len(res.IncompletePackages) > 0 {
		return "incomplete or crashed package(s): " + strings.Join(res.IncompletePackages, ", ")
	}
	if len(res.PackagesStarted) == 0 && len(res.PackagesFailed) == 0 && len(res.PackagesPassed) == 0 && len(res.PackagesSkipped) == 0 {
		return "no test packages executed"
	}
	if !checkModuleScope {
		return ""
	}
	buildFlags, err := scanFullRunArgs(extraArgs)
	if err != nil {
		return err.Error()
	}
	allClaimPkgs, basePkgs, reason := verifyTargetCoversClaimPackages(ctx, repoRoot, patterns, buildFlags, res)
	if reason != "" {
		return reason
	}
	if len(allClaimPkgs) > 0 {
		if reason := verifyAllTopTestsExecuted(ctx, repoRoot, basePkgs, buildFlags, allClaimPkgs, res); reason != "" {
			return reason
		}
	}
	return ""
}

type goListPackage struct {
	ImportPath   string   `json:"ImportPath"`
	Name         string   `json:"Name"`
	ForTest      string   `json:"ForTest"`
	Dir          string   `json:"Dir"`
	Deps         []string `json:"Deps"`
	TestGoFiles  []string `json:"TestGoFiles"`
	XTestGoFiles []string `json:"XTestGoFiles"`
}

func verifyTargetCoversClaimPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string, res StreamResult) ([]string, map[string]goListPackage, string) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	if err := ValidatePatterns(patterns); err != nil {
		return nil, nil, err.Error()
	}
	allClaimPkgs, basePkgs, err := listModuleTestMetadata(ctx, repoRoot, buildFlags)
	if err != nil {
		return nil, nil, fmt.Sprintf("failed to discover claim packages: %v", err)
	}
	var targetSet map[string]struct{}
	if len(patterns) == 1 && patterns[0] == "./..." {
		targetSet = make(map[string]struct{}, len(basePkgs))
		for p := range basePkgs {
			targetSet[p] = struct{}{}
		}
	} else {
		targetPkgs, err := listPackages(ctx, repoRoot, patterns, buildFlags)
		if err != nil {
			return nil, nil, fmt.Sprintf("failed to list target packages: %v", err)
		}
		targetSet = make(map[string]struct{}, len(targetPkgs))
		for _, p := range targetPkgs {
			targetSet[p] = struct{}{}
		}
	}
	executedSet := make(map[string]struct{}, len(res.PackagesStarted)+len(res.PackagesPassed)+len(res.PackagesFailed)+len(res.PackagesSkipped))
	for _, list := range [][]string{res.PackagesStarted, res.PackagesPassed, res.PackagesFailed, res.PackagesSkipped} {
		for _, p := range list {
			executedSet[p] = struct{}{}
		}
	}
	var missing []string
	for _, p := range allClaimPkgs {
		if _, inTarget := targetSet[p]; !inTarget {
			missing = append(missing, p)
			continue
		}
		if _, ran := executedSet[p]; !ran {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Sprintf("target patterns omit package(s) importing %s: %s", ModulePath, strings.Join(missing, ", "))
	}
	return allClaimPkgs, basePkgs, ""
}

func isGoTestFuncName(s string) bool {
	if !strings.HasPrefix(s, "Test") {
		return false
	}
	for i, r := range s {
		if i == 4 && unicode.IsLower(r) {
			return false
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func findOverlayFlag(args []string) string {
	overlayPath := ""
	for i := range len(args) {
		arg := args[i]
		if val, ok := strings.CutPrefix(arg, "-overlay="); ok {
			overlayPath = val
			continue
		}
		if arg == "-overlay" && i+1 < len(args) {
			overlayPath = args[i+1]
		}
	}
	return overlayPath
}

func resolveOverlayKeyVariants(cleanedKey string) []string {
	keys := []string{cleanedKey}
	dir := filepath.Dir(cleanedKey)
	if resolvedDir, err := filepath.EvalSymlinks(dir); err == nil {
		resolvedKey := filepath.Join(resolvedDir, filepath.Base(cleanedKey))
		if resolvedKey != cleanedKey {
			keys = append(keys, resolvedKey)
		}
	}
	return keys
}

func resolveOverlayFlagPath(ctx context.Context, repoRoot string, buildFlags []string) (string, error) {
	if p := findOverlayFlag(buildFlags); p != "" {
		return p, nil
	}
	raw, err := readGOFLAGS(ctx, repoRoot)
	if err != nil || raw == "" {
		return "", err
	}
	fields, err := splitGOFLAGS(raw)
	if err != nil {
		return "", fmt.Errorf("invalid GOFLAGS: %w", err)
	}
	goFlagsBuild, err := scanFullRunArgs(fields)
	if err != nil {
		return "", err
	}
	return findOverlayFlag(goFlagsBuild), nil
}

func readBoundedOverlayFile(overlayPath string) ([]byte, error) {
	info, err := os.Stat(overlayPath)
	if err != nil {
		return nil, fmt.Errorf("stat -overlay %q: %w", overlayPath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("-overlay %q must be a regular file", overlayPath)
	}
	const maxOverlayBytes = 4 << 20
	f, err := os.Open(overlayPath) //nolint:gosec // reads explicit -overlay JSON supplied by caller
	if err != nil {
		return nil, fmt.Errorf("open -overlay %q: %w", overlayPath, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxOverlayBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read -overlay %q: %w", overlayPath, err)
	}
	if len(data) > maxOverlayBytes {
		return nil, fmt.Errorf("-overlay %q exceeded %d bytes", overlayPath, maxOverlayBytes)
	}
	return data, nil
}

func loadOverlayMap(ctx context.Context, repoRoot string, buildFlags []string) (map[string]string, error) {
	overlayPath, err := resolveOverlayFlagPath(ctx, repoRoot, buildFlags)
	if err != nil {
		return nil, err
	}
	if overlayPath == "" {
		return map[string]string{}, nil
	}
	if !filepath.IsAbs(overlayPath) && repoRoot != "" {
		overlayPath = filepath.Join(repoRoot, overlayPath)
	}
	data, err := readBoundedOverlayFile(overlayPath)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Replace map[string]string `json:"Replace"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("parse -overlay %q: %w", overlayPath, err)
	}
	cleaned := make(map[string]string, len(parsed.Replace))
	for k, v := range parsed.Replace {
		key := k
		if !filepath.IsAbs(key) && repoRoot != "" {
			key = filepath.Join(repoRoot, key)
		}
		val := v
		if val != "" && !filepath.IsAbs(val) && repoRoot != "" {
			val = filepath.Join(repoRoot, val)
		}
		for _, variant := range resolveOverlayKeyVariants(filepath.Clean(key)) {
			cleaned[variant] = val
		}
	}
	return cleaned, nil
}

func isTestingTParam(params *ast.FieldList, testingAliases map[string]bool, dotTesting bool) bool {
	if params == nil || len(params.List) != 1 || len(params.List[0].Names) > 1 {
		return false
	}
	star, ok := params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch x := star.X.(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && testingAliases[id.Name] && x.Sel.Name == "T"
	case *ast.Ident:
		return dotTesting && x.Name == "T"
	default:
		return false
	}
}

func parseTestFuncNames(fset *token.FileSet, srcPath string) ([]string, error) {
	f, err := parser.ParseFile(fset, srcPath, nil, 0)
	if err != nil {
		return nil, err
	}
	testingAliases := make(map[string]bool)
	dotTesting := false
	for _, imp := range f.Imports {
		unquoted, unqErr := strconv.Unquote(imp.Path.Value)
		if unqErr != nil || unquoted != "testing" {
			continue
		}
		switch {
		case imp.Name == nil:
			testingAliases["testing"] = true
		case imp.Name.Name == ".":
			dotTesting = true
		case imp.Name.Name != "_":
			testingAliases[imp.Name.Name] = true
		}
	}
	if len(testingAliases) == 0 && !dotTesting {
		return nil, nil
	}
	var names []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type.TypeParams != nil || fn.Type.Results != nil {
			continue
		}
		name := fn.Name.Name
		if name == "TestMain" || !isGoTestFuncName(name) {
			continue
		}
		if isTestingTParam(fn.Type.Params, testingAliases, dotTesting) {
			names = append(names, name)
		}
	}
	return names, nil
}

func verifyPackageTopTests(fset *token.FileSet, pkg string, info goListPackage, overlay map[string]string, executed map[string]struct{}) string {
	files := make([]string, 0, len(info.TestGoFiles)+len(info.XTestGoFiles))
	files = append(files, info.TestGoFiles...)
	files = append(files, info.XTestGoFiles...)
	for _, name := range files {
		srcPath := resolveOverlayPath(filepath.Clean(filepath.Join(info.Dir, name)), overlay)
		if srcPath == "" {
			continue
		}
		testNames, err := parseTestFuncNames(fset, srcPath)
		if err != nil {
			return fmt.Sprintf("failed to parse test file %s in %s: %v", name, pkg, err)
		}
		for _, tname := range testNames {
			if _, ran := executed[tname]; !ran {
				return fmt.Sprintf("top-level test %s in %s did not execute", tname, pkg)
			}
		}
	}
	return ""
}

func resolveOverlayPath(srcPath string, overlay map[string]string) string {
	if len(overlay) == 0 {
		return srcPath
	}
	if repl, replaced := overlay[srcPath]; replaced {
		return repl
	}
	return srcPath
}

func verifyAllTopTestsExecuted(ctx context.Context, repoRoot string, basePkgs map[string]goListPackage, buildFlags, claimPackages []string, res StreamResult) string {
	overlay, err := loadOverlayMap(ctx, repoRoot, buildFlags)
	if err != nil {
		return fmt.Sprintf("failed to load overlay metadata: %v", err)
	}
	fset := token.NewFileSet()
	for _, pkg := range claimPackages {
		if !isValidGoImportPath(pkg) {
			return fmt.Sprintf("invalid claim package path %q in test stream", pkg)
		}
		info, ok := basePkgs[pkg]
		if !ok {
			return "missing go list metadata for claim package " + pkg
		}
		if reason := verifyPackageTopTests(fset, pkg, info, overlay, res.ExecutedTopTests[pkg]); reason != "" {
			return reason
		}
	}
	return ""
}

func listModuleTestMetadata(ctx context.Context, repoRoot string, buildFlags []string) ([]string, map[string]goListPackage, error) {
	args := make([]string, 0, 5+len(buildFlags))
	args = append(args, "list", "-test", "-json")
	args = append(args, buildFlags...)
	args = append(args, "--", "./...")
	out, err := runGoCmd(ctx, repoRoot, args)
	if err != nil {
		return nil, nil, err
	}
	basePkgs := make(map[string]goListPackage)
	claimSet := make(map[string]struct{})
	dec := jsontext.NewDecoder(strings.NewReader(out))
	for {
		var pkg goListPackage
		err := json.UnmarshalDecode(dec, &pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("decode go list -test -json: %w", err)
		}
		if pkg.ForTest != "" {
			if pkg.ForTest == ModulePath || slices.Contains(pkg.Deps, ModulePath) {
				claimSet[pkg.ForTest] = struct{}{}
			}
			continue
		}
		if pkg.Name == "main" && strings.HasSuffix(pkg.ImportPath, ".test") {
			continue
		}
		basePkgs[pkg.ImportPath] = pkg
	}
	return slices.Sorted(maps.Keys(claimSet)), basePkgs, nil
}

func listPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string) ([]string, error) {
	args := make([]string, 0, 2+len(buildFlags)+len(patterns))
	args = append(args, "list")
	args = append(args, buildFlags...)
	args = append(args, "--")
	args = append(args, patterns...)
	out, err := runGoCmd(ctx, repoRoot, args)
	if err != nil {
		return nil, err
	}
	var pkgs []string
	for line := range strings.SplitSeq(out, "\n") {
		p := strings.TrimSpace(line)
		if p != "" {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}

func runGoCmd(ctx context.Context, repoRoot string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // invokes the local Go toolchain with fixed binary name and validated argv slices
	cmd.Dir = repoRoot
	var stdout, stderr BoundedBuffer
	stdout.Limit = maxGoListOutput
	stderr.Limit = maxStderrBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	if stdout.Truncated() {
		return "", fmt.Errorf("go %s output exceeded %d bytes", strings.Join(args, " "), stdout.Limit)
	}
	return stdout.String(), nil
}
