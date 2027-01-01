package packages

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	maxGoCmdOutputBytes   = 32 << 20
	maxGoCmdStderrBytes   = 64 << 10
	maxGoSourceBytes      = 8 << 20
	maxInactiveListVisits = 2048
)

var goMetaPatterns = map[string]bool{
	"all":  true,
	"cmd":  true,
	"main": true,
	"std":  true,
	"tool": true,
	"work": true,
}

func isValidGoListImportArg(imp string) bool {
	if imp == "" || imp == "C" || goMetaPatterns[imp] {
		return false
	}
	if strings.HasPrefix(imp, "-") || strings.HasPrefix(imp, "/") || strings.HasSuffix(imp, "/") || strings.Contains(imp, "...") {
		return false
	}
	if strings.ContainsAny(imp, `\*?:`) || strings.Contains(imp, "//") {
		return false
	}
	for _, r := range imp {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for seg := range strings.SplitSeq(imp, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

var goDocLinkRe = regexp.MustCompile(`\[(\*?[A-Za-z_][A-Za-z0-9_./-]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\]`)

func isGoDocIdentChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

// cleanGoDocSynopsis replaces Go 1.19+ doc-comment symbol links (such as [claims.Sequence.Call])
// with inline backtick code spans while preserving Go type expressions (such as map[string]string
// or Page[T]), Markdown links ([label](url)), and existing code spans.
func cleanGoDocSynopsis(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.ContainsRune(trimmed, '[') {
		return trimmed
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	inCode := false
	for i := 0; i < len(trimmed); {
		if trimmed[i] == '`' {
			inCode = !inCode
			b.WriteByte(trimmed[i])
			i++
			continue
		}
		if !inCode && trimmed[i] == '[' && (i == 0 || !isGoDocIdentChar(trimmed[i-1])) {
			if loc := goDocLinkRe.FindStringSubmatchIndex(trimmed[i:]); len(loc) >= 4 && loc[0] == 0 {
				end := i + loc[1]
				if end >= len(trimmed) || (trimmed[end] != '(' && trimmed[end] != '[' && !isGoDocIdentChar(trimmed[end])) {
					b.WriteByte('`')
					b.WriteString(trimmed[i+loc[2] : i+loc[3]])
					b.WriteByte('`')
					i = end
					continue
				}
			}
		}
		b.WriteByte(trimmed[i])
		i++
	}
	return b.String()
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		b.truncated = true
		_, _ = b.buf.Write(p[:rem])
		return len(p), nil
	}
	return b.buf.Write(p)
}

type goModIgnoreSet struct {
	rooted   map[string]bool
	unrooted []string
}

func (g goModIgnoreSet) matchesDir(relSlash string) bool {
	if relSlash == "." || relSlash == "" {
		return false
	}
	if g.rooted[relSlash] {
		return true
	}
	for _, p := range g.unrooted {
		if relSlash == p || strings.HasSuffix(relSlash, "/"+p) {
			return true
		}
	}
	return false
}

func (g goModIgnoreSet) matchesPackage(relPkg string) bool {
	if relPkg == "." || relPkg == "" {
		return false
	}
	for d := range g.rooted {
		if relPkg == d || strings.HasPrefix(relPkg, d+"/") {
			return true
		}
	}
	for _, p := range g.unrooted {
		if relPkg == p || strings.HasPrefix(relPkg, p+"/") || strings.HasSuffix(relPkg, "/"+p) || strings.Contains(relPkg, "/"+p+"/") {
			return true
		}
	}
	return false
}

type goModEditJSON struct {
	Module struct {
		Path string `json:"Path"`
	} `json:"Module"`
	Ignore []struct {
		Path string `json:"Path"`
	} `json:"Ignore"`
}

type goWorkEditJSON struct {
	Use []struct {
		DiskPath string `json:"DiskPath"`
	} `json:"Use"`
}

type workspaceModule struct {
	relDir    string
	modPath   string
	goModSkip goModIgnoreSet
}

type workspaceConfig struct {
	modules    []workspaceModule // ordered longest modPath first for prefix resolution
	modDirs    map[string]bool   // non-root workspace module dirs (relDir != ".")
	goWorkPath string            // absolute path to rootDir/go.work when active
}

func (wc workspaceConfig) ownerModule(relSlash string) (workspaceModule, string, bool) {
	var best workspaceModule
	bestLen := -1
	for _, m := range wc.modules {
		if m.relDir == "." {
			if bestLen < 0 {
				best = m
				bestLen = 0
			}
			continue
		}
		if relSlash == m.relDir || strings.HasPrefix(relSlash, m.relDir+"/") {
			if len(m.relDir) > bestLen {
				best = m
				bestLen = len(m.relDir)
			}
		}
	}
	if bestLen < 0 {
		return workspaceModule{}, "", false
	}
	if best.relDir == "." {
		return best, relSlash, true
	}
	if relSlash == best.relDir {
		return best, ".", true
	}
	return best, strings.TrimPrefix(relSlash, best.relDir+"/"), true
}

func (wc workspaceConfig) matchesIgnoredDir(relSlash string) bool {
	m, localRel, ok := wc.ownerModule(relSlash)
	return ok && m.goModSkip.matchesDir(localRel)
}

func (wc workspaceConfig) matchesIgnoredPackage(relPkg string) bool {
	m, localRel, ok := wc.ownerModule(relPkg)
	return ok && m.goModSkip.matchesPackage(localRel)
}

func runGoOutput(ctx context.Context, dir, goWorkPath string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // fixed local go toolchain binary with controlled argv
	cmd.Dir = dir
	if goWorkPath != "" {
		cmd.Env = append(os.Environ(), "GOWORK="+goWorkPath)
	} else {
		cmd.Env = append(os.Environ(), "GOWORK=off")
	}
	cmd.WaitDelay = 5 * time.Second
	stdout := boundedBuffer{limit: maxGoCmdOutputBytes}
	stderr := boundedBuffer{limit: maxGoCmdStderrBytes}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("go %s interrupted: %w", strings.Join(args, " "), ctxErr)
		}
		msg := strings.TrimSpace(stderr.buf.String())
		if msg != "" {
			return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return nil, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	if stdout.truncated {
		return nil, fmt.Errorf("go %s output exceeded %d bytes", strings.Join(args, " "), maxGoCmdOutputBytes)
	}
	return stdout.buf.Bytes(), nil
}

func readGoModFileAt(ctx context.Context, root *os.Root, rootDir, relDir string) (workspaceModule, error) {
	goModRel := "go.mod"
	if relDir != "." {
		goModRel = relDir + "/go.mod"
	}
	info, err := root.Lstat(goModRel)
	if err != nil {
		return workspaceModule{}, fmt.Errorf("read %s: %w", goModRel, err)
	}
	if !info.Mode().IsRegular() {
		return workspaceModule{}, fmt.Errorf("%s must be a regular file", goModRel)
	}

	goModArg := goModRel
	if relDir != "." {
		goModArg = "./" + goModRel
	}
	raw, err := runGoOutput(ctx, rootDir, "", "mod", "edit", "-json", "--", goModArg)
	if err != nil {
		return workspaceModule{}, fmt.Errorf("parse %s: %w", goModRel, err)
	}
	var parsed goModEditJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return workspaceModule{}, fmt.Errorf("decode go mod edit -json %s: %w", goModRel, err)
	}
	if strings.TrimSpace(parsed.Module.Path) == "" {
		return workspaceModule{}, fmt.Errorf("%s does not declare a module path", goModRel)
	}

	var ignores goModIgnoreSet
	ignores.rooted = make(map[string]bool)
	var unrooted []string
	for _, ig := range parsed.Ignore {
		rawPath := strings.ReplaceAll(strings.TrimSpace(ig.Path), "\\", "/")
		isRooted := strings.HasPrefix(rawPath, "./") || strings.HasPrefix(rawPath, "/")
		cleaned := strings.TrimPrefix(path.Clean(rawPath), "/")
		if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			continue
		}
		if isRooted {
			ignores.rooted[cleaned] = true
		} else {
			unrooted = append(unrooted, cleaned)
		}
	}
	slices.Sort(unrooted)
	ignores.unrooted = slices.Compact(unrooted)
	return workspaceModule{
		relDir:    relDir,
		modPath:   parsed.Module.Path,
		goModSkip: ignores,
	}, nil
}

func rejectWorkDirSymlinks(root *os.Root, relSlash string) error {
	if relSlash == "." {
		return nil
	}
	cur := ""
	for part := range strings.SplitSeq(relSlash, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("go.work use path contains invalid segment %q", part)
		}
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		info, err := root.Lstat(cur)
		if err != nil {
			return fmt.Errorf("stat go.work use directory %q: %w", cur, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("go.work use directory %q must be a regular non-symlink directory", cur)
		}
	}
	return nil
}

func loadWorkspaceConfig(ctx context.Context, rootDir string) (workspaceConfig, error) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return workspaceConfig{}, fmt.Errorf("open root %s: %w", rootDir, err)
	}
	defer func() { _ = root.Close() }()

	if os.Getenv("GOWORK") != "off" {
		if info, lerr := root.Lstat("go.work"); lerr == nil {
			if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
				return workspaceConfig{}, errors.New("go.work must be a regular non-symlink file")
			}
			raw, werr := runGoOutput(ctx, rootDir, "", "work", "edit", "-json", "--", "go.work")
			if werr != nil {
				return workspaceConfig{}, fmt.Errorf("parse go.work: %w", werr)
			}
			var parsed goWorkEditJSON
			if jerr := json.Unmarshal(raw, &parsed); jerr != nil {
				return workspaceConfig{}, fmt.Errorf("decode go work edit -json: %w", jerr)
			}
			seenDirs := make(map[string]bool)
			var mods []workspaceModule
			modDirs := make(map[string]bool)
			for _, u := range parsed.Use {
				disk := strings.TrimSpace(u.DiskPath)
				if disk == "" {
					continue
				}
				abs := disk
				if !filepath.IsAbs(abs) {
					abs = filepath.Join(rootDir, abs)
				}
				rel, rerr := filepath.Rel(rootDir, abs)
				if rerr != nil {
					return workspaceConfig{}, fmt.Errorf("go.work use path %q escapes root directory %s: %w", disk, rootDir, rerr)
				}
				relSlash := filepath.ToSlash(filepath.Clean(rel))
				if relSlash == ".." || strings.HasPrefix(relSlash, "../") {
					return workspaceConfig{}, fmt.Errorf("go.work use path %q escapes root directory %s", disk, rootDir)
				}
				if seenDirs[relSlash] {
					continue
				}
				seenDirs[relSlash] = true
				if serr := rejectWorkDirSymlinks(root, relSlash); serr != nil {
					return workspaceConfig{}, serr
				}
				mod, merr := readGoModFileAt(ctx, root, rootDir, relSlash)
				if merr != nil {
					return workspaceConfig{}, merr
				}
				mods = append(mods, mod)
				if relSlash != "." {
					modDirs[relSlash] = true
				}
			}
			if len(mods) > 0 {
				slices.SortFunc(mods, func(a, b workspaceModule) int {
					if len(a.modPath) != len(b.modPath) {
						return len(b.modPath) - len(a.modPath)
					}
					return strings.Compare(a.modPath, b.modPath)
				})
				return workspaceConfig{
					modules:    mods,
					modDirs:    modDirs,
					goWorkPath: filepath.Join(rootDir, "go.work"),
				}, nil
			}
		}
	}

	mod, err := readGoModFileAt(ctx, root, rootDir, ".")
	if err != nil {
		return workspaceConfig{}, err
	}
	return workspaceConfig{
		modules: []workspaceModule{mod},
		modDirs: map[string]bool{},
	}, nil
}

type goListPkgError struct {
	Err string `json:"Err"`
}

type goListPkg struct {
	Dir            string           `json:"Dir"`
	ImportPath     string           `json:"ImportPath"`
	Name           string           `json:"Name"`
	Doc            string           `json:"Doc"`
	Standard       bool             `json:"Standard"`
	GoFiles        []string         `json:"GoFiles"`
	IgnoredGoFiles []string         `json:"IgnoredGoFiles"`
	Imports        []string         `json:"Imports"`
	Deps           []string         `json:"Deps"`
	Error          *goListPkgError  `json:"Error"`
	DepsErrors     []goListPkgError `json:"DepsErrors"`
}

func decodeGoListStream(raw []byte) ([]goListPkg, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	var out []goListPkg
	for {
		var pkg goListPkg
		err := json.UnmarshalDecode(dec, &pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list -e -json: %w", err)
		}
		out = append(out, pkg)
	}
	return out, nil
}

func listGoPackages(ctx context.Context, rootDir string, wc workspaceConfig, explicitSkip map[string]bool) ([]goListPkg, error) {
	patterns := make([]string, 0, len(wc.modules))
	for _, m := range wc.modules {
		if m.relDir != "." && isUnderAnyDir(m.relDir, explicitSkip) {
			continue
		}
		if m.relDir == "." {
			patterns = append(patterns, "./...")
		} else {
			patterns = append(patterns, "./"+m.relDir+"/...")
		}
	}
	slices.Sort(patterns)
	if len(patterns) == 0 {
		return nil, nil
	}
	args := make([]string, 0, len(patterns)+3)
	args = append(args, "list", "-e", "-json")
	args = append(args, patterns...)
	raw, err := runGoOutput(ctx, rootDir, wc.goWorkPath, args...)
	if err != nil {
		return nil, err
	}
	return decodeGoListStream(raw)
}

func filterNonTestGoFilenames(names []string) []string {
	var out []string
	for _, name := range names {
		base := path.Base(strings.ReplaceAll(name, "\\", "/"))
		if base != name || !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
			continue
		}
		out = append(out, base)
	}
	return out
}

func resolveGOROOT(ctx context.Context, rootDir string) string {
	raw, err := runGoOutput(ctx, rootDir, "", "env", "GOROOT")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func isStdlibImportPath(goroot, imp string) bool {
	if imp == "C" {
		return true
	}
	if !isValidGoListImportArg(imp) || isExternalImportPath(imp) {
		return false
	}
	if imp == "cmd" || strings.HasPrefix(imp, "cmd/") || imp == "vendor" || goroot == "" {
		return false
	}
	dir := filepath.Join(goroot, "src", filepath.FromSlash(imp))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return true
		}
	}
	return false
}

func isNonStdlibImport(goroot, imp string) bool {
	return imp != "" && imp != "C" && !isStdlibImportPath(goroot, imp)
}

func resolveStdlibVendorImport(ctx context.Context, rootDir string, gorootCache *string, imp string) string {
	if strings.HasPrefix(imp, "vendor/") || !isExternalImportPath(imp) {
		return imp
	}
	if *gorootCache == "" {
		*gorootCache = resolveGOROOT(ctx, rootDir)
	}
	if *gorootCache == "" {
		return imp
	}
	vendorDir := filepath.Join(*gorootCache, "src", "vendor", filepath.FromSlash(imp))
	if info, err := os.Stat(vendorDir); err == nil && info.IsDir() {
		return "vendor/" + imp
	}
	return imp
}

// listImportDeps resolves direct and transitive dependencies for non-internal imports
// discovered behind non-active build tags (for example //go:build windows on Linux)
// as well as cross-OS IgnoredGoFiles inside actively imported non-audited packages
// (external dependencies, nested modules, or ignored internal packages), while keeping
// stdlib-vendored imports classified as stdlib and validating every import path before go list.
func listImportDeps(ctx context.Context, rootDir, goroot string, wc workspaceConfig, importPaths []string) (depsByImport map[string][]string, violations []string, err error) {
	if len(importPaths) == 0 {
		return nil, nil, nil
	}
	goWorkPath := wc.goWorkPath
	directGraph := make(map[string]map[string]struct{})
	visited := make(map[string]bool)
	var queue []string
	gorootCache := goroot

	enqueue := func(imp string) {
		if imp == "" || imp == "C" || visited[imp] {
			return
		}
		if !isValidGoListImportArg(imp) {
			visited[imp] = true
			violations = append(violations, imp+": invalid build-tag import path "+strconv.Quote(imp))
			return
		}
		visited[imp] = true
		queue = append(queue, imp)
	}
	for _, imp := range importPaths {
		enqueue(imp)
	}

	resolvedCount := 0
	for len(queue) > 0 {
		batch := queue
		queue = nil
		resolvedCount += len(batch)
		if resolvedCount > maxInactiveListVisits {
			violations = append(violations, fmt.Sprintf("build-tag dependency expansion exceeded %d packages", maxInactiveListVisits))
			break
		}
		args := make([]string, 0, len(batch)+4)
		args = append(args, "list", "-e", "-json", "--")
		args = append(args, batch...)
		raw, rerr := runGoOutput(ctx, rootDir, goWorkPath, args...)
		if rerr != nil {
			return nil, nil, rerr
		}
		pkgs, derr := decodeGoListStream(raw)
		if derr != nil {
			return nil, nil, derr
		}
		for _, pkg := range pkgs {
			depSet := directGraph[pkg.ImportPath]
			if depSet == nil {
				depSet = make(map[string]struct{}, len(pkg.Imports)+len(pkg.Deps))
				directGraph[pkg.ImportPath] = depSet
			}
			ignoredProdFiles := filterNonTestGoFilenames(pkg.IgnoredGoFiles)
			hasIgnoredFallback := len(ignoredProdFiles) > 0 && pkg.Dir != ""
			if pkg.Error != nil && pkg.Error.Err != "" && !hasIgnoredFallback {
				violations = append(violations, pkg.ImportPath+": build-tag dependency load error: "+pkg.Error.Err)
				continue
			}
			if pkg.Error == nil {
				for _, de := range pkg.DepsErrors {
					if de.Err != "" {
						violations = append(violations, pkg.ImportPath+": build-tag dependency load error: "+de.Err)
					}
				}
				for _, imp := range pkg.Imports {
					depSet[imp] = struct{}{}
					if !pkg.Standard {
						if _, inMod := normalizeTargetPath(imp, wc); inMod || isNonStdlibImport(gorootCache, imp) {
							enqueue(imp)
						}
					}
				}
				for _, dep := range pkg.Deps {
					depSet[dep] = struct{}{}
				}
			}
			if hasIgnoredFallback {
				root, oerr := os.OpenRoot(pkg.Dir)
				if oerr != nil {
					violations = append(violations, pkg.ImportPath+": build-tag dependency load error: "+oerr.Error())
					continue
				}
				var parsed parsedDirInfo
				var perr error
				_, isLocal := resolveLoadedPkgRelDir(pkg, wc, rootDir)
				if pkg.Error == nil {
					parsed, perr = parseNamedGoFiles(root, ".", ignoredProdFiles, !isLocal)
				} else {
					parsed, perr = parseNonIgnoreDirImports(root, ".", !isLocal)
				}
				_ = root.Close()
				if perr != nil {
					violations = append(violations, pkg.ImportPath+": build-tag dependency load error: "+perr.Error())
					continue
				}
				if pkg.Error != nil && pkg.Error.Err != "" && !parsed.hasNonIgnoreProd {
					violations = append(violations, pkg.ImportPath+": build-tag dependency load error: "+pkg.Error.Err)
					continue
				}
				for _, subImp := range parsed.imports {
					if pkg.Standard {
						subImp = resolveStdlibVendorImport(ctx, rootDir, &gorootCache, subImp)
					}
					depSet[subImp] = struct{}{}
					enqueue(subImp)
				}
			}
		}
	}

	depsByImport = make(map[string][]string, len(importPaths))
	for _, rootImp := range importPaths {
		seen := make(map[string]bool)
		closure := make(map[string]struct{})
		work := []string{rootImp}
		seen[rootImp] = true
		for len(work) > 0 {
			cur := work[0]
			work = work[1:]
			for dep := range directGraph[cur] {
				closure[dep] = struct{}{}
				if !seen[dep] {
					seen[dep] = true
					work = append(work, dep)
				}
			}
		}
		depsByImport[rootImp] = slices.Sorted(maps.Keys(closure))
	}
	return depsByImport, violations, nil
}

func hasNestedGoMod(root *os.Root, relDir string) bool {
	info, err := root.Lstat(relDir + "/go.mod")
	return err == nil && info.Mode().IsRegular()
}

func dirHasProdGoFiles(root *os.Root, relDir string) bool {
	found := false
	_ = fs.WalkDir(root.FS(), relDir, func(rel string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return fs.SkipAll
		}
		if d.IsDir() {
			if rel != relDir && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "testdata" || d.Name() == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

type treeScanResult struct {
	nestedMods   []string
	skippedGoMod []string
	prodDirs     []string
	violations   []string
}

func scanTreeStructure(rootDir string, explicitSkip map[string]bool, wc workspaceConfig) (treeScanResult, error) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return treeScanResult{}, fmt.Errorf("open root %s: %w", rootDir, err)
	}
	defer func() { _ = root.Close() }()

	defaultSkipNames := map[string]bool{
		".git":     true,
		"testdata": true,
		"vendor":   true,
	}
	nestedSet := make(map[string]bool)
	goModSeen := make(map[string]bool)
	prodDirSet := make(map[string]bool)
	var violations []string

	walkErr := fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "." {
			return nil
		}
		name := d.Name()
		if defaultSkipNames[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if explicitSkip[relSlash] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if wc.matchesIgnoredDir(relSlash) {
			if d.IsDir() {
				if dirHasProdGoFiles(root, relSlash) {
					goModSeen[relSlash] = true
				}
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			violations = append(violations, relSlash+": symlink not allowed inside analyzed package tree")
			return nil
		}
		if d.IsDir() && hasNestedGoMod(root, relSlash) {
			if wc.modDirs[relSlash] {
				return nil
			}
			nestedSet[relSlash] = true
			return fs.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			prodDirSet[path.Dir(relSlash)] = true
		}
		return nil
	})
	if walkErr != nil {
		return treeScanResult{}, fmt.Errorf("walk %s: %w", rootDir, walkErr)
	}

	var res treeScanResult
	res.violations = violations
	for nm := range nestedSet {
		res.nestedMods = append(res.nestedMods, nm)
	}
	for gm := range goModSeen {
		res.skippedGoMod = append(res.skippedGoMod, gm)
	}
	for pd := range prodDirSet {
		res.prodDirs = append(res.prodDirs, pd)
	}
	slices.Sort(res.nestedMods)
	slices.Sort(res.skippedGoMod)
	slices.Sort(res.prodDirs)
	return res, nil
}

// commentStartsLine reports whether pos in src has only spaces or tabs before it on its line,
// matching go/build's rule that `/* */ //go:build ignore` is not a build directive.
func commentStartsLine(fset *token.FileSet, pos token.Pos, src []byte) bool {
	tf := fset.File(pos)
	if tf == nil {
		return false
	}
	off := tf.Offset(pos)
	if off < 0 || off > len(src) {
		return false
	}
	lineStart := off
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	for i := lineStart; i < off; i++ {
		if src[i] != ' ' && src[i] != '\t' && src[i] != '\r' {
			return false
		}
	}
	return true
}

type triBool uint8

const (
	triFalse triBool = iota
	triTrue
	triMaybe
)

var standardBuildTags = map[string]bool{
	// Standard GOOS values.
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true,
	"hurd": true, "illumos": true, "ios": true, "js": true, "linux": true,
	"netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true,
	"windows": true, "zos": true,
	// Standard GOARCH values.
	"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true,
	"mips": true, "mips64": true, "mips64le": true, "mipsle": true,
	"ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true, "wasm": true,
	// Standard platform and compiler tags.
	"unix": true, "cgo": true, "gc": true, "gccgo": true,
}

func isStandardBuildTag(tag string) bool {
	if standardBuildTags[tag] {
		return true
	}
	if rest, ok := strings.CutPrefix(tag, "go1."); ok && rest != "" {
		for _, r := range rest {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	return false
}

func evalDefaultTargetTri(expr constraint.Expr) triBool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		if isStandardBuildTag(e.Tag) {
			return triMaybe
		}
		return triFalse
	case *constraint.NotExpr:
		switch evalDefaultTargetTri(e.X) {
		case triFalse:
			return triTrue
		case triTrue:
			return triFalse
		default:
			return triMaybe
		}
	case *constraint.AndExpr:
		a, b := evalDefaultTargetTri(e.X), evalDefaultTargetTri(e.Y)
		if a == triFalse || b == triFalse {
			return triFalse
		}
		if a == triTrue && b == triTrue {
			return triTrue
		}
		return triMaybe
	case *constraint.OrExpr:
		a, b := evalDefaultTargetTri(e.X), evalDefaultTargetTri(e.Y)
		if a == triTrue || b == triTrue {
			return triTrue
		}
		if a == triFalse && b == triFalse {
			return triFalse
		}
		return triMaybe
	default:
		return triMaybe
	}
}

// fileBuildConstraint extracts the effective build constraint expression for f following
// go/build placement rules (//go:build takes precedence over legacy // +build lines).
func fileBuildConstraint(fset *token.FileSet, f *ast.File, src []byte) (expr constraint.Expr, parseErr bool) {
	var goBuildExpr constraint.Expr
	var hasGoBuild bool
	var plusExpr constraint.Expr
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			continue
		}
		for _, c := range cg.List {
			if !strings.HasPrefix(c.Text, "//") || !commentStartsLine(fset, c.Pos(), src) {
				continue
			}
			if constraint.IsGoBuild(c.Text) {
				parsed, err := constraint.Parse(c.Text)
				if err != nil {
					parseErr = true
					continue
				}
				goBuildExpr = parsed
				hasGoBuild = true
			} else if constraint.IsPlusBuild(c.Text) && cg != f.Doc {
				parsed, err := constraint.Parse(c.Text)
				if err != nil {
					parseErr = true
					continue
				}
				if plusExpr == nil {
					plusExpr = parsed
				} else {
					plusExpr = &constraint.AndExpr{X: plusExpr, Y: parsed}
				}
			}
		}
	}
	if hasGoBuild {
		return goBuildExpr, parseErr
	}
	return plusExpr, parseErr
}

// isBuildIgnoreFile reports whether f carries a real //go:build ignore (or // +build ignore) directive
// before the package clause following go/build placement rules (line-start comments, and blank line
// before package for legacy // +build).
func isBuildIgnoreFile(fset *token.FileSet, f *ast.File, src []byte) bool {
	expr, _ := fileBuildConstraint(fset, f, src)
	return isIgnoreExpr(expr)
}

func isIgnoreExpr(expr constraint.Expr) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return e.Tag == "ignore"
	case *constraint.AndExpr:
		return isIgnoreExpr(e.X) || isIgnoreExpr(e.Y)
	default:
		return false
	}
}

func isDefaultTargetSatisfiable(fset *token.FileSet, f *ast.File, src []byte) bool {
	expr, parseErr := fileBuildConstraint(fset, f, src)
	if parseErr || expr == nil {
		return true
	}
	return evalDefaultTargetTri(expr) != triFalse
}

type parsedDirInfo struct {
	hasNonIgnoreProd bool
	imports          []string
	synopsis         string
}

func parseNamedGoFiles(root *os.Root, relDir string, filenames []string, defaultBuildOnly bool) (parsedDirInfo, error) {
	fset := token.NewFileSet()
	impSet := make(map[string]bool)
	var files []*ast.File
	pkgName := ""
	hasNonIgnore := false

	for _, name := range filenames {
		relFile := name
		if relDir != "." {
			relFile = relDir + "/" + name
		}
		info, lerr := root.Lstat(relFile)
		if lerr != nil {
			return parsedDirInfo{}, fmt.Errorf("stat %s: %w", relFile, lerr)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return parsedDirInfo{}, fmt.Errorf("symlinked Go file %s is not permitted", relFile)
		}
		if !info.Mode().IsRegular() {
			return parsedDirInfo{}, fmt.Errorf("non-regular Go file %s is not permitted", relFile)
		}
		f, oerr := root.Open(relFile)
		if oerr != nil {
			return parsedDirInfo{}, oerr
		}
		data, rerr := io.ReadAll(io.LimitReader(f, maxGoSourceBytes+1))
		_ = f.Close()
		if rerr != nil {
			return parsedDirInfo{}, rerr
		}
		if len(data) > maxGoSourceBytes {
			return parsedDirInfo{}, fmt.Errorf("%s exceeded %d bytes", relFile, maxGoSourceBytes)
		}
		parsed, perr := parser.ParseFile(fset, relFile, data, parser.ImportsOnly|parser.ParseComments)
		if perr != nil {
			return parsedDirInfo{}, fmt.Errorf("parse %s: %w", relFile, perr)
		}
		if isBuildIgnoreFile(fset, parsed, data) {
			continue
		}
		if defaultBuildOnly && !isDefaultTargetSatisfiable(fset, parsed, data) {
			continue
		}
		hasNonIgnore = true
		if pkgName == "" && parsed.Name != nil {
			pkgName = parsed.Name.Name
		}
		files = append(files, parsed)
		for _, imp := range parsed.Imports {
			if unq, uerr := strconv.Unquote(imp.Path.Value); uerr == nil && unq != "" {
				impSet[unq] = true
			}
		}
	}

	var syn string
	if len(files) > 0 && pkgName != "" {
		if p, derr := doc.NewFromFiles(fset, files, pkgName, doc.AllDecls); derr == nil {
			syn = cleanGoDocSynopsis(p.Synopsis(p.Doc))
		}
	}
	var imports []string
	for imp := range impSet {
		imports = append(imports, imp)
	}
	slices.Sort(imports)
	return parsedDirInfo{
		hasNonIgnoreProd: hasNonIgnore,
		imports:          imports,
		synopsis:         syn,
	}, nil
}

// parseNonIgnoreDirImports parses imports of all non-`_test.go` `.go` files in relDir whose
// build constraints are not literally `//go:build ignore`, catching imports behind non-active
// GOOS/GOARCH/custom build tags as well as packages whose files are all behind non-active tags.
func parseNonIgnoreDirImports(root *os.Root, relDir string, defaultBuildOnly bool) (parsedDirInfo, error) {
	entries, err := fs.ReadDir(root.FS(), relDir)
	if err != nil {
		return parsedDirInfo{}, err
	}
	var filenames []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		filenames = append(filenames, name)
	}
	return parseNamedGoFiles(root, relDir, filenames, defaultBuildOnly)
}

func resolveRootDir(override, sinkRoot string) string {
	chosen := ""
	switch {
	case strings.TrimSpace(override) != "":
		chosen = strings.TrimSpace(override)
	case sinkRoot != "":
		chosen = sinkRoot
	default:
		if wd, err := os.Getwd(); err == nil {
			cur := wd
			for {
				if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
					chosen = cur
					break
				}
				parent := filepath.Dir(cur)
				if parent == cur {
					break
				}
				cur = parent
			}
		}
	}
	if chosen == "" {
		chosen = "."
	}
	if abs, err := filepath.Abs(chosen); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			return resolved
		}
		return abs
	}
	return chosen
}

func resolveLoadedPkgRelDir(pkg goListPkg, wc workspaceConfig, rootDir string) (relDir string, inModule bool) {
	if rel, ok := normalizeTargetPath(pkg.ImportPath, wc); ok {
		return rel, true
	}
	if pkg.Dir != "" {
		if rel, err := filepath.Rel(rootDir, pkg.Dir); err == nil {
			slashed := filepath.ToSlash(rel)
			if slashed == "." {
				return ".", true
			}
			if slashed != ".." && !strings.HasPrefix(slashed, "../") {
				return slashed, true
			}
		}
	}
	return "", false
}

func isUnderAnyDir(relPkg string, dirs map[string]bool) bool {
	if relPkg == "." {
		return false
	}
	for d := range dirs {
		if relPkg == d || strings.HasPrefix(relPkg, d+"/") {
			return true
		}
	}
	return false
}

func isUnderAnySlice(relPkg string, dirs []string) bool {
	if relPkg == "." {
		return false
	}
	for _, d := range dirs {
		if relPkg == d || strings.HasPrefix(relPkg, d+"/") {
			return true
		}
	}
	return false
}
