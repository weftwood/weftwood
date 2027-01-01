package compiler

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	goparser "go/parser"
	"go/token"
	"go/types"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxWireInt = 1<<53 - 1

type islandExpr struct {
	goCode     string
	jsCode     string
	typ        *wireType
	at         int
	untypedInt bool
	intVal     int64
}

type exprScope map[string]islandExpr

type exprCompiler struct {
	parser *parser
	prefix string
	scope  exprScope
	pkg    *types.Package
	specs  []*ast.ImportSpec // of the file with the expressions
	callAt *int              // where a component is used, for the expressions in it
	std    *[]string         // functions of the standard library that the file calls
	goOnly bool              // for markup that stays as it is in Go if it calls one
}

func (x exprCompiler) parse(f fragment) *islandExpr {
	n, err := goparser.ParseExpr(f.text)
	if err != nil {
		x.parser.span(f, exprError, "expected a shared expression: %v", err)
		return nil
	}
	out := x.lower(f, n, 0)
	if out != nil {
		out.at = f.at
		if x.callAt != nil {
			out.at = *x.callAt
		}
	}
	return out
}

func subexpr(f fragment, n ast.Node) fragment {
	start, end := int(n.Pos())-1, int(n.End())-1
	return fragment{f.text[start:end], f.at + start}
}

func (x exprCompiler) bad(f fragment, n ast.Expr, msg string) *islandExpr {
	x.parser.span(subexpr(f, n), exprError, "%s; use a shared literal, wire field, state value, operator, or len", msg)
	return nil
}

func (x exprCompiler) lower(f fragment, n ast.Expr, depth int) *islandExpr {
	if depth == maxDepth {
		return x.bad(f, n, "shared expression is too deeply nested")
	}
	recurse := func(n ast.Expr) *islandExpr { return x.lower(f, n, depth+1) }
	switch n := n.(type) {
	case *ast.ParenExpr:
		return recurse(n.X)
	case *ast.Ident:
		if ref, ok := x.scope[n.Name]; ok {
			return &ref
		}
		if n.Name == "true" || n.Name == "false" {
			return &islandExpr{goCode: n.Name, jsCode: n.Name, typ: boolWire}
		}
		return x.bad(f, n, "unknown shared name "+n.Name)
	case *ast.BasicLit:
		switch n.Kind {
		case token.INT:
			value, ok := constant.Int64Val(constant.MakeFromLiteral(n.Value, token.INT, 0))
			if ok && value >= 0 && value <= maxWireInt {
				dec := strconv.FormatInt(value, 10)
				return &islandExpr{goCode: "int64(" + dec + ")", jsCode: dec, typ: intWire, untypedInt: true, intVal: value}
			}
			return x.bad(f, n, "integer literal must be within ±(2^53-1)")
		case token.FLOAT:
			if strings.HasPrefix(n.Value, "0x") || strings.HasPrefix(n.Value, "0X") {
				return x.bad(f, n, "hexadecimal float literals are not supported; use decimal float syntax")
			}
			value, _ := constant.Float64Val(constant.MakeFromLiteral(n.Value, token.FLOAT, 0))
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return x.bad(f, n, "float literal must be finite")
			}
			dec := strconv.FormatFloat(value, 'g', -1, 64)
			return &islandExpr{goCode: "float64(" + dec + ")", jsCode: dec, typ: floatWire}
		case token.IMAG:
			return x.bad(f, n, "imaginary literals are not supported")
		case token.STRING:
			value, err := strconv.Unquote(n.Value)
			if err == nil && utf8.ValidString(value) {
				return &islandExpr{goCode: strconv.Quote(value), jsCode: jsQuote(value), typ: stringWire}
			}
			return x.bad(f, n, "string literal must be valid UTF-8")
		}
		return x.bad(f, n, "literal must be a valid UTF-8 string, an integer within ±(2^53-1), or a decimal float")
	case *ast.SelectorExpr:
		base := recurse(n.X)
		if base == nil {
			return nil
		}
		field, ok := base.typ.fields[n.Sel.Name]
		if !ok {
			return x.bad(f, n, "field must be declared on a public wire struct")
		}
		return x.ref(base.goCode+"."+n.Sel.Name, base.jsCode+"["+jsQuote(field.json)+"]", field.typ)
	case *ast.UnaryExpr:
		arg := recurse(n.X)
		if arg == nil {
			return nil
		}
		switch {
		case n.Op == token.NOT && arg.typ.kind == wireBool:
			return &islandExpr{goCode: "(!" + arg.goCode + ")", jsCode: "(!" + arg.jsCode + ")", typ: boolWire}
		case n.Op == token.ADD && (arg.typ.kind == wireInt || arg.typ.kind == wireFloat):
			return arg
		case n.Op == token.SUB && arg.typ.kind == wireInt:
			return &islandExpr{
				goCode:     "(-" + arg.goCode + ")",
				jsCode:     x.jsHelper("integerOp") + "('-',0," + arg.jsCode + ")",
				typ:        intWire,
				untypedInt: arg.untypedInt,
				intVal:     -arg.intVal,
			}
		case n.Op == token.SUB && arg.typ.kind == wireFloat:
			return &islandExpr{
				goCode: fmt.Sprintf("%sRender.FloatNeg(%s)", x.prefix, arg.goCode),
				jsCode: "(-" + arg.jsCode + ")",
				typ:    floatWire,
			}
		}
		return x.bad(f, n, "unsupported unary operator or operand type")
	case *ast.BinaryExpr:
		left, right := recurse(n.X), recurse(n.Y)
		if left == nil || right == nil {
			return nil
		}
		return x.binary(f, n, left, right)
	case *ast.CallExpr:
		name, ok := n.Fun.(*ast.Ident)
		if ok && name.Name == "sortBy" {
			return x.sortBy(f, n, depth+1)
		}
		if ok && name.Name == "float64" {
			if len(n.Args) != 1 || n.Ellipsis.IsValid() {
				return x.bad(f, n, "float64 requires one argument")
			}
			arg := recurse(n.Args[0])
			if arg == nil {
				return nil
			}
			switch arg.typ.kind {
			case wireInt:
				if arg.untypedInt {
					return x.asFloat(arg)
				}
				return &islandExpr{goCode: "float64(" + arg.goCode + ")", jsCode: arg.jsCode, typ: floatWire}
			case wireFloat:
				return &islandExpr{goCode: "float64(" + arg.goCode + ")", jsCode: arg.jsCode, typ: floatWire}
			}
			return x.bad(f, n, "float64 requires an integer or float argument")
		}
		if !ok || name.Name != "len" {
			return x.call(f, n, depth+1)
		}
		if len(n.Args) != 1 || n.Ellipsis.IsValid() {
			return x.bad(f, n, "len requires a string or slice")
		}
		arg := recurse(n.Args[0])
		if arg == nil {
			return nil
		}
		switch arg.typ.kind {
		case wireString:
			return &islandExpr{goCode: "int64(len(" + arg.goCode + "))", jsCode: x.jsHelper("byteLength") + "(" + arg.jsCode + ")", typ: intWire}
		case wireSlice:
			return &islandExpr{goCode: "int64(len(" + arg.goCode + "))", jsCode: arg.jsCode + ".length", typ: intWire}
		}
		return x.bad(f, n, "len requires a string or slice")
	}
	return x.bad(f, n, "this expression cannot be evaluated in both Go and the browser")
}

func (x exprCompiler) sortBy(f fragment, n *ast.CallExpr, depth int) *islandExpr {
	if len(n.Args) < 5 || n.Ellipsis.IsValid() {
		return x.bad(f, n, "use sortBy(items, enabled, item, item.Field, \"first\", ...)")
	}
	items := x.lower(f, n.Args[0], depth)
	enabled := x.lower(f, n.Args[1], depth)
	if items == nil || enabled == nil {
		return nil
	}
	if items.typ.kind != wireSlice || enabled.typ.kind != wireBool {
		return x.bad(f, n, "sortBy requires a slice and a boolean enable flag")
	}
	item, ok := n.Args[2].(*ast.Ident)
	if !ok || item.Name == "_" || sharedNames[item.Name] {
		return x.bad(f, n.Args[2], "sortBy needs an item identifier")
	}
	elem, ok := x.goType(items.typ.elemType)
	if !ok {
		return x.bad(f, n.Args[0], "sortBy needs elements of an exported type")
	}
	for name, ref := range x.scope {
		if ref.goCode == name && nameIn(fragment{text: elem}, map[string]bool{name: true}) {
			return x.bad(f, n.Args[0], "rename the island props parameter so it does not shadow the sortBy element type")
		}
	}
	goItem := x.prefix + "SortItem" + strconv.Itoa(int(n.Pos()))
	keyCompiler := x
	keyCompiler.scope = exprScope{item.Name: *x.ref(goItem, goItem, items.typ.elem)}
	key := keyCompiler.lower(f, n.Args[3], depth)
	if key == nil {
		return nil
	}
	if key.typ.kind != wireString {
		return x.bad(f, n.Args[3], "sortBy needs a string key")
	}
	var goOrder, jsOrder []string
	seen := make(map[string]bool)
	for _, arg := range n.Args[4:] {
		lit, ok := arg.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return x.bad(f, arg, "sortBy order needs string literals")
		}
		value := x.lower(f, lit, depth)
		if value == nil {
			return nil
		}
		if seen[value.goCode] {
			return x.bad(f, arg, "sortBy order repeats a string")
		}
		seen[value.goCode] = true
		goOrder = append(goOrder, value.goCode)
		jsOrder = append(jsOrder, value.jsCode)
	}
	return &islandExpr{
		goCode: fmt.Sprintf("%sRender.SortIslandBy(%s, %s, func(%s %s) string { return %s }, %s)",
			x.prefix, items.goCode, enabled.goCode, goItem, elem, key.goCode, strings.Join(goOrder, ", ")),
		jsCode: fmt.Sprintf("%s(%s, %s, (%s) => %s, [%s])",
			x.jsHelper("sortBy"), items.jsCode, enabled.jsCode, goItem, key.jsCode, strings.Join(jsOrder, ", ")),
		typ: items.typ,
	}
}

// call translates a call of a function that is marked as shared.
func (x exprCompiler) call(f fragment, n *ast.CallExpr, depth int) *islandExpr {
	refs := x.parser.refs
	var fn *types.Func
	goName, written := "", ""
	switch fun := n.Fun.(type) {
	case *ast.Ident:
		written = fun.Name
		fn, _ = x.pkg.Scope().Lookup(fun.Name).(*types.Func)
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok && !x.has(id.Name) {
			written = id.Name + "." + fun.Sel.Name
			if pkg := refs.imp.importedAs(x.specs, id.Name); pkg != nil && fun.Sel.IsExported() {
				fn, _ = pkg.Scope().Lookup(fun.Sel.Name).(*types.Func)
			}
		}
	}
	builtin := (written == "min" || written == "max") && !x.has(written) && x.pkg.Scope().Lookup(written) == nil
	std := isStd(fn)
	if !builtin && !std && (fn == nil || refs.imp.funcs[fn] == nil) || n.Ellipsis.IsValid() || x.goOnly && (builtin || std) {
		return x.bad(f, n, "only len, sortBy, float64 and functions of this module marked "+sharedDirective+" can be called in a shared expression, and of Go "+stdNames())
	}
	if builtin {
		return x.minMax(f, n, written, depth)
	}
	fail := func(n ast.Expr, format string, args ...any) *islandExpr {
		x.parser.span(subexpr(f, n), exprError, "%s cannot be called here: %s", written, fmt.Sprintf(format, args...))
		return nil
	}
	switch {
	case std && x.callAt != nil:
		goName = x.stdImport(fn.Pkg().Path()) + "." + fn.Name()
	case fn.Pkg() == refs.own:
		goName = fn.Name()
	case !fn.Exported():
		return fail(n.Fun, "another package uses this component, so export the function")
	case x.callAt == nil:
		goName = written
	default:
		goName = refs.goImport(x.prefix, fn.Pkg().Path()) + "." + fn.Name()
	}
	var shared *sharedFunc
	if std {
		shared = x.stdFunc(fn)
		if x.callAt == nil {
			*x.std = append(*x.std, written)
		}
	} else {
		shared = refs.function(fn, x.prefix)
	}
	if err := shared.check(); err != nil {
		return fail(n.Fun, "%v", err)
	}
	if len(n.Args) != len(shared.params) {
		return fail(n, "it has %d parameters", len(shared.params))
	}
	var goArgs, jsArgs []string
	for i, arg := range n.Args {
		value := x.lower(f, arg, depth)
		if value == nil {
			return nil
		}
		want, wire := shared.params[i], shared.wires[i]
		if wire.kind == wireFloat && value.untypedInt {
			value = x.asFloat(value)
		}
		typ := types.TypeString(want, types.RelativeTo(refs.own))
		if value.typ.kind != wire.kind || !types.Identical(value.typ.elemType, wire.elemType) || !types.Identical(value.typ.goType, wire.goType) {
			return fail(arg, "this parameter has the type %s", typ)
		}
		goArg := value.goCode
		if _, named := want.(*types.Named); named && wire.kind != wireStruct || scalar(value) {
			spelled, ok := x.goType(want)
			if !ok {
				return fail(arg, "export the type %s", typ)
			}
			goArg = spelled + "(" + goArg + ")"
		}
		goArgs = append(goArgs, goArg)
		jsArgs = append(jsArgs, value.jsCode)
	}
	goCode := goName + "(" + strings.Join(goArgs, ", ") + ")"
	jsCode, ok := stdCall(fn, x.jsHelper(""), jsArgs)
	if !ok {
		jsCode = shared.name + "(" + strings.Join(jsArgs, ", ") + ")"
	}
	switch shared.result.kind {
	case wireInt: // the operations check the range of the result
		goCode = fmt.Sprintf("%sRender.IntegerOp(\"+\", int64(%s), 0)", x.prefix, goCode)
		jsCode = x.jsHelper("safeInteger") + "(" + jsCode + ")"
	case wireFloat:
		goCode = fmt.Sprintf("%sRender.FloatOp(\"*\", float64(%s), 1)", x.prefix, goCode)
		jsCode = x.jsHelper("wireFloat") + "(" + jsCode + ")"
	case wireString:
		goCode = "string(" + goCode + ")"
	case wireBool:
		goCode = "bool(" + goCode + ")"
	}
	return &islandExpr{goCode: goCode, jsCode: jsCode, typ: shared.result}
}

func (x exprCompiler) has(name string) bool {
	_, ok := x.scope[name]
	return ok
}

// goType spells a type in generated Go. It fails for an unexported type of
// another package.
func (x exprCompiler) goType(t types.Type) (string, bool) {
	refs := x.parser.refs
	code := types.TypeString(t, func(pkg *types.Package) string {
		if pkg == refs.own {
			return ""
		}
		return refs.goImport(x.prefix, pkg.Path())
	})
	for _, name := range strings.Split(code, x.prefix+"Type")[1:] {
		if _, name, _ = strings.Cut(name, "."); !token.IsExported(name) {
			return "", false
		}
	}
	return code, true
}

func typeImport(prefix string, i int) string { return prefix + "Type" + strconv.Itoa(i) }

func (x exprCompiler) asFloat(e *islandExpr) *islandExpr {
	if e.typ.kind == wireFloat {
		return e
	}
	dec := strconv.FormatInt(e.intVal, 10)
	js := dec
	if e.intVal < 0 {
		js = "(" + dec + ")"
	}
	return &islandExpr{goCode: "float64(" + dec + ")", jsCode: js, typ: floatWire}
}

func (x exprCompiler) binary(f fragment, n *ast.BinaryExpr, left, right *islandExpr) *islandExpr {
	if left.typ.kind == wireFloat && right.untypedInt {
		right = x.asFloat(right)
	} else if right.typ.kind == wireFloat && left.untypedInt {
		left = x.asFloat(left)
	}
	kind := left.typ.kind
	if kind != right.typ.kind {
		if (kind == wireInt && right.typ.kind == wireFloat) || (kind == wireFloat && right.typ.kind == wireInt) {
			return x.bad(f, n, "cannot mix integer and float operands; convert with float64(...)")
		}
		return x.bad(f, n, "operator operands must have matching scalar types")
	}
	if kind > wireFloat {
		return x.bad(f, n, "operator operands must have matching scalar types")
	}
	op := n.Op.String()
	jsOp := op
	result := boolWire
	switch n.Op {
	case token.ADD, token.SUB, token.MUL, token.QUO, token.REM:
		if kind == wireInt {
			return &islandExpr{
				goCode: fmt.Sprintf("%sRender.IntegerOp(%q, %s, %s)", x.prefix, op, left.goCode, right.goCode),
				jsCode: fmt.Sprintf("%s(%q,%s,%s)", x.jsHelper("integerOp"), op, left.jsCode, right.jsCode),
				typ:    intWire,
			}
		}
		if kind == wireFloat {
			if n.Op == token.REM {
				return x.bad(f, n, "% is not supported on floats")
			}
			return &islandExpr{
				goCode: fmt.Sprintf("%sRender.FloatOp(%q, %s, %s)", x.prefix, op, left.goCode, right.goCode),
				jsCode: fmt.Sprintf("%s(%q,%s,%s)", x.jsHelper("floatOp"), op, left.jsCode, right.jsCode),
				typ:    floatWire,
			}
		}
		if n.Op != token.ADD || kind != wireString {
			return x.bad(f, n, "arithmetic requires integers or floats, or strings for concatenation")
		}
		result = stringWire
	case token.LAND, token.LOR:
		if kind != wireBool {
			return x.bad(f, n, "logical operators require booleans")
		}
	case token.EQL, token.NEQ:
		jsOp += "="
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		if kind == wireBool {
			return x.bad(f, n, "ordered comparison requires strings, integers, or floats")
		}
		if kind == wireString {
			return &islandExpr{
				goCode: fmt.Sprintf("(%s %s %s)", left.goCode, op, right.goCode),
				jsCode: fmt.Sprintf("(%s(%s,%s)%s0)", x.jsHelper("compareString"), left.jsCode, right.jsCode, op),
				typ:    boolWire,
			}
		}
	default:
		return x.bad(f, n, "unsupported shared operator")
	}
	return &islandExpr{
		goCode: fmt.Sprintf("(%s %s %s)", left.goCode, op, right.goCode),
		jsCode: fmt.Sprintf("(%s %s %s)", left.jsCode, jsOp, right.jsCode),
		typ:    result,
	}
}

func (x exprCompiler) ref(goCode, jsCode string, typ *wireType) *islandExpr {
	switch typ.kind {
	case wireInt:
		goCode = "int64(" + goCode + ")"
		jsCode = x.jsHelper("safeInteger") + "(" + jsCode + ")"
	case wireFloat:
		goCode = "float64(" + goCode + ")"
		jsCode = x.jsHelper("wireFloat") + "(" + jsCode + ")"
	case wireString:
		goCode = "string(" + goCode + ")"
		jsCode = x.jsHelper("wireString") + "(" + jsCode + ")"
	case wireBool:
		goCode = "bool(" + goCode + ")"
		jsCode = x.jsHelper("wireBool") + "(" + jsCode + ")"
	}
	return &islandExpr{goCode: goCode, jsCode: jsCode, typ: typ}
}

func (x exprCompiler) jsHelper(name string) string { return x.prefix + "DOM." + name }

func jsQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func nameIn(f fragment, names map[string]bool) bool {
	p := newParser("", []byte(f.text))
	next := p.goScanner(0)
	var previous token.Token
	for t := next(); t.kind != token.EOF; t = next() {
		if t.kind == token.COMMENT {
			continue
		}
		if t.kind == token.IDENT && previous != token.PERIOD && names[t.text] {
			return true
		}
		previous = t.kind
	}
	return false
}

func scalar(v *islandExpr) bool { return v != nil && v.typ.kind <= wireFloat }

func compilerPrefix(src string) string {
	prefix := "__weft"
	for strings.Contains(src, prefix) {
		prefix += "_"
	}
	return prefix
}
