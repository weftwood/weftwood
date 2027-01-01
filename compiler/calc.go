package compiler

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	goparser "go/parser"
	"go/token"
	"go/types"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/weftwood/weftwood/client"
)

const (
	calcError = "WEFT0037"

	// calcAttr shows the result of a shared function on the values of a form. The
	// browser computes it again when they change.
	calcAttr = "weft:calc"

	calcHint = "weft:calc={...} takes a call of a function marked " + sharedDirective + ", such as Total(form.Values.Lines); " +
		"its arguments can be form.Values or one of its fields, the same of a row, such as row.Values, values of the page, such as data.TaxPercent, " +
		"strings, numbers, true, false, and other such calls, also of min, max and the functions of Go that shared functions can call"
)

func (p *parser) validateCalc(el *element) {
	a := el.attr(calcAttr)
	switch {
	case p.island:
		p.span(a.name, calcError, "weft:calc={...} is for forms in server-rendered components; in an island, show a computed")
	case el.name.text != "output":
		p.span(a.name, calcError, "weft:calc={...} is only supported on <output>")
	case !a.dynamic:
		p.span(a.name, calcError, "use weft:calc={Total(form.Values.Lines)}, with a function marked %s", sharedDirective)
	}
}

// withoutCalc returns the source of nodes, which starts at start, with spaces for what
// weft:calc={...} says. The browser computes that again after each change.
func withoutCalc(src string, start int, nodes []node) string {
	nodesHave(nodes, func(n node) bool {
		if el, ok := n.(element); ok && !el.call {
			if a := el.attr(calcAttr); a != nil {
				at := a.value.at - start
				src = src[:at] + strings.Repeat(" ", len(a.value.text)) + src[at+len(a.value.text):]
			}
		}
		return false
	})
	return src
}

// emptyCalc checks that an output has no content besides its result.
func (p *parser) emptyCalc(el *element) {
	for _, n := range el.body {
		if text, ok := n.(literal); !ok || strings.TrimSpace(string(text)) != "" {
			p.span(el.name, calcError, "an <output> with weft:calc={...} gets its content from the function; remove what is between the tags")
			break
		}
	}
	el.body = nil
}

// calcCode is what the browser runs for the outputs of one file: a block that sets
// a function in calcs for each of them.
type calcCode struct{ prefix, code string }

// calcForm is a form whose values an expression can use.
type calcForm struct {
	routeAction
	typ types.Type
}

// calcRow is a list of a form whose rows an expression can use.
type calcRow struct {
	calcForm
	field formField
	list  bool // the state of the list, and not of one row
}

// calcVar is a variable that an expression can use.
type calcVar struct {
	name   string
	typ    string // of a parameter
	row    *calcRow
	copied bool // it differs between rows that the browser copies
}

// calcScope is what an expression at some place of the markup can use.
type calcScope struct {
	vars  []calcVar // the innermost is the last
	code  string    // the statements around it, in Go
	depth int       // how many blocks code opens
}

func (s calcScope) find(name string) *calcVar {
	for i := range slices.Backward(s.vars) {
		if s.vars[i].name == name {
			return &s.vars[i]
		}
	}
	return nil
}

// copied returns the names of the variables that differ between copied rows.
func (s calcScope) copied() []string {
	var names []string
	for _, v := range s.vars {
		if s.find(v.name).copied {
			names = append(names, v.name)
		}
	}
	return names
}

func (s calcScope) open(code string, vars ...calcVar) calcScope {
	return calcScope{append(slices.Clip(s.vars), vars...), s.code + code + "\n", s.depth + 1}
}

// calcOutput is what an <output> with weft:calc has for the browser.
type calcOutput struct {
	id   string
	row  *fragment  // the variable of its row
	args []fragment // values of the page
}

// calcPlanner translates the weft:calc of a file.
type calcPlanner struct {
	*parser
	prefix   string
	actions  []routeAction // the forms that this file declares
	id       string
	n        int
	probes   int
	siblings bool // other files of this package can declare forms
	packages map[string]map[string]routeAction
	broken   map[*types.Func]bool // functions whose problem was reported
	params   []parameter
	types    string // that the compiler generates for the file
	out      calcOutput
	code     strings.Builder
}

// planCalc translates the outputs with weft:calc and gives them their ids. It goes
// after planIslands, so that it changes nothing in the code of islands. generated
// declares the types of parameters that are not in the source.
func (p *parser) planCalc(program *program, siblings packageReader, actions []routeAction, generated string) calcCode {
	if !programHas(*program, func(n node) bool { el, ok := n.(element); return ok && !el.call && el.attr(calcAttr) != nil }) {
		return calcCode{}
	}
	if p.refs.imp == nil {
		p.wirePackage(siblings)
	}
	_, module := findModule(filepath.Dir(absolute(p.file.Name())))
	c := &calcPlanner{
		parser: p, prefix: compilerPrefix(p.src), actions: actions,
		// Two modules can have files with the same path.
		id:       fmt.Sprintf("%x", sha256.Sum256([]byte(module+"/"+p.fileID)))[:12],
		siblings: siblings != nil && p.lineName == "", // a route file is a page of its own
		packages: make(map[string]map[string]routeAction),
		broken:   make(map[*types.Func]bool),
		types:    generated,
	}
	for _, comp := range program.components {
		if comp.island != nil {
			continue
		}
		c.params = comp.params
		var scope calcScope
		for _, param := range comp.params {
			scope.vars = append(scope.vars, calcVar{name: param.name.text, typ: param.typ.text, row: c.rowState(param.typ.text)})
		}
		c.nodes(comp.body, scope)
	}
	if p.failed() {
		return calcCode{}
	}
	code := c.code.String()
	return calcCode{c.prefix, fmt.Sprintf("{\n// %s\n%s%s}\n", p.fileID, code, p.refs.sharedCode(code))}
}

func absolute(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// nodes plans the outputs in a list of nodes.
func (c *calcPlanner) nodes(nodes []node, scope calcScope) {
	for i, n := range nodes {
		switch n := n.(type) {
		case element:
			if a := n.attr(calcAttr); a != nil && !n.call {
				n.calc = c.output(*a, scope)
				nodes[i] = n
			}
			c.nodes(n.body, scope)
		case awaitNode:
			expr, err := goparser.ParseExpr(n.expr.text)
			settled := "Later"
			if n.live() {
				settled = "Live"
			}
			c.nodes(n.body, scope.open(
				fmt.Sprintf("{\n%s := %s%s(%s)", n.name.text, c.prefix, settled, n.expr.text),
				calcVar{name: n.name.text, copied: err == nil && !free(expr, scope.copied()...)}))
			c.nodes(n.pending, scope)
			c.nodes(n.failed, scope)
		case control:
			c.control(n, scope)
		}
	}
}

func (c *calcPlanner) control(n control, scope calcScope) {
	if n.kind == "else" {
		c.nodes(n.body, scope)
		return
	}
	header := parseHeader(n)
	copied := dependsOn(header, scope.copied())
	var vars []calcVar
	for _, name := range defined(header) {
		vars = append(vars, calcVar{name: name, copied: copied})
	}
	var names []string
	for _, v := range scope.vars {
		names = append(names, v.name)
	}
	code := n.kind + " " + n.header.text + " {"
	if loop := readRowsLoop(n, header, names); loop != nil {
		// The browser copies a row with a button that removes it.
		removes := nodesHave(n.body, func(n node) bool {
			el, ok := n.(element)
			if !ok || el.call {
				return false
			}
			a := el.attr(removeRowAttr)
			return a != nil && strings.TrimSpace(a.value.text) == loop.row.text
		})
		for i := range vars {
			vars[i].copied = copied || removes
			if vars[i].name == loop.row.text {
				if vars[i].row = c.rows(loop.list.text, scope); vars[i].row != nil {
					// The types of the rows are generated, and not known here.
					code = fmt.Sprintf("for %s, %s := range []struct{}{} {", loop.index.text, loop.row.text)
				}
			}
		}
	}
	c.nodes(n.body, scope.open(code, vars...))
	if n.other != nil {
		c.control(*n.other, scope.open(code+"\n} else {", vars...))
	}
}

// dependsOn reports whether the variables that a header declares can have other
// values if the variables with these names do.
func dependsOn(header ast.Stmt, names []string) bool {
	switch s := header.(type) {
	case *ast.RangeStmt:
		return !free(s.X, names...)
	case *ast.IfStmt:
		assign, ok := s.Init.(*ast.AssignStmt)
		return ok && slices.ContainsFunc(assign.Rhs, func(e ast.Expr) bool { return !free(e, names...) })
	}
	return false
}

// rows returns the list of a form that an expression such as form.Fields.Lines or
// lines is, or nil.
func (c *calcPlanner) rows(list string, scope calcScope) *calcRow {
	expr, err := goparser.ParseExpr(list)
	if err != nil {
		return nil
	}
	root, names := chain(expr)
	if root == nil {
		return nil
	}
	v := scope.find(root.Name)
	switch {
	case v == nil || v.typ == "":
	case len(names) == 0 && v.row != nil && v.row.list:
		return &calcRow{calcForm: v.row.calcForm, field: v.row.field}
	case len(names) == 2 && names[0] == "Fields":
		if form := c.form(v.typ); form != nil {
			for _, f := range form.fields {
				if f.kind == "rows" && f.name == names[1] {
					return &calcRow{calcForm: *form, field: f}
				}
			}
		}
	}
	return nil
}

// chain returns the parts of an expression that is only names and dots.
func chain(expr ast.Expr) (root *ast.Ident, names []string) {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e, nil
	case *ast.SelectorExpr:
		if root, names = chain(e.X); root != nil {
			names = append(names, e.Sel.Name)
		}
	}
	return root, names
}

// output translates one weft:calc.
func (c *calcPlanner) output(a attribute, scope calcScope) calcOutput {
	c.out = calcOutput{}
	expr, err := goparser.ParseExpr(a.value.text)
	if err != nil {
		return c.out // the parser has reported it
	}
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		c.span(subexpr(a.value, expr), calcError, "%s", calcHint)
		return c.out
	}
	js, result, ok := c.call(a.value, call, scope)
	if !ok {
		return c.out
	}
	kind := types.Invalid
	if basic, ok := result.Underlying().(*types.Basic); ok {
		kind = basic.Kind()
	}
	switch kind {
	case types.String, types.Bool:
	case types.Int, types.Int64:
		js = c.prefix + "DOM.safeInteger(" + js + ")"
	case types.Float64:
		js = c.prefix + "DOM.wireFloat(" + js + ")"
	default:
		c.span(subexpr(a.value, call), calcError, "weft:calc={...} shows a string, bool, int, int64 or float64, and this is a %s", c.typeName(result))
		return c.out
	}
	c.n++
	c.out.id = fmt.Sprintf("%s-%d", c.id, c.n)
	params := "form"
	if len(c.out.args) > 0 {
		params = "form, row, data"
	} else if c.out.row != nil {
		params = "form, row"
	}
	fmt.Fprintf(&c.code, "calcs[%q] = (%s) => %s;\n", c.out.id, params, js)
	return c.out
}

func (c *calcPlanner) typeName(t types.Type) string {
	return types.TypeString(t, func(pkg *types.Package) string {
		if pkg == c.refs.own {
			return ""
		}
		return pkg.Name()
	})
}

func (c *calcPlanner) call(f fragment, n *ast.CallExpr, scope calcScope) (js string, result types.Type, ok bool) {
	bad := func(n ast.Expr, format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, n), calcError, format, args...)
		return "", nil, false
	}
	var fn *types.Func
	builtin := ""
	switch fun := ast.Unparen(n.Fun).(type) {
	case *ast.Ident:
		if scope.find(fun.Name) == nil {
			obj := c.refs.own.Scope().Lookup(fun.Name)
			if fn, _ = obj.(*types.Func); obj == nil && (fun.Name == "min" || fun.Name == "max") {
				builtin = fun.Name
			}
		}
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok && scope.find(id.Name) == nil && fun.Sel.IsExported() {
			if pkg := c.refs.imp.importedAs(c.refs.imp.specs, id.Name); pkg != nil {
				fn, _ = pkg.Scope().Lookup(fun.Sel.Name).(*types.Func)
			}
		}
	}
	written := types.ExprString(n.Fun)
	std := isStd(fn)
	if builtin == "" && !std && (fn == nil || c.refs.imp.funcs[fn] == nil) || n.Ellipsis.IsValid() {
		return bad(n.Fun, "%s is not a function of this module marked %s; %s", written, sharedDirective, calcHint)
	}

	args := make([]calcArg, len(n.Args))
	for i, arg := range n.Args {
		a := &args[i]
		if a.val = literalValue(arg); a.val != nil {
			continue
		}
		if call, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
			a.js, a.typ, ok = c.call(f, call, scope)
			if !ok {
				return "", nil, false
			}
			continue
		}
		if a.js, a.typ, ok = c.argument(f, arg, scope); !ok {
			return "", nil, false
		}
	}
	if builtin != "" {
		return c.minMax(f, n, builtin, args)
	}
	var shared *sharedFunc
	if std {
		shared = exprCompiler{parser: c.parser}.stdFunc(fn)
	} else {
		shared = c.refs.function(fn, c.prefix)
	}
	if err := shared.check(); err != nil {
		if !c.broken[fn] {
			c.broken[fn] = true
			c.span(subexpr(f, n.Fun), exprError, "%s cannot be called here: %v", written, err)
		}
		return "", nil, false
	}
	if len(args) != len(shared.params) {
		return bad(n, "%s has %d parameters", written, len(shared.params))
	}
	var list []string
	for i, a := range args {
		want := shared.params[i]
		if a.val != nil {
			if a.js, ok = literalJS(a.val, shared.wires[i].kind); !ok {
				return bad(n.Args[i], "this parameter of %s has the type %s", written, c.typeName(want))
			}
		} else if !types.AssignableTo(a.typ, want) {
			return bad(n.Args[i], "this parameter of %s has the type %s, and this is a %s", written, c.typeName(want), c.typeName(a.typ))
		}
		list = append(list, a.js)
	}
	if js, ok = stdCall(fn, c.prefix+"DOM.", list); !ok {
		js = shared.name + "(" + strings.Join(list, ", ") + ")"
	}
	return js, fn.Signature().Results().At(0).Type(), true
}

// calcArg is an argument of a call in weft:calc.
type calcArg struct {
	js  string
	typ types.Type // nil for a constant
	val constant.Value
}

// minMax translates a call of Go's min or max. All values have the type of the first
// that is not a constant.
func (c *calcPlanner) minMax(f fragment, n *ast.CallExpr, name string, args []calcArg) (string, types.Type, bool) {
	bad := func(n ast.Expr, format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, n), calcError, format, args...)
		return "", nil, false
	}
	i := slices.IndexFunc(args, func(a calcArg) bool { return a.typ != nil })
	if i < 0 {
		return bad(n, "%s needs a value that can change; %s", name, calcHint)
	}
	typ, kind := args[i].typ, wireInt
	basic, _ := typ.Underlying().(*types.Basic)
	switch {
	case basic != nil && basic.Kind() == types.Float64:
		kind = wireFloat
	case basic == nil || basic.Kind() != types.Int && basic.Kind() != types.Int64:
		return bad(n.Args[i], "%s takes int, int64 or float64 here, and this is a %s", name, c.typeName(typ))
	}
	var list []string
	for i, a := range args {
		ok := a.val == nil && types.Identical(a.typ, typ)
		if a.val != nil {
			a.js, ok = literalJS(a.val, kind)
		}
		if !ok {
			return bad(n.Args[i], "the values of %s must all have the type %s", name, c.typeName(typ))
		}
		list = append(list, a.js)
	}
	return "Math." + name + "(" + strings.Join(list, ", ") + ")", typ, true
}

// literalValue returns the value of a string, a number, true or false, or nil.
func literalValue(expr ast.Expr) constant.Value {
	switch e := ast.Unparen(expr).(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING || e.Kind == token.INT || e.Kind == token.FLOAT {
			return constant.MakeFromLiteral(e.Value, e.Kind, 0)
		}
	case *ast.UnaryExpr:
		if v := literalValue(e.X); v != nil && (e.Op == token.SUB || e.Op == token.ADD) && (v.Kind() == constant.Int || v.Kind() == constant.Float) {
			return constant.UnaryOp(e.Op, v, 0)
		}
	case *ast.Ident:
		if e.Name == "true" || e.Name == "false" {
			return constant.MakeBool(e.Name == "true")
		}
	}
	return nil
}

// literalJS returns a constant as a value of the kind that a parameter has.
func literalJS(v constant.Value, kind wireKind) (string, bool) {
	switch kind {
	case wireString:
		if v.Kind() == constant.String {
			s := constant.StringVal(v)
			return jsQuote(s), utf8.ValidString(s)
		}
	case wireBool:
		return v.String(), v.Kind() == constant.Bool
	case wireInt:
		if n, ok := constant.Int64Val(constant.ToInt(numeric(v))); ok {
			return strconv.FormatInt(n, 10), n >= -maxWireInt && n <= maxWireInt
		}
	case wireFloat:
		if v = constant.ToFloat(numeric(v)); v.Kind() == constant.Float {
			n, _ := constant.Float64Val(v)
			return strconv.FormatFloat(n, 'g', -1, 64), !math.IsInf(n, 0)
		}
	}
	return "", false
}

// numeric returns an unknown value for one that is not a number.
func numeric(v constant.Value) constant.Value {
	if v.Kind() == constant.Int || v.Kind() == constant.Float {
		return v
	}
	return constant.MakeUnknown()
}

// argument translates form.Values, form.Values.Lines, the same of a row, and values
// of the page.
func (c *calcPlanner) argument(f fragment, expr ast.Expr, scope calcScope) (string, types.Type, bool) {
	bad := func(format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, expr), calcError, format, args...)
		return "", nil, false
	}
	written := types.ExprString(expr)
	hint := func() (string, types.Type, bool) { return bad("%s cannot be used here; %s", written, calcHint) }
	root, names := chain(expr)
	if root == nil {
		return hint()
	}
	v := scope.find(root.Name)
	if v == nil {
		return hint()
	}
	values := len(names) > 0 && names[0] == "Values"
	var form *calcForm
	if v.typ != "" {
		form = c.form(v.typ)
	}
	switch {
	case v.row != nil:
		field, name := v.row.field, root.Name+".Values"
		if !values || v.row.list {
			return hint()
		}
		if !field.hasRowValues() {
			return bad("%s has a field with the name Values, so its rows have no %s with the whole %[1]s; rename that field", field.row, name)
		}
		slice, ok := fieldType(v.row.typ, field.name).Underlying().(*types.Slice)
		if !ok {
			return bad("the type of %s is not known here", name)
		}
		if c.out.row != nil && c.out.row.text != root.Name {
			return bad("%s and %s are two rows, and weft:calc={...} can use one", c.out.row.text, root.Name)
		}
		at := subexpr(f, root)
		c.out.row = &at
		return c.values(f, expr, names[1:], name, field.row, slice.Elem(), field.cells, "row")
	case form != nil:
		if !values {
			return hint()
		}
		return c.values(f, expr, names[1:], root.Name+".Values", form.form, form.typ, form.fields, "form")
	case values && v.typ != "":
		return bad("%s is not the state of a form whose fields the compiler can find, such as FormState or ui.InvoiceFormState; %s", root.Name, calcHint)
	case v.copied:
		return bad("%s cannot be used here: the browser copies this row, and only row.Values can differ from row to row; %s", written, calcHint)
	}
	return c.data(f, expr, scope)
}

// values translates the values of a form or of a row, or one field of them.
func (c *calcPlanner) values(f fragment, expr ast.Expr, names []string, written, owner string, typ types.Type, fields []formField, from string) (string, types.Type, bool) {
	bad := func(format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, expr), calcError, format, args...)
		return "", nil, false
	}
	if _, ok := typ.Underlying().(*types.Struct); !ok || len(names) > 1 {
		return bad("%s cannot be used here; %s", types.ExprString(expr), calcHint)
	}
	if len(names) == 0 {
		for _, f := range fields {
			if problem := unusable(f); problem != "" {
				part := ""
				if i := slices.IndexFunc(fields, func(f formField) bool { return unusable(f) == "" }); i >= 0 {
					for j, f := range fields {
						if f.kind == "rows" && unusable(f) == "" {
							i = j
						}
					}
					part = fmt.Sprintf("; pass the part that the function needs, such as %s.%s", written, fields[i].name)
				}
				return bad("%s.%s %s%s", written, f.name, problem, part)
			}
		}
		js, ok := c.object(f, expr, typ, fields, from)
		return js, typ, ok
	}
	i := slices.IndexFunc(fields, func(f formField) bool { return f.name == names[0] })
	if i < 0 {
		if from == "row" {
			return bad("%s cannot be used here: %s has no field %s", types.ExprString(expr), owner, names[0])
		}
		return bad("%s has no field %s", owner, names[0])
	}
	if problem := unusable(fields[i]); problem != "" {
		return bad("%s.%s %s", written, names[0], problem)
	}
	typ = fieldType(typ, names[0])
	js, ok := c.field(f, expr, typ, fields[i], from)
	return js, typ, ok
}

func fieldType(typ types.Type, name string) types.Type {
	if structure, ok := typ.Underlying().(*types.Struct); ok {
		for v := range structure.Fields() {
			if v.Name() == name {
				return v.Type()
			}
		}
	}
	return types.Typ[types.Invalid]
}

// data translates a value of the page, which the server writes next to the output.
func (c *calcPlanner) data(f fragment, expr ast.Expr, scope calcScope) (string, types.Type, bool) {
	at := subexpr(f, expr)
	typ, problem := c.typeAt(at, scope)
	if problem != nil {
		c.span(fragment{at.text[problem.at:], at.at + problem.at}, calcError, "%s", problem.text)
		return "", nil, false
	}
	if typ == types.Typ[types.Invalid] {
		c.span(at, calcError, "the compiler does not know the type of %s, as it comes from outside this package; put the value in a field of a type of this Go module, such as Data", at.text)
		return "", nil, false
	}
	probe := *c.parser
	probe.diagnostics = nil
	if probe.checkWire(typ, c.refs.imp.fs, fragment{}, make(map[types.Type]*wireType)) == nil {
		c.span(at, calcError, "a shared function cannot take %s: %s", at.text, probe.diagnostics[0].Message)
		return "", nil, false
	}
	i := slices.IndexFunc(c.out.args, func(f fragment) bool { return f.text == at.text })
	if i < 0 {
		i = len(c.out.args)
		c.out.args = append(c.out.args, at)
	}
	return fmt.Sprintf("data[%d]", i), typ, true
}

// typeAt returns the type that Go gives an expression in the markup, or the error
// that Go has for it, at its place in the expression.
func (c *calcPlanner) typeAt(expr fragment, scope calcScope) (types.Type, *fragment) {
	imp := c.refs.imp
	var body strings.Builder
	if c.refs.own.Scope().Lookup("Params") == nil {
		body.WriteString(c.types)
	}
	// As in Go, the name of a parameter does not hide a package from the next ones.
	body.WriteString("func _(")
	for _, param := range c.params {
		fmt.Fprintf(&body, "%s %s, ", param.name.text, param.typ.text)
	}
	body.WriteString(") {\n" + scope.code + "_ = ")
	start := body.Len()
	body.WriteString(expr.text + "\n" + strings.Repeat("}\n", scope.depth+1))
	// What an await or live block waits for.
	c.probes++
	route := c.prefix + "Route"
	for _, settled := range []string{"Later", "Live"} {
		name := c.prefix + settled
		fmt.Fprintf(&body, "func %s%d[T any](%s.%s[T]) (v T) { return }\n", name, c.probes, route, settled)
	}
	code := body.String()
	// A name of its own for each, as they all go in the scope of the package.
	for _, settled := range []string{"Later", "Live"} {
		old, name := ":= "+c.prefix+settled+"(", fmt.Sprintf(":= %s%s%d(", c.prefix, settled, c.probes)
		start += strings.Count(code[:start], old) * (len(name) - len(old))
		code = strings.ReplaceAll(code, old, name)
	}
	parse := func(imports string) (*ast.File, int) {
		head := "package " + c.packageName + "\n" + imports
		file, err := goparser.ParseFile(imp.fs, "", head+code, goparser.SkipObjectResolution)
		if err != nil {
			return nil, 0
		}
		return file, len(head) + start
	}
	file, _ := parse("")
	if file == nil {
		return types.Typ[types.Invalid], nil
	}
	used := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	imports := fmt.Sprintf("import %s %q\n", route, routeImport)
	for _, spec := range imp.neededImports(imp.specs, used) {
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports += "import " + name + " " + spec.Path.Value + "\n"
	}
	file, from := parse(imports)
	if file == nil {
		return types.Typ[types.Invalid], nil
	}
	offset := func(pos token.Pos) int { return imp.fs.PositionFor(pos, false).Offset - from }
	var problem *fragment
	info := types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	cfg := types.Config{Importer: imp, Error: func(err error) {
		var e types.Error
		if errors.As(err, &e) && problem == nil {
			if at := offset(e.Pos); at >= 0 && at < len(expr.text) {
				problem = &fragment{e.Msg, at}
			}
		}
	}}
	_ = types.NewChecker(&cfg, imp.fs, c.refs.own, &info).Files([]*ast.File{file})
	for e, tv := range info.Types {
		if offset(e.Pos()) == 0 && int(e.End()-e.Pos()) == len(expr.text) && problem == nil {
			return tv.Type, nil
		}
	}
	return types.Typ[types.Invalid], problem
}

// unusable says why a shared function cannot have a field, or returns "".
func unusable(f formField) string {
	const cannot = ", which a shared function cannot take"
	switch {
	case f.secret:
		// The server forgets it after an error, and the browser may not.
		return "is a secret field, whose value the page does not get back after an error"
	case f.optional:
		return "is a pointer" + cannot
	case f.isFile():
		return "is a file" + cannot
	case f.kind == "time":
		return "is a time" + cannot
	case f.kind == "text":
		return "has a type of its own" + cannot
	}
	for _, cell := range f.cells {
		if problem := unusable(cell); problem != "" {
			return "has rows whose " + cell.name + " " + problem
		}
	}
	return ""
}

// field returns the code that reads a field from the values that the browser sends.
func (c *calcPlanner) field(f fragment, at ast.Expr, typ types.Type, field formField, from string) (string, bool) {
	args := fmt.Sprintf("(%s, %s", from, jsQuote(field.key))
	calc, integer := c.prefix+"Calc.", c.prefix+"DOM.safeInteger("+c.prefix+"Calc.int"+args
	switch field.kind {
	case "string":
		return calc + "text" + args + ")", true
	case "bool":
		return calc + "bool" + args + ")", true
	case "int", "int64":
		return integer + "))", true
	case "uint":
		return integer + ", true))", true
	case "float64":
		return calc + "float" + args + ")", true
	case "list":
		return calc + "list" + args + ")", true
	case "rows":
		if slice, ok := typ.Underlying().(*types.Slice); ok {
			row, ok := c.object(f, at, slice.Elem(), field.cells, "row")
			return fmt.Sprintf("%srows%s, %d, (row) => (%s))", calc, args, field.maxRows, row), ok
		}
	}
	c.span(subexpr(f, at), calcError, "the type of %s is not known here", field.name)
	return "", false
}

// object returns the code for a struct, with the names that shared functions use.
func (c *calcPlanner) object(f fragment, at ast.Expr, typ types.Type, fields []formField, from string) (string, bool) {
	probe := *c.parser
	probe.diagnostics = nil
	wire := probe.checkWire(typ, c.refs.imp.fs, fragment{}, make(map[types.Type]*wireType))
	structure, ok := typ.Underlying().(*types.Struct)
	if wire == nil || !ok {
		message := "its type is not known here"
		if len(probe.diagnostics) > 0 {
			message = probe.diagnostics[0].Message
		}
		c.span(subexpr(f, at), calcError, "a shared function cannot take %s: %s", types.ExprString(at), message)
		return "", false
	}
	var members []string
	for v := range structure.Fields() {
		i := slices.IndexFunc(fields, func(f formField) bool { return f.name == v.Name() })
		if i < 0 {
			continue
		}
		js, ok := c.field(f, at, v.Type(), fields[i], from)
		if !ok {
			return "", false
		}
		members = append(members, jsQuote(wire.fields[v.Name()].json)+": "+js)
	}
	return "{ " + strings.Join(members, ", ") + " }", true
}

// form returns the form with the state that a component takes, or nil.
func (c *calcPlanner) form(state string) *calcForm {
	expr, err := goparser.ParseExpr(state)
	if err != nil {
		return nil
	}
	own, imp := c.refs.own, c.refs.imp
	if id, ok := expr.(*ast.Ident); ok {
		for _, a := range c.actions {
			if a.state != id.Name {
				continue
			}
			if a.shared != "" {
				return c.shared(a.shared)
			}
			return &calcForm{a, imp.resolve(a.form, own, imp.specs)}
		}
		if !c.siblings {
			return nil
		}
		if name, ok := strings.CutSuffix(id.Name, "State"); ok {
			if a, ok := c.load(filepath.Dir(c.file.Name()))[name]; ok {
				return &calcForm{a, imp.resolve(name, own, imp.specs)}
			}
		}
		return nil
	}
	if name, ok := strings.CutSuffix(packageType(expr), "State"); ok {
		return c.shared(name)
	}
	return nil
}

// rowState returns the list of a form whose generated type, for the list or for a
// row, a component takes, or nil.
func (c *calcPlanner) rowState(state string) *calcRow {
	expr, err := goparser.ParseExpr(state)
	if err != nil {
		return nil
	}
	find := func(a routeAction, name string, typ func() types.Type) *calcRow {
		for _, f := range a.fields {
			if f.kind == "rows" && (name == a.rowType(f) || name == a.rowsType(f)) {
				return &calcRow{calcForm{a, typ()}, f, name == a.rowsType(f)}
			}
		}
		return nil
	}
	imp := c.refs.imp
	if id, ok := expr.(*ast.Ident); ok {
		actions := c.actions
		if c.siblings {
			actions = append(slices.Clip(actions), slices.Collect(maps.Values(c.load(filepath.Dir(c.file.Name()))))...)
		}
		for _, a := range actions {
			if row := find(a, id.Name, func() types.Type { return imp.resolve(a.form, c.refs.own, imp.specs) }); row != nil {
				return row
			}
		}
		return nil
	}
	pkg, name, _ := strings.Cut(packageType(expr), ".")
	dir, ok := c.packageDir(pkg)
	if !ok || !strings.HasSuffix(name, "Row") && !strings.HasSuffix(name, "Rows") {
		return nil
	}
	for _, a := range c.load(dir) {
		if row := find(a, name, func() types.Type { return imp.resolve(pkg+"."+a.form, c.refs.own, imp.specs) }); row != nil {
			return row
		}
	}
	return nil
}

// packageDir returns the directory of the package of this module that the file knows
// by name.
func (c *calcPlanner) packageDir(name string) (string, bool) {
	if pkg := c.refs.imp.importedAs(c.refs.imp.specs, name); name != "" && pkg != nil {
		return c.refs.imp.dir(pkg.Path())
	}
	return "", false
}

// shared returns a form of another package, such as ui.InvoiceForm.
func (c *calcPlanner) shared(written string) *calcForm {
	name, form, _ := strings.Cut(written, ".")
	dir, ok := c.packageDir(name)
	if !ok {
		return nil
	}
	a, ok := c.load(dir)[form]
	if !ok {
		return nil
	}
	return &calcForm{a, c.refs.imp.resolve(written, c.refs.own, c.refs.imp.specs)}
}

// load reads the shared forms in the .weft files of a directory. Files with errors
// report them where they are compiled.
func (c *calcPlanner) load(dir string) map[string]routeAction {
	if forms, ok := c.packages[dir]; ok {
		return forms
	}
	forms := make(map[string]routeAction)
	c.packages[dir] = forms
	read := c.read
	if read == nil {
		read = os.ReadFile
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".weft") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := read(path)
		if err != nil {
			continue
		}
		p := newParser(path, src)
		program := p.parse()
		if p.failed() {
			continue
		}
		for _, a := range p.planSharedForms(program) {
			forms[a.form] = a
		}
	}
	return forms
}

// calcModule returns the browser entry with the functions of all outputs.
func calcModule(files []calcCode) []byte {
	slices.SortFunc(files, func(a, b calcCode) int { return strings.Compare(a.code, b.code) })
	files = slices.Compact(files)
	var imports, body strings.Builder
	seen := make(map[string]bool)
	for _, file := range files {
		if !seen[file.prefix] {
			seen[file.prefix] = true
			fmt.Fprintf(&imports, "import * as %sDOM from %q;\nimport * as %[1]sCalc from %[3]q;\n", file.prefix, client.DOMImportPath, client.CalcImportPath)
		}
		body.WriteString(file.code)
	}
	return fmt.Appendf(nil, "%simport { startCalc } from %q;\n%sconst calcs: Record<string, (form: Map<string, string[]>, row: Map<string, string[]>, data: any[]) => unknown> = {};\n%sstartCalc(calcs);\n",
		routeHeader, client.CalcImportPath, imports.String(), body.String())
}
