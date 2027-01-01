package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// rowsLoop is a loop over the rows of a form that the browser can add to and
// remove from without a request. After its rows, the page has a blank one.
type rowsLoop struct {
	list  fragment // form.Fields.Lines
	rows  fragment // Rows, after it
	index fragment // _ if the loop does not name it
	row   fragment
}

// blankNumber matches render.RowIndex and the nine numbers after it, which the
// browser replaces.
var blankNumber = regexp.MustCompile(`200000001\d`)

func isRows(n node) bool { c, ok := n.(control); return ok && c.rows != nil }

// planRows marks the loops that get a blank row, and reports whether there is one.
// If the browser could show anything else than the server would, there is none.
func planRows(prog program) bool {
	for _, c := range prog.components {
		if c.island != nil {
			continue
		}
		var names []string
		for _, param := range c.params {
			names = append(names, param.name.text)
		}
		planner := rowsPlanner{prog: prog, component: c}
		planner.nodes(c.body, names)
	}
	return programHas(prog, isRows)
}

type rowsPlanner struct {
	prog      program
	component component
}

// nodes marks the loops in a list of nodes. The markup can use names, which are
// variables of the component.
func (p *rowsPlanner) nodes(nodes []node, names []string) {
	for i, n := range nodes {
		switch n := n.(type) {
		case element:
			p.nodes(n.body, names)
		case awaitNode:
			p.nodes(n.body, append(slices.Clip(names), n.name.text))
			p.nodes(n.pending, names)
			p.nodes(n.failed, names)
		case control:
			p.control(&n, names)
			nodes[i] = n
		}
	}
}

func (p *rowsPlanner) control(c *control, names []string) {
	header := parseHeader(*c)
	names = append(slices.Clip(names), defined(header)...)
	p.nodes(c.body, names)
	if c.other != nil {
		p.control(c.other, names)
	}
	if loop := readRowsLoop(*c, header, names); loop != nil && p.uses(loop.list.text) == 1 {
		body := rowsBody{prog: p.prog, index: loop.index.text, row: loop.row.text, names: names}
		if body.single(c.body) && body.nodes(c.body, false, false) && body.removes {
			c.rows = loop
		}
	}
}

// uses counts how often the markup of the component names the rows of a list.
// Next to the loop, that can be a text such as "No lines yet", which only the
// server brings up to date.
func (p *rowsPlanner) uses(list string) int {
	want, _ := goparser.ParseExpr(list + ".Rows")
	if want == nil {
		return 0
	}
	count := 0
	inspect := func(n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && types.ExprString(sel) == types.ExprString(want) {
				count++
			}
			return true
		})
	}
	expr := func(f fragment) {
		if e, err := goparser.ParseExpr(f.text); err == nil {
			inspect(e)
		}
	}
	nodesHave(p.component.body, func(n node) bool {
		switch n := n.(type) {
		case interpolation:
			expr(n.fragment)
		case element:
			for _, a := range n.attrs {
				if a.dynamic {
					expr(a.value)
				}
			}
		case awaitNode:
			expr(n.expr)
		case control:
			if header := parseHeader(n); header != nil {
				inspect(header)
			}
		}
		return false
	})
	return count
}

const headerStart = "package p\nfunc _() {\n"

// parseHeader returns an if or for statement without its body, or nil.
func parseHeader(c control) ast.Stmt {
	if c.kind == "else" {
		return nil
	}
	src := headerStart + c.kind + " " + c.header.text + " {}\n}"
	file, err := goparser.ParseFile(token.NewFileSet(), "", src, goparser.SkipObjectResolution)
	if err != nil || len(file.Decls) != 1 {
		return nil
	}
	f, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || len(f.Body.List) != 1 {
		return nil
	}
	return f.Body.List[0]
}

// defined returns the variables that the header of a statement declares.
func defined(header ast.Stmt) []string {
	var names []string
	add := func(exprs ...ast.Expr) {
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok {
				names = append(names, id.Name)
			}
		}
	}
	var init ast.Stmt
	switch s := header.(type) {
	case *ast.RangeStmt:
		if s.Tok == token.DEFINE {
			add(s.Key, s.Value)
		}
	case *ast.IfStmt:
		init = s.Init
	case *ast.ForStmt:
		init = s.Init
	}
	if s, ok := init.(*ast.AssignStmt); ok && s.Tok == token.DEFINE {
		add(s.Lhs...)
	}
	return names
}

// readRowsLoop returns the parts of a loop such as
// for i, row := range form.Fields.Lines.Rows, or nil for any other.
func readRowsLoop(c control, header ast.Stmt, names []string) *rowsLoop {
	loop, ok := header.(*ast.RangeStmt)
	if !ok || loop.Tok != token.DEFINE {
		return nil
	}
	index, ok1 := loop.Key.(*ast.Ident)
	row, ok2 := loop.Value.(*ast.Ident)
	rows, ok3 := loop.X.(*ast.SelectorExpr)
	if !ok1 || !ok2 || !ok3 || row.Name == "_" || rows.Sel.Name != "Rows" {
		return nil
	}
	switch list := rows.X.(type) {
	case *ast.Ident:
		// The name of a package is no value.
		if !slices.Contains(names, list.Name) {
			return nil
		}
	default:
		if !isChain(list) {
			return nil
		}
	}
	part := func(n ast.Node) fragment {
		start := int(n.Pos()) - 1 - len(headerStart) - len(c.kind) - 1 // positions start at 1
		return fragment{c.header.text[start : start+int(n.End()-n.Pos())], c.header.at + start}
	}
	return &rowsLoop{list: part(rows.X), rows: part(rows.Sel), index: part(index), row: part(row)}
}

// isChain reports whether expr is only names and dots, so that evaluating it twice
// changes nothing.
func isChain(expr ast.Expr) bool {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return true
		case *ast.SelectorExpr:
			expr = e.X
		default:
			return false
		}
	}
}

// rowsBody checks the markup of one row.
type rowsBody struct {
	prog       program
	index, row string
	names      []string
	removes    bool // it has weft:remove={row}
}

// single reports whether nodes are one element that is always there.
func (r *rowsBody) single(nodes []node) bool {
	count := 0
	for _, n := range nodes {
		switch n := n.(type) {
		case literal:
			if strings.TrimSpace(string(n)) != "" {
				return false
			}
		case element:
			if n.call {
				return false
			}
			count++
		default:
			return false
		}
	}
	return count == 1
}

// nodes reports whether the browser can fill in the markup. choice says that it is
// in a <select value={...}>, and typed that it is in a <textarea>.
func (r *rowsBody) nodes(nodes []node, choice, typed bool) bool {
	for _, n := range nodes {
		ok := false
		switch n := n.(type) {
		case literal:
			ok = !blankNumber.MatchString(string(n))
		case interpolation:
			ok = n.text != "children" && r.code(n.fragment, !typed)
		case element:
			ok = r.element(n, choice, typed)
		case control:
			ok = r.control(n, choice, typed)
		}
		if !ok {
			return false
		}
	}
	return true
}

func (r *rowsBody) control(c control, choice, typed bool) bool {
	if c.rows != nil {
		return false
	}
	if c.kind != "else" {
		header := parseHeader(c)
		if header == nil || !r.keeps(header) || slices.Contains(defined(header), r.row) || !free(header, r.index) {
			return false
		}
	}
	return r.nodes(c.body, choice, typed) && (c.other == nil || r.control(*c.other, choice, typed))
}

func (r *rowsBody) element(el element, choice, typed bool) bool {
	tag := el.name.text
	if el.call && (el.load.text != "" || r.moves(tag, make(map[string]bool))) {
		return false
	}
	own := tag == "select" && el.attr("value") != nil && el.attr("value").dynamic
	for _, a := range el.attrs {
		name := a.name.text
		if !a.dynamic {
			if blankNumber.MatchString(a.value.text) {
				return false
			}
			continue
		}
		if name == removeRowAttr && strings.TrimSpace(a.value.text) == r.row {
			r.removes = true
			continue
		}
		// The server compares the value of a <select> with those of its options.
		compared := name == "value" && (own || choice)
		shown := !el.call && !compared && !booleanAttrs[name] && !rowAttrs[name] && name != formFieldAttr
		if !r.code(a.value, shown) {
			return false
		}
	}
	return r.nodes(el.body, choice || own, typed || tag == "textarea")
}

// moves reports whether a component of this file has something that starts or
// arrives in the browser. That of another package shows only there.
func (r *rowsBody) moves(name string, seen map[string]bool) bool {
	i := slices.IndexFunc(r.prog.components, func(c component) bool { return c.name.text == name })
	if i < 0 || seen[name] {
		return false
	}
	seen[name] = true
	c := r.prog.components[i]
	return c.island != nil || nodesHave(c.body, func(n node) bool {
		el, ok := n.(element)
		return isAwait(n) || isLive(n) || ok && el.call && r.moves(el.name.text, seen)
	})
}

// code checks an expression. If shown, the page has its value as it is, so that
// the number of the row can be part of it.
func (r *rowsBody) code(f fragment, shown bool) bool {
	expr, err := goparser.ParseExpr(f.text)
	if err != nil || !r.keeps(expr) {
		return false
	}
	return free(expr, r.index) || shown && (r.number(expr) || r.joined(expr))
}

// joined reports whether expr has the number of the row only as in
// "Line " + strconv.Itoa(i+1).
func (r *rowsBody) joined(expr ast.Expr) bool {
	switch e := ast.Unparen(expr).(type) {
	case *ast.BinaryExpr:
		return e.Op == token.ADD && r.joined(e.X) && r.joined(e.Y)
	case *ast.CallExpr:
		if fn, ok := e.Fun.(*ast.SelectorExpr); ok && len(e.Args) == 1 && !e.Ellipsis.IsValid() && r.number(e.Args[0]) {
			name := types.ExprString(fn)
			pkg, _, _ := strings.Cut(name, ".")
			return (name == "strconv.Itoa" || name == "fmt.Sprint") && !slices.Contains(r.names, pkg)
		}
	}
	return free(expr, r.index)
}

// number reports whether expr is i or i + N, with N from 0 to 9.
func (r *rowsBody) number(expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if sum, ok := expr.(*ast.BinaryExpr); ok && sum.Op == token.ADD {
		n, ok := sum.Y.(*ast.BasicLit)
		if !ok || n.Kind != token.INT {
			return false
		}
		if v, err := strconv.ParseInt(n.Value, 0, 64); err != nil || v > 9 {
			return false
		}
		expr = ast.Unparen(sum.X)
	}
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == r.index
}

// keeps reports whether no function in the code could have its own i or row.
func (r *rowsBody) keeps(code ast.Node) bool {
	ok := true
	ast.Inspect(code, func(n ast.Node) bool {
		if f, is := n.(*ast.FuncLit); is && !free(f, r.index, r.row) {
			ok = false
		}
		return ok
	})
	return ok
}

// free reports whether code does not have any of the names, except after a dot.
func free(code ast.Node, names ...string) bool {
	found := false
	ast.Inspect(code, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			found = found || !free(n.X, names...)
			return false
		case *ast.Ident:
			found = found || n.Name != "_" && slices.Contains(names, n.Name)
		}
		return !found
	})
	return !found
}

// rowsLoop writes a loop over the rows of a list and then, in a template for the
// browser, over a blank row. The markup is there only once, so that Go reports its
// errors once. The types of the list and its rows are unknown here, so Go decides
// whether there is a blank row.
func (g *generator) rowsLoop(c control) {
	r := c.rows
	index := "_"
	if r.index.text != "_" {
		index = g.prefix + "Index"
	}
	g.emit("{\n%[1]sList := %[2]s\n%[1]sRows := %[1]sList.%[3]s\n", g.prefix, g.mapped(r.list), g.mapped(r.rows))
	g.emit("for %[1]sBlank := false; ; %[1]sBlank = true {\n", g.prefix)
	g.emit("for %s, %s := range %s {\n", index, g.mapped(r.row), g.mapped(fragment{g.prefix + "Rows", r.list.at}))
	if index != "_" {
		g.emit("%[2]s := %[1]sRender.RowNumber(%[1]sBlank, %[1]sIndex)\n", g.prefix, g.mapped(r.index))
	}
	g.hideFields(r.row.text, c.body)
	g.nodes(c.body)
	g.flush()
	g.emit("}\n")
	if c.choices != nil {
		g.checked("%[1]sRender.CheckRows(%[1]sRows)", g.prefix)
	}
	g.emit("if %sBlank {\n", g.prefix)
	g.static.WriteString("</template>")
	g.flush()
	g.emit("break\n}\nvar %[1]sFound bool\n", g.prefix)
	g.emit("if %[1]sRows, %[1]sFound = %[1]sRender.BlankRows(%[1]sList, %[1]sRows); !%[1]sFound {\nbreak\n}\n", g.prefix)
	g.checked("%[1]sRender.OpenBlankRow(%[1]sW, %[1]sList)", g.prefix)
	g.emit("}\n}")
}
