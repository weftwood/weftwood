package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

const calcRowPage = `package app

import (
	"net/http"
	"time"

	"fixture/parts"
	"fixture/shop"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name  string
	Qty   int
	Until time.Time #type:"date"#
	Pin   string #secret:"true"#
}

type Simple struct {
	Name string
	Qty  int
}

type Own struct {
	Values int
}

type Form struct {
	Lines []Line
	Items []Simple
	Owns  []Own
}

type SharedForm = parts.OrderForm

type Inner struct{ Prices []int }

type Extra struct{ Percent int }

type Data struct {
	TaxPercent int
	Name       string
	Small      float32
	Count      uint
	Shop       Inner
	More       *Inner
	Products   []shop.Product
	Stats      route.Later[[]Extra]
	Now        route.Live[Extra]
	When       time.Time
	Names      map[string]int
	hidden     int
}

func (d Data) Sum() int { return 1 }

func products(d Data) []shop.Product { return d.Products }

var listed = []shop.Product{}

func load(_ *http.Request, _ Params) (Data, error) { return Data{}, nil }
func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }
func actionShared(_ *http.Request, _ Params, _ SharedForm, _ *route.FormErrors) error { return nil }

//weft:shared
func One(row Simple) int { return row.Qty }

//weft:shared
func Row(row Line) int { return row.Qty }

//weft:shared
func All(rows []Simple) int { return len(rows) }

//weft:shared
func Share(row Simple, rows []Simple) int { return row.Qty + len(rows) }

//weft:shared
func Num(n int) int { return n }

//weft:shared
func Two(a, b int) int { return a + b }

//weft:shared
func Text(s string) string { return s }

//weft:shared
func Prices(list []int) int { return len(list) }

component Page(data Data, form FormState, sharedForm SharedFormState, params Params) {
	<form method="post" action={form.URL}>
MARKUP
	</form>
}

component Fields(row FormItemsRow, lines FormItemsRows, all []FormItemsRow, ptr *FormItemsRow, other parts.OrderFormRowsRow, pct int) {
PART
}
`

func calcRowApp(t *testing.T) string {
	dir := calcApp(t)
	routeFile(t, dir, "shop/shop.go", `package shop

type Product struct {
	Name  string
	Cents int
}

//weft:shared
func Price(p Product, n int) int { return p.Cents * n }

//weft:shared
func All(list []Product) int { return len(list) }
`)
	routeFile(t, dir, "parts/one.go", "package parts\n\n//weft:shared\nfunc One(r Row) int { return r.N }\n")
	return dir
}

// Each « is where the error is.
func TestCalcRowsAndData(t *testing.T) {
	dir := calcRowApp(t)
	out := func(expr string) string { return "<output weft:calc={" + expr + "}></output>" }
	row := func(body string) string {
		return "for i, row := range form.Fields.Items.Rows {\n<p>{i}\n" + body + "\n<button weft:remove={row}>x</button></p>\n}"
	}
	lines := func(body string) string {
		return "for _, row := range form.Fields.Lines.Rows {\n<p>" + body + "<button weft:remove={row}>x</button></p>\n}"
	}
	for _, test := range []struct{ name, markup, want string }{
		{"row", row(out("One(row.Values)")), ""},
		{"field of a row", row(out("Num(row.Values.Qty)")), ""},
		{"parentheses", row(out("One((row.Values))")), ""},
		{"row and form", row(out("Share(row.Values, form.Values.Items)")), ""},
		{"row without a button", "for i, row := range form.Fields.Items.Rows {\n" + out("Two(row.Values.Qty, i)") + "\n}", ""},
		{"shared form", "for _, row := range sharedForm.Fields.Rows.Rows {\n" + out("parts.One(row.Values)") + "\n}", ""},
		{"in an if", row("if row.Qty.Error() == \"\" {\n" + out("One(row.Values)") + "\n} else {\n" + out("One(row.Values)") + "\n}"), ""},
		{"field of a row with others", lines(out("Num(row.Values.Qty)")), ""},
		{"data", out("Num(data.TaxPercent)"), ""},
		{"deep data", out("Prices(data.Shop.Prices)"), ""},
		{"data behind a pointer", out("Prices(data.More.Prices)"), ""},
		{"data in a row", row(out("Two(row.Values.Qty, data.TaxPercent)")), ""},
		{"product", "for _, p := range data.Products {\n" + out("shop.Price(p, 2)") + out("Num(p.Cents)") + "\n}", ""},
		{"product in a row", row("for _, p := range data.Products {\n" + out("shop.Price(p, row.Values.Qty)") + "\n}"), ""},
		{"index", "for n := range data.Products {\n" + out("Num(n)") + "\n}", ""},
		{"variable of an if", "if n := data.TaxPercent; n > 1 {\n" + out("Num(n)") + "\n} else if s := data.Name; s != \"\" {\n" + out("Two(n, len2(s))") + "\n} else {\n" + out("Two(n, len2(s))") + "\n}", ""},
		{"result of a function", "for _, p := range products(data) {\n" + out("Num(p.Cents)") + "\n}", ""},
		{"package variable", "for _, p := range listed {\n" + out("Num(p.Cents)") + "\n}", ""},
		{"await", "await stats := data.Stats {\nfor _, s := range stats {\n" + out("Num(s.Percent)") + "\n}\n} failed {\n" + out("Num(data.TaxPercent)") + "\n}", ""},
		{"live", "live now := data.Now {\n" + out("Share2(form.Values.Items, now.Percent)") + "\n}", ""},
		{"params", out("Text(params.ID)"), ""},
		{"shadowed data", "for _, data := range data.Products {\n" + out("Num(data.Cents)") + "\n}", ""},
		{"shadowed row", row("for _, row := range data.Products {\n" + out("Num(row.Cents)") + "\n}"), ""},
		{"shadowed index", row("for i := range data.Products {\n" + out("Num(i)") + "\n}"), ""},
		{"form is a row", "for _, form := range form.Fields.Items.Rows {\n" + out("One(form.Values)") + "\n}", ""},

		{"state of the row", row(out("One(«row)")), "row cannot be used here; weft:calc={...} takes a call"},
		{"field of the state", row(out("Text(«row.Name)")), "row.Name cannot be used here"},
		{"unknown field", row(out("Num(«row.Values.Qtty)")), "row.Values.Qtty cannot be used here: Simple has no field Qtty"},
		{"no such name", row(out("One(«row.Valuez)")), "row.Valuez cannot be used here"},
		{"too deep", row(out("Num(«row.Values.Qty.X)")), "cannot be used here"},
		{"own Values", "for _, row := range form.Fields.Owns.Rows {\n" + out("Num(«row.Values)") + "\n}", "Own has a field with the name Values, so its rows have no row.Values"},
		{"row with a time", lines(out("Row(«row.Values)")), "row.Values.Until is a time, which a shared function cannot take; pass the part that the function needs, such as row.Values.Name"},
		{"secret of a row", lines(out("Text(«row.Values.Pin)")), "row.Values.Pin is a secret field"},
		{"wrong row", "for _, row := range sharedForm.Fields.Rows.Rows {\n" + out("One(«row.Values)") + "\n}", "has the type Simple, and this is a parts.Row"},
		{"two rows", row("for _, sub := range sharedForm.Fields.Rows.Rows {\n" + out("Two(row.Values.Qty, «sub.Values.N)") + "\n}"), "row and sub are two rows"},
		{"rows of a name", "if items := form.Fields.Items; true {\nfor _, row := range items.Rows {\n" + out("One(«row.Values)") + "\n}\n}", "the compiler does not know the type of row.Values"},
		{"index in a row", row(out("Num(«i)")), "i cannot be used here: the browser copies this row, and only row.Values can differ"},
		{"depends on the index", row("if n := i + 1; n > 0 {\n" + out("Num(«n)") + "\n}"), "n cannot be used here: the browser copies this row"},
		{"depends on the row", row("for _, s := range names(row.Name.Value()) {\n" + out("Text(«s)") + "\n}"), "s cannot be used here: the browser copies this row"},
		{"unknown data", out("Num(data.«TaxPercnt)"), "data.TaxPercnt undefined (type Data has no field or method TaxPercnt)"},
		{"unexported elsewhere", "for _, p := range data.Products {\n" + out("Num(p.«cents)") + "\n}", "p.cents undefined"},
		{"call", out("Num(«data.Sum())"), "data.Sum is not a function of this module"},
		{"method", out("Num(«data.Sum)"), "a shared function cannot take data.Sum: type func() int is outside the wire subset"},
		{"index of data", out("Num(«data.Shop.Prices[0])"), "cannot be used here"},
		{"sum", out("Num(«data.TaxPercent + 1)"), "cannot be used here"},
		{"not", out("Text(«!data.Name)"), "cannot be used here"},
		{"float32", out("Num(«data.Small)"), "use float64 instead of float32"},
		{"map", out("Num(«data.Names)"), "type map[string]int is outside the wire subset"},
		{"time", out("Text(«data.When)"), "the compiler does not know the type of data.When"},
		{"wrong type", out("Num(«data.Name)"), "this parameter of Num has the type int, and this is a string"},
		{"uint", out("Num(«data.Count)"), "has the type int, and this is a uint"},
		{"other struct", "for _, p := range data.Products {\n" + out("One(«p)") + "\n}", "has the type Simple, and this is a shop.Product"},
		{"Later", out("Num(«data.Stats)"), "a shared function cannot take data.Stats: "},
		{"form in the scope of data", "for _, form := range data.Products {\n" + out("All(form.«Values.Items)") + "\n}", "form.Values undefined"},
		{"data is a row", "for _, data := range form.Fields.Items.Rows {\n" + out("Num(«data.TaxPercent)") + "\n}", "data.TaxPercent cannot be used here"},
		{"address of the form", out("Text(«form.URL)"), "form.URL cannot be used here"},
		{"line of the values", "for _, line := range form.Values.Items {\n" + out("One(«line)") + "\n}", "the compiler does not know the type of line"},
		{"package name", out("Num(«shop.Cents)"), "cannot be used here"},
		{"form outside weft:calc", "live now := data.Now {\n" + out("Num(now.Percent)") + "{len(«form.Values.Items)}\n}", "errors of the form outside the live block"},

		{"PART row", out("One(row.Values)"), ""},
		{"PART field", out("Two(row.Values.Qty, pct)"), ""},
		{"PART rows", "for _, line := range lines.Rows {\n" + out("One(line.Values)") + "\n}", ""},
		{"PART other package", out("parts.One(other.Values)"), ""},
		{"PART name of a package", "}\n\ncomponent Named(shop []shop.Product, one shop.Product) {\n" + out("Two(row2(one.Cents), one.Cents)") + "\nfor _, p := range shop {\n" + out("Num(p.Cents)") + "\n}", ""},
		{"PART list", out("All(«lines.Values)"), "lines.Values cannot be used here"},
		{"PART pointer", out("One(«ptr.Values)"), "ptr is not the state of a form"},
		{"PART slice of rows", "for _, line := range all {\n" + out("One(«line.Values)") + "\n}", "the compiler does not know the type of line.Values"},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := strings.ReplaceAll(calcRowPage, "#", "`")
			src = strings.Replace(src, "component Page(", "//weft:shared\nfunc row2(n int) int { return n }\n\n//weft:shared\nfunc len2(s string) int { return len(s) }\n\nfunc names(s string) []string { return nil }\n\n//weft:shared\nfunc Share2(rows []Simple, n int) int { return len(rows) * n }\n\ncomponent Page(", 1)
			if strings.HasPrefix(test.name, "PART") {
				src = strings.Replace(strings.Replace(src, "PART", test.markup, 1), "MARKUP", "", 1)
			} else {
				src = strings.Replace(strings.Replace(src, "MARKUP", test.markup, 1), "PART", "", 1)
			}
			before, _, marked := strings.Cut(src, "«")
			src = strings.Replace(src, "«", "", 1)
			path := routeFile(t, dir, "app/[id]/page.weft", src)
			tree, diags, err := readRouteTree(filepath.Join(dir, "app"))
			if err != nil || len(diags) != 0 {
				t.Fatal(diags, err)
			}
			result, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(src), nil)
			if !marked {
				if result.Go == nil || result.calc.code == "" {
					t.Fatal(diags)
				}
				// A row with the button still works without a request.
				if (strings.Contains(test.markup, "weft:remove") && !strings.HasPrefix(test.name, "shadowed")) != result.hasRows {
					t.Errorf("hasRows is %v", result.hasRows)
				}
				return
			}
			line, column := strings.Count(before, "\n")+1, len(before)-strings.LastIndex(before, "\n")
			if len(diags) != 1 || result.Go != nil {
				t.Fatalf("%d problems: %v", len(diags), diags)
			}
			if d := diags[0]; d.Line != line || d.Column != column || !strings.Contains(d.Message, test.want) {
				t.Errorf("%s\nwant %s:%d:%d: ...%s", d, path, line, column, test.want)
			}
		})
	}
}

// A row has the same values as the form, in each state.
func TestRowValues(t *testing.T) {
	dir := tempModule(t)
	types := `type Line struct {
	Name string
	Qty  int ` + "`min:\"1\"`" + `
	Tags []string
	Pin  string ` + "`secret:\"true\"`" + `
}

type Own struct{ Values string }

`
	form := "struct {\n\tLines []Line `minrows:\"2\"`\n\tOwns  []Own\n}\n"
	show := `	for _, row := range form.Fields.Lines.Rows {
		[{fmt.Sprint(row.Values)}]
	}
	for _, row := range form.Fields.Owns.Rows {
		<i>{row.Values.Value()}</i>
	}
	={fmt.Sprint(form.Values.Lines)}
`
	routeFile(t, dir, "parts/form.weft", "package parts\n\nimport \"fmt\"\n\n"+types+"//weft:form\ntype OrderForm "+form+"\ncomponent Show(Form OrderFormState) {\n"+strings.ReplaceAll(show, "form.", "Form.")+"}\n")
	page := func(types, form, initial, show string) string {
		return strings.NewReplacer("Shown", "Shown"+initial[:1], "first(", "first"+initial[:1]+"(").Replace(`package app

import (
	"fmt"
	"net/http"

	"fixture/parts"
	"github.com/weftwood/weftwood/route"
)

` + types + "type Form " + form + `
var _ parts.Line

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

func first(r FormState, initial bool) FormState {
	if initial {
		return r.WithInitial(Form{Lines: []` + initial + `{{Name: "a", Qty: 3, Tags: []string{"x"}, Pin: "1234"}, {Name: "b"}, {Qty: 7, Pin: "5"}}})
	}
	return r
}

type Data struct{ Initial bool }

func load(r *http.Request, _ Params) (Data, error) { return Data{r.URL.Query().Has("initial")}, nil }

component Page(data Data, form FormState) {
	<Shown form={first(form, data.Initial)} />
	{fmt.Sprint()}
}

component Shown(form FormState) {
` + show + "}\n")
	}
	routeFile(t, dir, "app/page.weft", page(types, form, "Line", show))
	routeFile(t, dir, "app/shared/page.weft", page("", "= parts.OrderForm\n", "parts.Line", "<parts.Show Form={form} />\n"))
	routeFile(t, dir, "app/values_test.go", `package app

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func TestValues(t *testing.T) {
	h := Routes(route.Options{})
	two := "lines.0.name=a&lines.0.qty=1&lines.0.pin=99&lines.3.name=b&lines.3.qty=x&lines.3.tags=1&lines.3.tags=2&owns.0.values=mine"
	for _, path := range []string{"/", "/shared"} {
		for _, test := range []struct{ name, query, body, want string }{
			{"new", "", "", ""},
			{"initial", "?initial", "", "[{a 3 [x] } {b 0 [] } { 7 [] }]"},
			{"error", "", two, "[{a 1 [] } {b 0 [1 2] }]"},
			{"initial after an error", "?initial", two, "[{a 1 [] } {b 0 [1 2] }]"},
			{"add", "", two + "&_weft_row=add:lines", "[{a 1 [] } {b 0 [1 2] } { 0 [] }]"},
			{"remove", "", two + "&lines.4.name=c&_weft_row=remove:lines:0", "[{b 0 [1 2] } {c 0 [] }]"},
		} {
			req := httptest.NewRequest("GET", path+test.query, nil)
			if test.body != "" {
				if _, err := url.ParseQuery(test.body); err != nil {
					t.Fatal(err)
				}
				req = httptest.NewRequest("POST", path+test.query, strings.NewReader(test.body))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Sec-Fetch-Site", "same-origin")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			body := html.UnescapeString(rec.Body.String())
			i := strings.LastIndex(body, "=[")
			rows, all := body[:i], body[i+1:]
			got := regexp.MustCompile("<i>.*").ReplaceAllString(strings.ReplaceAll(rows[strings.Index(rows, "["):], "][", " "), "")
			all = all[:strings.LastIndex(all, "]")+1]
			if test.want == "" { // the rows are there, and the values have none yet
				test.want = "[{ 0 [] } { 0 [] }]"
				if all != "[]" {
					t.Errorf("%s, %s: the form has %s", path, test.name, all)
				}
			} else if all != test.want {
				t.Errorf("%s, %s: the form has\n%s, want\n%s", path, test.name, all, test.want)
			}
			if got != test.want {
				t.Errorf("%s, %s: the rows have\n%s, want\n%s\n%s", path, test.name, got, test.want, body)
			}
			if test.body != "" && !strings.Contains(body, "<i>mine</i>") {
				t.Errorf("%s, %s: no field Values in\n%s", path, test.name, body)
			}
		}
	}
}

var _ = http.MethodGet
`)
	var stderr strings.Builder
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "test", "./app"); err != nil {
		t.Error(out)
	}
}
