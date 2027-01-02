// Package packages verifies Go production package dependency DAGs, layers,
// direct/transitive import bans, and external dependency boundaries with zero
// external dependencies.
//
// Separating package analysis from the root [github.com/fmind/go-claims] SDK
// keeps core test binaries free of go/parser and os/exec. Use [Check] inside
// claim tests to verify a [Spec] and emit grounded Mermaid package diagrams,
// or call [Analyze] standalone without a [*claims.C] handle.
package packages

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

func computeTransitiveDeps(seenPkgs map[string]bool, directDeps, internalAdj map[string]map[string]bool) map[string]map[string]bool {
	out := make(map[string]map[string]bool, len(seenPkgs))
	for pkg := range seenPkgs {
		visited := make(map[string]bool)
		deps := make(map[string]bool)
		queue := []string{pkg}
		visited[pkg] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for imp := range directDeps[cur] {
				deps[imp] = true
			}
			for next := range internalAdj[cur] {
				if !visited[next] {
					visited[next] = true
					queue = append(queue, next)
				}
			}
		}
		out[pkg] = deps
	}
	return out
}

func normalizeTargetPath(impPath string, wc workspaceConfig) (rel string, inMod bool) {
	for _, m := range wc.modules {
		if impPath == m.modPath {
			return m.relDir, true
		}
		if suffix, ok := strings.CutPrefix(impPath, m.modPath+"/"); ok {
			if m.relDir == "." {
				return suffix, true
			}
			return m.relDir + "/" + suffix, true
		}
	}
	return impPath, false
}

type pkgEntry struct {
	doc            string
	imports        map[string]bool
	activeImports  map[string]bool
	deps           map[string]bool
	inactiveExtern []string
}

type layerPattern struct {
	pattern   string
	prefix    string
	isSubtree bool
	level     int
	name      string
}

type validatedSpec struct {
	cleanGroup        string
	title             string
	rootDir           string
	goroot            string
	workspace         workspaceConfig
	hasLayers         bool
	exactLayers       map[string]layerPattern
	subtreeLayers     []layerPattern
	forbidAllExternal bool
	scopedForbidExt   []string
	hasExternalPolicy bool
	explicitSkip      map[string]bool
	declaredSkipDirs  []string
	ignorePkgs        map[string]bool
	declaredIgnored   []string
}

func (vs validatedSpec) classifyPackage(relDir string) (level int, layerName, matchedPattern string, ok bool) {
	if lp, exact := vs.exactLayers[relDir]; exact {
		return lp.level, lp.name, lp.pattern, true
	}
	bestLen := -1
	var best layerPattern
	for _, lp := range vs.subtreeLayers {
		if relDir == lp.prefix || strings.HasPrefix(relDir, lp.prefix+"/") {
			if len(lp.prefix) > bestLen {
				bestLen = len(lp.prefix)
				best = lp
			}
		}
	}
	if bestLen >= 0 {
		return best.level, best.name, best.pattern, true
	}
	return 0, "", "", false
}

func validateAndPrepareSpec(ctx context.Context, caller, modSlug, sinkRoot string, requireGroup bool, spec Spec) (validatedSpec, error) {
	if len(spec.Layers) == 0 && len(spec.LayerExceptions) == 0 && len(spec.AllowOnlyEdges) == 0 && len(spec.ForbidImports) == 0 && len(spec.ForbidDeps) == 0 && len(spec.ForbidExternal) == 0 && len(spec.AllowExternal) == 0 {
		return validatedSpec{}, fmt.Errorf("%s: declare at least one layer or policy rule", caller)
	}
	if len(spec.LayerExceptions) > 0 && len(spec.Layers) == 0 {
		return validatedSpec{}, fmt.Errorf("%s: LayerExceptions requires Layers; use AllowOnlyEdges when Layers is empty", caller)
	}
	if len(spec.AllowOnlyEdges) > 0 && len(spec.Layers) > 0 {
		return validatedSpec{}, fmt.Errorf("%s: cannot combine AllowOnlyEdges with Layers; use LayerExceptions for targeted layer exceptions", caller)
	}
	forbidAllExt, scopedForbidExt, err := validateForbidExternalRules(caller, spec.ForbidExternal)
	if err != nil {
		return validatedSpec{}, err
	}
	if forbidAllExt && len(spec.AllowExternal) > 0 {
		return validatedSpec{}, fmt.Errorf("%s: cannot combine whole-module ForbidExternal with AllowExternal; scope ForbidExternal to specific packages or use AllowExternal alone", caller)
	}
	if err := validateEdgeRules(caller, "LayerExceptions", spec.LayerExceptions, true, false); err != nil {
		return validatedSpec{}, err
	}
	if err := validateEdgeRules(caller, "AllowOnlyEdges", spec.AllowOnlyEdges, true, false); err != nil {
		return validatedSpec{}, err
	}
	if err := validateEdgeRules(caller, "ForbidImports", spec.ForbidImports, false, true); err != nil {
		return validatedSpec{}, err
	}
	if err := validateEdgeRules(caller, "ForbidDeps", spec.ForbidDeps, false, true); err != nil {
		return validatedSpec{}, err
	}
	if err := validateAllowExternalRules(caller, spec.AllowExternal); err != nil {
		return validatedSpec{}, err
	}

	cleanGroup := ""
	if requireGroup {
		cleanGroup, err = sanitize.SanitizeDiagramGroup(spec.Group, modSlug)
		if err != nil {
			return validatedSpec{}, fmt.Errorf("%s: %w", caller, err)
		}
	}

	rootDir := resolveRootDir(spec.RootDir, sinkRoot)
	wc, merr := loadWorkspaceConfig(ctx, rootDir)
	if merr != nil {
		return validatedSpec{}, fmt.Errorf("%s: %w", caller, merr)
	}

	exactLayers := make(map[string]layerPattern)
	seenSubtree := make(map[string]layerPattern)
	var subtreeLayers []layerPattern
	for _, layer := range spec.Layers {
		if len(layer.Packages) == 0 {
			return validatedSpec{}, fmt.Errorf("%s: layer %d (%q) must declare at least one package", caller, layer.Level, layer.Name)
		}
		for _, p := range layer.Packages {
			norm, isSubtree, perr := validateLayerPackagePattern(p)
			if perr != nil {
				return validatedSpec{}, fmt.Errorf("%s: layer %d (%q): %w", caller, layer.Level, layer.Name, perr)
			}
			if !isSubtree {
				if prev, dup := exactLayers[norm]; dup && prev.level != layer.Level {
					return validatedSpec{}, fmt.Errorf("%s: package %q assigned to both layer %d and %d", caller, norm, prev.level, layer.Level)
				}
				exactLayers[norm] = layerPattern{pattern: norm, level: layer.Level, name: layer.Name}
				continue
			}
			prefix := strings.TrimSuffix(norm, "/...")
			if prev, dup := seenSubtree[prefix]; dup {
				if prev.level != layer.Level {
					return validatedSpec{}, fmt.Errorf("%s: subtree %q assigned to both layer %d and %d", caller, norm, prev.level, layer.Level)
				}
				continue
			}
			lp := layerPattern{pattern: norm, prefix: prefix, isSubtree: true, level: layer.Level, name: layer.Name}
			seenSubtree[prefix] = lp
			subtreeLayers = append(subtreeLayers, lp)
		}
	}

	explicitSkip := make(map[string]bool, len(spec.SkipDirs))
	var declaredSkipDirs []string
	for _, d := range spec.SkipDirs {
		clean, serr := validateExactPackagePath("SkipDirs", d, false)
		if serr != nil {
			return validatedSpec{}, fmt.Errorf("%s: %w", caller, serr)
		}
		if !explicitSkip[clean] {
			explicitSkip[clean] = true
			declaredSkipDirs = append(declaredSkipDirs, clean)
		}
	}

	ignorePkgs := make(map[string]bool, len(spec.IgnorePackages))
	var declaredIgnored []string
	for _, p := range spec.IgnorePackages {
		clean, ierr := validateExactPackagePath("IgnorePackages", p, true)
		if ierr != nil {
			return validatedSpec{}, fmt.Errorf("%s: %w", caller, ierr)
		}
		if !ignorePkgs[clean] {
			ignorePkgs[clean] = true
			declaredIgnored = append(declaredIgnored, clean)
		}
	}

	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = "Package Architecture"
	}
	return validatedSpec{
		cleanGroup:        cleanGroup,
		title:             title,
		rootDir:           rootDir,
		goroot:            resolveGOROOT(ctx, rootDir),
		workspace:         wc,
		hasLayers:         len(spec.Layers) > 0,
		exactLayers:       exactLayers,
		subtreeLayers:     subtreeLayers,
		forbidAllExternal: forbidAllExt,
		scopedForbidExt:   scopedForbidExt,
		hasExternalPolicy: len(spec.ForbidExternal) > 0 || len(spec.AllowExternal) > 0,
		explicitSkip:      explicitSkip,
		declaredSkipDirs:  declaredSkipDirs,
		ignorePkgs:        ignorePkgs,
		declaredIgnored:   declaredIgnored,
	}, nil
}

func collectPackageEntries(ctx context.Context, vs validatedSpec, spec Spec) (map[string]*pkgEntry, treeScanResult, map[string]bool, []string, error) {
	scan, scanErr := scanTreeStructure(vs.rootDir, vs.explicitSkip, vs.workspace)
	if scanErr != nil {
		return nil, treeScanResult{}, nil, nil, scanErr
	}
	violations := scan.violations
	matchedIgnored := make(map[string]bool, len(vs.ignorePkgs))

	loaded, loadErr := listGoPackages(ctx, vs.rootDir, vs.workspace, vs.explicitSkip)
	if loadErr != nil {
		return nil, treeScanResult{}, nil, nil, fmt.Errorf("load packages in %s: %w", vs.rootDir, loadErr)
	}

	entries := make(map[string]*pkgEntry)
	ensureEntry := func(relDir string) *pkgEntry {
		e, ok := entries[relDir]
		if !ok {
			e = &pkgEntry{
				imports:       make(map[string]bool),
				activeImports: make(map[string]bool),
				deps:          make(map[string]bool),
			}
			entries[relDir] = e
		}
		return e
	}

	for _, pkg := range loaded {
		relDir, inModule := resolveLoadedPkgRelDir(pkg, vs.workspace, vs.rootDir)
		if inModule && (vs.ignorePkgs[relDir] || isUnderAnyDir(relDir, vs.explicitSkip) || vs.workspace.matchesIgnoredPackage(relDir)) {
			if vs.ignorePkgs[relDir] && len(pkg.GoFiles) > 0 {
				matchedIgnored[relDir] = true
			}
			continue
		}
		if pkg.Error != nil && pkg.Error.Err != "" {
			label := relDir
			if label == "" {
				label = pkg.ImportPath
			}
			violations = append(violations, label+": load error: "+pkg.Error.Err)
			continue
		}
		if !inModule || len(pkg.GoFiles) == 0 {
			continue
		}
		for _, de := range pkg.DepsErrors {
			if de.Err != "" {
				violations = append(violations, relDir+": dependency load error: "+de.Err)
			}
		}
		e := ensureEntry(relDir)
		if e.doc == "" {
			e.doc = cleanGoDocSynopsis(pkg.Doc)
		}
		for _, imp := range pkg.Imports {
			e.imports[imp] = true
			e.activeImports[imp] = true
			e.deps[imp] = true
		}
		for _, dep := range pkg.Deps {
			e.deps[dep] = true
		}
	}

	// Parse imports across all non-ignore production .go files (including non-active build tags).
	rootHandle, err := os.OpenRoot(vs.rootDir)
	if err != nil {
		return nil, treeScanResult{}, nil, nil, fmt.Errorf("open root %s: %w", vs.rootDir, err)
	}
	defer func() { _ = rootHandle.Close() }()

	for _, relDir := range scan.prodDirs {
		if isUnderAnyDir(relDir, vs.explicitSkip) || vs.workspace.matchesIgnoredPackage(relDir) {
			continue
		}
		if vs.ignorePkgs[relDir] {
			if !matchedIgnored[relDir] {
				if parsed, perr := parseNonIgnoreDirImports(rootHandle, relDir, false); perr == nil && parsed.hasNonIgnoreProd {
					matchedIgnored[relDir] = true
				}
			}
			continue
		}
		parsed, perr := parseNonIgnoreDirImports(rootHandle, relDir, false)
		if perr != nil {
			violations = append(violations, relDir+": load error: "+perr.Error())
			continue
		}
		if !parsed.hasNonIgnoreProd {
			continue
		}
		e := ensureEntry(relDir)
		if e.doc == "" && parsed.synopsis != "" {
			e.doc = parsed.synopsis
		}
		for _, imp := range parsed.imports {
			e.imports[imp] = true
			e.deps[imp] = true
		}
	}

	constrainedForbidDeps, constrainedForbidExt := collectConstrainedDirs(entries, vs, spec)
	inactiveImports := make(map[string]struct{})
	for _, relDir := range slices.Sorted(maps.Keys(entries)) {
		inDeps := constrainedForbidDeps[relDir]
		inExt := constrainedForbidExt[relDir]
		if !inDeps && !inExt {
			continue
		}
		e := entries[relDir]
		for _, imp := range slices.Sorted(maps.Keys(e.imports)) {
			if imp == "C" {
				continue
			}
			dstRel, inMod := normalizeTargetPath(imp, vs.workspace)
			isActive := e.activeImports[imp]
			isNestedOrIgnored := isUnderAnySlice(dstRel, scan.nestedMods) || vs.ignorePkgs[dstRel]
			switch {
			case inDeps && ((!isActive && (!inMod || isNestedOrIgnored)) ||
				(isActive && ((!inMod && isNonStdlibImport(vs.goroot, imp)) || isNestedOrIgnored))):
				e.inactiveExtern = append(e.inactiveExtern, imp)
				inactiveImports[imp] = struct{}{}
			case inExt && ((inMod && vs.ignorePkgs[dstRel]) || isUnderAnySlice(dstRel, scan.nestedMods)):
				e.inactiveExtern = append(e.inactiveExtern, imp)
				inactiveImports[imp] = struct{}{}
			}
		}
	}

	if len(inactiveImports) > 0 {
		depsByImp, depViolations, derr := listImportDeps(ctx, vs.rootDir, vs.goroot, vs.workspace, slices.Sorted(maps.Keys(inactiveImports)))
		if derr != nil {
			return nil, treeScanResult{}, nil, nil, fmt.Errorf("resolve build-tag imports in %s: %w", vs.rootDir, derr)
		}
		violations = append(violations, depViolations...)
		for _, e := range entries {
			for _, imp := range e.inactiveExtern {
				for _, dep := range depsByImp[imp] {
					e.deps[dep] = true
				}
			}
		}
	}

	return entries, scan, matchedIgnored, violations, nil
}

func collectConstrainedDirs(entries map[string]*pkgEntry, vs validatedSpec, spec Spec) (forbidDeps, forbidExt map[string]bool) {
	needForbidDeps := len(spec.ForbidDeps) > 0
	needForbidExt := vs.forbidAllExternal || len(vs.scopedForbidExt) > 0
	if !needForbidDeps && !needForbidExt {
		return nil, nil
	}
	internalAdj := make(map[string]map[string]bool, len(entries))
	for relDir, e := range entries {
		for imp := range e.imports {
			dstRel, inMod := normalizeTargetPath(imp, vs.workspace)
			if !inMod || dstRel == relDir {
				continue
			}
			if _, ok := entries[dstRel]; !ok {
				continue
			}
			if internalAdj[relDir] == nil {
				internalAdj[relDir] = make(map[string]bool)
			}
			internalAdj[relDir][dstRel] = true
		}
	}
	expand := func(seeds []string) map[string]bool {
		if len(seeds) == 0 {
			return nil
		}
		reached := make(map[string]bool, len(seeds))
		queue := make([]string, 0, len(seeds))
		for _, s := range seeds {
			if !reached[s] {
				reached[s] = true
				queue = append(queue, s)
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for next := range internalAdj[cur] {
				if !reached[next] {
					reached[next] = true
					queue = append(queue, next)
				}
			}
		}
		return reached
	}
	if needForbidDeps {
		var seeds []string
		for relDir := range entries {
			for _, r := range spec.ForbidDeps {
				if matchesRuleSource(r, relDir) {
					seeds = append(seeds, relDir)
					break
				}
			}
		}
		forbidDeps = expand(seeds)
	}
	if needForbidExt {
		var seeds []string
		for relDir := range entries {
			if vs.forbidAllExternal || matchesAnyPathPattern(vs.scopedForbidExt, relDir) {
				seeds = append(seeds, relDir)
			}
		}
		forbidExt = expand(seeds)
	}
	return forbidDeps, forbidExt
}

type evaluatedGraph struct {
	seenPkgs   map[string]bool
	pkgInfoMap map[string]model.PackageInfo
	adj        map[string]map[string]bool
	extAdj     map[string]map[string]bool
	violations []string
}

func evaluatePackagePolicies(entries map[string]*pkgEntry, scan treeScanResult, matchedIgnored map[string]bool, baseViolations []string, vs validatedSpec, spec Spec) evaluatedGraph {
	violations := append([]string(nil), baseViolations...)
	seenPkgs := make(map[string]bool)
	pkgInfoMap := make(map[string]model.PackageInfo)
	adj := make(map[string]map[string]bool)
	extAdj := make(map[string]map[string]bool)
	directDeps := make(map[string]map[string]bool)
	matchedLayerPatterns := make(map[string]bool)
	pkgLayerOf := make(map[string]int, len(entries))

	for _, relDir := range slices.Sorted(maps.Keys(entries)) {
		e := entries[relDir]
		var srcLayer int
		var srcLayerName string
		if vs.hasLayers {
			var matchedPat string
			var ok bool
			srcLayer, srcLayerName, matchedPat, ok = vs.classifyPackage(relDir)
			if !ok {
				violations = append(violations, relDir+": unclassified package "+relDir)
				continue
			}
			matchedLayerPatterns[matchedPat] = true
			pkgLayerOf[relDir] = srcLayer
		}
		seenPkgs[relDir] = true
		pkgInfoMap[relDir] = model.PackageInfo{
			Description: e.doc,
			Layer:       srcLayer,
			LayerName:   srcLayerName,
			Path:        relDir,
		}
		directDeps[relDir] = e.deps
	}

	for _, relDir := range slices.Sorted(maps.Keys(seenPkgs)) {
		e := entries[relDir]
		srcLayer := pkgLayerOf[relDir]
		for _, impPath := range slices.Sorted(maps.Keys(e.imports)) {
			if matchesEdgeRule(spec.ForbidImports, relDir, impPath) {
				violations = append(violations, relDir+": forbidden import "+relDir+" -> "+impPath)
				continue
			}
			dstRel, inMod := normalizeTargetPath(impPath, vs.workspace)
			if !inMod {
				if isNonStdlibImport(vs.goroot, impPath) {
					if vs.forbidAllExternal || matchesAnyPathPattern(vs.scopedForbidExt, relDir) {
						violations = append(violations, relDir+": forbidden external import "+impPath)
					} else if len(spec.AllowExternal) > 0 && !matchesExternalRule(spec.AllowExternal, relDir, impPath) {
						violations = append(violations, relDir+": disallowed external import "+relDir+" -> "+impPath)
					}
					if vs.hasExternalPolicy {
						if extAdj[relDir] == nil {
							extAdj[relDir] = make(map[string]bool)
						}
						extAdj[relDir][impPath] = true
					}
				}
				continue
			}
			if matchesEdgeRule(spec.ForbidImports, relDir, dstRel) {
				violations = append(violations, relDir+": forbidden import "+relDir+" -> "+dstRel)
				continue
			}
			// Nested modules under the same module prefix are treated as external dependencies
			// before layer/edge classification runs so AllowExternal works cleanly alongside Layers.
			if isUnderAnySlice(dstRel, scan.nestedMods) {
				if vs.ignorePkgs[dstRel] {
					matchedIgnored[dstRel] = true
					continue
				}
				if vs.forbidAllExternal || matchesAnyPathPattern(vs.scopedForbidExt, relDir) {
					violations = append(violations, relDir+": forbidden nested-module import "+impPath)
				} else if len(spec.AllowExternal) == 0 || !matchesExternalRule(spec.AllowExternal, relDir, impPath) {
					violations = append(violations, relDir+": disallowed nested-module import "+relDir+" -> "+impPath+" (add to AllowExternal or IgnorePackages)")
				} else if vs.hasExternalPolicy {
					if extAdj[relDir] == nil {
						extAdj[relDir] = make(map[string]bool)
					}
					extAdj[relDir][impPath] = true
				}
				continue
			}
			if vs.ignorePkgs[dstRel] {
				matchedIgnored[dstRel] = true
				continue
			}
			if vs.hasLayers {
				dstLayer, ok := pkgLayerOf[dstRel]
				if !ok {
					violations = append(violations, relDir+": unclassified import "+dstRel)
					continue
				}
				if dstRel != relDir && !matchesEdgeRule(spec.LayerExceptions, relDir, dstRel) {
					if dstLayer > srcLayer || (!spec.AllowPeerImports && dstLayer == srcLayer) {
						violations = append(violations, relDir+": forbidden layer edge "+relDir+" -> "+dstRel)
					}
				}
			} else if len(spec.AllowOnlyEdges) > 0 && dstRel != relDir && !matchesEdgeRule(spec.AllowOnlyEdges, relDir, dstRel) {
				violations = append(violations, relDir+": disallowed package edge "+relDir+" -> "+dstRel)
			}
			if dstRel != relDir {
				if adj[relDir] == nil {
					adj[relDir] = make(map[string]bool)
				}
				adj[relDir][dstRel] = true
			}
		}
	}

	if vs.hasLayers {
		for pkg := range vs.exactLayers {
			if !matchedLayerPatterns[pkg] && !vs.ignorePkgs[pkg] {
				violations = append(violations, pkg+": declared layer package not found")
			}
		}
		for _, lp := range vs.subtreeLayers {
			if !matchedLayerPatterns[lp.pattern] {
				violations = append(violations, lp.pattern+": declared layer subtree matched zero packages")
			}
		}
	}
	// Fail closed whenever any production package imports an omitted same-module-prefix path
	// (go.mod ignored dir, SkipDirs, _hidden, or testdata).
	for src, dsts := range adj {
		for dst := range dsts {
			if seenPkgs[dst] || vs.ignorePkgs[dst] {
				continue
			}
			if vs.workspace.matchesIgnoredPackage(dst) || isUnderAnyDir(dst, vs.explicitSkip) {
				violations = append(violations, src+": imports skipped/ignored package "+dst+" (add to IgnorePackages or remove skip)")
				continue
			}
			violations = append(violations, src+": imports unaudited package "+dst+" outside ./... scan (add to IgnorePackages or move out of hidden/testdata dir)")
		}
	}

	for _, normPat := range vs.scopedForbidExt {
		matched := false
		for pkg := range seenPkgs {
			if matchesPathPattern(normPat, pkg) {
				matched = true
				break
			}
		}
		if !matched {
			violations = append(violations, fmt.Sprintf("ForbidExternal pattern %q matched zero packages", normPat))
		}
	}
	for _, ign := range vs.declaredIgnored {
		if !matchedIgnored[ign] {
			violations = append(violations, fmt.Sprintf("IgnorePackages entry %q matched zero packages", ign))
		}
	}
	checkExceptPatterns := func(kind string, rules []EdgeRule) {
		for _, r := range rules {
			for _, rawEx := range r.Except {
				normEx := normRulePath(rawEx)
				matched := false
				for pkg := range seenPkgs {
					if matchesPathPattern(normEx, pkg) {
						matched = true
						break
					}
				}
				if !matched {
					violations = append(violations, fmt.Sprintf("%s Except pattern %q matched zero packages", kind, normEx))
				}
			}
		}
	}
	checkExceptPatterns("ForbidImports", spec.ForbidImports)
	checkExceptPatterns("ForbidDeps", spec.ForbidDeps)
	checkExceptPatterns("AllowExternal", spec.AllowExternal)
	// Enforce transitive ForbidDeps and ForbidExternal across active go-list Deps, build-tag import deps, and internal closure.
	if len(spec.ForbidDeps) > 0 || vs.forbidAllExternal || len(vs.scopedForbidExt) > 0 {
		allDeps := computeTransitiveDeps(seenPkgs, directDeps, adj)
		for _, src := range slices.Sorted(maps.Keys(allDeps)) {
			forbidExt := vs.forbidAllExternal || matchesAnyPathPattern(vs.scopedForbidExt, src)
			for _, dep := range slices.Sorted(maps.Keys(allDeps[src])) {
				depRel, inMod := normalizeTargetPath(dep, vs.workspace)
				if inMod && depRel == src {
					continue
				}
				if len(spec.ForbidDeps) > 0 && (matchesEdgeRule(spec.ForbidDeps, src, dep) || (inMod && matchesEdgeRule(spec.ForbidDeps, src, depRel))) {
					display := dep
					if inMod {
						display = depRel
					}
					violations = append(violations, src+": forbidden transitive dependency "+src+" -> "+display)
				}
				if forbidExt && !entries[src].imports[dep] {
					if !inMod && isNonStdlibImport(vs.goroot, dep) {
						violations = append(violations, src+": forbidden transitive external dependency "+src+" -> "+dep)
					} else if inMod && isUnderAnySlice(depRel, scan.nestedMods) && !vs.ignorePkgs[depRel] {
						violations = append(violations, src+": forbidden transitive nested-module dependency "+src+" -> "+dep)
					}
				}
			}
		}
	}

	return evaluatedGraph{
		seenPkgs:   seenPkgs,
		pkgInfoMap: pkgInfoMap,
		adj:        adj,
		extAdj:     extAdj,
		violations: violations,
	}
}

func buildPackagesFact(ev evaluatedGraph, scan treeScanResult, vs validatedSpec, spec Spec) (model.PackagesFact, error) {
	if len(ev.seenPkgs) == 0 {
		return model.PackagesFact{}, fmt.Errorf("discovered zero Go packages under %s", vs.rootDir)
	}
	if len(ev.seenPkgs) > sanitize.MaxLayerPackages {
		return model.PackagesFact{}, fmt.Errorf("discovered %d packages, exceeding limit %d", len(ev.seenPkgs), sanitize.MaxLayerPackages)
	}

	pkgRecords := make([]model.PackageInfo, 0, len(ev.seenPkgs))
	diagramPkgs := make([]string, 0, len(ev.seenPkgs))
	for pkgPath, info := range ev.pkgInfoMap {
		diagramPkgs = append(diagramPkgs, pkgPath)
		pkgRecords = append(pkgRecords, info)
	}
	slices.SortFunc(pkgRecords, func(a, b model.PackageInfo) int {
		if d := cmp.Compare(b.Layer, a.Layer); d != 0 {
			return d
		}
		return cmp.Compare(a.Path, b.Path)
	})

	cmpPackageEdge := func(a, b model.PackageEdge) int {
		if d := cmp.Compare(a.From, b.From); d != 0 {
			return d
		}
		return cmp.Compare(a.To, b.To)
	}
	var directEdges []model.PackageEdge
	for _, src := range diagramPkgs {
		for dst := range ev.adj[src] {
			if !ev.seenPkgs[dst] {
				continue
			}
			directEdges = append(directEdges, model.PackageEdge{From: src, To: dst})
		}
	}
	slices.SortFunc(directEdges, cmpPackageEdge)
	if len(directEdges) > sanitize.MaxPackageEdges {
		return model.PackagesFact{}, fmt.Errorf("discovered %d internal import edges, exceeding limit %d", len(directEdges), sanitize.MaxPackageEdges)
	}
	reducedEdges, err := model.ReducePackageEdgesAcyclic(pkgRecords, directEdges)
	if err != nil {
		return model.PackagesFact{}, err
	}

	var extDeps []model.PackageEdge
	if vs.hasExternalPolicy {
		for _, src := range diagramPkgs {
			for ext := range ev.extAdj[src] {
				extDeps = append(extDeps, model.PackageEdge{From: src, To: ext})
			}
		}
		slices.SortFunc(extDeps, cmpPackageEdge)
		if len(extDeps) > sanitize.MaxExternalDeps {
			return model.PackagesFact{}, fmt.Errorf("discovered %d external dependency edges, exceeding limit %d", len(extDeps), sanitize.MaxExternalDeps)
		}
	}

	normalizeEdgeFacts := func(rules []EdgeRule, label string) ([]model.PackageEdge, error) {
		if len(rules) == 0 {
			return nil, nil
		}
		edges := make([]model.PackageEdge, 0, len(rules))
		for _, r := range rules {
			edges = append(edges, model.PackageEdge{
				From: normRulePath(r.From),
				To:   normRulePath(r.To),
			})
		}
		slices.SortFunc(edges, cmpPackageEdge)
		edges = slices.Compact(edges)
		if len(edges) > sanitize.MaxPackageExceptions {
			return nil, fmt.Errorf("%s count %d exceeds limit %d", label, len(edges), sanitize.MaxPackageExceptions)
		}
		return edges, nil
	}
	layerExceptionFacts, err := normalizeEdgeFacts(spec.LayerExceptions, "layer exceptions")
	if err != nil {
		return model.PackagesFact{}, err
	}
	allowedEdgeFacts, err := normalizeEdgeFacts(spec.AllowOnlyEdges, "allowed edges")
	if err != nil {
		return model.PackagesFact{}, err
	}

	allSkipped := make([]string, 0, len(vs.declaredSkipDirs)+len(scan.skippedGoMod))
	allSkipped = append(allSkipped, vs.declaredSkipDirs...)
	allSkipped = append(allSkipped, scan.skippedGoMod...)
	slices.Sort(allSkipped)
	allSkipped = slices.Compact(allSkipped)
	ignored := slices.Clone(vs.declaredIgnored)
	slices.Sort(ignored)

	policies := buildVerifiedPolicies(spec, vs.forbidAllExternal, vs.scopedForbidExt, len(layerExceptionFacts))
	if len(policies) > sanitize.MaxPackagePolicies {
		return model.PackagesFact{}, fmt.Errorf("policies count %d exceeds limit %d", len(policies), sanitize.MaxPackagePolicies)
	}

	return model.PackagesFact{
		AllowedEdges:    allowedEdgeFacts,
		DirectEdges:     directEdges,
		ExternalDeps:    extDeps,
		IgnoredPackages: ignored,
		LayerExceptions: layerExceptionFacts,
		NestedModules:   scan.nestedMods,
		Packages:        pkgRecords,
		Policies:        policies,
		ReducedEdges:    reducedEdges,
		SkippedDirs:     allSkipped,
		Title:           vs.title,
	}, nil
}

func runAnalysis(ctx context.Context, vs validatedSpec, spec Spec) (model.PackagesFact, error) {
	entries, scan, matchedIgnored, baseViolations, cerr := collectPackageEntries(ctx, vs, spec)
	if cerr != nil {
		return model.PackagesFact{}, cerr
	}
	ev := evaluatePackagePolicies(entries, scan, matchedIgnored, baseViolations, vs, spec)
	if len(ev.violations) > 0 {
		slices.Sort(ev.violations)
		ev.violations = slices.Compact(ev.violations)
		return model.PackagesFact{}, fmt.Errorf("policy violations:\n%s", strings.Join(ev.violations, "\n"))
	}
	return buildPackagesFact(ev, scan, vs, spec)
}

func edgesToRules(edges []model.PackageEdge) []EdgeRule {
	if len(edges) == 0 {
		return nil
	}
	out := make([]EdgeRule, len(edges))
	for i, e := range edges {
		out[i] = EdgeRule{From: e.From, To: e.To}
	}
	return out
}

// Analyze verifies Go production package imports standalone (without *claims.C) and returns
// the verified acyclic dependency graph and policies.
func Analyze(ctx context.Context, spec Spec) (Result, error) {
	vs, err := validateAndPrepareSpec(ctx, "packages.Analyze", "", "", false, spec)
	if err != nil {
		return Result{}, err
	}
	fact, err := runAnalysis(ctx, vs, spec)
	if err != nil {
		return Result{}, err
	}
	pkgs := make([]string, len(fact.Packages))
	for i, p := range fact.Packages {
		pkgs[i] = p.Path
	}
	return Result{
		Title:           fact.Title,
		Packages:        pkgs,
		DirectEdges:     edgesToRules(fact.DirectEdges),
		ReducedEdges:    edgesToRules(fact.ReducedEdges),
		ExternalDeps:    edgesToRules(fact.ExternalDeps),
		Policies:        slices.Clone(fact.Policies),
		IgnoredPackages: slices.Clone(fact.IgnoredPackages),
		SkippedDirs:     slices.Clone(fact.SkippedDirs),
		NestedModules:   slices.Clone(fact.NestedModules),
	}, nil
}

// Check verifies Go production package imports across active and build-constrained files
// against acyclic layers, direct/transitive import rules, and external dependency boundaries,
// emitting a grounded Mermaid flowchart inside a visible claim step.
func Check(c *claims.C, spec Spec) {
	if c == nil {
		panic("packages.Check: *claims.C must not be nil")
	}
	c.Helper()
	sink := model.LookupSemanticSink(c)
	if sink == nil {
		c.Fatal("packages.Check: *claims.C must come from Module.Test or Section.Test")
		return
	}
	if sink.IsParentAfterCase() {
		c.Error("packages.Check: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}

	vs, err := validateAndPrepareSpec(c.Context(), "packages.Check", sink.ModuleSlug(), sink.RepoRoot(), true, spec)
	if err != nil {
		sink.FatalMisuse(err.Error())
		return
	}

	var fact model.PackagesFact
	passed := false
	c.Step("packages: "+vs.title, func() {
		built, berr := runAnalysis(c.Context(), vs, spec)
		if berr != nil {
			c.Fatalf("packages.Check: %v", berr)
			return
		}
		fact = built
		passed = true
	})
	if !passed {
		return
	}

	if !sink.AddPackages(model.WirePackages{
		Group:    vs.cleanGroup,
		Packages: fact,
	}) {
		sink.FatalMisuse(fmt.Sprintf("packages.Check: exceeded limit of %d package checks per claim", sanitize.MaxPackagesPerCase))
	}
}
