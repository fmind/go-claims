package runner

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

var outerTMethodHints = map[string]string{
	"ArtifactDir": "c.ArtifactDir",
	"Attr":        "c.Record",
	"Chdir":       "c.Chdir",
	"Cleanup":     "c.Cleanup",
	"Context":     "c.Context",
	"Error":       "c.Error",
	"Errorf":      "c.Errorf",
	"Fail":        "c.Fail",
	"FailNow":     "c.FailNow",
	"Fatal":       "c.Fatal",
	"Fatalf":      "c.Fatalf",
	"Helper":      "c.Helper",
	"Log":         "c.Log or c.Note",
	"Logf":        "c.Logf or c.Note",
	"Name":        "c.Name",
	"Output":      "c.Output",
	"Parallel":    "c.Parallel",
	"Run":         "c.Case or c.Step",
	"Setenv":      "c.Setenv",
	"Skip":        "c.Skip",
	"SkipNow":     "c.SkipNow",
	"Skipf":       "c.Skipf",
	"TempDir":     "c.TempDir",
}

type outerVarKind uint8

const (
	outerVarNone outerVarKind = iota
	outerVarTesting
	outerVarCaptured
)

type outerVar struct {
	kind     outerVarKind
	captured string // method name when kind == outerVarCaptured
}

type hygieneScope struct {
	parent *hygieneScope
	vars   map[string]outerVar
}

func newHygieneScope(parent *hygieneScope) *hygieneScope {
	return &hygieneScope{parent: parent, vars: make(map[string]outerVar)}
}

func mergeOuterVar(prev, next outerVar) outerVar {
	if next.kind == outerVarTesting {
		return next
	}
	if prev.kind == outerVarNone && next.kind != outerVarNone {
		return next
	}
	return prev
}

func (s *hygieneScope) declare(name string, v outerVar) {
	if name == "" || name == "_" {
		return
	}
	if prev, exists := s.vars[name]; exists {
		// Same-scope redeclaration (e.g. `t, ok := m[0]`) cannot erase an active
		// outer testing or captured taint; child scopes still shadow cleanly.
		s.vars[name] = mergeOuterVar(prev, v)
		return
	}
	s.vars[name] = v
}

func (s *hygieneScope) assign(name string, v outerVar) {
	if name == "" || name == "_" {
		return
	}
	for cur := s; cur != nil; cur = cur.parent {
		if prev, ok := cur.vars[name]; ok {
			// Keep taint monotonic along outerVarNone < outerVarCaptured < outerVarTesting
			// so control-flow-insensitive assignments cannot drop or downgrade taint.
			cur.vars[name] = mergeOuterVar(prev, v)
			return
		}
	}
	s.vars[name] = v
}

func (s *hygieneScope) lookup(name string) (outerVar, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if v, ok := cur.vars[name]; ok {
			return v, true
		}
	}
	return outerVar{}, false
}

type hygieneAliases struct {
	claimsC    map[string]bool
	tVal       map[string]bool
	tPtr       map[string]bool
	tb         map[string]bool
	typeDefs   map[string]ast.Expr
	typeParams map[string][]string
}

func newHygieneAliases() *hygieneAliases {
	return &hygieneAliases{
		claimsC:    make(map[string]bool),
		tVal:       make(map[string]bool),
		tPtr:       make(map[string]bool),
		tb:         make(map[string]bool),
		typeDefs:   make(map[string]ast.Expr),
		typeParams: make(map[string][]string),
	}
}

type hygieneFile struct {
	fset           *token.FileSet
	pkg            string
	file           *ast.File
	testingAliases map[string]bool
	dotTesting     bool
	claimsAliases  map[string]bool
	dotClaims      bool
}

func verifyClaimTestHygiene(basePkgs map[string]goListPackage, overlay map[string]string, claimPackages []string, res StreamResult) error {
	fset := token.NewFileSet()
	for _, pkg := range slices.Sorted(maps.Keys(basePkgs)) {
		info := basePkgs[pkg]
		files := make([]string, 0, len(info.TestGoFiles)+len(info.XTestGoFiles))
		files = append(files, info.TestGoFiles...)
		files = append(files, info.XTestGoFiles...)
		if !slices.ContainsFunc(files, sanitize.IsClaimTestFilename) {
			continue
		}
		byFile, err := collectPackageTestFuncs(fset, info.Dir, files, overlay)
		if err != nil {
			return fmt.Errorf("inspect claim tests in %s: %w", pkg, err)
		}
		emitted := res.EmittedTopTests[pkg]
		for _, name := range files {
			if !sanitize.IsClaimTestFilename(name) {
				continue
			}
			for _, tname := range byFile[name] {
				if _, ok := emitted[tname]; !ok {
					return fmt.Errorf("%s in %s: top-level %s emitted no claim event (move non-claim tests out of claim_*_test.go or run via Module.Test/Section.Test)", name, pkg, tname)
				}
			}
		}
	}

	claimSet := make(map[string]bool, len(claimPackages))
	for _, p := range claimPackages {
		claimSet[p] = true
	}

	for _, pkg := range slices.Sorted(maps.Keys(basePkgs)) {
		info := basePkgs[pkg]
		var filesToCheck []string
		if claimSet[pkg] {
			filesToCheck = append(filesToCheck, info.TestGoFiles...)
			filesToCheck = append(filesToCheck, info.XTestGoFiles...)
		}
		if pkg != model.ModulePath && slices.Contains(info.Deps, model.ModulePath) {
			filesToCheck = append(filesToCheck, info.GoFiles...)
		}
		if len(filesToCheck) == 0 {
			continue
		}
		if err := auditPackageHygieneFiles(fset, pkg, info.Dir, filesToCheck, overlay); err != nil {
			return err
		}
	}
	return nil
}

func parseHygieneFile(fset *token.FileSet, pkg, srcPath string) (*hygieneFile, error) {
	src, err := readBoundedRegularFile(srcPath, "test file", maxTestSourceBytes)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseFile(fset, srcPath, src, 0)
	if err != nil {
		return nil, err
	}
	hf := &hygieneFile{
		fset:           fset,
		pkg:            pkg,
		file:           f,
		testingAliases: make(map[string]bool),
		claimsAliases:  make(map[string]bool),
	}
	for _, imp := range f.Imports {
		unquoted, uerr := strconv.Unquote(imp.Path.Value)
		if uerr != nil {
			continue
		}
		switch unquoted {
		case "testing":
			switch {
			case imp.Name == nil:
				hf.testingAliases["testing"] = true
			case imp.Name.Name == ".":
				hf.dotTesting = true
			case imp.Name.Name != "_":
				hf.testingAliases[imp.Name.Name] = true
			}
		case model.ModulePath:
			switch {
			case imp.Name == nil:
				hf.claimsAliases["claims"] = true
			case imp.Name.Name == ".":
				hf.dotClaims = true
			case imp.Name.Name != "_":
				hf.claimsAliases[imp.Name.Name] = true
			}
		}
	}
	return hf, nil
}

func auditPackageHygieneFiles(fset *token.FileSet, pkg, dir string, filenames []string, overlay map[string]string) error {
	byPkgName := make(map[string][]*hygieneFile)
	for _, name := range filenames {
		srcPath := resolveOverlayPath(filepath.Clean(filepath.Join(dir, name)), overlay)
		if srcPath == "" {
			continue
		}
		hf, err := parseHygieneFile(fset, pkg, srcPath)
		if err != nil {
			return fmt.Errorf("inspect %s in %s: %w", name, pkg, err)
		}
		byPkgName[hf.file.Name.Name] = append(byPkgName[hf.file.Name.Name], hf)
	}
	for _, pkgName := range slices.Sorted(maps.Keys(byPkgName)) {
		group := byPkgName[pkgName]
		aliases := newHygieneAliases()
		for range 8 {
			changed := false
			for _, hf := range group {
				if hf.collectPackageAliases(aliases) {
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		for _, hf := range group {
			if err := hf.walkFile(aliases); err != nil {
				return err
			}
		}
	}
	return nil
}

func unwrapExprParens(expr ast.Expr) ast.Expr {
	for {
		p, ok := expr.(*ast.ParenExpr)
		if !ok {
			return expr
		}
		expr = p.X
	}
}

func (hf *hygieneFile) isTestingTBExpr(expr ast.Expr, aliases *hygieneAliases) bool {
	switch x := unwrapExprParens(expr).(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && hf.testingAliases[id.Name] && x.Sel.Name == "TB"
	case *ast.Ident:
		return (hf.dotTesting && x.Name == "TB") || aliases.tb[x.Name]
	default:
		return false
	}
}

func (hf *hygieneFile) isTestingTValueExpr(expr ast.Expr, aliases *hygieneAliases) bool {
	switch x := unwrapExprParens(expr).(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && hf.testingAliases[id.Name] && x.Sel.Name == "T"
	case *ast.Ident:
		return (hf.dotTesting && x.Name == "T") || aliases.tVal[x.Name]
	default:
		return false
	}
}

func (hf *hygieneFile) isTestingTypeExpr(expr ast.Expr, aliases *hygieneAliases) bool {
	if expr == nil {
		return false
	}
	expr = unwrapExprParens(expr)
	if hf.isTestingTBExpr(expr, aliases) || hf.isTestingTValueExpr(expr, aliases) {
		return true
	}
	if id, ok := expr.(*ast.Ident); ok && aliases.tPtr[id.Name] {
		return true
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		return hf.isTestingTValueExpr(star.X, aliases) || hf.isTestingTBExpr(star.X, aliases)
	}
	return false
}

func (hf *hygieneFile) isClaimsCTypeExpr(expr ast.Expr, aliases *hygieneAliases) bool {
	if expr == nil {
		return false
	}
	expr = unwrapExprParens(expr)
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = unwrapExprParens(star.X)
	}
	switch x := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && hf.claimsAliases[id.Name] && x.Sel.Name == "C"
	case *ast.Ident:
		return (hf.dotClaims && x.Name == "C") || aliases.claimsC[x.Name]
	default:
		return false
	}
}

func (hf *hygieneFile) recordTypeAlias(ts *ast.TypeSpec, aliases *hygieneAliases) bool {
	if ts == nil || ts.Name.Name == "" || ts.Name.Name == "_" {
		return false
	}
	name := ts.Name.Name
	rhs := unwrapExprParens(ts.Type)
	changed := false
	if rhs != nil {
		if prev, exists := aliases.typeDefs[name]; !exists || prev != rhs {
			aliases.typeDefs[name] = rhs
			changed = true
		}
	}
	if ts.TypeParams != nil {
		var params []string
		for _, f := range ts.TypeParams.List {
			for _, p := range f.Names {
				params = append(params, p.Name)
			}
		}
		if len(params) > 0 && !slices.Equal(aliases.typeParams[name], params) {
			aliases.typeParams[name] = params
			changed = true
		}
	}
	if !ts.Assign.IsValid() {
		return changed
	}
	if hf.isClaimsCTypeExpr(rhs, aliases) && !aliases.claimsC[name] {
		aliases.claimsC[name] = true
		changed = true
	}
	if hf.isTestingTBExpr(rhs, aliases) && !aliases.tb[name] {
		aliases.tb[name] = true
		changed = true
	}
	if hf.isTestingTValueExpr(rhs, aliases) && !aliases.tVal[name] {
		aliases.tVal[name] = true
		changed = true
	}
	if id, ok := rhs.(*ast.Ident); ok && aliases.tPtr[id.Name] && !aliases.tPtr[name] {
		aliases.tPtr[name] = true
		changed = true
	}
	if star, ok := rhs.(*ast.StarExpr); ok && hf.isTestingTValueExpr(star.X, aliases) && !aliases.tPtr[name] {
		aliases.tPtr[name] = true
		changed = true
	}
	return changed
}

func (hf *hygieneFile) collectPackageAliases(aliases *hygieneAliases) bool {
	changed := false
	for _, decl := range hf.file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			if ts, ok := spec.(*ast.TypeSpec); ok && hf.recordTypeAlias(ts, aliases) {
				changed = true
			}
		}
	}
	return changed
}

func (hf *hygieneFile) funcHasClaimsC(ft *ast.FuncType, aliases *hygieneAliases) bool {
	if ft == nil || ft.Params == nil {
		return false
	}
	for _, f := range ft.Params.List {
		if hf.isClaimsCTypeExpr(f.Type, aliases) {
			return true
		}
	}
	return false
}

func (hf *hygieneFile) isAnyOrTestingConversion(expr ast.Expr, aliases *hygieneAliases) bool {
	if hf.isTestingTypeExpr(expr, aliases) {
		return true
	}
	switch x := unwrapExprParens(expr).(type) {
	case *ast.Ident:
		return x.Name == "any"
	case *ast.InterfaceType, *ast.FuncType:
		return true
	default:
		return false
	}
}

func declareFieldListShadow(fl *ast.FieldList, scope *hygieneScope) {
	if fl == nil {
		return
	}
	for _, f := range fl.List {
		for _, name := range f.Names {
			scope.declare(name.Name, outerVar{})
		}
	}
}

func (hf *hygieneFile) funcLitCapturesOuterT(lit *ast.FuncLit, scope *hygieneScope, aliases *hygieneAliases) (method string, captured bool) {
	if lit == nil || lit.Body == nil {
		return "", false
	}
	sub := newHygieneScope(scope)
	declareFieldListShadow(lit.Type.Params, sub)
	declareFieldListShadow(lit.Type.Results, sub)
	// Check whether lit.Body references any unshadowed outer testing variable or captured method.
	var found bool
	var capturedMethod string
	var walkBody func(n ast.Node, cur *hygieneScope)
	var walkComposite func(lit *ast.CompositeLit, expectedType ast.Expr, cur *hygieneScope)
	walkComposite = func(cl *ast.CompositeLit, expectedType ast.Expr, cur *hygieneScope) {
		effType := cl.Type
		if effType == nil {
			effType = expectedType
		}
		keyEltType := compositeEltType(effType, true, aliases)
		valEltType := compositeEltType(effType, false, aliases)
		for _, elt := range cl.Elts {
			if found {
				return
			}
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if shouldWalkCompositeKey(effType, kv.Key, aliases) {
					if child, isCL := unwrapExprParens(kv.Key).(*ast.CompositeLit); isCL {
						walkComposite(child, keyEltType, cur)
					} else {
						walkBody(kv.Key, cur)
					}
				}
				if child, isCL := unwrapExprParens(kv.Value).(*ast.CompositeLit); isCL {
					walkComposite(child, valEltType, cur)
				} else {
					walkBody(kv.Value, cur)
				}
				continue
			}
			if child, isCL := unwrapExprParens(elt).(*ast.CompositeLit); isCL {
				walkComposite(child, valEltType, cur)
			} else {
				walkBody(elt, cur)
			}
		}
	}
	walkBody = func(n ast.Node, cur *hygieneScope) {
		if found || n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.BlockStmt:
			inner := newHygieneScope(cur)
			for _, st := range x.List {
				walkBody(st, inner)
			}
		case *ast.IfStmt:
			inner := newHygieneScope(cur)
			walkBody(x.Init, inner)
			walkBody(x.Cond, inner)
			walkBody(x.Body, newHygieneScope(inner))
			walkBody(x.Else, newHygieneScope(inner))
		case *ast.ForStmt:
			inner := newHygieneScope(cur)
			walkBody(x.Init, inner)
			walkBody(x.Cond, inner)
			walkBody(x.Post, inner)
			walkBody(x.Body, newHygieneScope(inner))
		case *ast.RangeStmt:
			inner := newHygieneScope(cur)
			for _, lhs := range []ast.Expr{x.Key, x.Value} {
				if lhs != nil {
					if id, isID := lhs.(*ast.Ident); !isID || (x.Tok != token.DEFINE && id.Name != "_") {
						walkBody(lhs, inner)
					}
				}
			}
			walkBody(x.X, inner)
			if x.Tok == token.DEFINE {
				for _, lhs := range []ast.Expr{x.Key, x.Value} {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						inner.declare(id.Name, outerVar{})
					}
				}
			}
			walkBody(x.Body, newHygieneScope(inner))
		case *ast.SwitchStmt:
			inner := newHygieneScope(cur)
			walkBody(x.Init, inner)
			walkBody(x.Tag, inner)
			walkBody(x.Body, inner)
		case *ast.TypeSwitchStmt:
			inner := newHygieneScope(cur)
			walkBody(x.Init, inner)
			walkBody(x.Assign, inner)
			walkBody(x.Body, inner)
		case *ast.SelectStmt:
			walkBody(x.Body, newHygieneScope(cur))
		case *ast.CaseClause:
			inner := newHygieneScope(cur)
			for _, e := range x.List {
				walkBody(e, inner)
			}
			for _, st := range x.Body {
				walkBody(st, inner)
			}
		case *ast.CommClause:
			inner := newHygieneScope(cur)
			walkBody(x.Comm, inner)
			for _, st := range x.Body {
				walkBody(st, inner)
			}
		case *ast.LabeledStmt:
			walkBody(x.Stmt, cur)
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if id, isID := lhs.(*ast.Ident); !isID || (x.Tok != token.DEFINE && id.Name != "_") {
					walkBody(lhs, cur)
				}
			}
			for _, rhs := range x.Rhs {
				walkBody(rhs, cur)
			}
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						cur.declare(id.Name, outerVar{})
					}
				}
			}
		case *ast.DeclStmt:
			if gd, ok := x.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
				for _, spec := range gd.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, v := range vs.Values {
							walkBody(v, cur)
						}
						for _, name := range vs.Names {
							cur.declare(name.Name, outerVar{})
						}
					}
				}
			}
		case *ast.FuncLit:
			nested := newHygieneScope(cur)
			declareFieldListShadow(x.Type.Params, nested)
			declareFieldListShadow(x.Type.Results, nested)
			walkBody(x.Body, nested)
		case *ast.StructType, *ast.InterfaceType, *ast.FuncType:
			return
		case *ast.CompositeLit:
			walkComposite(x, nil, cur)
			return
		case *ast.SelectorExpr:
			if id, ok := unwrapExprParens(x.X).(*ast.Ident); ok {
				if v, ok := cur.lookup(id.Name); ok && v.kind == outerVarTesting {
					capturedMethod = x.Sel.Name
					found = true
					return
				}
			}
			walkBody(x.X, cur)
		case *ast.Ident:
			if v, ok := cur.lookup(x.Name); ok && v.kind != outerVarNone {
				capturedMethod = v.captured
				found = true
			}
		default:
			ast.Inspect(x, func(cn ast.Node) bool {
				if cn == x || found {
					return !found
				}
				walkBody(cn, cur)
				return false
			})
		}
	}
	walkBody(lit.Body, sub)
	return capturedMethod, found
}

func (hf *hygieneFile) inferCompositeLit(cl *ast.CompositeLit, expectedType ast.Expr, scope *hygieneScope, aliases *hygieneAliases) outerVar {
	effType := cl.Type
	if effType == nil {
		effType = expectedType
	}
	keyEltType := compositeEltType(effType, true, aliases)
	valEltType := compositeEltType(effType, false, aliases)
	for _, elt := range cl.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if shouldWalkCompositeKey(effType, kv.Key, aliases) {
				var v outerVar
				if child, isCL := unwrapExprParens(kv.Key).(*ast.CompositeLit); isCL {
					v = hf.inferCompositeLit(child, keyEltType, scope, aliases)
				} else {
					v = hf.inferOuterVar(kv.Key, scope, aliases)
				}
				if v.kind != outerVarNone {
					return outerVar{kind: outerVarCaptured, captured: v.captured}
				}
			}
			var v outerVar
			if child, isCL := unwrapExprParens(kv.Value).(*ast.CompositeLit); isCL {
				v = hf.inferCompositeLit(child, valEltType, scope, aliases)
			} else {
				v = hf.inferOuterVar(kv.Value, scope, aliases)
			}
			if v.kind != outerVarNone {
				return outerVar{kind: outerVarCaptured, captured: v.captured}
			}
			continue
		}
		var v outerVar
		if child, isCL := unwrapExprParens(elt).(*ast.CompositeLit); isCL {
			v = hf.inferCompositeLit(child, valEltType, scope, aliases)
		} else {
			v = hf.inferOuterVar(elt, scope, aliases)
		}
		if v.kind != outerVarNone {
			return outerVar{kind: outerVarCaptured, captured: v.captured}
		}
	}
	return outerVar{}
}

func (hf *hygieneFile) inferOuterVar(expr ast.Expr, scope *hygieneScope, aliases *hygieneAliases) outerVar {
	if expr == nil {
		return outerVar{}
	}
	expr = unwrapExprParens(expr)
	switch x := expr.(type) {
	case *ast.Ident:
		if v, ok := scope.lookup(x.Name); ok {
			return v
		}
	case *ast.TypeAssertExpr:
		return hf.inferOuterVar(x.X, scope, aliases)
	case *ast.IndexExpr:
		if v := hf.inferOuterVar(x.X, scope, aliases); v.kind != outerVarNone {
			return outerVar{kind: outerVarCaptured, captured: v.captured}
		}
	case *ast.SliceExpr:
		if v := hf.inferOuterVar(x.X, scope, aliases); v.kind != outerVarNone {
			return outerVar{kind: outerVarCaptured, captured: v.captured}
		}
	case *ast.StarExpr:
		if v := hf.inferOuterVar(x.X, scope, aliases); v.kind != outerVarNone {
			return outerVar{kind: outerVarCaptured, captured: v.captured}
		}
	case *ast.SelectorExpr:
		if v := hf.inferOuterVar(x.X, scope, aliases); v.kind != outerVarNone {
			if v.kind == outerVarTesting {
				if _, ok := outerTMethodHints[x.Sel.Name]; ok {
					return outerVar{kind: outerVarCaptured, captured: x.Sel.Name}
				}
			}
			return outerVar{kind: outerVarCaptured, captured: v.captured}
		}
	case *ast.CallExpr:
		if sel, ok := unwrapExprParens(x.Fun).(*ast.SelectorExpr); ok && sel.Sel.Name == "Output" {
			if hf.inferOuterVar(sel.X, scope, aliases).kind == outerVarTesting {
				return outerVar{kind: outerVarCaptured, captured: "Output"}
			}
		}
		if len(x.Args) == 1 && hf.isAnyOrTestingConversion(x.Fun, aliases) {
			if v := hf.inferOuterVar(x.Args[0], scope, aliases); v.kind != outerVarNone {
				return v
			}
		}
		if id, ok := unwrapExprParens(x.Fun).(*ast.Ident); ok && (id.Name == "append" || id.Name == "new") {
			for _, arg := range x.Args {
				if v := hf.inferOuterVar(arg, scope, aliases); v.kind != outerVarNone {
					return outerVar{kind: outerVarCaptured, captured: v.captured}
				}
			}
		}
		if fl, ok := unwrapExprParens(x.Fun).(*ast.FuncLit); ok {
			if method, captured := hf.funcLitCapturesOuterT(fl, scope, aliases); captured {
				return outerVar{kind: outerVarCaptured, captured: method}
			}
		}
	case *ast.FuncLit:
		if method, ok := hf.funcLitCapturesOuterT(x, scope, aliases); ok {
			return outerVar{kind: outerVarCaptured, captured: method}
		}
	case *ast.UnaryExpr:
		if x.Op == token.AND || x.Op == token.ARROW {
			if v := hf.inferOuterVar(x.X, scope, aliases); v.kind != outerVarNone {
				return outerVar{kind: outerVarCaptured, captured: v.captured}
			}
		}
	case *ast.CompositeLit:
		return hf.inferCompositeLit(x, nil, scope, aliases)
	}
	return outerVar{}
}

func baseIdentName(expr ast.Expr) string {
	for expr != nil {
		expr = unwrapExprParens(expr)
		switch x := expr.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			expr = x.X
		case *ast.IndexExpr:
			expr = x.X
		case *ast.SliceExpr:
			expr = x.X
		case *ast.StarExpr:
			expr = x.X
		default:
			return ""
		}
	}
	return ""
}

func (hf *hygieneFile) formatPos(pos token.Pos) (string, int) {
	p := hf.fset.Position(pos)
	return filepath.Base(p.Filename), p.Line
}

func (a *hygieneAliases) clone() *hygieneAliases {
	return &hygieneAliases{
		claimsC:    maps.Clone(a.claimsC),
		tVal:       maps.Clone(a.tVal),
		tPtr:       maps.Clone(a.tPtr),
		tb:         maps.Clone(a.tb),
		typeDefs:   maps.Clone(a.typeDefs),
		typeParams: maps.Clone(a.typeParams),
	}
}

func (hf *hygieneFile) walkFile(aliases *hygieneAliases) error {
	for _, decl := range hf.file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			fnAliases := aliases.clone()
			fnScope := newHygieneScope(nil)
			bindOuter := func(fl *ast.FieldList) {
				if fl == nil {
					return
				}
				for _, f := range fl.List {
					v := outerVar{}
					if hf.isTestingTypeExpr(f.Type, fnAliases) {
						v = outerVar{kind: outerVarTesting}
					}
					for _, name := range f.Names {
						fnScope.declare(name.Name, v)
					}
				}
			}
			bindOuter(d.Recv)
			bindOuter(d.Type.Params)
			inClaim := hf.funcHasClaimsC(d.Type, fnAliases)
			if err := hf.walkBlock(d.Body, inClaim, fnScope, fnAliases); err != nil {
				return err
			}
		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, val := range vs.Values {
					if err := hf.walkExpr(val, false, newHygieneScope(nil), aliases.clone()); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func (hf *hygieneFile) walkBlock(block *ast.BlockStmt, inClaim bool, scope *hygieneScope, aliases *hygieneAliases) error {
	if block == nil {
		return nil
	}
	for _, stmt := range block.List {
		if err := hf.walkStmt(stmt, inClaim, scope, aliases); err != nil {
			return err
		}
	}
	return nil
}

func (hf *hygieneFile) walkStmt(stmt ast.Stmt, inClaim bool, scope *hygieneScope, aliases *hygieneAliases) error {
	if stmt == nil {
		return nil
	}
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return hf.walkBlock(s, inClaim, newHygieneScope(scope), aliases)
	case *ast.AssignStmt:
		for _, lhs := range s.Lhs {
			id, isIdent := lhs.(*ast.Ident)
			checkBareIdent := false
			if isIdent && inClaim && id.Name != "_" {
				if s.Tok != token.DEFINE {
					checkBareIdent = true
				} else if existing, exists := scope.vars[id.Name]; exists && existing.kind != outerVarNone {
					checkBareIdent = true
				}
			}
			if !isIdent || checkBareIdent {
				if err := hf.walkExpr(lhs, inClaim, scope, aliases); err != nil {
					return err
				}
			}
		}
		for _, rhs := range s.Rhs {
			if err := hf.walkExpr(rhs, inClaim, scope, aliases); err != nil {
				return err
			}
		}
		isDefine := s.Tok == token.DEFINE
		var commaOKVal outerVar
		if !inClaim && len(s.Lhs) == 2 && len(s.Rhs) == 1 {
			switch rhs := unwrapExprParens(s.Rhs[0]).(type) {
			case *ast.TypeAssertExpr:
				commaOKVal = hf.inferOuterVar(rhs.X, scope, aliases)
			case *ast.IndexExpr:
				if v := hf.inferOuterVar(rhs.X, scope, aliases); v.kind != outerVarNone {
					commaOKVal = outerVar{kind: outerVarCaptured, captured: v.captured}
				}
			case *ast.UnaryExpr:
				if rhs.Op == token.ARROW {
					if v := hf.inferOuterVar(rhs.X, scope, aliases); v.kind != outerVarNone {
						commaOKVal = outerVar{kind: outerVarCaptured, captured: v.captured}
					}
				}
			}
		}
		for i, lhs := range s.Lhs {
			var v outerVar
			switch {
			case !inClaim && len(s.Lhs) == len(s.Rhs):
				v = hf.inferOuterVar(s.Rhs[i], scope, aliases)
			case !inClaim && i == 0 && commaOKVal.kind != outerVarNone:
				v = commaOKVal
			}
			id, ok := lhs.(*ast.Ident)
			if !ok {
				if !inClaim && v.kind != outerVarNone {
					if base := baseIdentName(lhs); base != "" && base != "_" {
						scope.assign(base, outerVar{kind: outerVarCaptured, captured: v.captured})
					}
				}
				continue
			}
			if id.Name == "_" {
				continue
			}
			if isDefine {
				scope.declare(id.Name, v)
			} else {
				scope.assign(id.Name, v)
			}
		}
		return nil
	case *ast.DeclStmt:
		gd, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return nil
		}
		if gd.Tok == token.TYPE {
			for _, spec := range gd.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					hf.recordTypeAlias(ts, aliases)
				}
			}
		} else if gd.Tok == token.VAR {
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, val := range vs.Values {
					if err := hf.walkExpr(val, inClaim, scope, aliases); err != nil {
						return err
					}
				}
				for i, name := range vs.Names {
					var v outerVar
					if !inClaim && i < len(vs.Values) {
						v = hf.inferOuterVar(vs.Values[i], scope, aliases)
					}
					scope.declare(name.Name, v)
				}
			}
		}
		return nil
	case *ast.ExprStmt:
		return hf.walkExpr(s.X, inClaim, scope, aliases)
	case *ast.GoStmt:
		return hf.walkExpr(s.Call, inClaim, scope, aliases)
	case *ast.DeferStmt:
		return hf.walkExpr(s.Call, inClaim, scope, aliases)
	case *ast.ReturnStmt:
		for _, r := range s.Results {
			if err := hf.walkExpr(r, inClaim, scope, aliases); err != nil {
				return err
			}
		}
		return nil
	case *ast.IfStmt:
		sub := newHygieneScope(scope)
		if err := hf.walkStmt(s.Init, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkExpr(s.Cond, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkBlock(s.Body, inClaim, newHygieneScope(sub), aliases); err != nil {
			return err
		}
		return hf.walkStmt(s.Else, inClaim, newHygieneScope(sub), aliases)
	case *ast.ForStmt:
		sub := newHygieneScope(scope)
		if err := hf.walkStmt(s.Init, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkExpr(s.Cond, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkStmt(s.Post, inClaim, sub, aliases); err != nil {
			return err
		}
		return hf.walkBlock(s.Body, inClaim, newHygieneScope(sub), aliases)
	case *ast.RangeStmt:
		sub := newHygieneScope(scope)
		for _, lhs := range []ast.Expr{s.Key, s.Value} {
			if lhs != nil {
				if id, isIdent := lhs.(*ast.Ident); !isIdent || (inClaim && s.Tok != token.DEFINE && id.Name != "_") {
					if err := hf.walkExpr(lhs, inClaim, sub, aliases); err != nil {
						return err
					}
				}
			}
		}
		if err := hf.walkExpr(s.X, inClaim, sub, aliases); err != nil {
			return err
		}
		var rangeTaint outerVar
		if !inClaim {
			if xv := hf.inferOuterVar(s.X, sub, aliases); xv.kind != outerVarNone {
				rangeTaint = outerVar{kind: outerVarCaptured, captured: xv.captured}
			}
		}
		for _, lhs := range []ast.Expr{s.Key, s.Value} {
			if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
				if s.Tok == token.DEFINE {
					sub.declare(id.Name, rangeTaint)
				} else {
					sub.assign(id.Name, rangeTaint)
				}
			}
		}
		return hf.walkBlock(s.Body, inClaim, newHygieneScope(sub), aliases)
	case *ast.SwitchStmt:
		sub := newHygieneScope(scope)
		if err := hf.walkStmt(s.Init, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkExpr(s.Tag, inClaim, sub, aliases); err != nil {
			return err
		}
		return hf.walkBlock(s.Body, inClaim, sub, aliases)
	case *ast.TypeSwitchStmt:
		sub := newHygieneScope(scope)
		if err := hf.walkStmt(s.Init, inClaim, sub, aliases); err != nil {
			return err
		}
		if err := hf.walkStmt(s.Assign, inClaim, sub, aliases); err != nil {
			return err
		}
		return hf.walkBlock(s.Body, inClaim, sub, aliases)
	case *ast.SelectStmt:
		return hf.walkBlock(s.Body, inClaim, newHygieneScope(scope), aliases)
	case *ast.CaseClause:
		sub := newHygieneScope(scope)
		for _, e := range s.List {
			if err := hf.walkExpr(e, inClaim, sub, aliases); err != nil {
				return err
			}
		}
		for _, st := range s.Body {
			if err := hf.walkStmt(st, inClaim, sub, aliases); err != nil {
				return err
			}
		}
		return nil
	case *ast.CommClause:
		sub := newHygieneScope(scope)
		if err := hf.walkStmt(s.Comm, inClaim, sub, aliases); err != nil {
			return err
		}
		for _, st := range s.Body {
			if err := hf.walkStmt(st, inClaim, sub, aliases); err != nil {
				return err
			}
		}
		return nil
	case *ast.LabeledStmt:
		return hf.walkStmt(s.Stmt, inClaim, scope, aliases)
	case *ast.SendStmt:
		if err := hf.walkExpr(s.Chan, inClaim, scope, aliases); err != nil {
			return err
		}
		if err := hf.walkExpr(s.Value, inClaim, scope, aliases); err != nil {
			return err
		}
		if !inClaim {
			if vv := hf.inferOuterVar(s.Value, scope, aliases); vv.kind != outerVarNone {
				if base := baseIdentName(s.Chan); base != "" && base != "_" {
					scope.assign(base, outerVar{kind: outerVarCaptured, captured: vv.captured})
				}
			}
		}
		return nil
	case *ast.IncDecStmt:
		return hf.walkExpr(s.X, inClaim, scope, aliases)
	default:
		return nil
	}
}

func (hf *hygieneFile) walkFuncLit(lit *ast.FuncLit, inClaim bool, scope *hygieneScope, aliases *hygieneAliases) error {
	nextInClaim := inClaim || hf.funcHasClaimsC(lit.Type, aliases)
	sub := newHygieneScope(scope)
	subAliases := aliases.clone()
	// Outside claim callbacks, testing-typed closure parameters act as outer handles that
	// nested func(c *claims.C) bodies must not capture; inside claim callbacks, redeclared
	// parameters (such as synctest.Test(c, func(t *testing.T) { ... })) legitimately shadow.
	if lit.Type.Params != nil {
		for _, f := range lit.Type.Params.List {
			v := outerVar{}
			if !inClaim && hf.isTestingTypeExpr(f.Type, subAliases) {
				v = outerVar{kind: outerVarTesting}
			}
			for _, name := range f.Names {
				sub.declare(name.Name, v)
			}
		}
	}
	declareFieldListShadow(lit.Type.Results, sub)
	return hf.walkBlock(lit.Body, nextInClaim, sub, subAliases)
}

func unwrapTypeInst(expr ast.Expr) (base ast.Expr, args []ast.Expr) {
	switch e := expr.(type) {
	case *ast.IndexExpr:
		return e.X, []ast.Expr{e.Index}
	case *ast.IndexListExpr:
		return e.X, e.Indices
	default:
		return expr, nil
	}
}

func resolveCompositeType(expr ast.Expr, aliases *hygieneAliases) ast.Expr {
	resolved, _ := resolveCompositeTypeWithArgs(expr, aliases)
	return resolved
}

func resolveCompositeTypeWithArgs(expr ast.Expr, aliases *hygieneAliases) (ast.Expr, map[string]ast.Expr) {
	var env map[string]ast.Expr
	for range 8 {
		if expr == nil {
			return nil, env
		}
		expr = unwrapExprParens(expr)
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = unwrapExprParens(star.X)
			continue
		}
		if id, ok := expr.(*ast.Ident); ok && env != nil {
			if bound, found := env[id.Name]; found {
				expr = bound
				env = nil
				continue
			}
		}
		base, args := unwrapTypeInst(expr)
		id, ok := unwrapExprParens(base).(*ast.Ident)
		if !ok || aliases == nil {
			return base, env
		}
		next, found := aliases.typeDefs[id.Name]
		if !found || next == nil {
			return base, env
		}
		if len(args) > 0 {
			params := aliases.typeParams[id.Name]
			if len(params) == len(args) {
				nextEnv := make(map[string]ast.Expr, len(params))
				for i, p := range params {
					arg := unwrapExprParens(args[i])
					if argID, isID := arg.(*ast.Ident); isID && env != nil {
						if bound, ok := env[argID.Name]; ok {
							arg = bound
						}
					}
					nextEnv[p] = arg
				}
				env = nextEnv
			} else {
				env = nil
			}
		} else {
			env = nil
		}
		expr = next
	}
	return expr, env
}

func compositeEltType(parentType ast.Expr, isMapKey bool, aliases *hygieneAliases) ast.Expr {
	resolved, env := resolveCompositeTypeWithArgs(parentType, aliases)
	var elt ast.Expr
	switch t := resolved.(type) {
	case *ast.ArrayType:
		elt = t.Elt
	case *ast.MapType:
		if isMapKey {
			elt = t.Key
		} else {
			elt = t.Value
		}
	default:
		return nil
	}
	if id, ok := unwrapExprParens(elt).(*ast.Ident); ok && env != nil {
		if bound, found := env[id.Name]; found {
			return bound
		}
	}
	return elt
}

func shouldWalkCompositeKey(effectiveType, kvKey ast.Expr, aliases *hygieneAliases) bool {
	id, bareIdent := kvKey.(*ast.Ident)
	if !bareIdent {
		return true
	}
	switch resolveCompositeType(effectiveType, aliases).(type) {
	case *ast.StructType:
		return false
	case *ast.MapType, *ast.ArrayType:
		return true
	case *ast.SelectorExpr, nil:
		// Imported struct types cannot have unexported fields, so an unexported bare key
		// on an external or unresolved composite literal must be a map/slice key variable.
		return !ast.IsExported(id.Name)
	default:
		return false
	}
}

func (hf *hygieneFile) walkCompositeLit(cl *ast.CompositeLit, expectedType ast.Expr, inClaim bool, scope *hygieneScope, aliases *hygieneAliases) error {
	effType := cl.Type
	if effType == nil {
		effType = expectedType
	}
	keyEltType := compositeEltType(effType, true, aliases)
	valEltType := compositeEltType(effType, false, aliases)
	for _, elt := range cl.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if shouldWalkCompositeKey(effType, kv.Key, aliases) {
				if child, isCL := unwrapExprParens(kv.Key).(*ast.CompositeLit); isCL {
					if err := hf.walkCompositeLit(child, keyEltType, inClaim, scope, aliases); err != nil {
						return err
					}
				} else if err := hf.walkExpr(kv.Key, inClaim, scope, aliases); err != nil {
					return err
				}
			}
			if child, isCL := unwrapExprParens(kv.Value).(*ast.CompositeLit); isCL {
				if err := hf.walkCompositeLit(child, valEltType, inClaim, scope, aliases); err != nil {
					return err
				}
			} else if err := hf.walkExpr(kv.Value, inClaim, scope, aliases); err != nil {
				return err
			}
			continue
		}
		if child, isCL := unwrapExprParens(elt).(*ast.CompositeLit); isCL {
			if err := hf.walkCompositeLit(child, valEltType, inClaim, scope, aliases); err != nil {
				return err
			}
		} else if err := hf.walkExpr(elt, inClaim, scope, aliases); err != nil {
			return err
		}
	}
	return nil
}

func (hf *hygieneFile) walkExpr(expr ast.Expr, inClaim bool, scope *hygieneScope, aliases *hygieneAliases) error {
	if expr == nil {
		return nil
	}
	var walkErr error
	ast.Inspect(expr, func(n ast.Node) bool {
		if walkErr != nil || n == nil {
			return false
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			if err := hf.walkFuncLit(x, inClaim, scope, aliases); err != nil {
				walkErr = err
			}
			return false
		case *ast.StructType, *ast.InterfaceType, *ast.FuncType:
			return false
		case *ast.CompositeLit:
			if err := hf.walkCompositeLit(x, nil, inClaim, scope, aliases); err != nil {
				walkErr = err
			}
			return false
		case *ast.SelectorExpr:
			if inClaim {
				if id, ok := unwrapExprParens(x.X).(*ast.Ident); ok {
					if v, found := scope.lookup(id.Name); found && v.kind == outerVarTesting {
						file, line := hf.formatPos(x.Pos())
						hint := outerTMethodHints[x.Sel.Name]
						if hint == "" {
							hint = "c." + x.Sel.Name
						}
						walkErr = fmt.Errorf("%s:%d in %s: direct outer %s.%s access inside claim body bypasses lifecycle/scrubbing; use %s", file, line, hf.pkg, id.Name, x.Sel.Name, hint)
						return false
					}
				}
			}
			if err := hf.walkExpr(x.X, inClaim, scope, aliases); err != nil {
				walkErr = err
			}
			return false
		case *ast.Ident:
			if !inClaim {
				return true
			}
			v, ok := scope.lookup(x.Name)
			if !ok {
				return true
			}
			switch v.kind {
			case outerVarNone:
			case outerVarTesting:
				file, line := hf.formatPos(x.Pos())
				walkErr = fmt.Errorf("%s:%d in %s: outer %s reference inside claim body bypasses lifecycle/scrubbing; pass c (*claims.C) instead", file, line, hf.pkg, x.Name)
				return false
			case outerVarCaptured:
				file, line := hf.formatPos(x.Pos())
				if v.captured == "" {
					walkErr = fmt.Errorf("%s:%d in %s: value capturing outer testing handle inside claim body bypasses lifecycle/scrubbing; pass c (*claims.C) instead", file, line, hf.pkg)
					return false
				}
				hint := outerTMethodHints[v.captured]
				if hint == "" {
					hint = "c." + v.captured
				}
				walkErr = fmt.Errorf("%s:%d in %s: captured outer testing.%s reference inside claim body bypasses lifecycle/scrubbing; use %s", file, line, hf.pkg, v.captured, hint)
				return false
			}
		}
		return true
	})
	return walkErr
}
