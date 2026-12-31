package compiler

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/constant"
	goparser "go/parser"
	"go/token"
	"go/types"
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
		"its arguments can be form.Values or one of its fields, strings, numbers, true, false, and other such calls"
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

// calcPlanner translates the weft:calc of a file.
type calcPlanner struct {
	*parser
	prefix   string
	actions  []routeAction // the forms that this file declares
	id       string
	n        int
	siblings bool // other files of this package can declare forms
	packages map[string]map[string]routeAction
	broken   map[*types.Func]bool // functions whose problem was reported
	params   []parameter
	code     strings.Builder
}

// planCalc translates the outputs with weft:calc and gives them their ids. It goes
// after planIslands, so that it changes nothing in the code of islands.
func (p *parser) planCalc(program *program, siblings packageReader, actions []routeAction) calcCode {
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
	}
	for _, comp := range program.components {
		if comp.island != nil {
			continue
		}
		c.params = comp.params
		var names []string
		for _, param := range comp.params {
			names = append(names, param.name.text)
		}
		c.nodes(comp.body, names, false)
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

// nodes plans the outputs in a list of nodes. names are the variables there, and
// inRow says that the browser can copy the nodes for a new row.
func (c *calcPlanner) nodes(nodes []node, names []string, inRow bool) {
	for i, n := range nodes {
		switch n := n.(type) {
		case element:
			if a := n.attr(calcAttr); a != nil && !n.call {
				n.calc = c.output(*a, names, inRow)
				nodes[i] = n
			}
			c.nodes(n.body, names, inRow)
		case awaitNode:
			c.nodes(n.body, append(slices.Clip(names), n.name.text), inRow)
			c.nodes(n.pending, names, inRow)
			c.nodes(n.failed, names, inRow)
		case control:
			c.control(n, names, inRow)
		}
	}
}

func (c *calcPlanner) control(n control, names []string, inRow bool) {
	header := parseHeader(n)
	names = append(slices.Clip(names), defined(header)...)
	loop := readRowsLoop(n, header, names)
	c.nodes(n.body, names, inRow || loop != nil && nodesHave(n.body, func(n node) bool {
		el, ok := n.(element)
		if !ok || el.call {
			return false
		}
		a := el.attr(removeRowAttr)
		return a != nil && strings.TrimSpace(a.value.text) == loop.row.text
	}))
	if n.other != nil {
		c.control(*n.other, names, inRow)
	}
}

// output translates one weft:calc and returns the id of its element.
func (c *calcPlanner) output(a attribute, names []string, inRow bool) string {
	if inRow {
		c.span(a.name, calcError, "weft:calc={...} cannot be in a row with weft:remove, as it has the values of the whole form; put the <output> after the loop")
		return ""
	}
	expr, err := goparser.ParseExpr(a.value.text)
	if err != nil {
		return "" // the parser has reported it
	}
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		c.span(subexpr(a.value, expr), calcError, "%s", calcHint)
		return ""
	}
	js, result, ok := c.call(a.value, call, names)
	if !ok {
		return ""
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
		return ""
	}
	c.n++
	id := fmt.Sprintf("%s-%d", c.id, c.n)
	fmt.Fprintf(&c.code, "calcs[%q] = (form) => %s;\n", id, js)
	return id
}

func (c *calcPlanner) typeName(t types.Type) string {
	return types.TypeString(t, func(pkg *types.Package) string {
		if pkg == c.refs.own {
			return ""
		}
		return pkg.Name()
	})
}

func (c *calcPlanner) call(f fragment, n *ast.CallExpr, names []string) (js string, result types.Type, ok bool) {
	bad := func(n ast.Expr, format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, n), calcError, format, args...)
		return "", nil, false
	}
	var fn *types.Func
	switch fun := ast.Unparen(n.Fun).(type) {
	case *ast.Ident:
		if !slices.Contains(names, fun.Name) {
			fn, _ = c.refs.own.Scope().Lookup(fun.Name).(*types.Func)
		}
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok && !slices.Contains(names, id.Name) && fun.Sel.IsExported() {
			if pkg := c.refs.imp.importedAs(c.refs.imp.specs, id.Name); pkg != nil {
				fn, _ = pkg.Scope().Lookup(fun.Sel.Name).(*types.Func)
			}
		}
	}
	written := types.ExprString(n.Fun)
	if fn == nil || c.refs.imp.funcs[fn] == nil || n.Ellipsis.IsValid() {
		return bad(n.Fun, "%s is not a function of this module marked %s; %s", written, sharedDirective, calcHint)
	}

	sig := fn.Signature()
	type argument struct {
		js  string
		typ types.Type // nil for a constant
		val constant.Value
	}
	args := make([]argument, len(n.Args))
	for i, arg := range n.Args {
		a := &args[i]
		if a.val = literalValue(arg); a.val != nil {
			continue
		}
		if call, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
			a.js, a.typ, ok = c.call(f, call, names)
			if !ok {
				return "", nil, false
			}
			continue
		}
		if a.js, a.typ, ok = c.values(f, arg, names); !ok {
			return "", nil, false
		}
	}
	shared := c.refs.function(fn, c.prefix)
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
	return shared.name + "(" + strings.Join(list, ", ") + ")", sig.Results().At(0).Type(), true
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

// values translates form.Values and form.Values.Lines.
func (c *calcPlanner) values(f fragment, expr ast.Expr, names []string) (string, types.Type, bool) {
	bad := func(format string, args ...any) (string, types.Type, bool) {
		c.span(subexpr(f, expr), calcError, format, args...)
		return "", nil, false
	}
	hint := func() (string, types.Type, bool) {
		return bad("%s cannot be used here; %s", types.ExprString(expr), calcHint)
	}
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok {
		return hint()
	}
	field := ""
	if inner, ok := ast.Unparen(sel.X).(*ast.SelectorExpr); ok {
		field, sel = sel.Sel.Name, inner
	}
	state, ok := ast.Unparen(sel.X).(*ast.Ident)
	i := slices.IndexFunc(c.params, func(p parameter) bool { return ok && p.name.text == state.Name })
	// A variable of a loop can have the name of the form.
	if i < 0 || sel.Sel.Name != "Values" || !once(names, state.Name) {
		return hint()
	}
	form := c.form(c.params[i].typ.text)
	if form == nil {
		return bad("%s is not the state of a form whose fields the compiler can find, such as FormState or ui.InvoiceFormState; %s", state.Name, calcHint)
	}
	structure, ok := form.typ.Underlying().(*types.Struct)
	if !ok {
		return hint()
	}
	values := state.Name + ".Values"
	fieldType := func(structure *types.Struct, name string) types.Type {
		for v := range structure.Fields() {
			if v.Name() == name {
				return v.Type()
			}
		}
		return types.Typ[types.Invalid]
	}
	if field == "" {
		for _, f := range form.fields {
			if problem := unusable(f); problem != "" {
				part := ""
				if i := slices.IndexFunc(form.fields, func(f formField) bool { return unusable(f) == "" }); i >= 0 {
					for j, f := range form.fields {
						if f.kind == "rows" && unusable(f) == "" {
							i = j
						}
					}
					part = fmt.Sprintf("; pass the part that the function needs, such as %s.%s", values, form.fields[i].name)
				}
				return bad("%s.%s %s%s", values, f.name, problem, part)
			}
		}
		js, ok := c.object(f, expr, form.typ, form.fields, "form")
		return js, form.typ, ok
	}
	i = slices.IndexFunc(form.fields, func(f formField) bool { return f.name == field })
	if i < 0 {
		return bad("%s has no field %s", form.form, field)
	}
	if problem := unusable(form.fields[i]); problem != "" {
		return bad("%s.%s %s", values, field, problem)
	}
	typ := fieldType(structure, field)
	js, ok := c.field(f, expr, typ, form.fields[i], "form")
	return js, typ, ok
}

func once(names []string, name string) bool {
	count := 0
	for _, n := range names {
		if n == name {
			count++
		}
	}
	return count == 1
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

// shared returns a form of another package, such as ui.InvoiceForm.
func (c *calcPlanner) shared(written string) *calcForm {
	name, form, _ := strings.Cut(written, ".")
	imp := c.refs.imp
	pkg := imp.importedAs(imp.specs, name)
	if pkg == nil {
		return nil
	}
	dir, ok := imp.dir(pkg.Path())
	if !ok {
		return nil
	}
	a, ok := c.load(dir)[form]
	if !ok {
		return nil
	}
	return &calcForm{a, imp.resolve(written, c.refs.own, imp.specs)}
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
	return fmt.Appendf(nil, "%simport { startCalc } from %q;\n%sconst calcs: Record<string, (form: Map<string, string[]>) => unknown> = {};\n%sstartCalc(calcs);\n",
		routeHeader, client.CalcImportPath, imports.String(), body.String())
}
