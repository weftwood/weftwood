package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

const calcPage = `package app

import (
	"net/http"
	"time"

	"fixture/parts"
	"fixture/pricing"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name string
	Qty  int
}

type Item struct {
	Name  string
	Until time.Time #type:"date"#
}

type Hidden struct {
	Name string
	Pin  string #secret:"true"#
}

type Form struct {
	Doc    route.File
	Name   string
	Lines  []Line
	Items  []Item
	Hidden []Hidden
	Secret string #secret:"true"#
	Until  time.Time #type:"date"#
	Limit  *int
	Mark   parts.Mark
	Count  uint
}

type OtherForm struct {
	Name string
}

type SharedForm = parts.OrderForm

type Money int

var Price = 5

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }
func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }
func actionShared(_ *http.Request, _ Params, _ SharedForm, _ *route.FormErrors) error { return nil }

//weft:shared
func Total(lines []Line) int { return len(lines) }

//weft:shared
func Cents(lines []Line) Money { return Money(len(lines)) }

//weft:shared
func Small(lines []Line) int32 { return 1 }

//weft:shared
func All(form Form) int { return 1 }

//weft:shared
func Other(form OtherForm) string { return form.Name }

//weft:shared
func Rows(lines []Line) []Line { return lines }

//weft:shared
func Mixed(name string, n int, f float64, ok bool) string { return name }

//weft:shared
func Bad(lines []Line) int { return cap(lines) }

//weft:shared
func Uses(lines []Line) int { return Bad(lines) }

func Plain(lines []Line) int { return len(lines) }

component Page(form FormState, otherForm OtherFormState, sharedForm SharedFormState) {
	<form method="post" action={form.URL}>
MARKUP
	</form>
}

component Part(Shared parts.OrderFormState, Name string, Plain parts.Order, ptr *FormState) {
PART
}
`

// calcApp has the packages next to a page with calcPage.
func calcApp(t *testing.T) string {
	t.Helper()
	dir := tempModule(t)
	routeFile(t, dir, "parts/order.weft", `package parts

type Row struct{ N int }

type Mark struct{ s string }

func (m *Mark) UnmarshalText(b []byte) error { m.s = string(b); return nil }
func (m Mark) MarshalText() ([]byte, error) { return []byte(m.s), nil }

//weft:form
type OrderForm struct {
	Rows []Row `+"`name:\"items\" maxrows:\"7\"`"+`
	Text string
}

type Order struct{ Values OrderForm }
`)
	routeFile(t, dir, "pricing/pricing.go", `package pricing

import "fixture/parts"

//weft:shared
func Total(rows []parts.Row) int { return len(rows) }

//weft:shared
func hidden(rows []parts.Row) int { return len(rows) }

func Plain(rows []parts.Row) int { return len(rows) }
`)
	return dir
}

// Each « is where the error is.
func TestCalcErrors(t *testing.T) {
	dir := calcApp(t)
	out := func(expr string) string { return "<output weft:calc={" + expr + "}></output>" }
	for _, test := range []struct{ name, markup, code, want string }{
		{"call", out("Total(form.Values.Lines)"), "", ""},
		{"parentheses", out("(Total((form.Values.Lines)))"), "", ""},
		{"named result", out("Cents(form.Values.Lines)"), "", ""},
		{"literals", out("Mixed(`a`, -5, 2, true)"), "", ""},
		{"float as an int", out(`Mixed("a", 5.0, -.5e3, false)`), "", ""},
		{"nested", out(`Mixed(Other(otherForm.Values), Total(form.Values.Lines), 1, true)`), "", ""},
		{"other package", out("pricing.Total(sharedForm.Values.Rows)"), "", ""},
		{"space inside", "<output weft:calc={Total(form.Values.Lines)}>\n</output>", "", ""},
		{"loop over other rows", "for _, row := range form.Fields.Lines.Rows {\n<p>{row.Name.Value()}" + out("Total(form.Values.Lines)") + "</p>\n}", "", ""},

		{"other element", "<p «weft:calc={Total(form.Values.Lines)}></p>", calcError, "only supported on <output>"},
		{"component", "<Part «weft:calc={Total(form.Values.Lines)} />", calcError, "belongs on an <output> inside the component"},
		{"quoted", `<output «weft:calc="Total"></output>`, calcError, "use weft:calc={"},
		{"bare", `<output «weft:calc></output>`, calcError, "use weft:calc={"},
		{"content", "<«output weft:calc={Total(form.Values.Lines)}>0</output>", calcError, "remove what is between the tags"},
		{"value inside", "<«output weft:calc={Total(form.Values.Lines)}>{form.URL}</output>", calcError, "remove what is between the tags"},
		{"no call", out("«form.Values.Name"), calcError, "takes a call of a function marked //weft:shared"},
		{"sum of calls", out("«Total(form.Values.Lines) + 1"), calcError, "takes a call of a function marked //weft:shared"},
		{"index", out("Total(«form.Values.Lines[0])"), calcError, "form.Values.Lines[0] cannot be used here"},
		{"slice", out("Total(«form.Values.Lines[1:])"), calcError, "cannot be used here"},
		{"deeper field", out("Total(«form.Values.Lines.Name)"), calcError, "cannot be used here"},
		{"fields", out("Total(«form.Fields.Lines)"), calcError, "cannot be used here"},
		{"state", out("Total(«form)"), calcError, "cannot be used here"},
		{"variable", out("Mixed(«Price, 1, 1, true)"), calcError, "cannot be used here"},
		{"sum", out("Mixed(form.Values.Name, «1 + 1, 1, true)"), calcError, "cannot be used here"},
		{"rune", out("Mixed(«'a', 1, 1, true)"), calcError, "cannot be used here"},
		{"unmarked", out("«Plain(form.Values.Lines)"), calcError, "Plain is not a function of this module marked //weft:shared"},
		{"unmarked elsewhere", out("«pricing.Plain(sharedForm.Values.Rows)"), calcError, "pricing.Plain is not a function"},
		{"unexported elsewhere", out("«pricing.hidden(sharedForm.Values.Rows)"), calcError, "pricing.hidden is not a function"},
		{"unknown", out("«Missing(form.Values.Lines)"), calcError, "Missing is not a function"},
		{"builtin", out("«len(form.Values.Lines)"), calcError, "len is not a function"},
		{"method", out("«form.Values.Sum()"), calcError, "is not a function"},
		{"spread", out("«Total(form.Values.Lines...)"), calcError, "is not a function"},
		{"nested unmarked", out("Mixed(«Plain(form.Values.Lines), 1, 1, true)"), calcError, "Plain is not a function"},
		{"unknown field", out("Total(«form.Values.Linez)"), calcError, "Form has no field Linez"},
		{"type", out("Total(«form.Values.Name)"), calcError, "this parameter of Total has the type []Line, and this is a string"},
		{"uint for int", out(`Mixed("", «form.Values.Count, 1, true)`), calcError, "has the type int, and this is a uint"},
		{"named", out(`Mixed("", «Cents(form.Values.Lines), 1, true)`), calcError, "has the type int, and this is a Money"},
		{"literal type", out(`Mixed("", «1.5, 1, true)`), calcError, "has the type int"},
		{"text for float", out(`Mixed("", 1, «"1", true)`), calcError, "has the type float64"},
		{"number for text", out(`Mixed(«1, 1, 1, true)`), calcError, "has the type string"},
		{"large literal", out(`Mixed("", «9007199254740992, 1, true)`), calcError, "has the type int"},
		{"number of arguments", out("«Total()"), calcError, "Total has 1 parameters"},
		{"result", out("«Rows(form.Values.Lines)"), calcError, "this is a []Line"},
		{"small result", out("«Small(form.Values.Lines)"), calcError, "this is a int32"},
		{"whole form", out("All(«form.Values)"), calcError, "form.Values.Doc is a file, which a shared function cannot take; pass the part that the function needs, such as form.Values.Lines"},
		{"file", out("All(«form.Values.Doc)"), calcError, "form.Values.Doc is a file"},
		{"time", out("All(«form.Values.Until)"), calcError, "is a time"},
		{"pointer", out("All(«form.Values.Limit)"), calcError, "is a pointer"},
		{"own type", out("All(«form.Values.Mark)"), calcError, "has a type of its own"},
		{"secret", out("Mixed(«form.Values.Secret, 1, 1, true)"), calcError, "is a secret field"},
		{"rows with a time", out("Total(«form.Values.Items)"), calcError, "has rows whose Until is a time"},
		{"rows with a secret", out("Total(«form.Values.Hidden)"), calcError, "has rows whose Pin is a secret field"},
		{"broken function", out("«Bad(form.Values.Lines)"), exprError, "Bad cannot be called here: "},
		{"broken function, once", out("«Bad(form.Values.Lines)") + out("Bad(form.Values.Lines)"), exprError, "Bad cannot be called here: "},
		{"calls a broken function", out("«Uses(form.Values.Lines)"), exprError, "Uses cannot be called here: "},
		{"variable with the name of a function", "for _, Total := range form.Fields.Lines.Rows {\n" + out("«Total(form.Values.Lines)") + "\n}", calcError, "Total is not a function"},
		{"variable with the name of a package", "if pricing := form.Error; pricing != \"\" {\n" + out("«pricing.Total(sharedForm.Values.Rows)") + "\n}", calcError, "is not a function"},
		{"variable with the name of the form", "for _, form := range form.Fields.Lines.Rows {\n" + out("Total(«form.Values.Lines)") + "\n}", calcError, "cannot be used here"},
		{"in a row", "for _, row := range form.Fields.Lines.Rows {\n<p><output «weft:calc={Total(form.Values.Lines)}></output><button weft:remove={row}>x</button></p>\n}", calcError, "cannot be in a row with weft:remove"},

		{"PART shared form", out("pricing.Total(Shared.Values.Rows)"), "", ""},
		{"PART text", out("Total(«Name.Values.Lines)"), calcError, "Name is not the state of a form"},
		{"PART other struct", out("pricing.Total(«Plain.Values.Rows)"), calcError, "Plain is not the state of a form"},
		{"PART pointer", out("Total(«ptr.Values.Lines)"), calcError, "ptr is not the state of a form"},
		{"PART form of the page", out("Total(«form.Values.Lines)"), calcError, "cannot be used here"},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := strings.ReplaceAll(calcPage, "#", "`")
			place, empty := "MARKUP", "PART\n}"
			if strings.HasPrefix(test.name, "PART") {
				place, empty = "PART\n}", "MARKUP"
			}
			markup := test.markup
			if place != "MARKUP" {
				markup += "\n}"
				src = strings.Replace(src, empty, "", 1)
			} else {
				src = strings.Replace(src, empty, "}", 1)
			}
			src = strings.Replace(src, place, markup, 1)
			before, _, marked := strings.Cut(src, "«")
			src = strings.Replace(src, "«", "", 1)
			path := routeFile(t, dir, "app/page.weft", src)
			tree, diags, err := readRouteTree(filepath.Join(dir, "app"))
			if err != nil || len(diags) != 0 {
				t.Fatal(diags, err)
			}
			result, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(src), nil)
			if !marked {
				if result.Go == nil || result.calc.code == "" {
					t.Fatal(diags)
				}
				return
			}
			line, column := strings.Count(before, "\n")+1, len(before)-strings.LastIndex(before, "\n")
			if len(diags) != 1 || result.Go != nil {
				t.Fatalf("%d problems: %v", len(diags), diags)
			}
			if d := diags[0]; d.Code != test.code || d.Line != line || d.Column != column || !strings.Contains(d.Message, test.want) {
				t.Errorf("%s\nwant %s:%d:%d: %s: ...%s", d, path, line, column, test.code, test.want)
			}
		})
	}
	if diags := compileCalcIsland(t); len(diags) != 1 || diags[0].Code != calcError || diags[0].Line != 8 || diags[0].Column != 18 {
		t.Errorf("in an island: %v", diags)
	}
}

func compileCalcIsland(t *testing.T) []Diagnostic {
	t.Helper()
	_, diags := CompileAssets("page.weft", []byte(`package page

type LikeProps struct{ N int }

island component Like(props LikeProps) {
	state n = props.N
	<p>{n}
		<b></b><output weft:calc={Total(n)}></output>
	</p>
}
`))
	return diags
}

// Only the pages that need it load the module, and the code of all others stays as
// it is.
func TestCalcPages(t *testing.T) {
	dir := calcApp(t)
	page := func(use, markup string) string {
		return `package app

import (
	"net/http"

	"fixture/parts"
	"github.com/weftwood/weftwood/route"
)

type Form = parts.OrderForm

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	` + markup + `
}
`
	}
	const plain = `<p>{form.Values.Text}</p>`
	routeFile(t, dir, "app/a/page.weft", page("", `<parts.Fields Form={form} />`))
	routeFile(t, dir, "app/b/page.weft", page("", `<parts.Fields Form={form} />`))
	routeFile(t, dir, "app/c/page.weft", page("", plain))
	routeFile(t, dir, "parts/other.weft", "package parts\n\n//weft:shared\nfunc Quote(n int, text string) string { return text + text }\n")
	fields := func(output string) {
		t.Helper()
		routeFile(t, dir, "parts/fields.weft", `package parts

component Fields(Form OrderFormState) {
	<form method="post">
		<input weft:field={Form.Fields.Text} aria-label="Text">
		`+output+`
	</form>
}
`)
	}
	files := func() map[string]string {
		t.Helper()
		var stderr bytes.Buffer
		if code := RunGen([]string{dir}, &stderr); code != 0 {
			t.Fatal(stderr.String())
		}
		result := make(map[string]string)
		for _, pattern := range []string{"app/*_weft*", "app/*/*_weft*", "parts/*_weft*"} {
			paths, _ := filepath.Glob(filepath.Join(dir, pattern))
			for _, path := range paths {
				rel, _ := filepath.Rel(dir, path)
				result[filepath.ToSlash(rel)] = string(read(t, path))
			}
		}
		return result
	}
	fields("")
	before := files()
	fields(`<output weft:calc={Quote(len2(Form.Values.Rows), Form.Values.Text)}></output>`)
	routeFile(t, dir, "parts/len.go", "package parts\n\n//weft:shared\nfunc len2(rows []Row) int { return len(rows) }\n")
	after := files()
	if got := strings.Count(after["app/"+routeGoFile], "Calc: true"); got != 2 {
		t.Errorf("%d pages load the module:\n%s", got, after["app/"+routeGoFile])
	}
	if strings.Contains(after["app/"+routeGoFile], "Rows: true") || strings.Contains(after["app/"+routeGoFile], "Entry:") {
		t.Errorf("the pages load more than the module:\n%s", after["app/"+routeGoFile])
	}
	module := after["app/"+routeCalcJSFile]
	for _, want := range []string{`rows(form, "items", 7, `, `text(form, "Text")`, "Quote(", "len2("} {
		if !strings.Contains(strings.Replace(module, `"text"`, `"Text"`, 1), want) {
			t.Errorf("no %s in\n%s", want, module)
		}
	}
	for name, src := range after {
		if name != "app/"+routeGoFile && name != "app/"+routeCalcJSFile && name != "parts/fields_weft.go" && src != before[name] {
			t.Errorf("%s changed", name)
		}
	}
	if out, err := goCommand(t, dir, "vet", "./parts"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil || entries[route.CalcEntry] == "" || entries[route.RowsEntry] != "" {
		t.Errorf("entries %v, %v", entries, err)
	}

	// The function changes in another file, and with it only the module.
	routeFile(t, dir, "parts/len.go", "package parts\n\n//weft:shared\nfunc len2(rows []Row) int { return len(rows) + 41 }\n")
	if next := files()["app/"+routeCalcJSFile]; next == module || !strings.Contains(next, "41") {
		t.Errorf("after an edit of the function:\n%s", next)
	}
	fields("")
	if next := files(); next["app/"+routeGoFile] != before["app/"+routeGoFile] {
		t.Error("the route table is not as before")
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeCalcJSFile)); !os.IsNotExist(err) {
		t.Errorf("the entry is still there: %v", err)
	}
}

// An island and an output can use the same function, and the code of the island is as
// without the output.
func TestCalcNextToIsland(t *testing.T) {
	const src = `package page

type LikeProps struct{ N int }

//weft:shared
func Double(n int) int { return n * 2 }

//weft:shared
func First(n int) int { return n }

//weft:form
type NumberForm struct{ N int }

component Page(form NumberFormState) {
	<form>OUTPUT</form>
	<Like N={1} />
}

island component Like(props LikeProps) {
	state n = props.N
	<b>{Double(n)}</b>
}
`
	compile := func(output string) Output {
		out, diags := CompileAssets("page.weft", []byte(strings.Replace(src, "OUTPUT", output, 1)))
		if out.Go == nil {
			t.Fatal(diags)
		}
		return out
	}
	trim := func(code []byte) string { // the source map has the lines of the file
		before, _, _ := strings.Cut(string(code), "//# sourceMappingURL=")
		return before
	}
	without := compile("")
	with := compile("<output weft:calc={First(Double(form.Values.N))}></output>")
	if without.calc.code != "" || with.calc.code == "" || trim(without.Client) != trim(with.Client) {
		t.Errorf("client code:\n%s\nwith an output:\n%s\n%s", without.Client, with.Client, with.calc.code)
	}
	if strings.Count(with.calc.code, "function ") != 2 {
		t.Errorf("code:\n%s", with.calc.code)
	}
}

// Rows next to an output still have a blank row.
func TestCalcKeepsBlankRow(t *testing.T) {
	dir := calcApp(t)
	src := strings.ReplaceAll(calcPage, "#", "`")
	src = strings.Replace(src, "PART\n", "", 1)
	src = strings.Replace(src, "MARKUP", "for _, row := range form.Fields.Lines.Rows {\n<p>"+rowsButton+"</p>\n}\n<output weft:calc={Total(form.Values.Lines)}></output>", 1)
	routeFile(t, dir, "app/page.weft", src)
	tree, _, err := readRouteTree(filepath.Join(dir, "app"))
	if err != nil {
		t.Fatal(err)
	}
	out, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(src), nil)
	if out.Go == nil || !out.hasRows || out.calc.code == "" {
		t.Error(diags)
	}
}

func TestCalcFormat(t *testing.T) {
	dir := calcApp(t)
	src := strings.Replace(strings.ReplaceAll(calcPage, "#", "`"), "PART\n", "", 1)
	path := routeFile(t, dir, "app/page.weft", strings.Replace(src, "MARKUP", `<output   class="a"  weft:calc={Total( form.Values.Lines )}></output>`, 1))
	out, diags := Format(path, read(t, path), nil)
	if len(diags) != 0 || !strings.Contains(string(out), "\t\t<output class=\"a\" weft:calc={Total(form.Values.Lines)}></output>\n") {
		t.Errorf("%v\n%s", diags, out)
	}
}
