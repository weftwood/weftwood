package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/types"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
)

// sharedMain calls functions of package calc with the cases it reads.
const sharedMain = `package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"

	"fixture/calc"
)

var calls = map[string]any{
%s}

// encode writes numbers as their bits, so that -0 and rounding count.
func encode(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Float64:
		if math.IsNaN(v.Float()) {
			return "NaN"
		}
		return fmt.Sprintf("%%016x", math.Float64bits(v.Float()))
	case reflect.Int, reflect.Int64:
		return fmt.Sprintf("%%016x", math.Float64bits(float64(v.Int())))
	case reflect.Slice:
		var out []string
		for i := range v.Len() {
			out = append(out, encode(v.Index(i)))
		}
		return "[" + strings.Join(out, " ") + "]"
	case reflect.Struct:
		var out []string
		for i := range v.NumField() {
			out = append(out, encode(v.Field(i)))
		}
		return "{" + strings.Join(out, " ") + "}"
	}
	return fmt.Sprintf("%%v", v)
}

func call(name string, args []json.RawMessage) (out string) {
	defer func() {
		if e := recover(); e != nil {
			out = "panic"
		}
	}()
	fn := reflect.ValueOf(calls[name])
	var in []reflect.Value
	for i, arg := range args {
		v := reflect.New(fn.Type().In(i))
		if err := json.Unmarshal(arg, v.Interface()); err != nil {
			panic(err)
		}
		in = append(in, v.Elem())
	}
	return encode(fn.Call(in)[0])
}

func main() {
	var cases []struct {
		Name string
		Args []json.RawMessage
	}
	if err := json.NewDecoder(os.Stdin).Decode(&cases); err != nil {
		panic(err)
	}
	var out []string
	for _, c := range cases {
		out = append(out, call(c.Name, c.Args))
	}
	json.NewEncoder(os.Stdout).Encode(out)
}
`

type sharedCase struct {
	Name string
	Args []any
}

// compareShared runs the cases in Go and in the browser's version.
func compareShared(t *testing.T, src string, cases []sharedCase) (skipped, panics int) {
	t.Helper()
	dir := tempModule(t)
	routeFile(t, dir, "calc/calc.go", src)
	p := newParser(filepath.Join(dir, "views", "x.weft"), []byte("package views\n"))
	p.parse()
	_, imp := p.wirePackage(readPackage)
	pkg, err := imp.Import("fixture/calc")
	if err != nil {
		t.Fatal(err)
	}
	var js, table strings.Builder
	js.WriteString(`import * as __weftDOM from "./dom.js";` + "\n")
	for _, name := range pkg.Scope().Names() {
		fn, ok := pkg.Scope().Lookup(name).(*types.Func)
		if !ok || !fn.Exported() {
			continue
		}
		f := p.refs.function(fn, "__weft")
		if err := f.check(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, src)
		}
		fmt.Fprintf(&table, "\t%q: calc.%s,\n", name, name)
		fmt.Fprintf(&js, "globalThis.%s = (...args: any) => %s(...args);\n", name, f.name)
	}
	js.WriteString(p.refs.sharedCode(js.String()))
	routeFile(t, dir, "main.go", fmt.Sprintf(sharedMain, table.String()))
	input, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	routeFile(t, dir, "cases.json", string(input))
	if out, err := goCommand(t, dir, "build", "-o", "calc.exe", "."); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, src)
	}
	stdout := runFile(t, dir, "calc.exe", "cases.json")
	var want []string
	if err := json.Unmarshal(stdout, &want); err != nil {
		t.Fatal(err)
	}

	source, err := filepath.Abs("../client/src")
	if err != nil {
		t.Fatal(err)
	}
	bundle := api.Build(api.BuildOptions{
		Stdin:  &api.StdinOptions{Contents: js.String(), ResolveDir: source, Loader: api.LoaderTS},
		Bundle: true, Format: api.FormatIIFE, Target: api.ES2022,
	})
	if len(bundle.Errors) > 0 {
		t.Fatalf("%v\n%s", bundle.Errors, js.String())
	}
	vm := goja.New()
	run := func(code string) goja.Value {
		t.Helper()
		v, err := vm.RunString(code)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	run(`globalThis.TextEncoder = class {
		encode(s) { return Uint8Array.from(unescape(encodeURIComponent(s)), (c) => c.charCodeAt(0)); }
	};
	function encode(v) {
		if (typeof v === "number") {
			if (v !== v) return "NaN";
			const view = new DataView(new ArrayBuffer(8));
			view.setFloat64(0, v);
			return [0, 4].map((at) => view.getUint32(at).toString(16).padStart(8, "0")).join("");
		}
		if (Array.isArray(v)) return "[" + v.map(encode).join(" ") + "]";
		if (typeof v === "object") return "{" + ["n", "f", "s", "on", "list"].map((k) => encode(v[k])).join(" ") + "}";
		return String(v);
	}
	function call({ Name, Args }) {
		try {
			const before = JSON.stringify(Args);
			const out = encode(globalThis[Name](...Args));
			return JSON.stringify(Args) === before ? out : "changed its arguments";
		} catch (e) {
			if (!(e instanceof RangeError)) return "error " + e;
			return e.message.includes("integer exceeds") && !/division/.test(e.message) ? "unsafe" : "panic";
		}
	}`)
	if _, err := vm.RunString(string(bundle.OutputFiles[0].Contents)); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal([]byte(run("JSON.stringify("+string(input)+".map(call))").String()), &got); err != nil {
		t.Fatal(err)
	}
	failures := 0
	for i, c := range cases {
		if got[i] == "unsafe" {
			skipped++ // Go panics, or has an integer that JavaScript cannot
			continue
		}
		if want[i] == "panic" {
			panics++
		}
		if got[i] != want[i] {
			args, _ := json.Marshal(c.Args)
			t.Errorf("%s(%s) = %s in the browser, %s in Go", c.Name, args, got[i], want[i])
			if failures++; failures == 5 {
				t.Fatalf("%s\n%s", src, js.String())
			}
		}
	}
	return skipped, panics
}

func runFile(t *testing.T, dir, name, input string) []byte {
	t.Helper()
	stdin, err := os.Open(filepath.Join(dir, input))
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd := exec.Command(filepath.Join(dir, name))
	cmd.Stdin = stdin
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// randomShared writes functions of the shared part of Go.
type randomShared struct {
	*rand.Rand
	out    strings.Builder
	indent int
	vars   []randomVar
	funcs  []randomFunc
	count  int
	loops  int
}

type randomVar struct {
	name, typ string
	fixed     bool // a parameter or loop variable, which statements do not append to
}

type randomFunc struct {
	name, result string
	params       []string
}

var randomTypes = []string{"int", "int", "float64", "float64", "string", "bool", "[]int", "[]Item", "Item", "[]string"}

func (r *randomShared) pick(options ...string) string { return options[r.IntN(len(options))] }

func (r *randomShared) line(format string, args ...any) {
	r.out.WriteString(strings.Repeat("\t", r.indent) + fmt.Sprintf(format, args...) + "\n")
}

func (r *randomShared) variable(typ string) string {
	var names []string
	seen := make(map[string]bool)
	for i := len(r.vars) - 1; i >= 0; i-- {
		v := r.vars[i]
		if !seen[v.name] && v.typ == typ {
			names = append(names, v.name)
		}
		seen[v.name] = true
	}
	if len(names) == 0 {
		return ""
	}
	return r.pick(names...)
}

func (r *randomShared) expr(typ string, depth int) string {
	if depth <= 0 || r.IntN(5) == 0 {
		if v := r.variable(typ); v != "" && r.IntN(4) > 0 {
			return v
		}
		switch typ {
		case "int":
			return fmt.Sprint(r.IntN(20))
		case "float64":
			return r.pick("0.1", "0.2", "1.5", "3.0", "1e3", "0.7", "19.99")
		case "string":
			return r.pick(`""`, `"a"`, `"Zoë"`, `" İx "`, `"日本😀"`, `"b\"\n"`)
		case "bool":
			return r.pick("true", "false")
		case "Item":
			return "Item{N: " + r.expr("int", 0) + ", S: " + r.expr("string", 0) + "}"
		}
		return typ + "{" + r.expr(typ[2:], 0) + "}"
	}
	d := depth - 1
	e := func(typ string) string { return r.expr(typ, d) }
	if len(r.funcs) > 0 && r.IntN(8) == 0 {
		if f := r.funcs[r.IntN(len(r.funcs))]; f.result == typ && f.name != "none" {
			var args []string
			for _, p := range f.params {
				args = append(args, e(p))
			}
			return f.name + "(" + strings.Join(args, ", ") + ")"
		}
	}
	switch typ {
	case "int":
		switch r.IntN(12) {
		case 0, 1:
			return "(" + e("int") + r.pick(" + ", " - ") + e("int") + ")"
		case 2:
			return "(" + e("int") + " * " + e("int") + ")"
		case 3:
			return "(" + e("int") + r.pick(" / ", " % ") + "(p*p + 1 + max(0, " + e("int") + ")))"
		case 4:
			return "len(" + e(r.pick("string", "[]int", "[]Item")) + ")"
		case 5:
			return "(-" + e("int") + ")"
		case 6:
			if r.IntN(12) == 0 {
				return e("[]int") + "[p + " + e("int") + "]"
			}
			return "Pickint(" + e("[]int") + ", " + e("int") + ")"
		case 7:
			return e("Item") + ".N"
		case 8:
			return r.pick("min", "max") + "(" + e("int") + ", " + e("int") + ")"
		case 9:
			return "int(p2 * float64(" + e("float64") + "))"
		case 10:
			return "int(int64(" + e("int") + ") + int64(p))"
		}
		return "Double(" + e("int") + ")"
	case "float64":
		switch r.IntN(10) {
		case 0, 1:
			return "(" + e("float64") + r.pick(" + ", " - ") + e("float64") + ")"
		case 2:
			return "float64(" + e("float64") + " * " + e("float64") + ")"
		case 3:
			return "(" + e("float64") + " / (p2 + " + e("float64") + "))"
		case 4:
			return "float64(" + e("int") + ")"
		case 5:
			return "math." + r.pick("Abs", "Ceil", "Floor", "Round", "Sqrt", "Trunc") + "(" + e("float64") + ")"
		case 6:
			return e("Item") + ".F"
		case 7:
			return "(-" + e("float64") + ")"
		case 8:
			return r.pick("min", "max") + "(" + e("float64") + ", p2, " + e("float64") + ")"
		}
		return "float64(Money(" + e("float64") + " * " + e("float64") + "))"
	case "string":
		switch r.IntN(7) {
		case 0, 1:
			return "(" + e("string") + " + " + e("string") + ")"
		case 2:
			return "strconv.Itoa(" + e("int") + ")"
		case 3:
			return "strings." + r.pick("ToLower", "TrimSpace") + "(" + e("string") + ")"
		case 4:
			return e("Item") + ".S"
		case 5:
			return "strings.Join(" + e("[]string") + ", " + e("string") + ")"
		}
		return "string(Name(" + e("string") + "))"
	case "bool":
		switch r.IntN(7) {
		case 0, 1:
			typ := r.pick("int", "float64", "string")
			return "(" + e(typ) + r.pick(" < ", " <= ", " > ", " >= ", " == ", " != ") + e(typ) + ")"
		case 2:
			return "(" + e("bool") + r.pick(" == ", " != ", " && ", " || ") + e("bool") + ")"
		case 3:
			return "(!" + e("bool") + ")"
		case 4:
			return e("Item") + ".On"
		case 5:
			return "strings." + r.pick("Contains", "HasPrefix", "HasSuffix") + "(" + e("string") + ", " + e("string") + ")"
		}
		return "(len(" + e("[]Item") + ") > p)"
	case "Item":
		if r.IntN(3) == 0 {
			return "PickItem(" + e("[]Item") + ", " + e("int") + ")"
		}
		return "Item{" + e("int") + ", " + e("float64") + ", " + e("string") + ", " + e("bool") + ", " + e("[]int") + "}"
	}
	elem := typ[2:]
	switch r.IntN(5) {
	case 0:
		return typ + "(nil)"
	case 1:
		return "append(" + typ + "{}, " + e(typ) + "...)"
	case 2:
		// The end stays within the length: Go allows more, up to the capacity.
		return "First" + strings.Trim(typ, "[]") + "(" + e(typ) + ", " + e("int") + ")"
	}
	return typ + "{" + e(elem) + ", " + e(elem) + "}"
}

func (r *randomShared) block(statements int) {
	r.indent++
	mark := len(r.vars)
	for range statements {
		r.stmt()
	}
	r.vars = r.vars[:mark]
	r.indent--
}

func (r *randomShared) stmt() {
	switch kind := r.IntN(14); {
	case kind < 4 || r.indent > 4:
		// Often a name of an outer variable, whose value it can still read.
		typ := randomTypes[r.IntN(len(randomTypes))]
		name := r.pick("a", "b", "c", "new", "delete")
		taken := false
		for _, v := range r.vars {
			taken = taken || v.name == name
		}
		if taken && r.IntN(3) > 0 || r.indent == 1 {
			r.count++
			name = fmt.Sprintf("v%d", r.count)
		} else {
			r.line("{")
			defer r.line("}")
		}
		r.line("%s := %s", name, r.expr(typ, 2))
		r.line("_ = %s", name)
		r.vars = append(r.vars, randomVar{name, typ, true})
		if name[0] != 'v' {
			r.line("total += %s", r.pick("1", r.expr("int", 1)))
			r.vars = r.vars[:len(r.vars)-1]
		}
	case kind == 4:
		r.count++
		name, elem := fmt.Sprintf("v%d", r.count), r.pick("int", "Item", "string")
		r.line("%s", r.pick("var "+name+" []"+elem, name+" := []"+elem+"{"+r.expr(elem, 1)+"}", name+" := append([]"+elem+"{}, "+r.expr("[]"+elem, 1)+"...)", name+" := make([]"+elem+", 0, 8)"))
		r.line("%s = append(%s, %s)", name, name, r.expr(elem, 1))
		r.vars = append(r.vars, randomVar{name, "[]" + elem, false})
	case kind == 5:
		for _, v := range r.vars {
			if !v.fixed && r.IntN(2) == 0 {
				r.line("%s = append(%s, %s, %s)", v.name, v.name, r.expr(v.typ[2:], 1), r.expr(v.typ[2:], 1))
				r.line("held = %s", r.expr("[]int", 1))
				r.line("%s = append(%s, %s...)", v.name, v.name, r.expr(v.typ, 1))
				return
			}
		}
		r.line("total++")
	case kind == 6:
		r.line("total %s %s", r.pick("+=", "-=", "="), r.expr("int", 2))
	case kind == 7:
		r.line("sum %s %s", r.pick("+=", "-=", "/=", "="), r.expr("float64", 2))
	case kind == 8:
		r.line("text, sum, total = %s, %s, %s", r.expr("string", 1), r.expr("float64", 1), r.expr("int", 1))
	case kind == 9:
		r.line("if n := (%s); n > total {", r.expr("int", 1))
		r.vars = append(r.vars, randomVar{"n", "int", true})
		r.block(2)
		r.line("} else if (%s) {", r.expr("bool", 2))
		r.block(1)
		r.line("} else {")
		r.block(1)
		r.vars = r.vars[:len(r.vars)-1]
		r.line("}")
	case kind == 10:
		r.line("switch (%s) {", r.expr("int", 1))
		r.line("case 1, %s:", r.pick("2", "p"))
		r.block(1)
		r.line("default:")
		r.block(1)
		r.line("case 3:")
		r.indent++
		r.line("if (%s) {", r.expr("bool", 1))
		r.line("\tbreak")
		r.line("}")
		r.indent--
		r.block(1)
		r.line("}")
	case r.loops >= 2:
		r.line("total--")
	default:
		r.loops++
		mark := len(r.vars)
		switch kind {
		case 11:
			r.line("for i := 0; i < %d; i++ {", 1+r.IntN(4))
			r.vars = append(r.vars, randomVar{"i", "int", true})
		case 12:
			r.line("for i := range min(%s, 4) {", r.expr("int", 1))
			r.line("\ti += %s", r.expr("int", 0))
			r.vars = append(r.vars, randomVar{"i", "int", true})
		default:
			typ := r.pick("[]int", "[]Item", "[]string")
			r.line("for i, x := range (%s) {", r.expr(typ, 1))
			r.line("\t_, _ = i, x")
			r.vars = append(r.vars, randomVar{"i", "int", true}, randomVar{"x", typ[2:], true})
		}
		r.block(1)
		r.line("\tif (%s) {", r.expr("bool", 1))
		r.line("\t\t%s", r.pick("break", "continue", "return "+r.expr(r.funcs[len(r.funcs)-1].result, 1)))
		r.line("\t}")
		r.block(1)
		r.line("}")
		r.vars = r.vars[:mark]
		r.loops--
	}
}

const randomPrelude = `package calc

import (
	"math"
	"strconv"
	"strings"
)

type Item struct {
	N    int     ` + "`json:\"n\"`" + `
	F    float64 ` + "`json:\"f\"`" + `
	S    string  ` + "`json:\"s\"`" + `
	On   bool    ` + "`json:\"on\"`" + `
	List []int   ` + "`json:\"list\"`" + `
}

type Money float64

type Name string

var (
	_ = math.Abs
	_ = strconv.Itoa
	_ = strings.Join
)

//weft:shared
func Double(n int) int { return n * 2 }

//weft:shared
func Firstint(s []int, n int) []int { return s[max(0, min(n, len(s))):] }

//weft:shared
func FirstItem(s []Item, n int) []Item { return s[:max(0, min(n, len(s)))] }

//weft:shared
func Firststring(s []string, n int) []string { return s[:max(0, min(n, len(s)))] }

//weft:shared
func Pickint(s []int, n int) int {
	if n < 0 || n >= len(s) {
		return len(s)
	}
	return s[n]
}

//weft:shared
func PickItem(s []Item, n int) Item {
	for i, item := range s {
		if i == n {
			return item
		}
	}
	return Item{N: n}
}
`

func TestSharedFunctionsAgree(t *testing.T) {
	functions, inputs := 250, 8
	if testing.Short() {
		functions = 40
	}
	seed := uint64(1)
	if s := os.Getenv("WEFT_SHARED_SEED"); s != "" {
		if _, err := fmt.Sscan(s, &seed); err != nil {
			t.Fatal(err)
		}
	}
	r := &randomShared{Rand: rand.New(rand.NewPCG(seed, 2))}
	r.out.WriteString(randomPrelude)
	var cases []sharedCase
	for i := range functions {
		f := randomFunc{name: fmt.Sprintf("F%d", i), result: randomTypes[r.IntN(len(randomTypes))], params: []string{"int", "float64"}}
		r.vars = []randomVar{{"p", "int", true}, {"p2", "float64", true}}
		params := "p int, p2 float64"
		for j := range r.IntN(3) {
			typ := randomTypes[r.IntN(len(randomTypes))]
			name := fmt.Sprintf("q%d", j)
			params += ", " + name + " " + typ
			f.params = append(f.params, typ)
			r.vars = append(r.vars, randomVar{name, typ, true})
		}
		r.line("\n//weft:shared\nfunc %s(%s) %s {", f.name, params, f.result)
		r.line("\ttotal, sum := p, p2\n\ttext := \"\"\n\tvar held []int")
		r.vars = append(r.vars, randomVar{"total", "int", true}, randomVar{"sum", "float64", true}, randomVar{"text", "string", true}, randomVar{"held", "[]int", true})
		// Only earlier functions are called, so that all of them end.
		r.funcs = append(r.funcs, randomFunc{result: f.result, name: "none"})
		r.indent = 1
		for range 5 {
			r.stmt()
		}
		r.line("_, _, _, _ = text, held, sum, total")
		r.line("return %s", r.expr(f.result, 3))
		r.indent = 0
		r.line("}")
		r.funcs[len(r.funcs)-1] = f
		for range inputs {
			var args []any
			for _, typ := range f.params {
				args = append(args, r.value(typ))
			}
			cases = append(cases, sharedCase{f.name, args})
		}
	}
	skipped, panics := compareShared(t, r.out.String(), cases)
	t.Logf("of %d cases, %d had integers beyond 2^53 and %d panicked", len(cases), skipped, panics)
	if skipped+panics > len(cases)/4 {
		t.Error("too few cases compare anything")
	}
}

func (r *randomShared) value(typ string) any {
	switch typ {
	case "int":
		return r.IntN(9) - 3
	case "float64":
		return []float64{0, 0.1, -0.5, 2.5, 1e15, -3.75, 0.49999999999999994, r.Float64() * 100}[r.IntN(8)]
	case "string":
		return []string{"", "a", "Straße ΑΣ", "\u0085 x\ufeff", "日本😀", "İI"}[r.IntN(6)]
	case "bool":
		return r.IntN(2) == 0
	case "Item":
		return map[string]any{"n": r.value("int"), "f": r.value("float64"), "s": r.value("string"), "on": r.value("bool"), "list": r.value("[]int")}
	}
	out := []any{}
	for range r.IntN(4) {
		out = append(out, r.value(typ[2:]))
	}
	return out
}

// What random functions rarely reach.
func TestSharedFunctionEdges(t *testing.T) {
	src := "package calc\n" + strings.ReplaceAll(`
type Item struct {
	List []int `+"`json:\"list\"`"+`
}
func Copies(n int) []int {
	a := []int{1}
	b := a
	held := Item{a}
	all := []Item{held, {a}}
	a = append(a, n)
	for _, v := range a {
		a = append(a, v)
	}
	return append([]int{len(b), len(held.List), len(all[1].List), len(a)}, b...)
}
func Zero(n int) int { return n * 0 }
func Less(a, b string) bool { return a < b }
func Part(s []int, low, high int) []int { return s[low:high] }
func Divide(a, b int) int { return a / b }
func Rest(a, b int) int { return a % b }
func Swap(a, b int) int {
	for a > 0 {
		a, b = b, a-1
	}
	return b
}
func Shadow(a int) int {
	if a := a + 1; a > 2 {
		a := a * 2
		return a
	}
	return a
}
func Order(n int) string {
	switch {
	default:
		return "default"
	case n > 2:
		return "more"
	case n > 1:
		break
	}
	return "break"
}
`, "\nfunc ", "\n//weft:shared\nfunc ")
	const most = 1<<53 - 1
	var cases []sharedCase
	add := func(name string, args ...any) { cases = append(cases, sharedCase{name, args}) }
	add("Copies", 5)
	for _, n := range []int{-3, 0, 1, 2, 3} {
		add("Zero", n)
		add("Swap", n, 4)
		add("Shadow", n)
		add("Order", n)
		add("Part", []int{1, 2, 3}, n, 2)
		add("Part", []int{1, 2, 3}, 1, n)
	}
	words := []string{"", "a", "b", "ab", "\uff5e", "😀", "é", "z"}
	for _, a := range words {
		for _, b := range words {
			add("Less", a, b)
		}
	}
	for _, a := range []int{0, 7, -7, most, -most, most - 1, most / 2, most / 3} {
		for _, b := range []int{0, 1, -1, 2, -2, 3, 7, most, most - 1, most/2 + 1, 94906267} {
			add("Divide", a, b)
			add("Rest", a, b)
		}
	}
	if skipped, _ := compareShared(t, src, cases); skipped > 0 {
		// Only a division by zero, which panics in Go.
		t.Logf("%d divisions by zero", skipped)
	}
}

func TestSharedFunctionInComponent(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "ui/ui.go", `package ui

type Kind string

type Tone struct{ Name string }

//weft:shared
func Class(k Kind, tones []Tone, size int) string {
	if len(tones) > size {
		return "badge " + string(k)
	}
	return "badge"
}

//weft:shared
func Size(k Kind) int { return len(k) * (1<<53 - 1) }
`)
	routeFile(t, dir, "ui/ui.weft", `package ui

component Badge(Kind Kind, Tones []Tone) {
	<b class={Class(Kind, Tones, 1)}>{Size(Kind)}</b>
}
`)
	// sortBy names the type of the elements in generated Go.
	routeFile(t, dir, "views/views.weft", `package views

import "fixture/ui"

type P struct { Kind ui.Kind; Tones []ui.Tone }

island component Card(p P) {
	state kind = p.Kind
	<div>
		<ui.Badge Kind={kind} Tones={p.Tones} />
		{len(sortBy(p.Tones, kind == "", item, item.Name, "a"))}
	</div>
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	routeFile(t, dir, "views/views_test.go", `package views

import (
	"strings"
	"testing"

	"fixture/ui"
)

func Test(t *testing.T) {
	var out strings.Builder
	if err := Card(&out, P{Kind: "n", Tones: []ui.Tone{{Name: "b"}, {Name: "a"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "badge n") || !strings.Contains(out.String(), "9007199254740991") {
		t.Error(out.String())
	}
	// The browser cannot hold this result.
	if err := Card(&out, P{Kind: "nn"}, nil); err == nil || !strings.Contains(err.Error(), "integer exceeds") {
		t.Error(err)
	}
}
`)
	if out, err := goCommand(t, dir, "test", "./views"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestSharedFunctionErrors(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "calc/calc.go", `package calc

import (
	"math"
	"sort"
	"strings"
)

type Line struct { Name string; Price float64; Count int; Small int32 }

type hidden string

var rate = 1.5

const Most = 1 << 60

func Plain(n int) int { return n }

`+strings.ReplaceAll(`
func Variable(n int) float64 { return rate }
func Calls(n int) int { return Plain(n) }
func Deep(n int) int { return Calls(n) }
func Fused(a, b, c float64) float64 { return a*b + c }
func Later(a, b float64) float64 { p := a * b; return p }
func FusedLater(a, b, c float64) float64 { return Later(a, b) - c }
func FusedSet(a, b float64) float64 { a *= b; a++; return a }
func Rounded(a, b, c float64) float64 { return float64(a*b) + math.Floor(a*b) - float64(a*b*c)/2 }
func Product(a, b float64) float64 { return -(a * b) }
func Map(n int) int { m := map[int]int{}; return len(m) }
func Field(l Line) int { l.Count = 2; return l.Count }
func Element(l []Line) int { l[0] = Line{}; return len(l) }
func Pointer(l Line) int { p := &l; return p.Count }
func Append(l []Line) int { l = append(l, Line{}); return len(l) }
func AppendOther(l []Line) []Line { return append(l, Line{}) }
func Bytes(s string) int { for range s { return 1 }; return 0 }
func Index(s string) bool { return s[0] == 'a' }
func Sort(l []string) int { sort.Strings(l); return 0 }
func Fields(s string) int { return len(strings.Fields(s)) }
func Two(n int) (int, bool) { return n, true }
func Named(n int) (out int) { return n }
func Generic[T any](n T) int { return 0 }
func Small(l []Line) int32 { return l[0].Small + 1 }
func Convert(n int) int32 { return int32(n) }
func Big(n int) int { return n + Most }
func Closure(n int) int { f := func() int { return n }; return f() }
func Nil(l []Line) bool { return l == nil }
func Go(n int) int { go Plain(n); return n }
func Hidden(s hidden) bool { return s == "" }
func Endless(n int) int { if n > 0 { return Endless(n - 1) }; return 0 }
func Good(l []Line, tax float64) string {
	sum := 0.0
	for _, line := range l { sum += float64(line.Price * float64(line.Count)) }
	if sum > 10 { return "much" }
	return "little"
}
`, "\nfunc ", "\n//weft:shared\nfunc "))
	for _, tc := range []struct{ call, want string }{
		{"calc.Plain(n)", "13:6: WEFT0013: only len, sortBy, float64 and functions of this module marked //weft:shared can be called"},
		{"calc.Missing(n)", "marked //weft:shared"},
		{"strings.ToUpper(s)", "marked //weft:shared"},
		{"calc.Variable(n)", "13:6: WEFT0013: calc.Variable cannot be called here: calc/calc.go:21:39: undefined: rate; a shared function can use types"},
		{"calc.Calls(n)", "calc.go:23:32: undefined: Plain"},
		{"calc.Deep(n)", "calc.go:23:32: undefined: Plain"},
		{"calc.Fused(f, f, f)", "calc.go:27:46: write float64(a * b) for this product"},
		{"calc.Later(f, f)", ""},
		{"calc.FusedLater(f, f, f)", "calc.go:29:41: write float64(a * b) for this product"},
		{"calc.FusedSet(f, f)", "calc.go:33:39: write float64(a * b) for this product"},
		{"calc.Rounded(f, f, f)", ""},
		{"calc.Product(f, f)", ""},
		{"calc.Map(n)", "type map[int]int is outside the wire subset"},
		{"calc.Field(l[0])", "calc.go:41:26: a shared function cannot change a field or element"},
		{"calc.Element(l)", "calc.go:43:30: a shared function cannot change a field or element"},
		{"calc.Append(l)", "the caller holds l too; append to a copy, such as out := append([]Line{}, l...)"},
		{"calc.AppendOther(l)", "append to a variable of this function"},
		{"calc.Bytes(s)", "cannot loop over a string"},
		{"calc.Index(s)", "can only index slices"},
		{"calc.Sort(names)", "undefined: sort"},
		{"calc.Fields(s)", "undefined: strings.Fields; a shared function can use types, constants and other shared functions of its module, and some of Go: min, max, math.Abs"},
		{"calc.Two(n)", "returns one value"},
		{"calc.Named(n)", "returns one value, without a name"},
		{"calc.Generic(n)", "cannot be generic"},
		{"calc.Small(l)", "arithmetic with int32 can wrap around in Go; convert it to int first"},
		{"calc.Convert(n)", "can only convert to int"},
		{"calc.Big(n)", "within ±(2^53-1)"},
		{"calc.Closure(n)", "cannot run in the browser"},
		{"calc.Nil(l)", "compare len with 0"},
		{"calc.Go(n)", "undefined: Plain"},
		{"calc.Hidden(s)", "export the type"},
		{"calc.Endless(n)", ""},
		{"calc.Endless(s)", "13:19: WEFT0013: calc.Endless cannot be called here: this parameter has the type int"},
		{"calc.Endless(n, n)", "it has 1 parameters"},
		{"calc.Good(l, 2)", ""},
		{"calc.Good(l, n)", "this parameter has the type float64"},
		{"calc.Good(names, 2)", "this parameter has the type []fixture/calc.Line"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			src := "package views\n\nimport (\"fixture/calc\"; \"strings\")\n\ntype P struct { L []calc.Line; Names []string }\n\n" +
				"island component Test(p P) { state n = 1; state f = 0.5; state s = \"\"; state l = p.L; state names = p.Names\n<b>{\t" + tc.call + "\t}</b> }\n"
			src = strings.ReplaceAll(strings.ReplaceAll(src, "; state", "\nstate"), "{ state", "{\nstate")
			_, diags := CompileAssets(filepath.Join(dir, "views", "test.weft"), []byte(src))
			got := strings.ReplaceAll(filepath.ToSlash(fmt.Sprint(diags)), filepath.ToSlash(dir)+"/", "")
			if tc.want == "" && len(diags) > 0 || !strings.Contains(got, tc.want) {
				t.Errorf("got %s\nwant %s", got, tc.want)
			}
		})
	}
}
