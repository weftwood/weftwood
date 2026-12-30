package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouteFormRowDiagnostics(t *testing.T) {
	const header = "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\n"
	const action = "func action(r *http.Request, p Params, f Form, e *route.FormErrors) error { return nil }\n"
	const btn = "component Btn() { <button>x</button> }\n"
	const line = "type Line struct{ Name string }\ntype Form struct{ Lines []Line }\n"
	for _, tc := range []struct{ name, declaration, body, code, message string }{
		{"rows in rows", "type Sub struct{ X string }\ntype Line struct{ Name string; Subs []Sub }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "Subs must be a supported form field type"},
		{"file", "type Line struct{ Name string; Doc route.File }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "a row has no files"},
		{"name of generated code", "type Line struct{ FormRow string }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "FormRow is a name of the generated code"},
		{"pointers", "type Line struct{ Name string }\ntype Form struct{ Lines []*Line }\n", "", formSchemaError, "a slice of a struct in this file"},
		{"numbers", "type Form struct{ Nums []int }\n", "", formSchemaError, "a slice of a struct in this file"},
		{"struct of another file", "type Form struct{ Lines []Elsewhere }\n", "", formSchemaError, "a slice of a struct in this file"},
		{"alias", "type Base struct{ Name string }\ntype Line = Base\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "a slice of a struct in this file"},
		{"only checkboxes", "type Line struct{ Done bool; Tags []string }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "the row would be lost"},
		{"rule of a cell", "type Line struct{ Name string `min:\"1\"` }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "min requires"},
		{"minrows on a text", "type Form struct{ Name string `minrows:\"1\"` }\n", "", formSchemaError, "minrows requires a slice of a struct"},
		{"minrows over maxrows", "type Line struct{ Name string }\ntype Form struct{ Lines []Line `minrows:\"5\" maxrows:\"3\"` }\n", "", formSchemaError, "minrows must be at most maxrows"},
		{"no rows", "type Line struct{ Name string }\ntype Form struct{ Lines []Line `maxrows:\"0\"` }\n", "", formSchemaError, "maxrows must be a number up to 1000"},
		{"too many rows", "type Line struct{ Name string }\ntype Form struct{ Lines []Line `maxrows:\"1001\"` }\n", "", formSchemaError, "maxrows must be a number up to 1000"},
		{"required", "type Line struct{ Name string }\ntype Form struct{ Lines []Line `required:\"true\"` }\n", "", formSchemaError, "required does not apply to rows"},
		{"reserved name", "type Form struct{ Name string `name:\"_weft_row\"` }\n", "", formSchemaError, "the name _weft_row is for"},
		{"dot in the list", "type Line struct{ Name string }\ntype Form struct{ Lines []Line `name:\"a.b\"` }\n", "", formSchemaError, "cannot have a dot"},
		{"dot in a cell", "type Line struct{ Name string `name:\"a.b\"` }\ntype Form struct{ Lines []Line }\n", "", formSchemaError, "cannot have a dot"},
		{"field named like a cell", "type Line struct{ Name string }\ntype Form struct{ Lines []Line; Other string `name:\"lines.0.name\"` }\n", "", formSchemaError, "is like that of a row in \"lines\""},
		{"generated type", "type Line struct{ Name string }\ntype FormLinesRow struct{}\ntype Form struct{ Lines []Line }\n", "", routeActionError, "FormLinesRow is generated"},
		{"add on a link", line, "<a href=\"/\" weft:add={form.Fields.Lines}>Add</a>", formControlError, "weft:add={...} is supported on a server-rendered button"},
		{"add without a value", line, "<button weft:add>Add</button>", formControlError, "use weft:add={Go expression}"},
		{"add and remove", line, "<button weft:add={form.Fields.Lines} weft:remove={form.Fields.Lines.Rows[0]}>Both</button>", formControlError, "weft:"},
		{"add with a type", line, "<button type=\"submit\" weft:add={form.Fields.Lines}>Add</button>", formControlError, "type"},
		{"remove with a name", line, "<button name=\"x\" weft:remove={form.Fields.Lines.Rows[0]}>Remove</button>", formControlError, "name"},
		{"add on a component", line, "<Btn weft:add={form.Fields.Lines} />", formControlError, "belongs on a <button> inside the component"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", header+tc.declaration+action+btn+"component Page(form FormState) { <form method=\"post\" action={form.URL}>"+tc.body+"</form> }\n")
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); status != 1 {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			var diag Diagnostic
			if err := json.NewDecoder(&stderr).Decode(&diag); err != nil {
				t.Fatal(err)
			}
			if diag.Code != tc.code || !strings.Contains(diag.Message, tc.message) {
				t.Fatalf("got %+v, want code=%s message containing %q", diag, tc.code, tc.message)
			}
		})
	}
}

func TestRouteFormRowsA11y(t *testing.T) {
	const header = "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\ntype Line struct{ Name string }\ntype Form struct{ Lines []Line `minrows:\"1\"` }\nfunc action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }\n"

	// Good markup: zero warnings.
	dir := t.TempDir()
	routeFile(t, dir, "app/page.weft", header+`
component Page(form FormState) {
	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<div>
				<label for={row.Name.ID()}>Line {i + 1}</label>
				<input weft:field={row.Name}>
				if row.Name.Error() != "" {
					<span id={row.Name.ErrorID()}>{row.Name.Error()}</span>
				}
				<button weft:remove={row}>Remove line {i + 1}</button>
			</div>
		}
		<button weft:add={form.Fields.Lines}>Add line</button>
		<button type="submit">Save</button>
	</form>
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{"-json", dir}, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("expected zero warnings, status=%d stderr=%s", status, stderr.String())
	}

	// Bad markup: static id in loop (WEFT0031) and unnamed remove button (WEFT0030).
	dir2 := t.TempDir()
	routeFile(t, dir2, "app/page.weft", header+`
component Page(form FormState) {
	<form method="post" action={form.URL}>
		for _, row := range form.Fields.Lines.Rows {
			<div id="row-box">
				<input weft:field={row.Name}>
				<button weft:remove={row}></button>
			</div>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`)
	stderr.Reset()
	if status := RunGen([]string{"-json", dir2}, &stderr); status != 0 {
		t.Fatalf("gen failed: %d %s", status, stderr.String())
	}
	out := stderr.String()
	if !strings.Contains(out, idWarning) || !strings.Contains(out, nameWarning) {
		t.Fatalf("expected WEFT0031 and WEFT0030 warnings, got: %s", out)
	}
}

func TestGeneratedRouteFormRows(t *testing.T) {
	dir := tempModule(t)
	// Layout that guards requests with ?block=1.
	routeFile(t, dir, "app/layout.weft", `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

type Data struct{}

func load(r *http.Request, _ Params) (Data, error) {
	if r.URL.Query().Get("block") == "1" {
		return Data{}, route.Status(http.StatusForbidden)
	}
	return Data{}, nil
}

component Layout(head render.Children) {
	<!doctype html>
	<html lang="en">
		<head><meta charset="utf-8">{head}</head>
		<body>{children}</body>
	</html>
}
`)
	// Main invoice form with rows, secrets in rows, checkboxes, WithInitial, Validate, action errors, and a second list that may be empty.
	routeFile(t, dir, "app/page.weft", strings.ReplaceAll(`package app

import (
	"net/http"
	"strconv"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name string #required:"true" maxlength:"80"#
	Qty  int    #required:"true" min:"1"#
	Paid bool
	Pin  string #secret:"true"#
}

type Flag struct {
	Label  string
	Tags   []string
	Active bool
}

type Form struct {
	Customer string #required:"true"#
	Lines    []Line #minrows:"1" maxrows:"3"#
	Flags    []Flag #minrows:"0" maxrows:"4"#
}

var (
	stored = Form{
		Customer: "Acme",
		Lines: []Line{
			{Name: "Bolt", Qty: 2, Paid: false, Pin: "secret-pin"},
			{Name: "Nut", Qty: 5, Paid: true, Pin: "secret-pin-2"},
		},
		Flags: []Flag{{Active: false}, {Active: true}},
	}
	savedForms   []Form
	validateHits int
	submitHits   int
)

func (f Form) Validate(errs *route.FormErrors) {
	validateHits++
	for i, line := range f.Lines {
		if line.Name == "bad-validate" {
			errs.SetField(FormFieldNames().Lines.Row(i).Name, "Rejected by Validate.")
		}
		if line.Name == "list-err" {
			errs.SetField(FormFieldNames().Lines.List, "List error from Validate.")
		}
	}
	for i, flag := range f.Flags {
		if flag.Label == "bad" {
			errs.SetField(FormFieldNames().Flags.Row(i).Label, "Bad label.")
			errs.SetField(FormFieldNames().Flags.List, "Bad flags.")
		}
	}
}

func action(_ *http.Request, _ Params, form Form, errs *route.FormErrors) error {
	submitHits++
	for i, line := range form.Lines {
		if line.Name == "soldout" {
			errs.SetField(FormFieldNames().Lines.Row(i).Name, "This product is sold out.")
			return nil
		}
	}
	savedForms = append(savedForms, form)
	return nil
}

type Data struct{ Prefill bool }

func load(r *http.Request, _ Params) (Data, error) {
	return Data{Prefill: r.URL.Query().Get("prefill") == "1"}, nil
}

component Page(data Data, form FormState) {
	if data.Prefill {
		<InvoiceEditor form={form.WithInitial(stored)} />
	} else {
		<InvoiceEditor form={form} />
	}
}

component AddButton(List render.FormRows) {
	<button weft:add={List}>Add flag</button>
}

component InvoiceEditor(form FormState) {
	<h1>Invoice</h1>
	<form method="post" action={form.URL}>
		if form.Error != "" {
			<p role="alert">{form.Error}</p>
		}
		<p>
			<label for={form.Fields.Customer.ID()}>Customer</label>
			<input weft:field={form.Fields.Customer}>
			if form.Fields.Customer.Error() != "" {
				<span id={form.Fields.Customer.ErrorID()} role="alert">{form.Fields.Customer.Error()}</span>
			}
		</p>
		<fieldset>
			<legend>Lines</legend>
			if form.Fields.Lines.Error() != "" {
				<p id={form.Fields.Lines.ErrorID()} role="alert">{form.Fields.Lines.Error()}</p>
			}
			for i, row := range form.Fields.Lines.Rows {
				<div class="line-row" data-row={strconv.Itoa(i)}>
					<label for={row.Name.ID()}>Line {i + 1} name</label>
					<input weft:field={row.Name}>
					if row.Name.Error() != "" {
						<span id={row.Name.ErrorID()} role="alert">{row.Name.Error()}</span>
					}
					<label for={row.Qty.ID()}>Line {i + 1} qty</label>
					<input weft:field={row.Qty}>
					if row.Qty.Error() != "" {
						<span id={row.Qty.ErrorID()} role="alert">{row.Qty.Error()}</span>
					}
					<label>
						<input weft:field={row.Paid}>
						Line {i + 1} paid
					</label>
					<label for={row.Pin.ID()}>Line {i + 1} pin</label>
					<input weft:field={row.Pin}>
					<button weft:remove={row}>Remove line {i + 1}</button>
				</div>
			}
			<button weft:add={form.Fields.Lines}>Add line</button>
		</fieldset>
		<fieldset>
			<legend>Flags</legend>
			{form.Fields.Flags.Error()}
			for i, row := range form.Fields.Flags.Rows {
				<div class="flag-row">
					<label>
						<input weft:field={row.Active}>
						Flag {i + 1}
					</label>
					<input weft:field={row.Label} aria-label="Flag label">
					<button weft:remove={row}>Remove flag {i + 1}</button>
				</div>
			}
			<AddButton List={form.Fields.Flags.FormRows} />
		</fieldset>
		<button type="submit">Save invoice</button>
	</form>
}
`, "#", "`"))

	// A page with types of the same names.
	routeFile(t, dir, "app/other/page.weft", `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Other string }

type Form struct{ Lines []Line }

func action(*http.Request, Params, Form, *route.FormErrors) error { return nil }

component Page(form FormState) {
	<form method="post" action={form.URL}><button weft:add={form.Fields.Lines}>Add</button></form>
}
`)

	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("weft gen failed (%d): %s", status, stderr.String())
	}
	// 256 fields as in any form, 3 rows of 4 fields, and 4 rows of 2 fields and a
	// list, which counts as 8.
	routes, err := os.ReadFile(filepath.Join(dir, "app/routes_weft.go"))
	if err != nil || !strings.Contains(string(routes), "FormFields: map[string]int{\n\t\t\t\t\"\": 308,") {
		t.Errorf("no limit of 308 fields in the routes (%v): %s", err, routes)
	}

	routeFile(t, dir, "app/rows_runtime_test.go", strings.ReplaceAll(`package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func TestRowsHTTPAndWebtest(t *testing.T) {
	h := Routes(route.Options{})
	post := func(path string, v url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Fresh GET shows minrows=1 empty row, remove disabled, hidden default submit button.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, #name="lines.0.name"#) || strings.Contains(body, #name="lines.1.name"#) {
		t.Fatalf("fresh GET: %d %s", rec.Code, body)
	}
	if !strings.Contains(body, #<span hidden><input type="submit"></span><button name="_weft_row"#) {
		t.Fatalf("missing default submit button: %s", body)
	}
	if !strings.Contains(body, #value="remove:lines:0" formnovalidate disabled#) {
		t.Fatalf("remove button should be disabled at minrows: %s", body)
	}

	// 2. WithInitial fills rows and redacts row secrets.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?prefill=1", nil))
	body = rec.Body.String()
	if !strings.Contains(body, #value="Acme"#) || !strings.Contains(body, #value="Bolt"#) || !strings.Contains(body, #value="Nut"#) ||
		strings.Contains(body, "secret-pin") {
		t.Fatalf("prefill GET: %s", body)
	}
	if stored.Lines[0].Pin != "secret-pin" {
		t.Fatal("the app's own rows lost their secret")
	}

	// 3. Layout guard runs on add-row POST (403, never renders form or calls action).
	validateHits, submitHits = 0, 0
	rec = post("/?block=1", url.Values{"_weft_row": {"add:lines"}})
	if rec.Code != 403 || validateHits != 0 || submitHits != 0 {
		t.Fatalf("layout guard on add: %d v=%d a=%d", rec.Code, validateHits, submitHits)
	}

	// 4. Add row keeps invalid text ("abc" in Qty), keeps unchecked checkbox in its row, redacts secret, focuses new row, runs neither Validate nor action, shows no errors.
	rec = post("/", url.Values{
		"_weft_row":         {"add:lines"},
		"customer":          {"Acme"},
		"lines.0.name":      {"Bolt"},
		"lines.0.qty":       {"abc"},
		"lines.0.pin":       {"topsecret"},
	})
	body = rec.Body.String()
	if rec.Code != 422 || validateHits != 0 || submitHits != 0 {
		t.Fatalf("add row: %d v=%d a=%d", rec.Code, validateHits, submitHits)
	}
	if !strings.Contains(body, #name="lines.0.qty"#) || !strings.Contains(body, #value="abc"#) ||
		!strings.Contains(body, #name="lines.1.name"#) || strings.Contains(body, "topsecret") ||
		strings.Contains(body, #aria-invalid="true"#) {
		t.Fatalf("add row body: %s", body)
	}
	if !strings.Contains(body, #name="lines.1.name"#) || !strings.Contains(body, # autofocus>#) {
		t.Fatalf("add row missing autofocus on new row: %s", body)
	}

	// 5. Remove middle row renumbers, preserves unchecked checkbox & invalid text in row 2 -> row 1.
	rec = post("/", url.Values{
		"_weft_row":         {"remove:lines:1"},
		"customer":          {"Acme"},
		"lines.0.name":      {"First"},
		"lines.0.qty":       {"1"},
		"lines.1.name":      {"Middle"},
		"lines.1.qty":       {"2"},
		"lines.2.name":      {"Last"},
		"lines.2.qty":       {"oops"},
		"lines.2.paid":      {"on"},
	})
	body = rec.Body.String()
	if rec.Code != 422 || validateHits != 0 || submitHits != 0 ||
		strings.Contains(body, #value="Middle"#) || !strings.Contains(body, #value="Last"#) ||
		!strings.Contains(body, #value="oops"#) || !strings.Contains(body, #name="lines.1.paid"#) || !strings.Contains(body, " checked>") {
		t.Fatalf("remove middle: %s", body)
	}

	// 6. Forged _weft_row values never call Validate or action and do nothing harmful.
	for _, forged := range []string{"add:unknown", "remove:lines:99", "remove:lines:0", "add:lines", "garbage"} {
		v := url.Values{
			"_weft_row":         {forged},
			"customer":          {"Acme"},
			"lines.0.name":      {"Only"},
			"lines.0.qty":       {"1"},
		}
		if forged == "add:lines" {
			// Already at maxrows=3.
			v.Set("lines.1.name", "Two")
			v.Set("lines.1.qty", "2")
			v.Set("lines.2.name", "Three")
			v.Set("lines.2.qty", "3")
		}
		rec = post("/", v)
		if rec.Code != 422 || validateHits != 0 || submitHits != 0 {
			t.Fatalf("forged %q: %d v=%d a=%d", forged, rec.Code, validateHits, submitHits)
		}
		if forged == "add:lines" && strings.Contains(rec.Body.String(), #name="lines.3.name"#) {
			t.Fatalf("forged add exceeded maxrows")
		}
		if forged == "remove:lines:0" && !strings.Contains(rec.Body.String(), #name="lines.0.name"#) {
			t.Fatalf("forged remove went below minrows")
		}
	}

	// 7. Submit with minrows violation (0 rows) and huge sparse index (maxrows violation).
	rec = post("/", url.Values{"customer": {"Acme"}})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Enter at least 1 row.") {
		t.Fatalf("minrows violation: %d %s", rec.Code, rec.Body.String())
	}
	rec = post("/", url.Values{"customer": {"Acme"}, "lines.99999999.name": {"Huge"}, "lines.99999999.qty": {"1"}})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Enter at most 3 rows.") {
		t.Fatalf("maxrows/sparse violation: %d %s", rec.Code, rec.Body.String())
	}

	// 8. Action error on specific row cell (row 1).
	rec = post("/", url.Values{
		"customer":     {"Acme"},
		"lines.0.name": {"Bolt"},
		"lines.0.qty":  {"2"},
		"lines.1.name": {"soldout"},
		"lines.1.qty":  {"3"},
	})
	body = rec.Body.String()
	if rec.Code != 422 || !strings.Contains(body, "This product is sold out.") ||
		!strings.Contains(body, #aria-invalid="true"#) || !strings.Contains(body, #-Lines-Name-1-error"#) {
		t.Fatalf("action row error: %d %s", rec.Code, body)
	}

	// An error in the second list.
	rec = post("/", url.Values{
		"customer":      {"Acme"},
		"lines.0.name":  {"Bolt"},
		"lines.0.qty":   {"2"},
		"flags.0.label": {"fine"},
		"flags.1.label": {"bad"},
	})
	body = rec.Body.String()
	if rec.Code != 422 || !strings.Contains(body, #-Flags-Label-1-error"#) || strings.Contains(body, #-Flags-Label-0-error"#) || !strings.Contains(body, "Bad flags.") {
		t.Fatalf("error in the second list: %d %s", rec.Code, body)
	}

	// A field's error is not that of its neighbor.
	rec = post("/", url.Values{"customer": {"Acme"}, "lines.0.name": {"Bolt"}, "lines.0.qty": {"abc"}})
	body = rec.Body.String()
	if rec.Code != 422 || !strings.Contains(body, #-Lines-Qty-0-error"#) || strings.Contains(body, #-Lines-Name-0-error"#) {
		t.Fatalf("error of one field: %d %s", rec.Code, body)
	}

	// 9. Remove only flag row (minrows=0) focuses Add flag button; valid submit saves all typed rows including checkbox-only flags.
	rec = post("/", url.Values{
		"_weft_row":         {"remove:flags:0"},
		"customer":          {"Acme"},
		"lines.0.name":      {"Bolt"},
		"lines.0.qty":       {"2"},
		"flags.0.label":     {"Old"},
	})
	body = rec.Body.String()
	if rec.Code != 422 || !strings.Contains(body, #value="add:flags" formnovalidate autofocus#) {
		t.Fatalf("remove last flag autofocus: %d %s", rec.Code, body)
	}

	savedForms = nil
	rec = post("/", url.Values{
		"customer":          {"Widgets Co"},
		"lines.0.name":      {"Screw"},
		"lines.0.qty":       {"4"},
		"lines.1.name":      {"Washer"},
		"lines.1.qty":       {"10"},
		"lines.1.paid":      {"on"},
		"flags.0.label":     {""},
		"flags.1.label":     {""},
		"flags.1.active":    {"on"},
	})
	if rec.Code != 303 || len(savedForms) != 1 {
		t.Fatalf("valid submit: %d saved=%d body=%s", rec.Code, len(savedForms), rec.Body.String())
	}
	got := savedForms[0]
	if got.Customer != "Widgets Co" || len(got.Lines) != 2 ||
		got.Lines[0].Name != "Screw" || got.Lines[0].Qty != 4 || got.Lines[0].Paid ||
		got.Lines[1].Name != "Washer" || got.Lines[1].Qty != 10 || !got.Lines[1].Paid ||
		len(got.Flags) != 2 || got.Flags[0].Active || !got.Flags[1].Active {
		t.Fatalf("unexpected saved form: %+v", got)
	}
}
`, "#", "`"))
	if output, err := goCommand(t, dir, "test", "-race", "-count=1", "./app"); err != nil {
		t.Fatalf("generated row form tests failed: %v\n%s", err, output)
	}
}
