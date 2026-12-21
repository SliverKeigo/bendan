package fix

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

type visitFn func(node ast.Node) ast.Visitor

func (fn visitFn) Visit(node ast.Node) ast.Visitor {
	return fn(node)
}

// collectReferences collects selector expressions for unimported packages in
// deterministic first-appearance order. Only colliding stdlib basenames need
// per-symbol maps; unique stdlib basenames only track presence.
func collectReferences(f *ast.File, occur map[string]struct{}) (map[string]map[string]bool, []string) {
	refs := make(map[string]map[string]bool)
	seen := make(map[string]struct{})
	var order []string

	var visitor visitFn
	visitor = func(node ast.Node) ast.Visitor {
		if node == nil {
			return visitor
		}
		if v, ok := node.(*ast.SelectorExpr); ok {
			if xident, ok := v.X.(*ast.Ident); ok && xident.Obj == nil && ast.IsExported(v.Sel.Name) {
				pkgName := xident.Name
				if _, imported := occur[pkgName]; imported {
					return visitor
				}
				if _, exists := seen[pkgName]; !exists {
					seen[pkgName] = struct{}{}
					order = append(order, pkgName)
				}
				if _, collides := collidingStdlib[pkgName]; collides {
					r := refs[pkgName]
					if r == nil {
						r = make(map[string]bool)
						refs[pkgName] = r
					}
					r[v.Sel.Name] = true
				}
			}
		}
		return visitor
	}
	ast.Walk(visitor, f)
	return refs, order
}

func match(left string, right map[string]bool) string {
	if pkg, ok := uniqueStdlib[left]; ok {
		if right != nil && len(right) == 0 {
			return ""
		}
		return pkg
	}
	candidates, ok := collidingStdlib[left]
	if !ok {
		return ""
	}
	bestPath := ""
	bestScore := 0
	for _, cand := range candidates {
		score := 0
		for sym := range right {
			if _, exists := cand.symbols[sym]; exists {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestPath = cand.path
		}
	}
	return bestPath
}

func Imports(code string) string {
	f, err := parser.ParseFile(token.NewFileSet(), "", code, 0)
	if err != nil {
		return ""
	}

	occur := make(map[string]struct{}, len(f.Imports))
	for _, i := range f.Imports {
		if i.Name != nil {
			occur[i.Name.Name] = struct{}{}
		} else if u, err := strconv.Unquote(i.Path.Value); err == nil {
			occur[path.Base(u)] = struct{}{}
		}
	}

	refs, order := collectReferences(f, occur)
	var buf strings.Builder
	for _, left := range order {
		if s := match(left, refs[left]); s != "" {
			buf.WriteString(`import"`)
			buf.WriteString(s)
			buf.WriteString(`";`)
		}
	}
	return buf.String()
}
