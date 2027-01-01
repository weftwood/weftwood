package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/types"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
)

// stdExprs call each function that an expression in an island can call directly.
var stdExprs = []string{
	"math.Abs(p.F)", "math.Ceil(p.F)", "math.Floor(p.F)", "math.Round(p.F)", "math.Sqrt(p.F)", "math.Trunc(p.F)", "math.Abs(-2)", "math.Round(p.F / p.G)",
	"strconv.Itoa(p.N)", "strconv.Itoa(-p.N)", "strconv.Itoa(-3)",
	"str.Contains(p.A, p.B)", "str.HasPrefix(p.A, p.B)", "str.HasSuffix(p.A, p.B)", `str.Contains(p.A + "x", "x")`, `str.Contains("a%sb", p.B)`,
	"str.Join(p.L, p.B)", "str.ToLower(p.A)", "str.TrimSpace(p.A)", "str.ToLower(str.TrimSpace(p.A)) == p.B",
	"utf8.RuneCountInString(p.A)", "utf8.RuneCountInString(p.A + p.B)", "utf8.RuneCountInString(string1(p.A))",
	"min(p.N, p.M)", "max(p.N, p.M)", "min(p.N, p.M, 3)", "max(0, p.N) - 1", "min(p.N)", "min(p.F, p.G)", "max(p.F, p.G)", "max(p.F, 0)", "max(p.F, float64(p.N), 1.5)",
	"min(utf8.RuneCountInString(p.A), len(p.A))", `strconv.Itoa(max(p.N, 1)) + "/" + strconv.Itoa(p.M)`,
}

type stdCase struct {
	A, B string
	N, M int
	F, G float64
	L    []string
}

// The code for Go and for the browser gives the same for each function of Go that is
// called directly.
func TestStdCallsAgree(t *testing.T) {
	dir := tempModule(t)
	src := `package views

import (
	"math"
	"strconv"
	str "strings"
	"unicode/utf8"
)

type P struct {
	A, B string
	N, M int
	F, G float64
	L    []string
}

//weft:shared
func string1(s string) string { return s }

var _ = []any{math.Abs, strconv.Itoa, str.Contains, utf8.RuneCountInString}
`
	p := newParser(filepath.Join(dir, "views", "x.weft"), []byte(src))
	p.parse()
	pkg, imp := p.wirePackage(readPackage)
	wire := p.checkWire(pkg.Scope().Lookup("P").Type(), imp.fs, fragment{}, make(map[types.Type]*wireType))
	x := exprCompiler{parser: p, prefix: "__weft", scope: exprScope{"p": {goCode: "p", jsCode: "p", typ: wire}}, pkg: pkg, specs: imp.specs, std: new([]string)}
	used := strings.Join(stdExprs, "\n")
	for name := range sharedStdJS {
		if name = name[strings.LastIndex(name, "/")+1:]; !strings.Contains(strings.ReplaceAll(used, "str.", "strings."), name+"(") {
			t.Errorf("no case calls %s", name)
		}
	}

	var goList, jsList strings.Builder
	for _, text := range stdExprs {
		e := x.parse(fragment{text: text})
		if e == nil {
			t.Fatalf("%s: %v", text, p.diagnostics)
		}
		fmt.Fprintf(&goList, "\tfunc(p P) any { return %s },\n", e.goCode)
		fmt.Fprintf(&jsList, "\t(p: any) => %s,\n", e.jsCode)
	}
	routeFile(t, dir, "main.go", strings.Replace(src, "package views\n\nimport (", `package main

import (
	"encoding/json"
	"fmt"
	"os"
	__weftRender "github.com/weftwood/weftwood/render"
`, 1)+`
var calls = []func(P) any{
`+goList.String()+`}

func main() {
	var cases []P
	if err := json.NewDecoder(os.Stdin).Decode(&cases); err != nil { panic(err) }
	var out [][]string
	for _, p := range cases {
		var row []string
		for _, call := range calls {
			row = append(row, func() (s string) {
				defer func() { if recover() != nil { s = "panic" } }()
				v := call(p)
				if f, ok := v.(float64); ok { return fmt.Sprintf("%016x", math.Float64bits(f)) }
				return fmt.Sprint(v)
			}())
		}
		out = append(out, row)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil { panic(err) }
}
`)
	texts := []string{"", "a", "A", "Straße", " \t x\u0085\u3000", "\ufeffx", "😀", "👨‍👩‍👧", "e\u0301", "é", "İSTANBUL", "ΑΣ", "日本語", "\ufffd", "\U0010ffff\ue000", "a😀b", "$&"}
	numbers := []float64{0, 0.5, -0.5, 1.5, -1.5, 2.5, 0.49999999999999994, 4503599627370497.5, 1e21, -1e-7, 5e-324}
	ints := []int{0, 1, -1, 7, 1<<53 - 1, -(1<<53 - 1)}
	rng := rand.New(rand.NewPCG(1, 2))
	var cases []stdCase
	for _, a := range texts {
		for _, b := range texts {
			cases = append(cases, stdCase{a, b, ints[rng.IntN(len(ints))], ints[rng.IntN(len(ints))],
				numbers[rng.IntN(len(numbers))], numbers[rng.IntN(len(numbers))], texts[:rng.IntN(4)]})
		}
	}
	input, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	routeFile(t, dir, "cases.json", string(input))
	if out, err := goCommand(t, dir, "build", "-o", "std.exe", "."); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, goList.String())
	}
	var want, got [][]string
	if err := json.Unmarshal(runFile(t, dir, "std.exe", "cases.json"), &want); err != nil {
		t.Fatal(err)
	}
	run := browserCode(t, `import * as __weftDOM from "./dom.js";`+"\n(globalThis as any).calls = [\n"+jsList.String()+"];\n"+p.refs.sharedCode(jsList.String()))
	result := run(`JSON.stringify(` + string(input) + `.map((p) => calls.map((call, i) => {
		try {
			const v = call(p);
			if (typeof v !== "number" || !` + floatResults(stdExprs, x) + `[i]) return String(v);
			const view = new DataView(new ArrayBuffer(8));
			view.setFloat64(0, v);
			return [0, 4].map((at) => view.getUint32(at).toString(16).padStart(8, "0")).join("");
		} catch (e) {
			return e instanceof RangeError ? "panic" : "error " + e;
		}
	})))`)
	if err := json.Unmarshal([]byte(result.String()), &got); err != nil {
		t.Fatal(err)
	}
	failures := 0
	for i := range cases {
		for j, text := range stdExprs {
			if got[i][j] != want[i][j] {
				if failures++; failures > 10 {
					t.FailNow()
				}
				t.Errorf("%s with %+v is %s in the browser, %s in Go", text, cases[i], got[i][j], want[i][j])
			}
		}
	}

	// A text field can hold half of a character. What Go gets for it is U+FFFD, which
	// counts as one too.
	for _, test := range []struct {
		js   string
		want int64
	}{
		{`"\ud83d"`, 1}, {`"a\ude00b"`, 3}, {`"\ude00\ud83d"`, 2}, {`"\ud83d\ud83d\ude00"`, 2}, {`"\ud83d\ude00\ude00"`, 2},
		{`"a😀".repeat(5000)`, 10000},
	} {
		if got := run("count(" + test.js + ")").ToInteger(); got != test.want {
			t.Errorf("%s has %d characters in the browser, want %d", test.js, got, test.want)
		}
	}
}

func floatResults(exprs []string, x exprCompiler) string {
	floats := make([]bool, len(exprs))
	for i, text := range exprs {
		floats[i] = x.parse(fragment{text: text}).typ.kind == wireFloat
	}
	out, _ := json.Marshal(floats)
	return string(out)
}

// browserCode runs TypeScript that can import the runtime, and returns a function that
// evaluates more JavaScript. count is the runtime's runeCount.
func browserCode(t *testing.T, code string) func(string) goja.Value {
	t.Helper()
	source, err := filepath.Abs("../client/src")
	if err != nil {
		t.Fatal(err)
	}
	bundle := api.Build(api.BuildOptions{
		Stdin:  &api.StdinOptions{Contents: code + "\nimport { runeCount } from \"./dom.js\";\n(globalThis as any).count = runeCount;\n", ResolveDir: source, Loader: api.LoaderTS},
		Bundle: true, Format: api.FormatIIFE, Target: api.ES2022,
	})
	if len(bundle.Errors) > 0 {
		t.Fatalf("%v\n%s", bundle.Errors, code)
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
	};`)
	run(string(bundle.OutputFiles[0].Contents))
	return run
}

// stdIsland is a page package with one island.
func stdIsland(imports, decls, island string) string {
	return "package views\n\n" + imports + "\n\ntype P struct { Name string; N int; F float64; Tags []string }\n" + decls + "\n\nisland component Card(p P) {\n" + island + "\n}\n"
}

func TestStdCallsInIslands(t *testing.T) {
	const ui = `package ui

import (
	"strings"
	"unicode/utf8"
)

component Count(Text string, Most int) {
	<b class={strings.ToLower(Text)}>{utf8.RuneCountInString(Text)}/{max(Most, 1)}</b>
}

component Ignores(Text string) { <i>nothing</i> }
`
	for name, test := range map[string]struct {
		imports, decls, island string
		want, never            []string // in the generated Go
	}{
		"everywhere": {`import ("strconv"; "strings"; "unicode/utf8")`, "", `	state name = p.Name
	state tags = p.Tags
	computed left = max(0, 20 - utf8.RuneCountInString(name))
	<div title={strings.ToLower(name)}>
		if strings.Contains(name, "a") {
			<p>{strconv.Itoa(left)}</p>
		}
		<ul>
			for _, tag := range tags key={strings.ToLower(tag)} {
				<li>{strings.TrimSpace(tag)}</li>
			}
		</ul>
	</div>`, []string{`"unicode/utf8"`, "max(", "strings.ToLower("}, nil},
		"another name": {`import str "strings"`, "", "	state name = p.Name\n	<p>{str.ToLower(name)}</p>", []string{"str.ToLower("}, nil},
		"markup that stays": {`import "strings"`, "", "	state name = p.Name\n	<p title={strings.ToUpper(p.Name)} class={name}>{strings.ToLower(p.Name)} {min(p.N, 2)}</p>",
			[]string{" strings.ToLower(p.Name))", " min(p.N, 2))"}, []string{"int64(2)"}},
		"in a component":            {`import "fixture/ui"`, "", "	state name = p.Name\n	<p><ui.Count Text={name} Most={p.N} /></p>", []string{`"unicode/utf8"`, `"strings"`}, nil},
		"in both":                   {"import (\n\"fixture/ui\"\nlow \"strings\"\n)", "", "	state name = p.Name\n	<p title={low.ToLower(name)}><ui.Count Text={name} Most={p.N} /></p>", []string{"low.ToLower("}, nil},
		"ignored":                   {"import (\n\"fixture/ui\"\n\"strings\"\n)", "", "	state name = p.Name\n	<p title={name}><ui.Ignores Text={strings.ToLower(name)} /></p>", []string{"_ = strings.ToLower"}, nil},
		"shared with a name":        {"", "//weft:shared\nfunc min(a, b int) int { return a - b }", "	state n = p.N\n	<p>{min(n, 1)}</p>", nil, []string{"Math.min"}},
		"a package of another name": {`import "fixture/ui"`, "", "	state strings = p.Name\n	<p><ui.Count Text={strings} Most={1} /></p>", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := tempModule(t)
			routeFile(t, dir, "ui/ui.weft", ui)
			routeFile(t, dir, "views/card.weft", stdIsland(test.imports, test.decls, test.island))
			var stderr bytes.Buffer
			if status := RunGen([]string{dir}, &stderr); status != 0 {
				t.Fatal(stderr.String())
			}
			if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
				t.Fatal(out)
			}
			code := string(read(t, filepath.Join(dir, "views/card_weft.go")))
			for _, text := range test.want {
				if !strings.Contains(code, text) {
					t.Errorf("no %s in\n%s", text, code)
				}
			}
			code += string(read(t, filepath.Join(dir, "views/card_weft.client.ts")))
			for _, text := range test.never {
				if strings.Contains(code, text) {
					t.Errorf("%s is in\n%s", text, code)
				}
			}
			for _, path := range []string{`"strings"`, `"unicode/utf8"`, `"strconv"`} {
				if n := strings.Count(code, path); n > 1 {
					t.Errorf("%d imports of %s in\n%s", n, path, code)
				}
			}
		})
	}
}

func TestStdCallErrors(t *testing.T) {
	const allowed = "only len, sortBy, float64 and functions of this module marked //weft:shared can be called in a shared expression, and of Go min, max, math.Abs, math.Ceil, math.Floor, math.Round, math.Sqrt, math.Trunc, " +
		"strconv.Itoa, strings.Contains, strings.HasPrefix, strings.HasSuffix, strings.Join, strings.ToLower, strings.TrimSpace, utf8.RuneCountInString; "
	for _, test := range []struct{ decls, state, call, want string }{
		{"", "", "strings.ToUpper(name)", allowed},
		{"", "", "strconv.Itoa(name)", "strconv.Itoa cannot be called here: this parameter has the type int"},
		{"", "", "strconv.Itoa()", "strconv.Itoa cannot be called here: it has 1 parameters"},
		{"", "", "strings.Join(name, name)", "this parameter has the type []string"},
		{"", "", "min()", "min requires integers or floats"},
		{"", "", "min(name, name)", "min requires integers or floats"},
		{"", "", "max(n, f)", "cannot mix integer and float operands"},
		{"", "", "min(p.Tags...)", allowed},
		{"", "	state strings = p.Name\n", "strings.ToLower(name)", allowed},
		{"", "	state min = p.N\n", "min(n, 1)", allowed},
		{"func max(a, b int) int { return a }", "", "max(n, 1)", allowed},
	} {
		dir := tempModule(t)
		src := stdIsland(`import ("strings"; "strconv"); var _, _ = strings.ToLower, strconv.Itoa`, test.decls,
			test.state+"	state name = p.Name\n	state n = p.N\n	state f = p.F\n	computed out = "+test.call+"\n	<p>{out}</p>")
		routeFile(t, dir, "views/card.weft", src)
		_, diags := CompileAssets(filepath.Join(dir, "views/card.weft"), []byte(src))
		if len(diags) != 1 || !strings.Contains(diags[0].Message, test.want) || strings.Contains(diags[0].Message, "\n") {
			t.Errorf("%s: %v, want %q", test.call, diags, test.want)
		}
	}

	// In the package of the island, min is another function.
	dir := tempModule(t)
	routeFile(t, dir, "ui/ui.weft", "package ui\ncomponent Least(N int) { <b>{min(N, 1)}</b> }\n")
	for _, test := range []struct{ decl, param string }{{"func min() {}", "p"}, {"", "min"}} {
		src := strings.ReplaceAll(stdIsland(`import "fixture/ui"`, test.decl, "	state n = p.N\n	<p><ui.Least N={n} /></p>"), "p.N", test.param+".N")
		src = strings.Replace(src, "Card(p P)", "Card("+test.param+" P)", 1)
		_, diags := CompileAssets(filepath.Join(dir, "views/card.weft"), []byte(src))
		if len(diags) != 1 || !strings.Contains(diags[0].Message, "min has another meaning in the file of the island") {
			t.Errorf("%+v: %v", test, diags)
		}
	}
	// A parameter can have the name of the package that a component uses.
	routeFile(t, dir, "ui/ui.weft", "package ui\nimport \"strings\"\ncomponent Low(Text string) { <b>{strings.ToLower(Text)}</b> }\n")
	src := strings.ReplaceAll(stdIsland("import (\n\"fixture/ui\"\n\"strings\"\n)\nvar _ = strings.ToUpper", "", "	state name = p.Name\n	<p><ui.Low Text={name} /></p>"), "p.Name", "strings.Name")
	routeFile(t, dir, "views/card.weft", strings.Replace(src, "Card(p P)", "Card(strings P)", 1))
	var stderr bytes.Buffer
	if RunGen([]string{dir}, &stderr) != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Error(out)
	}
}

func TestStdCallsInCalc(t *testing.T) {
	page := func(calc string) map[string]string {
		return map[string]string{"app/page.weft": `package app

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/weftwood/weftwood/route"
)

type Form struct {
	Name  string
	Qty   int
	Big   int64
	Price float64
}

var _ = []any{math.Abs, strconv.Itoa, strings.ToLower, utf8.RuneCountInString}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func double(n int) int { return n * 2 }

component Page(form FormState) {
	<form method="post" action={form.URL}><output weft:calc={` + calc + `}></output></form>
}
`}
	}
	for calc, want := range map[string]string{
		"utf8.RuneCountInString(form.Values.Name)":             "DOM.runeCount(",
		"strings.ToLower(strings.TrimSpace(form.Values.Name))": "DOM.toLower(",
		`strings.Contains(form.Values.Name, "a")`:              `.includes("a")`,
		"math.Round(form.Values.Price)":                        "DOM.round(",
		"max(0, form.Values.Qty, 3)":                           "Math.max(0, ",
		"min(form.Values.Price, 1.5)":                          ", 1.5)",
		"double(max(form.Values.Qty, 1))":                      "(Math.max(",
		"strconv.Itoa(min(double(form.Values.Qty), 100))":      "String(Math.min(",
	} {
		dir, out := privateApp(t, page(calc))
		if out != "" {
			t.Errorf("%s: %s", calc, out)
			continue
		}
		if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
			t.Errorf("%s: %s", calc, out)
		}
		if code := string(read(t, filepath.Join(dir, "app/routes_calc_weft.client.ts"))); !strings.Contains(code, want) {
			t.Errorf("%s: no %s in\n%s", calc, want, code)
		}
	}
	// A function of the file comes before the one of Go.
	files := page("min(form.Values.Qty, 2)")
	files["app/page.weft"] += "\n//weft:shared\nfunc min(a, b int) int { return a - b }\n"
	dir, out := privateApp(t, files)
	if code := string(read(t, filepath.Join(dir, "app/routes_calc_weft.client.ts"))); out != "" || strings.Contains(code, "Math.min") {
		t.Errorf("%s\n%s", out, code)
	}
	for calc, want := range map[string]string{
		"strings.ToUpper(form.Values.Name)":     "strings.ToUpper is not a function of this module marked //weft:shared",
		"max(1, 2)":                             "max needs a value that can change",
		"max(form.Values.Name)":                 "max takes int, int64 or float64 here, and this is a string",
		"max(form.Values.Qty, form.Values.Big)": "the values of max must all have the type int",
		"min(form.Values.Qty, 1.5)":             "the values of min must all have the type int",
		"strconv.Itoa(form.Values.Big)":         "this parameter of strconv.Itoa has the type int, and this is a int64",
		"math.Abs(1, 2)":                        "math.Abs has 1 parameters",
	} {
		if _, out := privateApp(t, page(calc)); !strings.Contains(out, "WEFT0037: "+want) {
			t.Errorf("%s: %s", calc, out)
		}
	}
}

func TestFormNameHint(t *testing.T) {
	const hint = "the form of action has the name Form, and an action with a name has its own, such as actionLogin with LoginForm"
	head := "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\ntype LoginForm struct{ Name string }\n"
	for action, want := range map[string]string{
		"func action(_ *http.Request, _ Params, _ LoginForm, _ *route.FormErrors) error { return nil }\n":     "expected func action(r *http.Request, p Params, form Form, errors *route.FormErrors) error; " + hint,
		"func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }\n":          "declare type Form struct in this page file; " + hint,
		"func actionJoin(_ *http.Request, _ Params, _ LoginForm, _ *route.FormErrors) error { return nil }\n": "expected func actionJoin(r *http.Request, p Params, form JoinForm, errors *route.FormErrors) error\n",
	} {
		if _, out := privateApp(t, map[string]string{"app/page.weft": head + action + "component Page() { <p>x</p> }\n"}); !strings.Contains(out, "WEFT0023: "+want) {
			t.Errorf("%s: %s", action, out)
		}
	}
}
