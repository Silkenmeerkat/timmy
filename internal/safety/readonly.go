// Package safety holds static checks that enforce Timmy's safety rules.
//
// ScanReadOnly enforces safety rule 2: scout code may not declare or call
// anything whose name starts with a mutating verb.
package safety

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// mutatingVerbs are API verbs that change cloud or cluster state.
var mutatingVerbs = []string{
	"Delete", "Put", "Create", "Modify", "Update", "Terminate", "Stop",
	"Reboot", "Patch", "Apply", "Replace", "Evict", "Remove",
}

// Violation is one forbidden declaration or call.
type Violation struct {
	File string
	Line int
	What string // "interface method" or "call"
	Name string
	Verb string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s:%d: %s %s (mutating verb %s)", v.File, v.Line, v.What, v.Name, v.Verb)
}

// mutatingVerb returns the verb name starts with, as a whole word, or "".
func mutatingVerb(name string) string {
	for _, verb := range mutatingVerbs {
		rest, ok := strings.CutPrefix(name, verb)
		if !ok {
			continue
		}
		if r := []rune(rest); len(r) == 0 || !unicode.IsLower(r[0]) {
			return verb
		}
	}
	return ""
}

// ScanReadOnly parses every non-test Go file under root and reports interface
// methods and selector calls named with a mutating verb. Calls on standard
// library packages (strings.Replace) are ignored.
func ScanReadOnly(root string) ([]Violation, error) {
	var out []Violation
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		v, err := scanFile(path)
		out = append(out, v...)
		return err
	})
	return out, err
}

func scanFile(path string) ([]Violation, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("safety: %w", err)
	}
	stdlib := stdlibImports(f)
	var out []Violation
	report := func(pos token.Pos, what, name string) {
		if verb := mutatingVerb(name); verb != "" {
			out = append(out, Violation{File: filepath.ToSlash(path), Line: fset.Position(pos).Line, What: what, Name: name, Verb: verb})
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				for _, name := range m.Names { // embedded interfaces have no names
					report(name.Pos(), "interface method", name.Name)
				}
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, isIdent := sel.X.(*ast.Ident); isIdent && stdlib[pkg.Name] {
				return true
			}
			report(sel.Sel.Pos(), "call", sel.Sel.Name)
		}
		return true
	})
	return out, nil
}

// stdlibImports returns the local names of standard-library imports
// (import paths whose first element has no dot).
func stdlibImports(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value) // the parser guarantees a valid literal
		first, _, _ := strings.Cut(path, "/")
		if strings.Contains(first, ".") {
			continue
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = true
	}
	return names
}
