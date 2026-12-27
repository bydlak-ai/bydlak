package codingspec

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// changedGoFunction compares declarations rather than the replacement text:
// a body-only edit still identifies its function, and unchanged context in
// a model-supplied replacement does not trigger a search for a bystander.
func changedGoFunction(path, before, after string) string {
	if !strings.HasSuffix(path, ".go") || len(before)+len(after) > 128<<10 || before == after {
		return ""
	}
	type decl struct{ name, text string }
	declarations := func(src string) ([]decl, bool) {
		if src == "" {
			return nil, true
		}
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, path, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, false
		}
		var out []decl
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok {
				out = append(out, decl{fn.Name.Name, src[fs.PositionFor(fn.Pos(), false).Offset:fs.PositionFor(fn.End(), false).Offset]})
			}
		}
		return out, true
	}
	old, ok := declarations(before)
	if !ok {
		return ""
	}
	next, ok := declarations(after)
	if !ok {
		return ""
	}
	seen := map[decl]bool{}
	for _, d := range old {
		seen[d] = true
	}
	for _, d := range next {
		if !seen[d] {
			return d.name
		}
		delete(seen, d)
	}
	for _, d := range old {
		if seen[d] {
			return d.name
		}
	}
	return ""
}
