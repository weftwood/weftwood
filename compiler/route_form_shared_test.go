package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func quoted(src string) string { return strings.ReplaceAll(src, "#", "`") }

// sharedFormFile imports by its own names what the generated code also needs.
const sharedFormFile = `package components

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Description string #required:"true" pattern:"[^!]*"#
	Qty         int    #min:"1"#
	Pin         string #secret:"true"#
}

// InvoiceForm is what people fill in.
//
//weft:form
type InvoiceForm struct {
	Number   string #required:"true"#
	Password string #secret:"true"#
	Due      string #type:"date" min:"2026-01-01"#
	Paid     bool
	Tags     []string
	Lines    []Line #minrows:"1" maxrows:"3"#
}

// Validated and Posted count calls. They also use the imports.
var (
	Validated = len(slices.Clone([]int(nil)))
	_ http.Handler
	_ url.Values
	_ *regexp.Regexp
	_ render.Children
)

func (f *InvoiceForm) Validate(errs *route.FormErrors) {
	Validated++
	if f.Number == "x" {
		errs.SetField(InvoiceFormFieldNames().Number, "Not x.")
	}
	for i, line := range f.Lines {
		if line.Description == "bad" {
			errs.SetField(InvoiceFormFieldNames().Lines.Row(i).Description, "Bad line.")
		}
	}
}

type (
	//weft:form
	CreditForm struct {
		Reason string
		Lines  []Line
	}

	Other struct{}
)

component InvoiceFields(Form InvoiceFormState) {
	if Form.Error != "" {
		<p role="alert">{Form.Error}</p>
	}
	<Text Label="Number" Field={Form.Fields.Number} />
	<Text Label="Password" Field={Form.Fields.Password} />
	<Text Label="Due" Field={Form.Fields.Due} />
	<label><input weft:field={Form.Fields.Paid}> Paid</label>
	for i, row := range Form.Fields.Lines.Rows {
		<Text Label={"Line " + strconv.Itoa(i+1)} Field={row.Description} />
		<Text Label="Quantity" Field={row.Qty} />
		<Text Label="Pin" Field={row.Pin} />
		<button weft:remove={row}>Remove line {i + 1}</button>
	}
	<p id={Form.Fields.Lines.ErrorID()}>{Form.Fields.Lines.Error()}</p>
	<button weft:add={Form.Fields.Lines}>Add line</button>
	<button type="submit">Save</button>
}

component CreditFields(Form CreditFormState) {
	<Text Label="Reason" Field={Form.Fields.Reason} />
	for _, row := range Form.Fields.Lines.Rows {
		<Text Label="Line" Field={row.Description} />
	}
}

component Text(Label string, Field render.FormField) {
	<label for={Field.ID()}>{Label}</label>
	<input weft:field={Field}>
	if Field.Error() != "" {
		<p id={Field.ErrorID()}>{Field.Error()}</p>
	}
}
`

const sharedNewPage = `package app

import (
	"net/http"

	ui "fixture/components"
	"github.com/weftwood/weftwood/route"
)

type Form = ui.InvoiceForm

var saved []Form

func action(_ *http.Request, _ Params, form Form, errs *route.FormErrors) error {
	if form.Number == "taken" {
		errs.SetField(FormFieldNames().Number, "Already used.")
		errs.SetField(FormFieldNames().Lines.Row(0).Qty, "Too few.")
		return nil
	}
	if form.Number == "broken" {
		return route.Status(http.StatusTeapot)
	}
	saved = append(saved, form)
	return nil
}

component Page(form FormState) {
	<form method="post" action={form.URL} enctype={form.Enctype}><ui.InvoiceFields Form={form} /></form>
}
`

const sharedEditPage = `package app

import (
	"net/http"

	"fixture/components"
	"github.com/weftwood/weftwood/route"
)

type Form = components.InvoiceForm

var stored = Form{Number: "A7", Password: "hunter2", Due: "2026-02-03", Paid: true, Lines: []components.Line{{Description: "Bolt", Qty: 2, Pin: "9876"}, {Description: "Nut", Qty: 5}}}

var edited string

func action(_ *http.Request, p Params, form Form, _ *route.FormErrors) error {
	edited = p.ID + " " + form.Number
	return nil
}

component Page(form FormState) {
	<form method="post" action={form.URL}><components.InvoiceFields Form={form.WithInitial(stored)} /></form>
}
`

// Two actions with one form, a form of the page itself, one with files, and one
// without rows.
const sharedManyPage = `package app

import (
	"net/http"

	ui "fixture/components"
	"github.com/weftwood/weftwood/route"
)

type (
	CreateForm = ui.InvoiceForm
	UpdateForm = ui.InvoiceForm
	UploadForm = ui.UploadForm
	EmptyForm  = ui.EmptyForm
	OwnForm    struct{ Name string #required:"true"# }
)

var uploaded string

func actionCreate(_ *http.Request, _ Params, form CreateForm, errs *route.FormErrors) error {
	errs.SetField(CreateFormFieldNames().Number, "Create failed.")
	return nil
}

func actionUpdate(_ *http.Request, _ Params, form UpdateForm, errs *route.FormErrors) error {
	errs.SetForm("Update failed.")
	return nil
}

func actionUpload(_ *http.Request, _ Params, form UploadForm, _ *route.FormErrors) error {
	data, err := form.Doc.Bytes()
	uploaded = form.Title + ":" + string(data)
	return err
}

func actionEmpty(_ *http.Request, _ Params, _ EmptyForm, _ *route.FormErrors) error { return nil }

func actionOwn(_ *http.Request, _ Params, _ OwnForm, _ *route.FormErrors) error { return nil }

component Page(createForm CreateFormState, updateForm UpdateFormState, uploadForm UploadFormState, ownForm OwnFormState, emptyForm EmptyFormState) {
	<section id="create"><form method="post" action={createForm.URL}><ui.InvoiceFields Form={createForm} /></form></section>
	<section id="update"><form method="post" action={updateForm.URL}><ui.InvoiceFields Form={updateForm} /></form></section>
	<section id="upload">
		<form method="post" action={uploadForm.URL} enctype={uploadForm.Enctype}>
			<input weft:field={uploadForm.WithInitial(UploadForm{Title: "Scan"}).Fields.Title} aria-label="Title">
			<input weft:field={uploadForm.Fields.Doc} aria-label="File">
			<p>{uploadForm.Fields.Doc.Error()}</p>
		</form>
	</section>
	<section id="own"><form method="post" action={ownForm.URL}><input weft:field={ownForm.Fields.Name} aria-label="Name"></form></section>
	<section id="empty"><form method="post" action={emptyForm.URL}></form></section>
}
`

func TestSharedForms(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "weft.json", `{}`)
	routeFile(t, dir, "components/invoice_form.weft", quoted(sharedFormFile))
	// No component, and a second file with forms.
	routeFile(t, dir, "components/upload.weft", quoted(`package components

import "github.com/weftwood/weftwood/route"

//weft:form
type UploadForm struct {
	Title string
	Doc   route.File #required:"true" accept:"text/plain" maxsize:"1KB"#
}
`))
	routeFile(t, dir, "components/empty.weft", "package components\n\n//weft:form\ntype EmptyForm struct{}\n")
	routeFile(t, dir, "app/new/page.weft", sharedNewPage)
	routeFile(t, dir, "app/invoices/[id]/page.weft", sharedEditPage)
	routeFile(t, dir, "app/many/page.weft", quoted(sharedManyPage))

	routeFile(t, dir, "components/preview_test.go", `package components

import (
	"strings"
	"testing"
)

func TestZeroState(t *testing.T) {
	rows := []Line{{Description: "Bolt", Pin: "9876"}}
	form := InvoiceFormState{}.WithInitial(InvoiceForm{Number: "7", Password: "hunter2", Lines: rows})
	var out strings.Builder
	if err := InvoiceFields(&out, InvoiceFieldsProps{Form: form}, nil); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	if !strings.Contains(html, "value=\"7\"") || !strings.Contains(html, "id=\"weft-InvoiceForm-Lines-Description-0\"") ||
		strings.Contains(html, "hunter2") || strings.Contains(html, "9876") {
		t.Error(html)
	}
	if form.Values.Password != "" || form.Values.Lines[0].Pin != "" || rows[0].Pin != "9876" {
		t.Errorf("%+v %+v", form.Values, rows)
	}
	if err := InvoiceFields(&out, InvoiceFieldsProps{}, nil); err != nil {
		t.Fatal(err)
	}
	b := BindInvoiceForm("x")
	if b.MaxFields() != 256+9 || b.Uploads() != nil || BindEmptyForm("y").MaxFields() != 0 {
		t.Error(b.MaxFields(), b.Uploads())
	}
}
`)
	routeFile(t, dir, "app/shared_test.go", quoted(`package app

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fixture/components"
	"github.com/weftwood/weftwood/route"
)

type answer struct {
	code int
	body string
	to   string
}

func send(r *http.Request) answer {
	w := httptest.NewRecorder()
	Routes(route.Options{}).ServeHTTP(w, r)
	return answer{w.Code, w.Body.String(), w.Header().Get("Location")}
}

func get(path string) answer { return send(httptest.NewRequest("GET", path, nil)) }

func post(path string, values ...string) answer {
	form := make(url.Values)
	for i := 0; i < len(values); i += 2 {
		form.Add(values[i], values[i+1])
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return send(r)
}

func (a answer) check(t *testing.T, code int, has []string, not ...string) {
	t.Helper()
	if a.code != code {
		t.Errorf("status %d, want %d", a.code, code)
	}
	for _, text := range has {
		if !strings.Contains(a.body, text) {
			t.Errorf("no %s in %s", text, a.body)
		}
	}
	for _, text := range not {
		if strings.Contains(a.body, text) {
			t.Errorf("%s in %s", text, a.body)
		}
	}
}

func section(t *testing.T, body, id string) string {
	t.Helper()
	_, part, ok := strings.Cut(body, #<section id="#+id+#">#)
	part, _, end := strings.Cut(part, "</section>")
	if !ok || !end {
		t.Fatalf("no section %s in %s", id, body)
	}
	return part
}

func TestNew(t *testing.T) {
	get("/new").check(t, 200, []string{#action="/new"#, #enctype="application/x-www-form-urlencoded"#, #name="number"#, #name="lines.0.description"#, #type="date" min="2026-01-01"#}, #name="lines.1#, "aria-invalid")

	// Field checks come first, then Validate, then the action.
	components.Validated = 0
	post("/new", "password", "hunter2", "due", "2025-01-01", "paid", "on", "lines.0.description", "Bolt", "lines.0.qty", "0", "lines.0.pin", "9876").
		check(t, 422, []string{"This field is required.", "Enter 1 or more.", "Enter a later date.", #value="Bolt"#, #value="0"#, " checked"}, "hunter2", "9876")
	if components.Validated != 0 {
		t.Error("Validate ran after a failed field check")
	}
	post("/new", "number", "x", "lines.0.description", "bad", "lines.0.qty", "1").
		check(t, 422, []string{"Not x.", "Bad line."})
	if components.Validated != 1 || len(saved) != 0 {
		t.Errorf("validated %d, saved %v", components.Validated, saved)
	}
	post("/new", "number", "taken", "lines.0.description", "Bolt", "lines.0.qty", "3").
		check(t, 422, []string{"Already used.", "Too few.", #value="taken"#, #action="/new"#})
	post("/new", "number", "broken", "lines.0.description", "Bolt", "lines.0.qty", "3").check(t, 418, nil)

	a := post("/new", "number", "A1", "password", "hunter2", "lines.0.description", "Bolt", "lines.0.qty", "3", "lines.0.pin", "9876", "tags", "a", "tags", "b")
	if a.code != 303 || a.to != "/new" || len(saved) != 1 || saved[0].Password != "hunter2" || saved[0].Lines[0] != (components.Line{Description: "Bolt", Qty: 3, Pin: "9876"}) || len(saved[0].Tags) != 2 {
		t.Errorf("%+v %+v", a, saved)
	}
}

func TestRows(t *testing.T) {
	components.Validated, saved = 0, nil
	post("/new", "_weft_row", "add:lines", "number", "x", "lines.0.description", "Bolt", "lines.0.qty", "zero", "lines.0.pin", "9876").
		check(t, 200, []string{#name="lines.1.description"#, #value="zero"#, #value="x"#}, "aria-invalid", "9876")
	post("/new", "_weft_row", "remove:lines:0", "lines.0.description", "Bolt", "lines.1.description", "Nut").
		check(t, 200, []string{#value="Nut"#}, "Bolt", #name="lines.1#)
	if components.Validated != 0 || saved != nil {
		t.Error("a row button ran Validate or the action")
	}
	post("/new", "number", "A1").check(t, 422, []string{"Enter at least 1 row."})

	// The limit of a form with rows is higher, and that of others is the default.
	many := []string{"number", "A1", "lines.0.description", "Bolt", "lines.0.qty", "1"}
	for range 257 - 3 {
		many = append(many, "tags", "x")
	}
	post("/new", many...).check(t, 303, nil)
	post("/many?action=upload", many...).check(t, 413, nil)
	for range 9 {
		many = append(many, "tags", "x")
	}
	post("/new", many...).check(t, 413, nil)
	for _, name := range []string{"upload", "empty", "own"} {
		post("/many?action="+name, "_weft_row", "add:lines").check(t, 400, nil)
	}
	post("/many?action=empty").check(t, 303, nil)
}

func TestEdit(t *testing.T) {
	get("/invoices/7").check(t, 200, []string{#action="/invoices/7"#, #value="A7"#, #value="2026-02-03"#, #value="Bolt"#, #value="Nut"#, " checked"}, "hunter2", "9876")
	if stored.Lines[0].Pin != "9876" {
		t.Error("WithInitial changed the rows of the page")
	}
	// What people sent stays, not the initial values.
	post("/invoices/7", "number", "x", "lines.0.description", "Screw", "lines.0.qty", "1").
		check(t, 422, []string{#action="/invoices/7"#, #value="x"#, #value="Screw"#}, "A7", "Nut")
	if a := post("/invoices/7", "number", "A8", "lines.0.description", "Screw", "lines.0.qty", "1"); a.code != 303 || a.to != "/invoices/7" || edited != "7 A8" {
		t.Errorf("%+v %q", a, edited)
	}
}

func TestSeveralActions(t *testing.T) {
	for _, body := range []string{get("/many").body, post("/many?action=create", "number", "x").body} {
		seen := make(map[string]bool)
		ids := regexp.MustCompile(# id="([^"]*)"#).FindAllStringSubmatch(body, -1)
		for _, id := range ids {
			if seen[id[1]] {
				t.Errorf("the id %s is there twice", id[1])
			}
			seen[id[1]] = true
		}
		if len(ids) < 14 {
			t.Errorf("%d ids", len(ids))
		}
	}
	valid := []string{"number", "N1", "lines.0.description", "Bolt", "lines.0.qty", "1"}
	a := post("/many?action=create", valid...)
	create, update := section(t, a.body, "create"), section(t, a.body, "update")
	if a.code != 422 || !strings.Contains(create, "Create failed.") || !strings.Contains(create, "N1") || !strings.Contains(create, #action="/many?action=create"#) ||
		strings.Contains(update, "failed") || strings.Contains(update, "N1") || !strings.Contains(update, #action="/many?action=update"#) {
		t.Errorf("%d %s", a.code, a.body)
	}
	a = post("/many?action=update", valid...)
	create, update = section(t, a.body, "create"), section(t, a.body, "update")
	if a.code != 422 || !strings.Contains(update, "Update failed.") || !strings.Contains(update, "N1") || strings.Contains(create, "failed") || strings.Contains(create, "N1") {
		t.Errorf("%d %s", a.code, a.body)
	}
}

func TestUpload(t *testing.T) {
	upload := func(field, text string) answer {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		w.WriteField("title", "Mine")
		part, _ := w.CreateFormFile(field, "a.txt")
		part.Write([]byte(text))
		w.Close()
		r := httptest.NewRequest("POST", "/many?action=upload", &body)
		r.Header.Set("Content-Type", w.FormDataContentType())
		return send(r)
	}
	get("/many").check(t, 200, []string{#enctype="multipart/form-data"#, #type="file"#, #accept="text/plain"#, #value="Scan"#})
	if a := upload("doc", "hello"); a.code != 303 || uploaded != "Mine:hello" {
		t.Errorf("%+v %q", a, uploaded)
	}
	upload("doc", strings.Repeat("x", 2000)).check(t, 422, []string{#value="Mine"#, #enctype="multipart/form-data"#}, #value="Scan"#, "a.txt")
	upload("other", "hello").check(t, 415, nil)
	post("/many?action=upload", "title", "Mine").check(t, 422, []string{"This field is required."})
}
`))
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("weft gen: %d %s", status, &stderr)
	}
	if status := RunGen([]string{"-check", dir}, &stderr); status != 0 {
		t.Errorf("weft gen -check: %s", &stderr)
	}
	if output, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Errorf("%v\n%s", err, output)
	}
	if output, err := goCommand(t, dir, "test", "-count=1", "./..."); err != nil {
		t.Errorf("%v\n%s", err, output)
	}
}

func TestSharedFormDiagnostics(t *testing.T) {
	const (
		form   = "package components\n\n//weft:form\ntype InvoiceForm struct { Number string }\n"
		page   = "package app\nimport (\n\"net/http\"\nui \"fixture/components\"\n\"github.com/weftwood/weftwood/route\"\n)\n"
		action = "func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }\ncomponent Page() { <p>x</p> }\n"
		alias  = page + "type Form = ui.InvoiceForm\n" + action
		plain  = "package app\ncomponent Page() { <p>x</p> }\n"
	)
	for _, tc := range []struct {
		name, form, page string
		file             string
		line, column     int
		code, message    string
	}{
		{"not marked", "package components\n\ntype InvoiceForm struct { Number string }\n", alias, "page.weft", 7, 13, formSchemaError, "ui.InvoiceForm is not a shared form; put //weft:form above the struct InvoiceForm, in a .weft file of that package"},
		{"alias in this package", form, page + "type Other struct{ A string }\ntype Form = Other\n" + action, "page.weft", 8, 6, formSchemaError, "a shared form goes in a package outside the routes directory, such as components"},
		{"alias of a slice", form, page + "type Form = []ui.InvoiceForm\n" + action, "page.weft", 7, 6, formSchemaError, "a shared form goes in a package outside the routes directory, such as components"},
		{"not an alias", form, page + "type Form ui.InvoiceForm\n" + action, "page.weft", 7, 6, formSchemaError, "for a shared form, write type Form = ui.InvoiceForm"},
		{"in a route file", form, page + "\n//weft:form\ntype Form struct { A string }\n" + action, "page.weft", 9, 6, formSchemaError, "//weft:form goes in a package outside the routes directory"},
		{"loose in a route file", form, plain + "\n//weft:form\n", "page.weft", 4, 1, formSchemaError, "//weft:form goes in a package outside the routes directory"},
		{"on a function", "package components\n\n//weft:form\nfunc f() {}\n", plain, "form.weft", 3, 1, formSchemaError, "put //weft:form directly above a struct type"},
		{"on a component", "package components\n\n//weft:form\ncomponent F() { <p>x</p> }\n", plain, "form.weft", 3, 1, formSchemaError, "put //weft:form directly above a struct type"},
		{"on a group", "package components\n\n//weft:form\ntype (\n\tF struct{ A string }\n)\n", plain, "form.weft", 3, 1, formSchemaError, "put //weft:form directly above a struct type"},
		{"with a line between", "package components\n\n//weft:form\n\ntype F struct{ A string }\n", plain, "form.weft", 3, 1, formSchemaError, "put //weft:form directly above a struct type"},
		{"before nothing", "package components\n\n//weft:form\n", plain, "form.weft", 3, 1, formSchemaError, "put //weft:form directly above a struct type"},
		{"on another type", "package components\n\n//weft:form\ntype F []string\n", plain, "form.weft", 4, 6, formSchemaError, "needs an exported, non-generic struct type, and F is not one"},
		{"on an alias", "package components\n\n//weft:form\ntype F = struct{ A string }\n", plain, "form.weft", 4, 6, formSchemaError, "needs an exported"},
		{"on a generic type", "package components\n\n//weft:form\ntype F[T any] struct{ A string }\n", plain, "form.weft", 4, 6, formSchemaError, "needs an exported"},
		{"on a private type", "package components\n\n//weft:form\ntype f struct{ A string }\n", plain, "form.weft", 4, 6, formSchemaError, "needs an exported"},
		{"another name", "package components\n\n//weft:form\ntype Invoice struct{ A string }\n", plain, "form.weft", 4, 6, formSchemaError, "must end in Form, such as InvoiceForm"},
		{"state declared", form + "type InvoiceFormState struct{}\n", alias, "form.weft", 5, 6, routeActionError, "InvoiceFormState is generated for InvoiceForm"},
		{"binding declared", form + "func BindInvoiceForm() {}\n", alias, "form.weft", 5, 1, routeActionError, "BindInvoiceForm is generated for InvoiceForm"},
		{"row declared", "package components\ntype Line struct{ A string }\n//weft:form\ntype AForm struct { Lines []Line }\nvar AFormLinesRow int\n", plain, "form.weft", 5, 5, routeActionError, "AFormLinesRow is generated for AForm"},
		{"component with a generated name", form + "component InvoiceFormFields() { <p>x</p> }\n", alias, "form.weft", 5, 11, routeActionError, "InvoiceFormFields is generated for InvoiceForm; give this component another name"},
		{"two forms with one generated name", "package components\ntype Line struct{ A string }\n//weft:form\ntype AForm struct { BFormC []Line }\n//weft:form\ntype AFormBForm struct { C []Line }\n", plain, "form.weft", 6, 6, routeActionError, "AFormBFormCRow"},
		{"validator in the page", form, page + "type Form = ui.InvoiceForm\nfunc (f *Form) Validate(_ *route.FormErrors) {}\n" + action, "page.weft", 8, 1, routeActionError, "put its Validate method next to the type InvoiceForm"},
		{"validator with another signature", form + "func (f InvoiceForm) Validate() {}\n", alias, "form.weft", 5, 1, routeActionError, "expected one Validate"},
		{"generated name in the page", form, page + "type Form = ui.InvoiceForm\ntype FormState int\n" + action, "page.weft", 8, 6, routeActionError, "FormState is generated for action"},
		{"unsupported field", "package components\n\n//weft:form\ntype InvoiceForm struct {\n\tA string\n\tB map[int]string\n}\n", alias, "form.weft", 6, 4, formSchemaError, "B must be a supported form field type"},
		{"wrong tag", "package components\n\n//weft:form\ntype InvoiceForm struct {\n\tA string #min:\"1\"#\n}\n", alias, "form.weft", 5, 11, formSchemaError, "min requires a number field"},
		{"wrong tag in a row", "package components\n\ntype Line struct {\n\tA string #nope:\"1\"#\n}\n\n//weft:form\ntype InvoiceForm struct { Lines []Line }\n", alias, "form.weft", 4, 11, formSchemaError, "unknown form tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "go.mod", "module fixture\n")
			routeFile(t, dir, "components/form.weft", quoted(tc.form))
			routeFile(t, dir, "app/page.weft", tc.page)
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); status != 1 {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			check := func(d Diagnostic) {
				t.Helper()
				if filepath.Base(d.File) != tc.file || d.Line != tc.line || d.Column != tc.column || d.Code != tc.code || !strings.Contains(d.Message, tc.message) {
					t.Errorf("got %+v", d)
				}
			}
			decoder := json.NewDecoder(&stderr)
			for decoder.More() { // the page must not repeat a problem of the component file
				var d Diagnostic
				if err := decoder.Decode(&d); err != nil {
					t.Fatal(err)
				}
				check(d)
			}
			// The editor finds the same.
			found := 0
			for _, sub := range []string{"app", "components"} {
				pkg, err := AnalyzePackage(filepath.Join(dir, sub), os.ReadFile)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range pkg.Files {
					for _, d := range f.Diagnostics {
						check(d)
						found++
					}
				}
			}
			if found == 0 {
				t.Error("the editor finds nothing")
			}
		})
	}
}

// Go says what is wrong with a package that weft does not know.
func TestSharedFormOfUnknownPackage(t *testing.T) {
	for _, path := range []string{"fixture/missing", "example.com/other/ui"} {
		dir := t.TempDir()
		routeFile(t, dir, "go.mod", "module fixture\n")
		routeFile(t, dir, "app/page.weft", strings.Replace(sharedNewPage, "fixture/components", path, 1))
		var stderr bytes.Buffer
		if status := RunGen([]string{dir}, &stderr); status != 0 || stderr.Len() != 0 {
			t.Errorf("%s: %d %s", path, status, &stderr)
		}
	}
}

// The example in docs/routing.md builds as it is.
func TestSharedFormDocs(t *testing.T) {
	_, text, _ := strings.Cut(string(read(t, "../docs/routing.md")), "\n### One form on several pages\n")
	text, _, _ = strings.Cut(text, "\n### ")
	dir := tempModule(t)
	mod := filepath.Join(dir, "go.mod")
	write(t, mod, bytes.Replace(read(t, mod), []byte("module fixture"), []byte("module example.com/shop"), 1))
	files := strings.Split(text, "```go\n// ")[1:]
	if len(files) != 3 {
		t.Fatalf("%d files in the example", len(files))
	}
	for _, file := range files {
		name, src, _ := strings.Cut(file, "\n")
		src, _, _ = strings.Cut(src, "```")
		routeFile(t, dir, name, src)
	}
	routeFile(t, dir, "invoices/invoices.go", `package invoices

import (
	"context"
	"errors"

	"example.com/shop/components"
)

var ErrNumberTaken = errors.New("taken")

func Create(context.Context, components.InvoiceForm) (string, error)       { return "", nil }
func Find(context.Context, string) (invoice components.InvoiceForm, _ error) { return }
func Save(context.Context, string, components.InvoiceForm) error           { return nil }
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("weft gen: %d %s", status, &stderr)
	}
	if output, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Errorf("%v\n%s", err, output)
	}
}
