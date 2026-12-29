package claims_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const archModulePath = "github.com/fmind/go-claims"

var archSkipDirs = map[string]bool{
	".git":     true,
	"claims":   true,
	"docs":     true,
	"skills":   true,
	"testdata": true,
	"tools":    true,
}

func classifyClaimsLayer(rel string) (int, bool) {
	switch rel {
	case "internal/sanitize":
		return 0, true
	case "internal/model":
		return 1, true
	case ".", "internal/render", "internal/runner", "internal/storage":
		return 2, true
	case "report":
		return 3, true
	case "internal/cli":
		return 4, true
	case "cmd/go-claims":
		return 5, true
	default:
		return 0, false
	}
}

func walkClaimsProdGo(t *testing.T, mode parser.Mode, fn func(relPath, relDir string, file *ast.File)) {
	t.Helper()
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != "." && (archSkipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel := filepath.ToSlash(p)
		dir := filepath.ToSlash(filepath.Dir(p))
		file, parseErr := parser.ParseFile(fset, p, nil, mode)
		if parseErr != nil {
			return parseErr
		}
		fn(rel, dir, file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPackageImportDAG(t *testing.T) {
	t.Parallel()
	var violations []string
	walkClaimsProdGo(t, parser.ImportsOnly, func(relPath, relDir string, file *ast.File) {
		srcLayer, ok := classifyClaimsLayer(relDir)
		if !ok {
			violations = append(violations, relPath+": unclassified package "+relDir)
			return
		}
		for _, imp := range file.Imports {
			raw, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				violations = append(violations, relPath+": bad import "+imp.Path.Value)
				continue
			}
			if relDir == "." && raw == "os/exec" {
				violations = append(violations, relPath+": root authoring SDK must not import os/exec")
				continue
			}
			var dstRel string
			switch {
			case raw == archModulePath:
				dstRel = "."
			case strings.HasPrefix(raw, archModulePath+"/"):
				dstRel = strings.TrimPrefix(raw, archModulePath+"/")
			default:
				if strings.Contains(raw, ".") {
					violations = append(violations, relPath+": zero-dependency policy forbids external import "+raw)
				}
				continue
			}
			dstLayer, ok := classifyClaimsLayer(dstRel)
			if !ok {
				violations = append(violations, relPath+": unclassified import "+dstRel)
				continue
			}
			if dstLayer > srcLayer || (dstLayer == srcLayer && dstRel != relDir) {
				violations = append(violations, relPath+": forbidden layer edge "+relDir+" -> "+dstRel)
			}
		}
	})
	if len(violations) > 0 {
		t.Fatalf("architecture DAG violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestNoOSExitOrInitInLibrary(t *testing.T) {
	t.Parallel()
	var violations []string
	walkClaimsProdGo(t, 0, func(relPath, relDir string, file *ast.File) {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				violations = append(violations, relPath+": forbidden func init()")
			}
		}
		if relDir == "cmd/go-claims" {
			return
		}
		osAliases := map[string]bool{}
		for _, imp := range file.Imports {
			raw, err := strconv.Unquote(imp.Path.Value)
			if err != nil || raw != "os" {
				continue
			}
			alias := "os"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			if alias != "_" && alias != "." {
				osAliases[alias] = true
			}
		}
		if len(osAliases) == 0 {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Exit" {
				return true
			}
			if ident, ok := sel.X.(*ast.Ident); ok && osAliases[ident.Name] {
				violations = append(violations, relPath+": forbidden "+ident.Name+".Exit call")
			}
			return true
		})
	})
	if len(violations) > 0 {
		t.Fatalf("policy violations:\n%s", strings.Join(violations, "\n"))
	}
}
