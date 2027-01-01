package compiler

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const choicePage = `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	ID   int
	Name string
	Size string
	Tags []string
	Done bool
}

type Form struct {
	Ticket string #required:"true"#
	Seats  int
	Days   []string
	News   bool
	Key    string #secret:"true"#
	Doc    route.File
	Lines  []Line
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Cell(row FormLinesRow) {
	<input type="hidden" weft:field={row.ID}>
}

component Page(form FormState) {
	<form method="post" action={form.URL}>
MARKUP
	</form>
}

component Part(row FormLinesRow, lines FormLinesRows) {
PART
}
`

func TestFormChoiceDiagnostics(t *testing.T) {
	rows := func(body string) string {
		return "for _, row := range form.Fields.Lines.Rows {\n<fieldset>" + body + "</fieldset>\n}"
	}
	for _, tc := range []struct{ name, markup, part, message string }{
		{name: "radio", markup: `<label><input type="radio" weft:field={form.Fields.Ticket} value="a" id="a"> A</label><label><input TYPE="Radio" value={form.Error} weft:field={form.Fields.Seats}> B</label>`},
		{name: "checkbox", markup: `<label><input type="checkbox" weft:field={form.Fields.Days} value="a"> A</label>`},
		{name: "hidden", markup: `<input type="hidden" weft:field={form.Fields.Ticket}><input type="hidden" weft:field={form.Fields.News}>`},
		{name: "name", markup: "for _, day := range form.Values.Days {\n<input type=\"hidden\" name={form.Fields.Days.Name()} value={day}>\n}"},

		{name: "other type", markup: `<input type="email" weft:field={form.Fields.Ticket}>`, message: `only type="radio", type="checkbox" and type="hidden" can stand beside it`},
		{name: "dynamic type", markup: `<input type={form.Error} weft:field={form.Fields.Ticket} value="a">`, message: "as fixed text"},
		{name: "type on select", markup: `<select type="hidden" weft:field={form.Fields.Ticket}></select>`, message: "supplies the type attribute"},
		{name: "radio without value", markup: `<input type="radio" weft:field={form.Fields.Ticket}>`, message: "needs a value, such as"},
		{name: "checkbox without value", markup: `<input type="checkbox" weft:field={form.Fields.News}>`, message: "for a bool, write <input weft:field={...}>"},
		{name: "hidden with value", markup: `<input type="hidden" weft:field={form.Fields.Ticket} value="a">`, message: "supplies the value attribute"},
		{name: "hidden with id", markup: `<input type="hidden" weft:field={form.Fields.Ticket} id="a">`, message: "supplies the id attribute"},
		{name: "radio with checked", markup: `<input type="radio" weft:field={form.Fields.Ticket} value="a" checked>`, message: "supplies the checked attribute"},
		{name: "radio with name", markup: `<input type="radio" weft:field={form.Fields.Ticket} value="a" name="b">`, message: "supplies the name attribute"},
		{name: "value without type", markup: `<input weft:field={form.Fields.Days} value="a">`, message: "supplies the value attribute"},

		{name: "radio for a bool", markup: `<input type="radio" weft:field={form.Fields.News} value="true">`, message: `form.Fields.News cannot have type="radio": a bool is true as soon as`},
		{name: "radio for a list", markup: `<input type="radio" weft:field={form.Fields.Days} value="a">`, message: `use type="checkbox"`},
		{name: "radio for a file", markup: `<input type="radio" weft:field={form.Fields.Doc} value="a">`, message: "a file field"},
		{name: "checkbox for a bool", markup: `<input type="checkbox" weft:field={form.Fields.News} value="on">`, message: "has no type and no value"},
		{name: "checkbox for a text", markup: `<input type="checkbox" weft:field={form.Fields.Ticket} value="a">`, message: "needs a []string field"},
		{name: "hidden list", markup: `<input type="hidden" weft:field={form.Fields.Days}>`, message: "name={field.Name()}"},
		{name: "hidden secret", markup: `<input type="hidden" weft:field={form.Fields.Key}>`, message: "always be empty"},
		{name: "hidden file", markup: `<input type="hidden" weft:field={form.Fields.Doc}>`, message: "a file field"},
		{name: "in a row", markup: rows(`<input type="radio" weft:field={row.Done} value="a"><input weft:field={row.Name}>`), message: "row.Done cannot have"},
		{name: "row parameter", part: `<input type="hidden" weft:field={row.Tags}>`, message: "row.Tags cannot have"},
		{name: "rows parameter", part: "for _, line := range lines.Rows {\n<p><input type=\"hidden\" weft:field={line.Tags}></p>\n}", message: "line.Tags cannot have"},

		{name: "row with only radio", markup: rows(`<input type="radio" weft:field={row.Size} value="a">`), message: "this row has only radio buttons and checkboxes; browsers send nothing"},
		{name: "row with only choices", markup: rows(`<input type="checkbox" weft:field={row.Tags} value="a"><input weft:field={row.Done}><select weft:field={row.Tags}></select><input type="hidden" weft:field={row.Done}>`), message: "the row would be lost"},
		{name: "row with radio and component", markup: rows(`<p>{form.Error}</p><label><input type="radio" weft:field={row.Size} value="a"> A</label><Cell row={row} />`)},
		{name: "row with radio and hidden", markup: rows(`<label><input type="radio" weft:field={row.Size} value="a"> A</label><input type="hidden" weft:field={row.ID}>`)},
		{name: "row with only a bool", markup: rows(`<label><input weft:field={row.Done}> Done</label>`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", quoted(strings.NewReplacer("MARKUP", tc.markup, "PART", tc.part).Replace(choicePage)))
			var stderr bytes.Buffer
			status := RunGen([]string{"-json", dir}, &stderr)
			if tc.message == "" {
				if status != 0 || stderr.Len() != 0 {
					t.Fatalf("status %d: %s", status, &stderr)
				}
				return
			}
			var diag Diagnostic
			if err := json.NewDecoder(&stderr).Decode(&diag); err != nil {
				t.Fatalf("status %d: %v", status, err)
			}
			if status != 1 || diag.Code != formControlError || !strings.Contains(diag.Message, tc.message) {
				t.Fatalf("got %+v, want a message with %q", diag, tc.message)
			}
		})
	}
}

// A form of another package, whose fields the page cannot check, twice on one page.
func TestFormChoicePages(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "components/order.weft", quoted(`package components

import "github.com/weftwood/weftwood/render"

type Line struct {
	ID   int
	Gone bool
	Size string
	Name string
}

//weft:form
type OrderForm struct {
	Ref    string #pattern:"[a-z]*"#
	Ticket string #required:"true"#
	Price  float64
	Days   []string #required:"true"#
	News   bool
	Lines  []Line #minrows:"1" maxrows:"5"#
}

var Names = []string{"day", "\"ä\" & <b>"}

component Radio(Field render.FormField, Value string) {
	<label><input type="radio" weft:field={Field} value={Value}> {Value}</label>
}

component Hidden(Field render.FormField) {
	<input type="hidden" weft:field={Field}>
}

component Order(Form OrderFormState) {
	<form method="post" action={Form.URL}>
		<input type="hidden" weft:field={Form.Fields.Ref}>
		<p>{Form.Fields.Ref.Error()}</p>
		for _, name := range Names {
			<Radio Field={Form.Fields.Ticket} Value={name} />
		}
		<b id={Form.Fields.Ticket.ErrorID()}>{Form.Fields.Ticket.Error()}</b>
		for _, price := range ([]float64{0.5, 2}) {
			<label><input type="radio" weft:field={Form.Fields.Price} value={price}> {int(price)}</label>
		}
		for _, name := range Names {
			<label><input type="checkbox" weft:field={Form.Fields.Days} value={name}> {name}</label>
		}
		<input type="hidden" weft:field={Form.Fields.News}>
		for _, row := range Form.Fields.Lines.Rows {
			<fieldset>
				<input weft:field={row.Name} aria-label="Name">
				<label><input type="radio" weft:field={row.Size} value="s"> S</label>
				<label><input type="radio" weft:field={row.Size} value="m"> M</label>
				<input type="hidden" weft:field={row.ID}>
				<input type="hidden" weft:field={row.Gone}>
				<button weft:remove={row}>Remove</button>
			</fieldset>
		}
		<button weft:add={Form.Fields.Lines}>Add</button>
	</form>
}

component Lost(Form OrderFormState) {
	for _, row := range Form.Fields.Lines.Rows {
		<Radio Field={row.Size} Value="s" />
	}
}

component LostPart(Lines OrderFormLinesRows) {
	for _, row := range Lines.Rows {
		<Radio Field={row.Size} Value="s" />
	}
}

component Kept(Form OrderFormState) {
	for _, row := range Form.Fields.Lines.Rows {
		<Radio Field={row.Size} Value="s" /><Hidden Field={row.ID} />
	}
}
`))
	page := `package app

import (
	"fmt"
	"net/http"

	"fixture/components"
	"github.com/weftwood/weftwood/route"
)

type (
	Form      = components.OrderForm
	OtherForm = components.OrderForm
)

func action(_ *http.Request, _ Params, f Form, errs *route.FormErrors) error {
	errs.SetForm(fmt.Sprintf("%q %q %v %q %t %v", f.Ref, f.Ticket, f.Price, f.Days, f.News, f.Lines))
	return nil
}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(form FormState, otherForm OtherFormState) {
	BODY
}
`
	routeFile(t, dir, "app/page.weft", strings.Replace(page, "BODY", `<pre>{form.Error}</pre>
	<components.Order Form={form} />
	<hr>
	<components.Order Form={otherForm.WithInitial(OtherForm{Ticket: components.Names[1], Price: 0.5, Days: components.Names[1:], News: true, Lines: []components.Line{{ID: 7, Size: "m", Gone: true}}})} />`, 1))
	routeFile(t, dir, "app/lost/page.weft", strings.Replace(page, "BODY", "<components.Lost Form={form} />", 1))
	routeFile(t, dir, "app/lostpart/page.weft", strings.Replace(page, "BODY", "<components.LostPart Lines={form.Fields.Lines} />", 1))
	routeFile(t, dir, "app/kept/page.weft", strings.Replace(page, "BODY", "<components.Kept Form={form} />", 1))
	routeFile(t, dir, "app/wrong/page.weft", strings.Replace(page, "BODY", "<components.Radio Field={form.Fields.News} Value=\"true\" />", 1))
	routeFile(t, dir, "app/choice_test.go", quoted(`package app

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

func send(method, path string, values url.Values) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	var problem error
	Routes(route.Options{OnError: func(_ *http.Request, _ int, err error) { problem = err }}).ServeHTTP(w, r)
	if problem != nil {
		return w.Code, problem.Error()
	}
	return w.Code, w.Body.String()
}

var inputs = regexp.MustCompile(#<input [^>]*>#)

// controls returns the controls of the first or second form, without their ids.
func controls(body string, form int) []string {
	part := strings.Split(body, "<hr>")[form]
	part, _, _ = strings.Cut(part, "<template")
	var list []string
	for _, tag := range inputs.FindAllString(part, -1) {
		if !strings.Contains(tag, "submit") {
			list = append(list, html.UnescapeString(regexp.MustCompile(# id="[^"]*"#).ReplaceAllString(tag, "")))
		}
	}
	return list
}

func same(t *testing.T, got []string, want string) {
	t.Helper()
	if text := strings.Join(got, "\n"); text != strings.TrimSpace(want) {
		t.Errorf("got\n%s\nwant\n%s", text, want)
	}
}

func TestChoices(t *testing.T) {
	_, body := send("GET", "/", nil)
	same(t, controls(body, 0), #
<input name="ref" type="hidden" value="">
<input name="ticket" type="radio" value="day" required>
<input name="ticket" type="radio" value=""ä" & <b>" required>
<input name="price" type="radio" value="0.5">
<input name="price" type="radio" value="2">
<input name="days" type="checkbox" value="day">
<input name="days" type="checkbox" value=""ä" & <b>">
<input name="news" type="hidden" value="on" disabled>
<input aria-label="Name" name="lines.0.name">
<input name="lines.0.size" type="radio" value="s">
<input name="lines.0.size" type="radio" value="m">
<input name="lines.0.id" type="hidden" value="">
<input name="lines.0.gone" type="hidden" value="on" disabled>#)
	same(t, controls(body, 1), #
<input name="ref" type="hidden" value="">
<input name="ticket" type="radio" value="day" required>
<input name="ticket" type="radio" value=""ä" & <b>" required checked>
<input name="price" type="radio" value="0.5" checked>
<input name="price" type="radio" value="2">
<input name="days" type="checkbox" value="day">
<input name="days" type="checkbox" value=""ä" & <b>" checked>
<input name="news" type="hidden" value="on">
<input aria-label="Name" name="lines.0.name">
<input name="lines.0.size" type="radio" value="s">
<input name="lines.0.size" type="radio" value="m" checked>
<input name="lines.0.id" type="hidden" value="7">
<input name="lines.0.gone" type="hidden" value="on">#)

	// The focus goes to a radio button, once, although the name is before it and the
	// hidden fields of the row after it. In the blank row, too.
	_, body = send("POST", "/", url.Values{"_weft_row": {"add:lines"}, "lines.0.id": {"7"}, "lines.0.size": {"m"}})
	if n := strings.Count(body, " autofocus"); n != 3 || strings.Count(strings.Split(body, "<template")[0], " autofocus") != 1 ||
		!strings.Contains(body, #name="lines.1.size" type="radio" value="s" autofocus#) ||
		!strings.Contains(body, #name="lines.2000000010.size" type="radio" value="s" autofocus#) || !strings.Contains(body, #name="lines.0.size" type="radio" value="m" checked#) {
		t.Errorf("%d controls with the focus: %s", n, body)
	}

	// What people chose stays, and comes back as it was.
	odd := #"ä" & <b>#
	code, body := send("POST", "/", url.Values{"ref": {"ab"}, "ticket": {odd}, "price": {"2"}, "days": {"day", odd}, "lines.0.id": {"7"}, "lines.1.id": {"8"}, "lines.1.size": {"s"}, "lines.1.gone": {"on"}})
	if code != 422 || !strings.Contains(html.UnescapeString(body), #<pre>"ab" "\"ä\" & <b>" 2 ["day" "\"ä\" & <b>"] false [{7 false  } {8 true s }]</pre>#) {
		t.Errorf("%d %s", code, body)
	}
	if got := strings.Join(controls(body, 0), ""); strings.Count(got, " checked") != 5 || !strings.Contains(got, #value=""ä" & <b>" required checked#) {
		t.Errorf("after an error: %s", got)
	}

	// Nothing chosen: one message, and each radio button has it.
	code, body = send("POST", "/", url.Values{"ref": {"1"}, "lines.0.id": {""}})
	first := strings.Split(body, "<hr>")[0]
	if code != 422 || strings.Count(first, ">This field is required.<") != 1 || strings.Count(first, #-Ticket-error"#) != 3 || strings.Count(first, #-Days-error"#) != 2 ||
		strings.Count(first, "<p>Enter a value in the requested format.</p>") != 1 || strings.Count(first, "aria-invalid") != 4 || strings.Contains(strings.Split(body, "<hr>")[1], "aria-invalid") {
		t.Errorf("%d %s", code, body)
	}

	for _, path := range []string{"/lost", "/lostpart"} {
		if code, text := send("GET", path, nil); code != 500 || !strings.Contains(text, "a row of \"lines\" has only radio buttons and checkboxes") {
			t.Errorf("%s: %d %s", path, code, text)
		}
	}
	if code, text := send("GET", "/wrong", nil); code != 500 || !strings.Contains(text, #<input type="radio"> for the field "news": a bool is true#) {
		t.Errorf("%d %s", code, text)
	}
	if code, text := send("GET", "/kept", nil); code != 200 {
		t.Errorf("%d %s", code, text)
	}
}
`))
	var stderr bytes.Buffer
	if code := RunGen([]string{dir}, &stderr); code != 0 || stderr.Len() > 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "test", "./app"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
