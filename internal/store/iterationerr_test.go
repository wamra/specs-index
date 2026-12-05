package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// iterator returns the variable of a "for v.Next()" or "for v.Scan()" loop.
func iterator(s ast.Stmt) string {
	if l, ok := s.(*ast.LabeledStmt); ok {
		s = l.Stmt
	}
	f, ok := s.(*ast.ForStmt)
	if !ok {
		return ""
	}
	c, ok := f.Cond.(*ast.CallExpr)
	if !ok || len(c.Args) != 0 {
		return ""
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Next" && sel.Sel.Name != "Scan" {
		return ""
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func callsErr(s ast.Stmt, v string) bool {
	found := false
	ast.Inspect(s, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Err" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == v {
				found = true
			}
		}
		return !found
	})
	return found
}

// A row or line loop that ends early looks like one that read everything unless
// Err is asked afterwards; a cut-off read would then be stored as the truth.
func TestEveryIterationLoopChecksItsError(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	loops := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			var list []ast.Stmt
			switch b := n.(type) {
			case *ast.BlockStmt:
				list = b.List
			case *ast.CaseClause:
				list = b.Body
			case *ast.CommClause:
				list = b.Body
			}
			for i, s := range list {
				v := iterator(s)
				if v == "" {
					continue
				}
				loops++
				ok := false
				for _, next := range list[i+1:] {
					if iterator(next) != "" {
						break
					}
					if callsErr(next, v) {
						ok = true
						break
					}
				}
				if !ok {
					t.Errorf("%s: the loop over %s is not followed by %s.Err()", fset.Position(s.Pos()), v, v)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if loops == 0 {
		t.Fatal("no iteration loop found; the walk is not reading the sources")
	}
}
