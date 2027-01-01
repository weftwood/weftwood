package compiler

import (
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"
)

// A request to a page can call the server functions of the islands that the page
// can render, and no others: the layouts of the page decide who may call them. A
// file of a page behind a login can also declare something harmless that a public
// page uses. So this follows single declarations, not files as islandGraph does
// for the code of islands, where too much is only slower. Where it cannot follow an
// island, the calls of that island fail, which shows at the first try.

// declName is a declaration of a package. A method belongs to its type.
type declName struct {
	pkg  *islandPackage
	name string
}

// declCode is what the code of a declaration mentions.
type declCode struct {
	uses  map[declName]bool
	sets  map[declName]bool // variables that it assigns to
	flows []declFlow
}

// declFlow is a statement that can put an island in a variable of a package.
type declFlow struct {
	uses map[declName]bool
	sets map[declName]bool
	runs bool // by itself, when the app starts
}

// declPlace is a declaration in one file, also one that has no name, as init.
type declPlace struct {
	file *islandFile
	name string
}

// reachableCalls returns the server functions of the islands that the declarations
// of a route file with this prefix lead to. files are those that the route needs.
func reachableCalls(start *islandFile, prefix string, files map[*islandFile]bool) []serverCall {
	if !slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(f *islandFile) bool { return len(f.calls) > 0 }) {
		return nil
	}
	// A page that uses a variable can render what the app puts in it, such as the
	// islands that init functions register.
	fills := make(map[declName][]declFlow)
	for file := range files {
		for _, code := range file.read() {
			for _, flow := range code.flows {
				into := maps.Clone(flow.sets)
				for use := range flow.uses {
					if !flow.runs {
						break
					}
					if use.pkg.isVar(use.name) {
						into[use] = true
					}
					for _, other := range use.pkg.decls[use.name] {
						if files[other] && other.read()[use.name] != nil {
							maps.Copy(into, other.read()[use.name].sets)
						}
					}
				}
				for v := range into {
					fills[v] = append(fills[v], flow)
				}
			}
		}
	}

	var calls []serverCall
	seen := make(map[declPlace]bool)
	var queue []declPlace
	add := func(at declPlace) {
		if files[at.file] && !seen[at] {
			seen[at] = true
			queue = append(queue, at)
		}
	}
	// Other route files cannot use these names, so the rest is for them. A private
	// helper counts only if one of these uses it.
	for name := range start.read() {
		if strings.HasPrefix(name, prefix) && !strings.HasPrefix(name, start.prefix) {
			add(declPlace{start, name})
		}
	}
	var follow func(uses map[declName]bool)
	followed := make(map[declName]bool)
	follow = func(uses map[declName]bool) {
		for use := range uses {
			if followed[use] {
				continue
			}
			followed[use] = true
			for _, file := range use.pkg.decls[use.name] {
				add(declPlace{file, use.name})
			}
			for _, flow := range fills[use] {
				follow(flow.uses)
			}
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		calls = append(calls, at.file.calls[at.name]...)
		if code := at.file.read()[at.name]; code != nil {
			follow(code.uses)
		}
	}
	return sortCalls(calls)
}

func (p *islandPackage) isVar(name string) bool {
	return slices.ContainsFunc(p.decls[name], func(file *islandFile) bool {
		obj := file.syntax.Scope.Objects[name]
		return obj != nil && obj.Kind == ast.Var
	})
}

// read finds what each declaration of a linked file mentions.
func (file *islandFile) read() map[string]*declCode {
	if file.code != nil {
		return file.code
	}
	file.code = make(map[string]*declCode)
	unresolved := make(map[*ast.Ident]bool)
	for _, id := range file.syntax.Unresolved {
		unresolved[id] = true
	}
	// names returns the declarations that an expression can stand for.
	names := func(expr ast.Node) []declName {
		var found []declName
		switch expr := expr.(type) {
		case *ast.Ident:
			if file.declares(expr) {
				return []declName{{file.pkg, expr.Name}}
			}
			if unresolved[expr] {
				for _, pkg := range file.scopes {
					if len(pkg.decls[expr.Name]) > 0 {
						found = append(found, declName{pkg, expr.Name})
					}
				}
			}
		case *ast.SelectorExpr:
			if x, ok := expr.X.(*ast.Ident); ok && x.Obj == nil && file.imports[x.Name] != nil {
				found = append(found, declName{file.imports[x.Name], expr.Sel.Name})
			}
		}
		return found
	}
	// look returns what code mentions and what it assigns to.
	look := func(code ast.Node) (uses, sets map[declName]bool) {
		uses, sets = make(map[declName]bool), make(map[declName]bool)
		ast.Inspect(code, func(n ast.Node) bool {
			for _, name := range names(n) {
				uses[name] = true
			}
			if assign, ok := n.(*ast.AssignStmt); ok && assign.Tok != token.DEFINE {
				for _, to := range assign.Lhs {
					for _, name := range names(assigned(to, names)) {
						sets[name] = true
					}
				}
			}
			return true
		})
		return uses, sets
	}
	for _, decl := range file.syntax.Decls {
		for _, d := range declared(decl) {
			code := file.code[d.name]
			if code == nil {
				code = &declCode{uses: make(map[declName]bool), sets: make(map[declName]bool)}
				file.code[d.name] = code
			}
			uses, sets := look(d.node)
			maps.Copy(code.uses, uses)
			maps.Copy(code.sets, sets)
			body, _ := d.node.(*ast.BlockStmt)
			switch {
			case body != nil && d.name == "init":
				for _, statement := range body.List {
					uses, sets := look(statement)
					code.flows = append(code.flows, declFlow{uses, sets, true})
				}
			case body != nil:
				ast.Inspect(body, func(n ast.Node) bool {
					if assign, ok := n.(*ast.AssignStmt); ok {
						if uses, sets := look(assign); len(sets) > 0 {
							code.flows = append(code.flows, declFlow{uses, sets, false})
						}
					}
					return true
				})
			case d.name == "_":
				code.flows = append(code.flows, declFlow{uses, sets, true})
			}
		}
	}
	return file.code
}

// assigned returns the variable in the target of an assignment, such as panels in
// panels["admin"].Body = body.
func assigned(expr ast.Expr, names func(ast.Node) []declName) ast.Expr {
	for {
		switch e := expr.(type) {
		case *ast.IndexExpr:
			expr = e.X
		case *ast.StarExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.SelectorExpr:
			if len(names(e)) > 0 { // a variable of another package
				return e
			}
			expr = e.X
		default:
			return expr
		}
	}
}
