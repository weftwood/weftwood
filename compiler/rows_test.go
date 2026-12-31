package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

const rowsButton = "<button weft:remove={row}>Remove</button>"

func TestRowsLoops(t *testing.T) {
	loop := func(header, body string) string { return "\tfor " + header + " {\n" + body + "\n\t}\n" }
	in := func(body string) string {
		return loop("i, row := range form.Fields.Lines.Rows", "<div>\n"+body+"\n"+rowsButton+"</div>")
	}
	for _, tc := range []struct {
		name, markup string
		want         int
	}{
		// 1. The loop.
		{"with i", in("<b>{i + 1}</b>"), 1},
		{"without i", loop("_, row := range form.Fields.Lines.Rows", "<div>"+rowsButton+"</div>"), 1},
		{"other names", loop("n, line := range form.Fields.Lines.Rows", "<div>{n}<button weft:remove={ line }>x</button></div>"), 1},
		{"a parameter", loop("_, row := range list.Rows", "<div>"+rowsButton+"</div>"), 1},
		{"a variable of an if", "if lines := form.Fields.Lines; more {\n" + loop("_, row := range lines.Rows", "<div>"+rowsButton+"</div>") + "}\n", 1},
		{"in an else", "if more {\n<p>a</p>\n} else if form.Error != \"\" {\n<p>b</p>\n} else {\n" + in("") + "}\n", 1},
		{"a name of a package or file", loop("_, row := range lines.Rows", "<div>"+rowsButton+"</div>"), 0},
		{"a call", loop("_, row := range form.Lines().Rows", "<div>"+rowsButton+"</div>"), 0},
		{"an index", loop("_, row := range form.Lists[0].Rows", "<div>"+rowsButton+"</div>"), 0},
		{"a part of the rows", loop("_, row := range form.Fields.Lines.Rows[1:]", "<div>"+rowsButton+"</div>"), 0},
		{"another field", loop("_, row := range form.Fields.Lines.Items", "<div>"+rowsButton+"</div>"), 0},
		{"only i", loop("i := range form.Fields.Lines.Rows", "<div><button weft:remove={form.Fields.Lines.Rows[i]}>x</button></div>"), 0},
		{"assigned", loop("i, row = range form.Fields.Lines.Rows", "<div>"+rowsButton+"</div>"), 0},

		// 2. The button.
		{"deep button", in("<p><span><button weft:remove={row}>x</button></span></p>"), 1},
		{"no button", loop("_, row := range form.Fields.Lines.Rows", "<div>{row.Name.Value()}</div>"), 0},
		{"button of another row", loop("_, row := range form.Fields.Lines.Rows", "<div>{row.Name.Value()}<button weft:remove={other}>x</button></div>"), 0},

		// 3. One element.
		{"two elements", loop("_, row := range form.Fields.Lines.Rows", "<div>"+rowsButton+"</div><hr>"), 0},
		{"text beside", loop("_, row := range form.Fields.Lines.Rows", "<div>"+rowsButton+"</div> and"), 0},
		{"value beside", loop("i, row := range form.Fields.Lines.Rows", "{i}<div>"+rowsButton+"</div>"), 0},
		{"in an if", loop("_, row := range form.Fields.Lines.Rows", "if more {\n<div>"+rowsButton+"</div>\n}"), 0},
		{"if beside", loop("_, row := range form.Fields.Lines.Rows", "<div>"+rowsButton+"</div>\nif more {\n<hr>\n}"), 0},
		{"component", loop("_, row := range form.Fields.Lines.Rows", "<Card>"+rowsButton+"</Card>"), 0},
		{"template comment beside", loop("_, row := range form.Fields.Lines.Rows", "{/* a row */}<div>"+rowsButton+"</div>"), 1},

		// 4. The number.
		{"attribute", in(`<b title={i + 9}></b>`), 1},
		{"strconv", in(`<b title={strconv.Itoa(i)}>{strconv.Itoa(i + 1)}</b>`), 1},
		{"fmt", in(`<b>{fmt.Sprint(i + 1)}</b>`), 1},
		{"part of a text", in(`<b aria-label={"Line " + strconv.Itoa(i + 1) + " of " + form.Name}></b>`), 1},
		{"after a dot", in(`<b>{form.i}</b>`), 1},
		{"in the markup of a component", in(`<Card>{i + 1}</Card>`), 1},
		{"in an if of the row", in("if row.Name.Error() != \"\" {\n<b>{i + 1}</b>\n} else {\n<i>{i}</i>\n}"), 1},
		{"plus 10", in("<b>{i + 10}</b>"), 0},
		{"plus 5 plus 5", in("<b>{i + 5 + 5}</b>"), 0},
		{"minus", in("<b>{i - 1}</b>"), 0},
		{"times", in("<b>{i * 2}</b>"), 0},
		{"plus a variable", in("<b>{i + n}</b>"), 0},
		{"variable plus i", in("<b>{n + i + 1}</b>"), 0},
		{"condition", in("if i > 0 {\n<b>and</b>\n}"), 0},
		{"else condition", in("if more {\n<b>a</b>\n} else if i == 0 {\n<b>and</b>\n}"), 0},
		{"boolean attribute", in("<b hidden={i == 0}></b>"), 0},
		{"index", in("<b>{prices[i]}</b>"), 0},
		{"index of a text", in("<b>{names[strconv.Itoa(i)]}</b>"), 0},
		{"another function", in(`<b>{fmt.Sprintf("%02d", i)}</b>`), 0},
		{"function of a text", in(`<b>{label(strconv.Itoa(i))}</b>`), 0},
		{"two arguments", in(`<b>{fmt.Sprint(i, 1)}</b>`), 0},
		{"prop", in("<Card Index={i} />"), 0},
		{"text prop", in("<Card Title={strconv.Itoa(i)} />"), 0},
		{"another strconv", "for _, strconv := range list.Names {\n" + in("<b>{strconv.Itoa(i)}</b>") + "}\n", 0},
		{"value of a select", in(`<select aria-label="a" value={strconv.Itoa(i)}><option value="1">1</option></select>`), 0},
		{"value of an option", in(`<select aria-label="a" value={form.Name}><option value={strconv.Itoa(i)}>1</option></select>`), 0},
		{"option without a value of the select", in(`<select aria-label="a"><option value={i}>{i}</option></select>`), 1},
		{"in a textarea", in(`<textarea aria-label="a">{i}</textarea>`), 0},
		{"its own i", in("for i, tag := range row.Tags {\n<b>{tag}</b>\n}"), 0},
		{"its own row", in("for _, row := range list.Names {\n<b>{row}</b>\n}"), 0},
		{"its own row in an if", in("if row := more; row {\n<b>a</b>\n}"), 0},
		{"i in a function", in("<b>{func(i int) string { return names[i] }(2)}</b>"), 0},
		{"row in a function", in("<b>{func(row string) string { return row }(form.Name)}</b>"), 0},
		{"other function", in("<b>{func(x string) string { return x }(form.Name)}</b>"), 1},
		{"other loop", in("for _, tag := range row.Tags {\n<b>{tag}</b>\n}"), 1},
		{"the number in a text", in("<b>2000000012</b>"), 0},
		{"the number in an attribute", in(`<b title="No. 12000000012">x</b>`), 0},

		// 5. What starts or arrives in the browser.
		{"await", in("await n := later {\n<b>{n}</b>\n}"), 0},
		{"live", in("live n := now {\n<b>{n}</b>\n}"), 0},
		{"children", in("{children}"), 0},
		{"children in a component", in("<Card>{children}</Card>"), 0},
		{"island", in("<Like N={1} />"), 0},
		{"component with an island", in("<Fan />"), 0},
		{"component with await", in("<Slow Later={later} />"), 0},
		{"plain component", in("<Card />"), 1},

		// The rest of the page.
		{"two lists", in("") + loop("_, row := range list.Rows", "<div>"+rowsButton+"</div>"), 2},
		{"loop in a loop", loop("_, row := range form.Fields.Lines.Rows", "<div>"+rowsButton+"\n"+
			loop("_, sub := range list.Rows", "<div><button weft:remove={sub}>x</button></div>")+"</div>"), 1},
		{"number of rows", in("") + "<p>{len(form.Fields.Lines.Rows)} lines</p>\n", 0},
		{"no rows", "if len(form.Fields.Lines.Rows) == 0 {\n<p>No lines yet.</p>\n}\n" + in(""), 0},
		{"rows as a prop", in("") + "<Card Rows={form.Fields.Lines.Rows} />\n", 0},
		{"rows in the body", in("if len(form.Fields.Lines.Rows) > 1 {\n<b>x</b>\n}"), 0},
		{"the other list", in("") + "<p>{len(form.Fields.Flags.Rows)}</p>\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package views\n\nimport (\n\"fmt\"\n\"strconv\"\n)\n\n" +
				"component Page(form FormState, list ListRows, more bool, later Later, now Now, n int) {\n<form>\n" + tc.markup + "\n</form>\n}\n" +
				"component Card(Title string) {\n<b>{Title}{children}</b>\n}\n" +
				"component Fan() {\n<Like N={1} />\n}\n" +
				"component Slow(Later Later) {\nawait n := Later {\n<b>{n}</b>\n}\n}\n" +
				"type LikeProps struct{ N int }\n" +
				"island component Like(props LikeProps) {\nstate n = props.N\n<b>{n}</b>\n}\n"
			out, diags := CompileAssets("page.weft", []byte(src))
			if out.Go == nil {
				t.Fatal(diags)
			}
			if got := strings.Count(string(out.Go), "Render.BlankRows("); got != tc.want {
				t.Errorf("%d blank rows, want %d:\n%s", got, tc.want, tc.markup)
			}
			if out.hasRows != (tc.want > 0) {
				t.Errorf("hasRows is %v", out.hasRows)
			}
		})
	}
}

// The generated code compiles for a list of any type, and only a list of a form has
// a blank row.
func TestRowsOfAnyType(t *testing.T) {
	dir := tempModule(t)
	compileIn(t, dir, "page", `package page

import (
	"iter"

	"github.com/weftwood/weftwood/render"
)

type Row struct {
	render.FormRow
	Name string
}

type (
	Slice struct{ Rows []Row }
	Array struct{ Rows [2]Row }
	Map   struct{ Rows map[int]Row }
	Seq   struct{ Rows iter.Seq2[int, Row] }
	Other struct {
		render.FormRows
		Rows []Row
	}
)

var Lists struct{ Pointers *Slice }

component Page(a Slice, b Array, c Map, d Seq, e *Slice, f Other) {
	for i, row := range a.Rows {
		<p>{i + 1}{row.Name}<button weft:remove={row}>x</button></p>
	}
	for i, row := range b.Rows {
		<p>{i + 1}{row.Name}<button weft:remove={row}>x</button></p>
	}
	for i, row := range c.Rows {
		<p>{i + 1}{row.Name}<button weft:remove={row}>x</button></p>
	}
	for i, row := range d.Rows {
		<p>{i + 1}{row.Name}<button weft:remove={row}>x</button></p>
	}
	for i, row := range e.Rows {
		<p>{i + 1}{row.Name}<button weft:remove={row}>x</button></p>
	}
	for _, row := range f.Rows {
		<p>{row.Name}<button weft:remove={row}>x</button></p>
	}
	for _, row := range Lists.Pointers.Rows {
		<p>{row.Name}<button weft:remove={row}>x</button></p>
	}
}
`)
	write(t, filepath.Join(dir, "page_test.go"), []byte(`package page

import (
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func TestPage(t *testing.T) {
	rows := []Row{{Name: "x"}}
	Lists.Pointers = &Slice{rows}
	spec := render.FormRowsSpec{Name: "lines", Max: 3}
	for _, other := range []Other{{Rows: rows}, {render.NewFormRows(&spec, 1, -1, ""), rows}} {
		var b strings.Builder
		if err := Page(&b, PageProps{a: Slice{rows}, d: Seq{func(yield func(int, Row) bool) { yield(0, rows[0]) }}, e: &Slice{rows}, f: other}, nil); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "<template") || strings.Count(b.String(), "<p>") != 7 {
			t.Error(b.String())
		}
	}
}
`))
	if out, err := goCommand(t, dir, "test", "-count=1", "."); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

const rowsHeader = `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Name string }

type Form struct {
	Lines []Line
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

`

// The markup is for the rows and for the blank one, but Go reports its errors once and
// where they are.
func TestRowsGoErrorOnce(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "app/page.weft", rowsHeader+`component Page(form FormState) {
	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<p>
				{row.Nam.Value()}
				{i + 1}
				if row.Name.Error() != 3 {
					<b>x</b>
				}
				<input weft:field={row.Name} aria-label={nothing}>
				<button weft:remove={row}>Remove</button>
			</p>
		}
	</form>
}
`)
	var stderr bytes.Buffer
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	out, err := goCommand(t, dir, "build", "./app")
	if err == nil {
		t.Fatal("the app builds")
	}
	for _, want := range []string{"page.weft:21:10: row.Nam undefined", "page.weft:23:28: ", "page.weft:26:46: undefined: nothing"} {
		if strings.Count(out, want) != 1 {
			t.Errorf("want %q once in:\n%s", want, out)
		}
	}
	if got := strings.Count(out, "page.weft:"); got != 3 {
		t.Errorf("%d errors, want 3", got)
	}
	// So are errors in the loop itself.
	for _, tc := range []struct{ old, new, want string }{
		{"Lines.Rows", "Linez.Rows", "page.weft:19:35: form.Fields.Linez undefined"},
		{"Lines.Rows", "URL.Rows", "page.weft:19:35: form.Fields.URL undefined"},
		{"form.Fields.Lines.Rows", "form.Fields.Rows", "page.weft:19:35: "},
		{"{i + 1}", "", "page.weft:19:7: declared and not used: i"},
	} {
		src := rowsHeader + `component Page(form FormState) {
	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<p>
				{i + 1}<input weft:field={row.Name} aria-label="Name"><button weft:remove={row}>Remove</button>
			</p>
		}
	</form>
}
`
		routeFile(t, dir, "app/page.weft", strings.Replace(src, tc.old, tc.new, 1))
		if code := RunGen([]string{dir}, &stderr); code != 0 {
			t.Fatal(stderr.String())
		}
		if out, _ := goCommand(t, dir, "build", "./app"); strings.Count(out, tc.want) != 1 || strings.Count(out, "page.weft:") != 1 {
			t.Errorf("%s: want only %q in:\n%s", tc.new, tc.want, out)
		}
	}
}

func TestRowsRoutes(t *testing.T) {
	dir := t.TempDir()
	const markup = `	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<p>{%s}<input weft:field={row.Name} aria-label="Name"><button weft:remove={row}>Remove</button></p>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`
	page := func(number string) string {
		return rowsHeader + "component Page(form FormState) {\n" + strings.ReplaceAll(markup, "%s", number)
	}
	shared := func(number string) string {
		return "package parts\n\ntype Line struct{ Name string }\n\n//weft:form\ntype LinesForm struct {\n\tLines []Line\n}\n\ncomponent Fields(form LinesFormState) {\n" +
			strings.ReplaceAll(markup, "%s", number)
	}
	write(t, filepath.Join(dir, "go.mod"), []byte("module example.com/rows\n\ngo 1.26\n"))
	routeFile(t, dir, "app/page.weft", "package app\n\ncomponent Page() {\n\t<p>plain</p>\n}\n")
	routeFile(t, dir, "app/own/page.weft", page("i + 1"))
	routeFile(t, dir, "app/not/page.weft", page("i * 2"))
	routeFile(t, dir, "parts/lines.weft", shared("i + 1"))
	routeFile(t, dir, "app/shared/page.weft", `package app

import (
	"net/http"

	"example.com/rows/parts"
	"github.com/weftwood/weftwood/route"
)

type Form = parts.LinesForm

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<parts.Fields form={form} />
}
`)
	generate := func() (table, not string) {
		t.Helper()
		var stderr bytes.Buffer
		if code := RunGen([]string{dir}, &stderr); code != 0 {
			t.Fatal(stderr.String())
		}
		files, _ := filepath.Glob(filepath.Join(dir, "app", "route_*_weft.go"))
		for _, file := range files {
			if src := string(read(t, file)); strings.Contains(src, "i * 2") {
				not = src
			}
		}
		return string(read(t, filepath.Join(dir, "app", routeGoFile))), not
	}
	table, not := generate()
	// Only the pages that need it load the module.
	if strings.Count(table, "Rows: true") != 2 {
		t.Errorf("table:\n%s", table)
	}
	if not == "" || strings.Contains(not, "Blank") {
		t.Errorf("the page without a suitable loop has a blank row:\n%s", not)
	}
	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil || entries[route.RowsEntry] == "" || entries[route.LiveEntry] != "" {
		t.Errorf("entries %v, %v", entries, err)
	}

	routeFile(t, dir, "app/own/page.weft", page("i * 3"))
	routeFile(t, dir, "parts/lines.weft", shared("i * 3"))
	if table, _ = generate(); strings.Contains(table, "Rows: true") {
		t.Errorf("table:\n%s", table)
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeRowsJSFile)); !os.IsNotExist(err) {
		t.Errorf("the entry is still there: %v", err)
	}
}

// A page has a blank row only if the browser can add and remove rows.
func TestRowsHTML(t *testing.T) {
	dir := tempModule(t)
	const table = `	<form method="post" action={form.URL}>
		<table><tbody>
			for i, row := range form.Fields.Lines.Rows {
				<tr><th>{i + 1}</th><td><input weft:field={row.Name} aria-label="Name"><button weft:remove={row}>Remove</button></td></tr>
			}
		</tbody></table>
		<p>{form.Fields.Lines.Error()}</p>
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`
	const validate = `func (f %s) Validate(errs *route.FormErrors) {
	if len(f.Lines) > 0 && f.Lines[0].Name == "bad" {
		errs.SetField(%sFieldNames().Lines.List, "Bad lines.")
	}
}

`
	lines := func(tags string) string {
		return strings.Replace(rowsHeader, "Lines []Line", "Lines []Line `"+tags+"`", 1)
	}
	routeFile(t, dir, "app/page.weft", lines(`maxrows:"3"`)+strings.ReplaceAll(validate, "%s", "Form")+"component Page(form FormState) {\n"+table)
	routeFile(t, dir, "app/fixed/page.weft", lines(`minrows:"2" maxrows:"2"`)+"component Page(form FormState) {\n"+table)
	routeFile(t, dir, "app/zero/page.weft", rowsHeader+"component Page(form FormState) {\n\t<View form={FormState{}} />\n}\n\ncomponent View(form FormState) {\n"+table)
	routeFile(t, dir, "parts/lines.weft", `package parts

import "github.com/weftwood/weftwood/route"

type Line struct{ Name string }

//weft:form
type LinesForm struct {
	Lines []Line
}

`+strings.ReplaceAll(validate, "%s", "LinesForm")+"component Fields(Form LinesFormState) {\n"+strings.ReplaceAll(table, "form.", "Form."))
	module, _, _ := strings.Cut(strings.TrimPrefix(string(read(t, filepath.Join(dir, "go.mod"))), "module "), "\n")
	routeFile(t, dir, "app/shared/page.weft", `package app

import (
	"net/http"

	"`+module+`/parts"
	"github.com/weftwood/weftwood/route"
)

type Form = parts.LinesForm

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<parts.Fields Form={form} />
}
`)
	routeFile(t, dir, "app/html_test.go", `package app

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func TestHTML(t *testing.T) {
	blank := regexp.MustCompile("</tr><template data-weft-rows=\"lines\" data-min=\"0\" data-max=\"(3|100)\"><tr><th>2000000011</th><td>"+
		"<input aria-label=\"Name\" name=\"lines.2000000010.name\" id=\"[^\"]*-2000000010\" autofocus><span hidden><input type=\"submit\"></span>"+
		"<button name=\"_weft_row\" value=\"remove:lines:2000000010\" formnovalidate>Remove</button></td></tr></template></tbody>")
	for _, test := range []struct {
		path, body string
		want       bool
	}{
		{"/", "_weft_row=add:lines", true},
		{"/shared", "_weft_row=add:lines", true},
		{"/", "lines.0.name=bad", false},
		{"/shared", "lines.0.name=bad", false},
		{"/fixed", "_weft_row=add:lines", false},
		{"/zero", "_weft_row=add:lines", false},
	} {
		r := httptest.NewRequest("POST", test.path, strings.NewReader(test.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		Routes(route.Options{}).ServeHTTP(w, r)
		body := w.Body.String()
		if !strings.Contains(body, "<tbody>") || blank.MatchString(body) != test.want || strings.Contains(body, "<template") != test.want {
			t.Errorf("%s %s: %d\n%s", test.path, test.body, w.Code, body)
		}
	}
}
`)
	var stderr bytes.Buffer
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "test", "./app"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
