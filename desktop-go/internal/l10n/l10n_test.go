package l10n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	cjk  = regexp.MustCompile(`[\x{3000}-\x{303f}\x{4e00}-\x{9fff}\x{ff00}-\x{ffef}]`)
	verb = regexp.MustCompile(`%[a-z]`)
)

// The shell's text is English in the code, and each has its Chinese.
func TestCatalog(t *testing.T) {
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "zh.go" {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Kind == token.STRING && cjk.MatchString(n.Value) {
					t.Errorf("%s: Chinese text in the code: %s", fset.Position(n.Pos()), n.Value)
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "T" || len(n.Args) != 1 {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "l10n" {
					return true
				}
				if lit, ok := n.Args[0].(*ast.BasicLit); ok {
					if s, _ := strconv.Unquote(lit.Value); zh[s] == "" {
						t.Errorf("%s: no Chinese for %q", fset.Position(n.Pos()), s)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for en, z := range zh {
		if a, b := verb.FindAllString(en, -1), verb.FindAllString(z, -1); !slices.Equal(a, b) {
			t.Errorf("%q has verbs %v, its Chinese %v", en, a, b)
		}
	}
}
