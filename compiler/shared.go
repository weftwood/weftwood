package compiler

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	goparser "go/parser"
	"go/token"
	"go/types"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const sharedDirective = "//weft:shared"

func isShared(decl *ast.FuncDecl) bool {
	return decl.Doc != nil && slices.ContainsFunc(decl.Doc.List, func(c *ast.Comment) bool {
		return strings.TrimSpace(c.Text) == sharedDirective
	})
}

// references is what the generated files of a .weft file need from elsewhere.
type references struct {
	imp         *wireImporter
	own         *types.Package
	typeImports []string // packages that generated Go names
	shared      map[*types.Func]*sharedFunc
	order       []*sharedFunc
}

// goImport returns the name of a package in generated Go.
func (r *references) goImport(prefix, path string) string {
	if !slices.Contains(r.typeImports, path) {
		r.typeImports = append(r.typeImports, path)
	}
	return typeImport(prefix, slices.Index(r.typeImports, path))
}

// sharedFunc is a Go function that is also translated to TypeScript.
type sharedFunc struct {
	name    string // in TypeScript
	params  []types.Type
	wires   []*wireType
	result  *wireType
	code    string
	err     error
	calls   []*sharedFunc
	sums    bool  // adds or subtracts floats
	product error // the first product of floats that it does not round
}

// function translates fn and what it calls.
func (r *references) function(fn *types.Func, prefix string) *sharedFunc {
	if f := r.shared[fn]; f != nil {
		return f
	}
	f := &sharedFunc{name: fmt.Sprintf("%sShared%d_%s", prefix, len(r.order), fn.Name())}
	if r.shared == nil {
		r.shared = make(map[*types.Func]*sharedFunc)
	}
	r.shared[fn] = f
	r.order = append(r.order, f)
	decl := r.imp.funcs[fn]
	if decl == nil {
		f.err = fmt.Errorf("mark it with %s", sharedDirective)
		return f
	}
	c := sharedCompiler{
		refs: r, f: f, prefix: prefix,
		info:  &types.Info{Types: make(map[ast.Expr]types.TypeAndValue), Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object)},
		names: make(map[types.Object]string), used: make(map[string]bool), grows: make(map[types.Object]bool),
	}
	f.err = c.translate(fn, decl)
	return f
}

func (c *sharedCompiler) translate(fn *types.Func, decl *ast.FuncDecl) (err error) {
	defer func() {
		if e := recover(); e != nil {
			failed, ok := e.(sharedError)
			if !ok {
				panic(e)
			}
			err = failed.error
		}
	}()
	c.function(fn, decl)
	return nil
}

// check returns the first problem of f and the functions it calls.
func (f *sharedFunc) check() error {
	var all []*sharedFunc
	var visit func(*sharedFunc)
	visit = func(f *sharedFunc) {
		if !slices.Contains(all, f) {
			all = append(all, f)
			for _, called := range f.calls {
				visit(called)
			}
		}
	}
	visit(f)
	for _, f := range all {
		if f.err != nil {
			return f.err
		}
	}
	// Go may add a product without rounding it first, in one machine instruction,
	// and it sees through variables and calls. Browsers always round.
	if slices.ContainsFunc(all, func(f *sharedFunc) bool { return f.sums }) {
		for _, f := range all {
			if f.product != nil {
				return f.product
			}
		}
	}
	return nil
}

// sharedCode returns the TypeScript of the functions that code calls.
func (r *references) sharedCode(code string) string {
	var out strings.Builder
	seen := make(map[*sharedFunc]bool)
	var add func(*sharedFunc)
	add = func(f *sharedFunc) {
		if !seen[f] {
			seen[f] = true
			out.WriteString("\n" + f.code)
			for _, called := range f.calls {
				add(called)
			}
		}
	}
	for _, f := range r.order {
		if f.code != "" && strings.Contains(code, f.name+"(") {
			add(f)
		}
	}
	return out.String()
}

// sharedStd declares the functions of the standard library that shared functions
// can call. sharedStdJS has the same results for them in the browser.
var sharedStd = sync.OnceValue(func() map[string]*types.Package {
	packages := make(map[string]*types.Package)
	for path, src := range map[string]string{
		"math":    "func Abs(x float64) float64; func Ceil(x float64) float64; func Floor(x float64) float64; func Round(x float64) float64; func Sqrt(x float64) float64; func Trunc(x float64) float64",
		"strconv": "func Itoa(i int) string",
		"strings": "func Contains(s, substr string) bool; func HasPrefix(s, prefix string) bool; func HasSuffix(s, suffix string) bool; func Join(elems []string, sep string) string; func ToLower(s string) string; func TrimSpace(s string) string",
	} {
		fs := token.NewFileSet()
		f, err := goparser.ParseFile(fs, "", "package "+path+"; "+src, 0)
		if err != nil {
			panic(err)
		}
		cfg := types.Config{IgnoreFuncBodies: true, Error: func(error) {}}
		packages[path], _ = cfg.Check(path, fs, []*ast.File{f}, nil)
	}
	return packages
})

// In a value, DOM is the module of the runtime's helpers.
var sharedStdJS = map[string]string{
	"math.Abs":          "Math.abs(%s)",
	"math.Ceil":         "Math.ceil(%s)",
	"math.Floor":        "Math.floor(%s)",
	"math.Round":        "DOM.round(%s)",
	"math.Sqrt":         "Math.sqrt(%s)",
	"math.Trunc":        "Math.trunc(%s)",
	"strconv.Itoa":      "String(%s)",
	"strings.Contains":  "%s.includes(%s)",
	"strings.HasPrefix": "%s.startsWith(%s)",
	"strings.HasSuffix": "%s.endsWith(%s)",
	"strings.Join":      "%s.join(%s)",
	"strings.ToLower":   "DOM.toLower(%s)",
	"strings.TrimSpace": "DOM.trimSpace(%s)",
}

// Names that a Go variable can have and a variable in a JavaScript module cannot,
// and those that the generated code uses.
var reservedJS = func() map[string]bool {
	names := make(map[string]bool)
	for _, name := range strings.Fields(`arguments async await catch class debugger delete do enum eval export extends
		finally function implements in instanceof interface let new null package private protected public static super this
		throw try typeof undefined void while with yield Math String`) {
		names[name] = true
	}
	return names
}()

type sharedError struct{ error }

// sharedCompiler translates one function. It covers the part of Go that works on
// values: nothing can change a struct or slice that something else also holds, so
// that references in the browser cannot be told from copies in Go.
type sharedCompiler struct {
	refs   *references
	f      *sharedFunc
	prefix string
	info   *types.Info
	names  map[types.Object]string
	used   map[string]bool
	grows  map[types.Object]bool // slices that the function appends to
	// The product that factor got last, which needs no rounding of its own.
	rounded ast.Node
	out     strings.Builder
	indent  int
}

func (c *sharedCompiler) errorAt(pos token.Pos, format string, args ...any) error {
	at := c.refs.imp.fs.PositionFor(pos, false)
	at.Filename = c.refs.imp.p.display(at.Filename)
	return fmt.Errorf("%s: %s", at, fmt.Sprintf(format, args...))
}

func (c *sharedCompiler) fail(n ast.Node, format string, args ...any) {
	panic(sharedError{c.errorAt(n.Pos(), format, args...)})
}

func (c *sharedCompiler) helper(name string) string { return c.prefix + "DOM." + name }

func (c *sharedCompiler) line(format string, args ...any) {
	c.out.WriteString(strings.Repeat("  ", c.indent))
	fmt.Fprintf(&c.out, format, args...)
	c.out.WriteByte('\n')
}

func (c *sharedCompiler) function(fn *types.Func, decl *ast.FuncDecl) {
	sig := fn.Signature()
	switch {
	case decl.Body == nil:
		c.fail(decl, "a function without a body cannot run in the browser")
	case sig.TypeParams().Len() > 0 || sig.Variadic():
		c.fail(decl.Name, "a shared function cannot be generic or variadic")
	case sig.Results().Len() != 1 || sig.Results().At(0).Name() != "":
		c.fail(decl.Name, "a shared function returns one value, without a name")
	}
	lit := &ast.FuncLit{Type: decl.Type, Body: decl.Body}
	if err := types.CheckExpr(c.refs.imp.fs, fn.Pkg(), decl.Pos(), lit, c.info); err != nil {
		if typeErr, ok := errors.AsType[types.Error](err); ok {
			panic(sharedError{c.errorAt(typeErr.Pos, "%s; a shared function can use types, constants and other shared functions of its module, and some of strings, strconv and math", typeErr.Msg)})
		}
		c.fail(decl.Name, "%v", err)
	}
	var params []string
	for _, field := range decl.Type.Params.List {
		if len(field.Names) == 0 {
			c.fail(field, "name this parameter")
		}
		for _, name := range field.Names {
			obj := sig.Params().At(len(c.f.params))
			wire := c.wire(field.Type, obj.Type())
			c.f.params = append(c.f.params, obj.Type())
			c.f.wires = append(c.f.wires, wire)
			params = append(params, c.declare(name)+": "+wire.typeScript())
		}
	}
	c.f.result = c.wire(decl.Type.Results.List[0].Type, sig.Results().At(0).Type())

	ast.Inspect(decl.Body, func(n ast.Node) bool {
		if assign, ok := n.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 {
			if to, ok := assign.Lhs[0].(*ast.Ident); ok && c.appendsTo(assign.Rhs[0], c.info.ObjectOf(to)) != nil {
				obj := c.info.ObjectOf(to)
				if c.names[obj] != "" { // so far only parameters have names
					c.fail(assign, "the caller holds %[1]s too; append to a copy, such as out := append(%[2]s{}, %[1]s...)", to.Name, types.TypeString(obj.Type(), types.RelativeTo(fn.Pkg())))
				}
				c.grows[obj] = true
			}
		}
		return true
	})
	at := c.refs.imp.fs.PositionFor(decl.Pos(), false)
	c.line("// %s of %s", fn.Name(), sourceFileID(at.Filename, ""))
	c.line("function %s(%s): %s {", c.f.name, strings.Join(params, ", "), c.f.result.typeScript())
	c.block(decl.Body.List)
	c.line("}")
	c.f.code = c.out.String()
}

func (c *sharedCompiler) wire(n ast.Node, t types.Type) *wireType {
	probe := *c.refs.imp.p
	probe.diagnostics = nil
	w := probe.checkWire(t, c.refs.imp.fs, fragment{}, make(map[types.Type]*wireType))
	if w == nil {
		c.fail(n, "%s", probe.diagnostics[0].Message)
	}
	return w
}

// declare names a variable. Go lets an inner variable read the one it shadows in
// its own declaration, so no two have the same name.
func (c *sharedCompiler) declare(id *ast.Ident) string {
	name := id.Name
	for i := 1; c.used[name] || reservedJS[name]; i++ {
		name = id.Name + "$" + strconv.Itoa(i)
	}
	c.used[name] = true
	if obj := c.info.Defs[id]; obj != nil {
		c.names[obj] = name
	}
	return name
}

func (c *sharedCompiler) typeOf(id *ast.Ident) string {
	obj := c.info.ObjectOf(id)
	w := c.wire(id, obj.Type())
	if c.grows[obj] {
		return "(" + w.elem.typeScript() + ")[]"
	}
	return w.typeScript()
}

func (c *sharedCompiler) block(list []ast.Stmt) {
	c.indent++
	for _, s := range list {
		c.stmt(s)
	}
	c.indent--
}

func (c *sharedCompiler) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.EmptyStmt:
	case *ast.BlockStmt:
		c.line("{")
		c.block(s.List)
		c.line("}")
	case *ast.ReturnStmt:
		if id, ok := ast.Unparen(s.Results[0]).(*ast.Ident); ok && c.grows[c.info.Uses[id]] {
			c.line("return %s;", c.names[c.info.Uses[id]])
			return
		}
		c.line("return %s;", c.expr(s.Results[0]))
	case *ast.DeclStmt:
		c.decl(s.Decl.(*ast.GenDecl))
	case *ast.AssignStmt, *ast.IncDecStmt:
		c.line("%s;", c.simple(s))
	case *ast.IfStmt:
		c.scoped(s.Init, func() {
			if known := c.info.Types[s.Cond].Value; known != nil { // leave out dead code
				if constant.BoolVal(known) {
					c.stmt(s.Body)
				} else if s.Else != nil {
					c.stmt(s.Else)
				}
				return
			}
			c.line("if (%s) {", c.expr(s.Cond))
			c.block(s.Body.List)
			if s.Else != nil {
				c.line("} else {")
				c.indent++
				c.stmt(s.Else)
				c.indent--
			}
			c.line("}")
		})
	case *ast.ForStmt:
		c.scoped(s.Init, func() {
			cond, post := "", ""
			if s.Cond != nil {
				cond = c.expr(s.Cond)
			}
			if s.Post != nil {
				post = c.simple(s.Post)
			}
			c.line("for (; %s; %s) {", cond, post)
			c.block(s.Body.List)
			c.line("}")
		})
	case *ast.RangeStmt:
		c.rangeStmt(s)
	case *ast.SwitchStmt:
		c.scoped(s.Init, func() { c.switchStmt(s) })
	case *ast.BranchStmt:
		if s.Label != nil || s.Tok != token.BREAK && s.Tok != token.CONTINUE {
			c.fail(s, "a shared function cannot use labels, goto or fallthrough")
		}
		c.line("%s;", s.Tok)
	default:
		c.fail(s, "this statement cannot run in the browser")
	}
}

// scoped writes a statement with the variables of its init statement.
func (c *sharedCompiler) scoped(init ast.Stmt, write func()) {
	if init == nil {
		write()
		return
	}
	c.line("{")
	c.indent++
	c.stmt(init)
	write()
	c.indent--
	c.line("}")
}

func (c *sharedCompiler) decl(d *ast.GenDecl) {
	if d.Tok == token.CONST {
		return // each use has the value
	}
	if d.Tok != token.VAR {
		c.fail(d, "declare this type outside the shared function")
	}
	for _, spec := range d.Specs {
		spec := spec.(*ast.ValueSpec)
		if len(spec.Values) > 0 && len(spec.Values) != len(spec.Names) {
			c.fail(spec, "a shared function returns one value")
		}
		// All values come first: they cannot refer to the new names.
		values := make([]string, len(spec.Names))
		for i, name := range spec.Names {
			if len(spec.Values) > 0 {
				values[i] = c.value(name, spec.Values[i])
			} else {
				values[i] = c.zero(name, c.info.Defs[name].Type())
			}
		}
		for i, name := range spec.Names {
			if name.Name == "_" {
				c.line("void %s;", values[i])
				continue
			}
			typ := c.typeOf(name)
			c.line("let %s: %s = %s;", c.declare(name), typ, values[i])
		}
	}
}

// value translates what a variable gets.
func (c *sharedCompiler) value(to *ast.Ident, e ast.Expr) string {
	if c.grows[c.info.ObjectOf(to)] {
		js, ok := c.fresh(e)
		if !ok {
			c.fail(e, "%s is appended to, so it must start as a new slice, such as append([]T{}, items...)", to.Name)
		}
		return js
	}
	return c.expr(e)
}

// simple translates a statement that can also be the last part of a for clause.
func (c *sharedCompiler) simple(s ast.Stmt) string {
	if s, ok := s.(*ast.IncDecStmt); ok {
		op := token.ADD
		if s.Tok == token.DEC {
			op = token.SUB
		}
		id := c.variable(s.X)
		return c.names[c.info.Uses[id]] + " = " + c.arithmetic(s, op, s.X, nil)
	}
	assign, ok := s.(*ast.AssignStmt)
	if !ok {
		c.fail(s, "this statement cannot run in the browser")
	}
	if len(assign.Lhs) != len(assign.Rhs) {
		c.fail(s, "a shared function returns one value")
	}
	if assign.Tok != token.ASSIGN && assign.Tok != token.DEFINE {
		id := c.variable(assign.Lhs[0])
		op := assign.Tok - token.ADD_ASSIGN + token.ADD
		return c.names[c.info.Uses[id]] + " = " + c.arithmetic(s, op, assign.Lhs[0], assign.Rhs[0])
	}
	if len(assign.Lhs) == 1 {
		id := c.variable(assign.Lhs[0])
		obj := c.info.ObjectOf(id)
		if call := c.appendsTo(assign.Rhs[0], obj); call != nil && assign.Tok == token.ASSIGN {
			name := c.names[obj]
			if call.Ellipsis.IsValid() {
				return name + " = " + name + ".concat(" + c.expr(call.Args[1]) + ")"
			}
			return name + ".push(" + c.list(call.Args[1:]) + ")"
		}
		if id.Name == "_" {
			return "void " + c.expr(assign.Rhs[0])
		}
		value := c.value(id, assign.Rhs[0])
		if c.info.Defs[id] == nil {
			return c.names[obj] + " = " + value
		}
		typ := c.typeOf(id)
		return "let " + c.declare(id) + ": " + typ + " = " + value
	}
	// All values come before the first change.
	values := make([]string, len(assign.Rhs))
	for i, e := range assign.Rhs {
		id := c.variable(assign.Lhs[i])
		if id.Name != "_" && (c.grows[c.info.ObjectOf(id)] || (assign.Tok == token.DEFINE) != (c.info.Defs[id] != nil)) {
			c.fail(id, "set this variable in a statement of its own")
		}
		values[i] = c.expr(e)
	}
	names, typs := make([]string, len(values)), make([]string, len(values))
	for i, e := range assign.Lhs {
		id := c.variable(e)
		if id.Name == "_" { // a hole in the pattern
			typs[i] = "unknown"
			continue
		}
		typs[i] = c.typeOf(id)
		if assign.Tok == token.DEFINE {
			c.declare(id)
		}
		names[i] = c.names[c.info.ObjectOf(id)]
	}
	if assign.Tok == token.DEFINE {
		return fmt.Sprintf("let [%s]: [%s] = [%s]", strings.Join(names, ", "), strings.Join(typs, ", "), strings.Join(values, ", "))
	}
	return fmt.Sprintf("[%s] = [%s]", strings.Join(names, ", "), strings.Join(values, ", "))
}

// variable returns the local variable that a statement sets.
func (c *sharedCompiler) variable(e ast.Expr) *ast.Ident {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		c.fail(e, "a shared function cannot change a field or element, which others may hold; make a new value")
	}
	if id.Name != "_" && c.info.Defs[id] == nil && c.names[c.info.Uses[id]] == "" {
		c.fail(e, "a shared function can only change its own variables")
	}
	return id
}

// appendsTo returns the call if e is append(obj, ...).
func (c *sharedCompiler) appendsTo(e ast.Expr, obj types.Object) *ast.CallExpr {
	if call := c.builtin(e, "append"); call != nil {
		if from, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok && obj != nil && c.info.Uses[from] == obj {
			return call
		}
	}
	return nil
}

func (c *sharedCompiler) builtin(e ast.Expr, name string) *ast.CallExpr {
	if call, ok := ast.Unparen(e).(*ast.CallExpr); ok && c.info.Types[call.Fun].IsBuiltin() {
		if fn, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && fn.Name == name {
			return call
		}
	}
	return nil
}

// fresh translates an expression for a slice that nothing else holds.
func (c *sharedCompiler) fresh(e ast.Expr) (string, bool) {
	e = ast.Unparen(e)
	if c.info.Types[e].IsNil() {
		return "[]", true
	}
	if _, ok := e.(*ast.CompositeLit); ok {
		return c.expr(e), true
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	if c.info.Types[call.Fun].IsType() {
		return c.fresh(call.Args[0])
	}
	if c.builtin(e, "make") != nil {
		size := c.info.Types[call.Args[min(1, len(call.Args)-1)]].Value
		return "[]", size != nil && constant.Sign(size) == 0
	}
	if c.builtin(e, "append") != nil {
		first, ok := c.fresh(call.Args[0])
		if !ok {
			return "", false
		}
		first = strings.TrimSuffix(first, "]")
		if len(call.Args) == 1 {
			return first + "]", true
		}
		if first != "[" {
			first += ", "
		}
		if call.Ellipsis.IsValid() {
			first += "..."
		}
		return first + c.list(call.Args[1:]) + "]", true
	}
	return "", false
}

func (c *sharedCompiler) rangeStmt(s *ast.RangeStmt) {
	key, _ := s.Key.(*ast.Ident)
	value, _ := s.Value.(*ast.Ident)
	if s.Tok == token.ASSIGN {
		c.fail(s, "declare the variables of the loop with :=")
	}
	if key != nil && key.Name == "_" {
		key = nil
	}
	if value != nil && value.Name == "_" {
		value = nil
	}
	switch t := c.info.TypeOf(s.X).Underlying().(type) {
	case *types.Slice:
		items := c.expr(s.X)
		switch {
		case value == nil && key == nil:
			c.line("for (const %s of %s) {", c.temporary("_"), items)
		case value == nil:
			c.line("for (let %s of %s.keys()) {", c.declare(key), items)
		case key == nil:
			c.line("for (let %s of %s) {", c.declare(value), items)
		default:
			c.line("for (let [%s, %s] of %s.entries()) {", c.declare(key), c.declare(value), items)
		}
		c.block(s.Body.List)
		c.line("}")
	case *types.Basic:
		if t.Info()&types.IsInteger == 0 {
			c.fail(s.X, "a shared function cannot loop over a string: Go and browsers divide it differently")
		}
		count, end := c.temporary("i"), c.temporary("n")
		c.line("for (let %[1]s = 0, %[2]s = %[3]s; %[1]s < %[2]s; %[1]s++) {", count, end, c.expr(s.X))
		if key != nil {
			c.indent++
			c.line("let %s = %s;", c.declare(key), count) // the body may change it
			c.indent--
		}
		c.block(s.Body.List)
		c.line("}")
	default:
		c.fail(s.X, "a shared function can only loop over a slice or an integer")
	}
}

func (c *sharedCompiler) temporary(name string) string {
	return c.declare(ast.NewIdent(name + "$"))
}

func (c *sharedCompiler) switchStmt(s *ast.SwitchStmt) {
	tag := ""
	if s.Tag != nil {
		value := c.expr(s.Tag)
		kind := c.kind(s.Tag, c.info.TypeOf(s.Tag))
		tag = c.temporary("tag")
		c.line("let %s: %s = %s;", tag, (&wireType{kind: kind}).typeScript(), value)
	}
	c.line("switch (true) {")
	c.indent++
	for _, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		if clause.List == nil {
			c.line("default:")
		}
		for _, e := range clause.List {
			if tag == "" {
				c.line("case %s:", c.expr(e))
			} else {
				c.line("case %s === %s:", tag, c.expr(e))
			}
		}
		c.line("{")
		c.block(clause.Body)
		c.line("}")
		c.line("break;")
	}
	c.indent--
	c.line("}")
}

func (c *sharedCompiler) list(list []ast.Expr) string {
	var out []string
	for _, e := range list {
		out = append(out, c.expr(e))
	}
	return strings.Join(out, ", ")
}

// kind returns the kind of a scalar.
func (c *sharedCompiler) kind(n ast.Node, t types.Type) wireKind {
	if basic, ok := t.Underlying().(*types.Basic); ok {
		switch info := basic.Info(); {
		case info&types.IsString != 0:
			return wireString
		case info&types.IsBoolean != 0:
			return wireBool
		case info&types.IsInteger != 0:
			return wireInt
		case info&types.IsFloat != 0 && basic.Kind() != types.Float32:
			return wireFloat
		}
	}
	c.fail(n, "a value of type %s cannot be used here in a shared function", types.TypeString(t, types.RelativeTo(c.refs.own)))
	return wireInvalid
}

func (c *sharedCompiler) constant(e ast.Expr, tv types.TypeAndValue) string {
	js := ""
	switch c.kind(e, tv.Type) {
	case wireBool:
		return strconv.FormatBool(constant.BoolVal(tv.Value))
	case wireString:
		s := constant.StringVal(tv.Value)
		if !utf8.ValidString(s) {
			c.fail(e, "a string in a shared function must be valid UTF-8")
		}
		return jsQuote(s)
	case wireInt:
		value, ok := constant.Int64Val(constant.ToInt(tv.Value))
		if !ok || value < -maxWireInt || value > maxWireInt {
			c.fail(e, "integers in a shared function must be within ±(2^53-1)")
		}
		js = strconv.FormatInt(value, 10)
	case wireFloat:
		value, _ := constant.Float64Val(tv.Value)
		if math.IsInf(value, 0) {
			c.fail(e, "this constant is too large")
		}
		js = strconv.FormatFloat(value, 'g', -1, 64)
	}
	if js[0] == '-' {
		return "(" + js + ")"
	}
	return js
}

func (c *sharedCompiler) zero(n ast.Node, t types.Type) string {
	w := c.wire(n, t)
	switch w.kind {
	case wireString:
		return `""`
	case wireBool:
		return "false"
	case wireSlice:
		return "[]"
	case wireStruct:
		return c.structure(n, t.Underlying().(*types.Struct), w, nil)
	}
	return "0"
}

func (c *sharedCompiler) structure(n ast.Node, t *types.Struct, w *wireType, set map[string]string) string {
	var fields []string
	for field := range t.Fields() {
		value, ok := set[field.Name()]
		if !ok {
			value = c.zero(n, field.Type())
		}
		fields = append(fields, jsQuote(w.fields[field.Name()].json)+": "+value)
	}
	return "{ " + strings.Join(fields, ", ") + " }"
}

func (c *sharedCompiler) expr(e ast.Expr) string {
	tv := c.info.Types[e]
	if tv.Value != nil {
		return c.constant(e, tv)
	}
	if tv.IsNil() {
		return "[]"
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.expr(e.X)
	case *ast.Ident:
		obj := c.info.Uses[e]
		name := c.names[obj]
		if name == "" {
			c.fail(e, "a shared function can only use its own variables, not %s", e.Name)
		}
		if c.grows[obj] {
			return name + ".slice()" // it may still change
		}
		return name
	case *ast.CompositeLit:
		return c.composite(e)
	case *ast.SelectorExpr:
		if t, ok := c.info.TypeOf(e.X).Underlying().(*types.Struct); ok && t.NumFields() > 0 {
			if field, ok := c.wire(e.X, c.info.TypeOf(e.X)).fields[e.Sel.Name]; ok {
				return c.expr(e.X) + "[" + jsQuote(field.json) + "]"
			}
		}
	case *ast.IndexExpr:
		c.sliceOnly(e.X)
		return c.helper("at") + "(" + c.direct(e.X) + ", " + c.expr(e.Index) + ")"
	case *ast.SliceExpr:
		c.sliceOnly(e.X)
		if e.Slice3 {
			c.fail(e, "a shared function cannot set the capacity of a slice")
		}
		low := "0"
		if e.Low != nil {
			low = c.expr(e.Low)
		}
		args := c.direct(e.X) + ", " + low
		if e.High != nil {
			args += ", " + c.expr(e.High)
		}
		return c.helper("slice") + "(" + args + ")"
	case *ast.UnaryExpr:
		switch kind := c.kind(e, tv.Type); {
		case e.Op == token.NOT:
			return "(!" + c.expr(e.X) + ")"
		case e.Op == token.ADD:
			return c.expr(e.X)
		case e.Op == token.SUB && kind == wireFloat:
			return "(-" + c.expr(e.X) + ")"
		case e.Op == token.SUB:
			c.wide(e.X)
			return "(0 - " + c.expr(e.X) + ")"
		}
	case *ast.BinaryExpr:
		return c.binary(e)
	case *ast.CallExpr:
		return c.call(e)
	}
	c.fail(e, "this expression cannot run in the browser")
	return ""
}

// direct translates a slice that is only read right away.
func (c *sharedCompiler) direct(e ast.Expr) string {
	if id, ok := ast.Unparen(e).(*ast.Ident); ok && c.grows[c.info.Uses[id]] {
		return c.names[c.info.Uses[id]]
	}
	return c.expr(e)
}

func (c *sharedCompiler) sliceOnly(e ast.Expr) {
	if _, ok := c.info.TypeOf(e).Underlying().(*types.Slice); !ok {
		c.fail(e, "a shared function can only index slices: Go and browsers divide strings differently")
	}
}

func (c *sharedCompiler) composite(e *ast.CompositeLit) string {
	t := c.info.TypeOf(e)
	w := c.wire(e, t)
	if w.kind == wireSlice {
		for _, item := range e.Elts {
			if _, ok := item.(*ast.KeyValueExpr); ok {
				c.fail(item, "list the elements without their index")
			}
		}
		return "[" + c.list(e.Elts) + "]"
	}
	fields := t.Underlying().(*types.Struct)
	set := make(map[string]string)
	for i, item := range e.Elts {
		if pair, ok := item.(*ast.KeyValueExpr); ok {
			set[pair.Key.(*ast.Ident).Name] = c.expr(pair.Value)
		} else {
			set[fields.Field(i).Name()] = c.expr(item)
		}
	}
	return c.structure(e, fields, w, set)
}

func (c *sharedCompiler) binary(e *ast.BinaryExpr) string {
	switch e.Op {
	case token.LAND, token.LOR:
		return "(" + c.expr(e.X) + " " + e.Op.String() + " " + c.expr(e.Y) + ")"
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return c.arithmetic(e, e.Op, e.X, e.Y)
	}
	if c.info.Types[e.X].IsNil() || c.info.Types[e.Y].IsNil() {
		c.fail(e, "the browser has no nil slices; compare len with 0")
	}
	kind := c.kind(e.X, c.info.TypeOf(e.X))
	c.kind(e.Y, c.info.TypeOf(e.Y))
	x, y := c.factor(e.X), c.factor(e.Y)
	op := e.Op.String()
	switch {
	case e.Op != token.EQL && e.Op != token.NEQ:
		if kind == wireString {
			return "(" + c.helper("compareString") + "(" + x + ", " + y + ") " + op + " 0)"
		}
	case kind == wireBool:
		return "((" + x + " as boolean) " + op + "= " + y + ")" // it may be known here, which TypeScript rejects
	default:
		op += "="
	}
	return "(" + x + " " + op + " " + y + ")"
}

// arithmetic translates x op y, or x op 1 without y.
func (c *sharedCompiler) arithmetic(n ast.Node, op token.Token, x, y ast.Expr) string {
	kind := c.kind(x, c.info.TypeOf(x))
	if kind == wireFloat && op == token.MUL && n != c.rounded && c.f.product == nil {
		c.f.product = c.errorAt(n.Pos(), "write float64(a * b) for this product: when Go adds to it, it may skip a rounding that browsers do")
	}
	operand := c.expr
	if op == token.MUL || op == token.QUO {
		operand = c.factor
	}
	left, right := operand(x), "1"
	if y != nil {
		c.kind(y, c.info.TypeOf(y))
		right = operand(y)
	}
	js := "(" + left + " " + op.String() + " " + right + ")"
	switch {
	case kind == wireString && op == token.ADD:
		return js
	case kind == wireFloat:
		switch op {
		case token.ADD, token.SUB:
			c.f.sums = true
			return js
		case token.MUL, token.QUO:
			return js
		}
	case kind == wireInt:
		c.wide(x)
		switch op {
		case token.ADD, token.SUB:
			return c.helper("safeInteger") + js
		case token.MUL:
			return c.helper("safeInteger") + "(" + left + " * " + right + " + 0)" // no -0
		case token.QUO, token.REM:
			return c.helper("integerOp") + "(" + jsQuote(op.String()) + ", " + left + ", " + right + ")"
		}
	}
	c.fail(n, "a shared function cannot use the operator %s here", op)
	return ""
}

// factor translates an operand that Go rounds before it uses it, or that it cannot
// merge with an addition.
func (c *sharedCompiler) factor(e ast.Expr) string {
	c.rounded = ast.Unparen(e)
	return c.expr(e)
}

// wide fails for integers that wrap around before 2^53.
func (c *sharedCompiler) wide(e ast.Expr) {
	switch t := c.info.TypeOf(e).Underlying().(*types.Basic); t.Kind() {
	case types.Int, types.Int64, types.UntypedInt, types.UntypedRune:
	default:
		c.fail(e, "arithmetic with %s can wrap around in Go; convert it to int first", t)
	}
}

func (c *sharedCompiler) call(e *ast.CallExpr) string {
	fun := c.info.Types[e.Fun]
	switch {
	case fun.IsType():
		return c.convert(e, fun.Type, e.Args[0])
	case fun.IsBuiltin():
		name := ast.Unparen(e.Fun).(*ast.Ident).Name
		switch name {
		case "len":
			if _, ok := c.info.TypeOf(e.Args[0]).Underlying().(*types.Slice); ok {
				return c.direct(e.Args[0]) + ".length"
			}
			c.kind(e.Args[0], c.info.TypeOf(e.Args[0]))
			return c.helper("byteLength") + "(" + c.expr(e.Args[0]) + ")"
		case "min", "max":
			if c.kind(e, c.info.TypeOf(e)) != wireString {
				return "Math." + name + "(" + c.list(e.Args) + ")"
			}
		case "append", "make":
			if js, ok := c.fresh(e); ok {
				return js
			}
			c.fail(e, "append to a variable of this function, as in out = append(out, item), or to a new slice")
		}
		c.fail(e, "a shared function cannot call %s", name)
	}
	var id *ast.Ident
	switch fun := ast.Unparen(e.Fun).(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	default:
		c.fail(e, "a shared function can only call functions by name")
	}
	fn, ok := c.info.Uses[id].(*types.Func)
	if !ok || fn.Signature().Recv() != nil {
		c.fail(e, "a shared function cannot call methods or function values")
	}
	if js, ok := sharedStdJS[fn.Pkg().Path()+"."+fn.Name()]; ok {
		var args []any
		for _, arg := range e.Args {
			args = append(args, c.factor(arg))
		}
		return fmt.Sprintf(strings.Replace(js, "DOM.", c.helper(""), 1), args...)
	}
	called := c.refs.function(fn, c.prefix)
	if called.err != nil {
		if c.refs.imp.funcs[fn] == nil {
			c.fail(e, "%s is not a shared function; %v", fn.Name(), called.err)
		}
		panic(sharedError{called.err})
	}
	c.f.calls = append(c.f.calls, called)
	return called.name + "(" + c.list(e.Args) + ")"
}

func (c *sharedCompiler) convert(n ast.Node, to types.Type, arg ast.Expr) string {
	from := c.info.TypeOf(arg)
	if c.info.Types[arg].IsNil() {
		return "[]"
	}
	if types.Identical(to.Underlying(), from.Underlying()) {
		if _, ok := to.Underlying().(*types.Struct); !ok {
			return c.factor(arg)
		}
	}
	source, target := c.kind(arg, from), c.kind(n, to)
	if target == wireInt {
		if kind := to.Underlying().(*types.Basic).Kind(); kind != types.Int && kind != types.Int64 {
			c.fail(n, "a shared function can only convert to int, int64, float64 and string types")
		}
		if source == wireFloat {
			return c.helper("safeInteger") + "(Math.trunc(" + c.factor(arg) + ") + 0)" // no -0
		}
	}
	if source != target && !(source == wireInt && target == wireFloat) {
		c.fail(n, "a shared function cannot convert %s to %s", from, to)
	}
	return c.factor(arg)
}
