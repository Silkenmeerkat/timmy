package experiments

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

// maxLiteralLen bounds string literals in non-test source: safety rule 10
// forbids prompt text in Go, and every message here is far shorter.
const maxLiteralLen = 160

func TestNoLongStringLiteralsInGoSource(t *testing.T) {
	roots := []string{".", filepath.Join("..", "..", "skills", "drafting-chaos-experiments", "scripts")}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, perr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if perr != nil {
				t.Errorf("parse %s: %v", path, perr)
				return nil
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					if len(s) > maxLiteralLen {
						t.Errorf("%s: string literal of %d bytes; move prompt-like text into catalog.yaml or a skill", path, len(s))
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
