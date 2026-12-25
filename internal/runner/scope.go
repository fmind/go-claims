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
)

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
	cfg, err := ResolveFullRunConfig(ctx, repoRoot, extraArgs, true)
	if err != nil {
		return err.Error()
	}
	return CheckPartialRunWithConfig(ctx, repoRoot, patterns, cfg, res, true)
}

// CheckPartialRunWithConfig verifies res represents a complete full-suite run using a pre-resolved FullRunConfig.
// When checkModuleScope is false (stdin mode), no go subprocesses are spawned.
func CheckPartialRunWithConfig(ctx context.Context, repoRoot string, patterns []string, cfg FullRunConfig, res StreamResult, checkModuleScope bool) string {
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
	allClaimPkgs, basePkgs, reason := verifyTargetCoversClaimPackages(ctx, repoRoot, patterns, cfg.BuildFlags, res)
	if reason != "" {
		return reason
	}
	if len(allClaimPkgs) > 0 {
		if reason := verifyAllTopTestsExecuted(repoRoot, basePkgs, cfg.OverlayPath, allClaimPkgs, res); reason != "" {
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

func loadOverlayMap(repoRoot, overlayPath string) (map[string]string, error) {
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

func verifyAllTopTestsExecuted(repoRoot string, basePkgs map[string]goListPackage, overlayPath string, claimPackages []string, res StreamResult) string {
	overlay, err := loadOverlayMap(repoRoot, overlayPath)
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
	cmd.WaitDelay = 5 * time.Second
	ConfigureProcessTree(cmd)
	var stdout, stderr BoundedBuffer
	stdout.Limit = maxGoListOutput
	stderr.Limit = maxStderrBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("go %s interrupted: %w", strings.Join(args, " "), ctxErr)
		}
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
