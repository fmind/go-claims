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

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	maxOverlayBytes    = 4 << 20
	maxTestSourceBytes = 8 << 20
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

// CheckPartialRunWithConfig verifies res represents a complete full-suite run using a pre-resolved FullRunConfig.
// When checkModuleScope is false (stdin mode), no go subprocesses are spawned.
func CheckPartialRunWithConfig(ctx context.Context, repoRoot string, patterns []string, cfg FullRunConfig, res StreamResult, checkModuleScope bool) error {
	if res.HasBuildFailure {
		return errors.New("build failed during go test")
	}
	if len(res.IncompletePackages) > 0 {
		scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: repoRoot})
		const maxShown = 5
		shown := res.IncompletePackages
		suffix := ""
		if len(shown) > maxShown {
			shown = shown[:maxShown]
			suffix = fmt.Sprintf(" (+%d more)", len(res.IncompletePackages)-maxShown)
		}
		clean := make([]string, 0, len(shown))
		for _, pkg := range shown {
			if s := sanitize.SanitizeSingleLine(pkg, scrubber, sanitize.MaxStringLen, nil); s != "" {
				clean = append(clean, s)
			}
		}
		if len(clean) == 0 {
			return errors.New("incomplete or crashed package(s)")
		}
		return fmt.Errorf("incomplete or crashed package(s): %s%s", strings.Join(clean, ", "), suffix)
	}
	if len(res.PackagesStarted) == 0 && len(res.PackagesFailed) == 0 && len(res.PackagesPassed) == 0 && len(res.PackagesSkipped) == 0 {
		return errors.New("no test packages executed")
	}
	if !checkModuleScope {
		return nil
	}
	allClaimPkgs, basePkgs, err := verifyTargetCoversClaimPackages(ctx, repoRoot, patterns, cfg.BuildFlags, res)
	if err != nil {
		return err
	}
	overlay, err := loadOverlayMap(repoRoot, cfg.OverlayPath)
	if err != nil {
		return fmt.Errorf("failed to load overlay metadata: %w", err)
	}
	if len(allClaimPkgs) > 0 {
		if err := verifyAllTopTestsExecutedWithOverlay(basePkgs, overlay, allClaimPkgs, res); err != nil {
			return err
		}
	}
	if err := verifyClaimTestHygiene(basePkgs, overlay, allClaimPkgs, res); err != nil {
		return err
	}
	return nil
}

type goListPackage struct {
	ImportPath   string   `json:"ImportPath"`
	Name         string   `json:"Name"`
	ForTest      string   `json:"ForTest"`
	Dir          string   `json:"Dir"`
	Deps         []string `json:"Deps"`
	GoFiles      []string `json:"GoFiles"`
	TestGoFiles  []string `json:"TestGoFiles"`
	XTestGoFiles []string `json:"XTestGoFiles"`
}

func verifyTargetCoversClaimPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string, res StreamResult) ([]string, map[string]goListPackage, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	if err := ValidatePatterns(patterns); err != nil {
		return nil, nil, err
	}
	allClaimPkgs, basePkgs, err := listModuleTestMetadata(ctx, repoRoot, buildFlags)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to discover claim packages: %w", err)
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
			return nil, nil, fmt.Errorf("failed to list target packages: %w", err)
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
		return nil, nil, fmt.Errorf("target patterns omit package(s) importing %s: %s", model.ModulePath, strings.Join(missing, ", "))
	}
	return allClaimPkgs, basePkgs, nil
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

func readBoundedRegularFile(filePath, label string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("stat %s %q: %w", label, filePath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s %q must be a regular file", label, filePath)
	}
	f, err := os.Open(filePath) //nolint:gosec // reads explicit overlay or go-list test source file
	if err != nil {
		return nil, fmt.Errorf("open %s %q: %w", label, filePath, err)
	}
	defer func() { _ = f.Close() }()
	postInfo, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("fstat %s %q: %w", label, filePath, err)
	}
	if !postInfo.Mode().IsRegular() || !os.SameFile(info, postInfo) {
		return nil, fmt.Errorf("%s %q changed or is not a regular file", label, filePath)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s %q: %w", label, filePath, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s %q exceeded %d bytes", label, filePath, maxBytes)
	}
	return data, nil
}

func readBoundedOverlayFile(overlayPath string) ([]byte, error) {
	return readBoundedRegularFile(overlayPath, "-overlay", maxOverlayBytes)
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
	if err := json.Unmarshal(data, &parsed, json.MatchCaseInsensitiveNames(true), json.RejectUnknownMembers(true)); err != nil {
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

func isTestingTParam(params *ast.FieldList, testingAliases map[string]bool, dotTesting bool, tValAliases, tPtrAliases map[string]bool) bool {
	if params == nil || len(params.List) != 1 || len(params.List[0].Names) > 1 {
		return false
	}
	typ := unwrapExprParens(params.List[0].Type)
	if id, ok := typ.(*ast.Ident); ok && tPtrAliases[id.Name] {
		return true
	}
	star, ok := typ.(*ast.StarExpr)
	if !ok {
		return false
	}
	elem := unwrapExprParens(star.X)
	switch x := elem.(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && testingAliases[id.Name] && x.Sel.Name == "T"
	case *ast.Ident:
		return (dotTesting && x.Name == "T") || tValAliases[x.Name]
	default:
		return false
	}
}

type parsedTestFile struct {
	filename       string
	file           *ast.File
	testingAliases map[string]bool
	dotTesting     bool
}

func parseTestASTFile(fset *token.FileSet, filename, srcPath string) (*parsedTestFile, error) {
	src, err := readBoundedRegularFile(srcPath, "test file", maxTestSourceBytes)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseFile(fset, srcPath, src, 0)
	if err != nil {
		return nil, err
	}
	pf := &parsedTestFile{
		filename:       filename,
		file:           f,
		testingAliases: make(map[string]bool),
	}
	for _, imp := range f.Imports {
		unquoted, unqErr := strconv.Unquote(imp.Path.Value)
		if unqErr != nil || unquoted != "testing" {
			continue
		}
		switch {
		case imp.Name == nil:
			pf.testingAliases["testing"] = true
		case imp.Name.Name == ".":
			pf.dotTesting = true
		case imp.Name.Name != "_":
			pf.testingAliases[imp.Name.Name] = true
		}
	}
	return pf, nil
}

func isTestingTValueExpr(expr ast.Expr, testingAliases map[string]bool, dotTesting bool, tValAliases map[string]bool) bool {
	switch x := unwrapExprParens(expr).(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && testingAliases[id.Name] && x.Sel.Name == "T"
	case *ast.Ident:
		return (dotTesting && x.Name == "T") || tValAliases[x.Name]
	default:
		return false
	}
}

func collectPackageTestFuncs(fset *token.FileSet, dir string, filenames []string, overlay map[string]string) (map[string][]string, error) {
	byPkgName := make(map[string][]*parsedTestFile)
	for _, name := range filenames {
		srcPath := resolveOverlayPath(filepath.Clean(filepath.Join(dir, name)), overlay)
		if srcPath == "" {
			continue
		}
		pf, err := parseTestASTFile(fset, name, srcPath)
		if err != nil {
			return nil, fmt.Errorf("failed to parse test file %s: %w", name, err)
		}
		byPkgName[pf.file.Name.Name] = append(byPkgName[pf.file.Name.Name], pf)
	}

	out := make(map[string][]string, len(filenames))
	for _, group := range byPkgName {
		tValAliases := make(map[string]bool)
		tPtrAliases := make(map[string]bool)
		for range 8 {
			changed := false
			for _, pf := range group {
				for _, decl := range pf.file.Decls {
					gd, ok := decl.(*ast.GenDecl)
					if !ok || gd.Tok != token.TYPE {
						continue
					}
					for _, spec := range gd.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok || !ts.Assign.IsValid() || ts.Name.Name == "" || ts.Name.Name == "_" {
							continue
						}
						rhs := unwrapExprParens(ts.Type)
						if isTestingTValueExpr(rhs, pf.testingAliases, pf.dotTesting, tValAliases) {
							if !tValAliases[ts.Name.Name] {
								tValAliases[ts.Name.Name] = true
								changed = true
							}
							continue
						}
						if id, ok := rhs.(*ast.Ident); ok && tPtrAliases[id.Name] {
							if !tPtrAliases[ts.Name.Name] {
								tPtrAliases[ts.Name.Name] = true
								changed = true
							}
							continue
						}
						if star, ok := rhs.(*ast.StarExpr); ok && isTestingTValueExpr(star.X, pf.testingAliases, pf.dotTesting, tValAliases) {
							if !tPtrAliases[ts.Name.Name] {
								tPtrAliases[ts.Name.Name] = true
								changed = true
							}
						}
					}
				}
			}
			if !changed {
				break
			}
		}

		for _, pf := range group {
			if len(pf.testingAliases) == 0 && !pf.dotTesting && len(tValAliases) == 0 && len(tPtrAliases) == 0 {
				continue
			}
			var names []string
			for _, decl := range pf.file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Type.TypeParams != nil || fn.Type.Results != nil {
					continue
				}
				name := fn.Name.Name
				if name == "TestMain" || !isGoTestFuncName(name) {
					continue
				}
				if isTestingTParam(fn.Type.Params, pf.testingAliases, pf.dotTesting, tValAliases, tPtrAliases) {
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				out[pf.filename] = names
			}
		}
	}
	return out, nil
}

func verifyPackageTopTests(fset *token.FileSet, pkg string, info goListPackage, overlay map[string]string, executed map[string]struct{}) error {
	files := make([]string, 0, len(info.TestGoFiles)+len(info.XTestGoFiles))
	files = append(files, info.TestGoFiles...)
	files = append(files, info.XTestGoFiles...)
	byFile, err := collectPackageTestFuncs(fset, info.Dir, files, overlay)
	if err != nil {
		return fmt.Errorf("%w in %s", err, pkg)
	}
	for _, name := range files {
		for _, tname := range byFile[name] {
			if _, ran := executed[tname]; !ran {
				return fmt.Errorf("top-level test %s in %s did not execute", tname, pkg)
			}
		}
	}
	return nil
}

func resolveOverlayPath(srcPath string, overlay map[string]string) string {
	if len(overlay) == 0 {
		return srcPath
	}
	for _, variant := range resolveOverlayKeyVariants(srcPath) {
		if repl, replaced := overlay[variant]; replaced {
			return repl
		}
	}
	return srcPath
}

func verifyAllTopTestsExecutedWithOverlay(basePkgs map[string]goListPackage, overlay map[string]string, claimPackages []string, res StreamResult) error {
	fset := token.NewFileSet()
	for _, pkg := range claimPackages {
		if !isValidGoImportPath(pkg) {
			return fmt.Errorf("invalid claim package path %q in test stream", pkg)
		}
		info, ok := basePkgs[pkg]
		if !ok {
			return fmt.Errorf("missing go list metadata for claim package %s", pkg)
		}
		if err := verifyPackageTopTests(fset, pkg, info, overlay, res.ExecutedTopTests[pkg]); err != nil {
			return err
		}
	}
	return nil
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
			if pkg.ForTest == model.ModulePath || slices.Contains(pkg.Deps, model.ModulePath) {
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
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: repoRoot})
	cmdLabel := sanitize.SanitizeSingleLine("go "+strings.Join(args, " "), scrubber, sanitize.MaxStringLen, nil)
	if cmdLabel == "" {
		cmdLabel = "go"
	}
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("%s interrupted: %w", cmdLabel, ctxErr)
		}
		msg := sanitizeStderr(stderr.String(), stderr.Truncated(), repoRoot)
		if msg != "" {
			return "", fmt.Errorf("%s: %w: %s", cmdLabel, err, msg)
		}
		return "", fmt.Errorf("%s: %w", cmdLabel, err)
	}
	if stdout.Truncated() {
		return "", fmt.Errorf("%s output exceeded %d bytes", cmdLabel, stdout.Limit)
	}
	return stdout.String(), nil
}
