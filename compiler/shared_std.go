package compiler

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// sharedStd declares the functions of the standard library that shared functions,
// expressions in islands and weft:calc can call. sharedStdJS has the same results for
// them in the browser.
var sharedStd = sync.OnceValue(func() map[string]*types.Package {
	packages := make(map[string]*types.Package)
	for name, src := range map[string]string{
		"math":         "func Abs(x float64) float64; func Ceil(x float64) float64; func Floor(x float64) float64; func Round(x float64) float64; func Sqrt(x float64) float64; func Trunc(x float64) float64",
		"strconv":      "func Itoa(i int) string",
		"strings":      "func Contains(s, substr string) bool; func HasPrefix(s, prefix string) bool; func HasSuffix(s, suffix string) bool; func Join(elems []string, sep string) string; func ToLower(s string) string; func TrimSpace(s string) string",
		"unicode/utf8": "func RuneCountInString(s string) int",
	} {
		fs := token.NewFileSet()
		f, err := goparser.ParseFile(fs, "", "package "+path.Base(name)+"; "+src, 0)
		if err != nil {
			panic(err)
		}
		cfg := types.Config{IgnoreFuncBodies: true, Error: func(error) {}}
		packages[name], _ = cfg.Check(name, fs, []*ast.File{f}, nil)
	}
	return packages
})

// In a value, DOM is the module of the runtime's helpers.
var sharedStdJS = map[string]string{
	"math.Abs":                       "Math.abs(%s)",
	"math.Ceil":                      "Math.ceil(%s)",
	"math.Floor":                     "Math.floor(%s)",
	"math.Round":                     "DOM.round(%s)",
	"math.Sqrt":                      "Math.sqrt(%s)",
	"math.Trunc":                     "Math.trunc(%s)",
	"strconv.Itoa":                   "String(%s)",
	"strings.Contains":               "%s.includes(%s)",
	"strings.HasPrefix":              "%s.startsWith(%s)",
	"strings.HasSuffix":              "%s.endsWith(%s)",
	"strings.Join":                   "%s.join(%s)",
	"strings.ToLower":                "DOM.toLower(%s)",
	"strings.TrimSpace":              "DOM.trimSpace(%s)",
	"unicode/utf8.RuneCountInString": "DOM.runeCount(%s)",
}

// stdNames lists what Go itself has that can be called, for messages.
var stdNames = sync.OnceValue(func() string {
	names := []string{"min", "max"}
	for _, name := range slices.Sorted(maps.Keys(sharedStdJS)) {
		names = append(names, path.Base(name))
	}
	return strings.Join(names, ", ")
})

// stdCall returns the browser's code for a call of fn, or false if it is not one of
// these functions. helpers is the name of the runtime's helpers with a dot.
func stdCall(fn *types.Func, helpers string, args []string) (string, bool) {
	if fn == nil || fn.Pkg() == nil {
		return "", false
	}
	js, ok := sharedStdJS[fn.Pkg().Path()+"."+fn.Name()]
	if !ok {
		return "", false
	}
	list := make([]any, len(args))
	for i, arg := range args {
		list[i] = arg
	}
	return fmt.Sprintf(strings.Replace(js, "DOM.", helpers, 1), list...), true
}

func isStd(fn *types.Func) bool {
	return fn != nil && fn.Pkg() != nil && sharedStdJS[fn.Pkg().Path()+"."+fn.Name()] != ""
}

// stdFunc describes the parameters and the result as those of a shared function.
func (x exprCompiler) stdFunc(fn *types.Func) *sharedFunc {
	wire := func(t types.Type) *wireType {
		return x.parser.checkWire(t, x.parser.refs.imp.fs, fragment{}, make(map[types.Type]*wireType))
	}
	f := &sharedFunc{result: wire(fn.Signature().Results().At(0).Type())}
	for v := range fn.Signature().Params().Variables() {
		f.params, f.wires = append(f.params, v.Type()), append(f.wires, wire(v.Type()))
	}
	return f
}

// stdImport returns the name that the generated Go has for a package. The markup of a
// component can use a package that the file with the island imports too.
func (x exprCompiler) stdImport(name string) string {
	refs := x.parser.refs
	for _, spec := range refs.imp.specs {
		if p, _ := strconv.Unquote(spec.Path.Value); p != name {
			continue
		}
		as := path.Base(name)
		if spec.Name != nil {
			as = spec.Name.Name
		}
		if as != "." && as != "_" && as != refs.props {
			return as
		}
	}
	return refs.goImport(x.prefix, name)
}

// minMax translates a call of Go's min or max.
func (x exprCompiler) minMax(f fragment, n *ast.CallExpr, name string, depth int) *islandExpr {
	refs := x.parser.refs
	if x.callAt != nil && (refs.own.Scope().Lookup(name) != nil || refs.props == name) {
		return x.bad(f, n, name+" has another meaning in the file of the island that uses this component; rename it there")
	}
	if len(n.Args) == 0 || n.Ellipsis.IsValid() {
		return x.bad(f, n, name+" requires integers or floats")
	}
	var args []*islandExpr
	float, integer := false, false
	for _, arg := range n.Args {
		value := x.lower(f, arg, depth)
		if value == nil {
			return nil
		}
		if value.typ.kind != wireInt && value.typ.kind != wireFloat {
			return x.bad(f, arg, name+" requires integers or floats")
		}
		float = float || value.typ.kind == wireFloat
		integer = integer || value.typ.kind == wireInt && !value.untypedInt
		args = append(args, value)
	}
	if float && integer {
		return x.bad(f, n, "cannot mix integer and float operands; convert with float64(...)")
	}
	typ := intWire
	var goArgs, jsArgs []string
	for _, arg := range args {
		if float {
			typ, arg = floatWire, x.asFloat(arg)
		}
		goArgs, jsArgs = append(goArgs, arg.goCode), append(jsArgs, arg.jsCode)
	}
	return &islandExpr{goCode: name + "(" + strings.Join(goArgs, ", ") + ")", jsCode: "Math." + name + "(" + strings.Join(jsArgs, ", ") + ")", typ: typ}
}

// mentions reports whether Go code has a name such as strings.Contains.
func mentions(code, name string) bool {
	pkg, member, _ := strings.Cut(name, ".")
	next := newParser("", []byte(code)).goScanner(0)
	var last [2]string
	for t := next(); t.kind != token.EOF; t = next() {
		if t.kind == token.COMMENT {
			continue
		}
		if t.kind == token.IDENT && t.text == member && last == [2]string{pkg, "."} {
			return true
		}
		text := t.text
		if t.kind == token.PERIOD {
			text = "."
		}
		last = [2]string{last[1], text}
	}
	return false
}
