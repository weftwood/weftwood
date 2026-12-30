package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRouteFormDiagnostics(t *testing.T) {
	const header = "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\n"
	const action = "func action(r *http.Request, p Params, f Form, e *route.FormErrors) error { return nil }\n"
	const page = "component Page(form FormState) { <input weft:field={form.Fields.Name}> }\n"
	for _, tc := range []struct {
		name, declaration, body, code, message string
		line                                   int
	}{
		{"signature", "type Form struct{}\nfunc action(_ *http.Request, _ Params, _ Form) error { return nil }\n", page, routeActionError, "expected func action(", 7},
		{"action variable", "var action int\n", page, routeActionError, "expected func action(", 6},
		{"name reserved", "func actionDefault() {}\n", page, routeActionError, "actionDefault is reserved", 6},
		{"missing type", action, page, routeActionError, "declare type Form struct", 6},
		{"invalid validator", "type Form struct{ Name string }\nfunc (f Form) Validate() error { return nil }\n" + action, page, routeActionError, "expected one Validate", 7},
		{"generated handle set", "type Form struct{ Name string }\nvar FormFieldNames int\n" + action, page, routeActionError, "FormFieldNames is generated for action", 7},
		{"invalid pattern", "type Form struct{ Name string `pattern:\"[\"` }\n" + action, page, formSchemaError, "invalid pattern", 6},
		{"unknown tag", "type Form struct{ Name string `require:\"true\"` }\n" + action, page, formSchemaError, "unknown form tag", 6},
		{"malformed tag", "type Form struct{ Name string `required:true` }\n" + action, page, formSchemaError, "invalid struct tag syntax", 6},
		{"incompatible tag", "type Form struct{ Name string `step:\"2\"` }\n" + action, page, formSchemaError, "requires a number field", 6},
		{"unknown type", "type Form struct{ Name string `type:\"month\"` }\n" + action, page, formSchemaError, "type must be text, email", 6},
		{"date type on number", "type Form struct{ Name int `type:\"date\"` }\n" + action, page, formSchemaError, "on a text field", 6},
		{"clock time", "import \"time\"\ntype Form struct{ Name time.Time `type:\"time\"` }\n" + action, page, formSchemaError, "a time without a date", 7},
		{"length of date", "type Form struct{ Name string `minlength:\"3\" type:\"date\"` }\n" + action, page, formSchemaError, "do not apply to type date", 6},
		{"date min", "type Form struct{ Name string `min:\"12/31/2026\" type:\"date\"` }\n" + action, page, formSchemaError, "min must look like 2026-12-31", 6},
		{"date range", "type Form struct{ Name string `type:\"date\" min:\"2026-12-31\" max:\"2026-12-30\"` }\n" + action, page, formSchemaError, "min must be at most max", 6},
		{"date step", "type Form struct{ Name string `type:\"date\" step:\"any\"` }\n" + action, page, formSchemaError, "positive number of days", 6},
		{"field on component", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <Input weft:field={form.Fields.Name}/> }\n", formControlError, "such as Field={...}", 8},
		{"invalid step", "type Form struct{ Name int `step:\"0\"` }\n" + action, page, formSchemaError, "step must be positive", 6},
		{"invalid range", "type Form struct{ Name float64 `min:\"1.5\" max:\"1.4\"` }\n" + action, page, formSchemaError, "min must be at most max", 6},
		{"duplicate name", "type Form struct{ Name string; Other string `name:\"name\"` }\n" + action, page, formSchemaError, "is repeated", 6},
		{"unsupported anonymous type", "type Form struct{ Name map[int]string }\n" + action, page, formSchemaError, "form field type", 6},
		{"misplaced field", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <div weft:field={form.Fields.Name}></div> }\n", formControlError, "server-rendered input", 8},
		{"duplicate managed attribute", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <input name=\"name\" weft:field={form.Fields.Name}> }\n", formControlError, "supplies the name", 8},
		{"duplicate accept attribute", "type Form struct{ Name route.File }\n" + action, "component Page(form FormState) { <input accept=\"image/png\" weft:field={form.Fields.Name}> }\n", formControlError, "supplies the accept", 8},
		{"select value", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <select value={form.Values.Name} weft:field={form.Fields.Name}></select> }\n", formControlError, "selected={field.HasValue(option)}", 8},
		{"textarea content", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <textarea weft:field={form.Fields.Name}>text</textarea> }\n", formControlError, "gets its content", 8},
		{"bad maxsize unit", "type Form struct{ Name route.File `maxsize:\"5XB\"` }\n" + action, page, formSchemaError, "unsupported unit", 6},
		{"maxsize without unit", "type Form struct{ Name route.File `maxsize:\"500\"` }\n" + action, page, formSchemaError, "positive integer followed by", 6},
		{"zero maxsize", "type Form struct{ Name route.File `maxsize:\"0MB\"` }\n" + action, page, formSchemaError, "positive size", 6},
		{"maxsize on non-file", "type Form struct{ Name string `maxsize:\"5MB\"` }\n" + action, page, formSchemaError, "requires a route.File field", 6},
		{"accept on non-file", "type Form struct{ Name string `accept:\"image/png\"` }\n" + action, page, formSchemaError, "requires a route.File field", 6},
		{"empty accept", "type Form struct{ Name route.File `accept:\"\"` }\n" + action, page, formSchemaError, "one or more MIME types", 6},
		{"extension in accept", "type Form struct{ Name route.File `accept:\".png\"` }\n" + action, page, formSchemaError, "invalid accept MIME type", 6},
		{"accept with params", "type Form struct{ Name route.File `accept:\"image/png; charset=utf-8\"` }\n" + action, page, formSchemaError, "invalid accept MIME type", 6},
		{"pointer to route.File", "type Form struct{ Name *route.File }\n" + action, page, formSchemaError, "form field type", 6},
		{"text tag on route.File", "type Form struct{ Name route.File `minlength:\"3\"` }\n" + action, page, formSchemaError, "on a text field", 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", header+tc.declaration+tc.body)
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); status != 1 {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			var diag Diagnostic
			if err := json.NewDecoder(&stderr).Decode(&diag); err != nil {
				t.Fatal(err)
			}
			if diag.Code != tc.code || diag.Line != tc.line || !strings.Contains(diag.Message, tc.message) {
				t.Fatalf("got %+v", diag)
			}
		})
	}
}

func TestGeneratedRouteForms(t *testing.T) {
	dir := tempModule(t)
	const source = `package app
import (
	h "net/http"
	"time"
	r "github.com/weftwood/weftwood/route"
)

type Form struct {
	Name string #name:"display" required:"true" minlength:"2" maxlength:"5"#
	Password string #type:"password" secret:"false"#
	Email string #type:"email"#
	Website string #type:"url"#
	Code string #pattern:"[A-Z]{3}"#
	Checked bool #required:"true"#
	Count int #min:"1" max:"9" step:"2"#
	Big int64 #min:"9007199254740993"#
	Unsigned uint
	Price float64 #min:"0.1" step:"0.1"#
	IntOpt *int
	BigOpt *int64
	UnsignedOpt *uint
	PriceOpt *float64
	Tags []string #required:"true"#
	Custom Token
	Date *time.Time
	Due time.Time #type:"date" min:"2026-01-05" max:"2026-12-28" step:"7"#
	Starts *time.Time #type:"datetime-local"#
	Alarm string #type:"time" min:"08:00" max:"18:30" step:"900"#
	Phone string #type:"tel" pattern:"[0-9 +]+"#
	Shade string #type:"color"#
	Query string #type:"search"#
}

func (f *Form) Validate(e *r.FormErrors) {
	if f.Name == "hook" { e.SetField(FormFieldNames().Name, "hook rejected") }
}
func action(_ *h.Request, _ Params, f Form, e *r.FormErrors) error {
	if f.Name == "taken" {
		e.SetField(FormFieldNames().Name, "<already taken>")
		return nil
	}
	if f.Name == "wrong" {
		e.SetField(DeleteFormFieldNames().Confirm, "Unrecognized field error.")
		return nil
	}
	if f.Name == "noopt" {
		if f.IntOpt != nil || f.BigOpt != nil || f.UnsignedOpt != nil || f.PriceOpt != nil || f.Date != nil || f.Starts != nil || !f.Due.IsZero() {
			panic("empty option was populated")
		}
		return nil
	}
	if f.Name == "" || f.Password != "secret-token" || !f.Checked || f.Count != 3 ||
		f.Big != 9007199254740993 || f.Unsigned != 2 || f.Price != .3 ||
		f.IntOpt == nil || *f.IntOpt != -1 || f.BigOpt == nil || *f.BigOpt != -2 ||
		f.UnsignedOpt == nil || *f.UnsignedOpt != 4 || f.PriceOpt == nil || *f.PriceOpt != .25 ||
		len(f.Tags) != 2 || f.Tags[1] != "b" || f.Custom != "ok" || f.Date == nil || f.Date.Year() != 2026 ||
		f.Due != time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC) || f.Starts == nil ||
		*f.Starts != time.Date(2026, 12, 6, 18, 30, 0, 0, time.UTC) || f.Alarm != "08:15" || f.Shade != "\x231E90ff" {
		panic("decoded values differ from submission")
	}
	return nil
}

type DeleteForm struct { Confirm bool #required:"true"# }
func actionDelete(_ *h.Request, p Params, _ DeleteForm, _ *r.FormErrors) error {
	return r.Redirect(Path.EntriesByID(p.ID), h.StatusSeeOther)
}

var starts = time.Date(2026, 7, 1, 9, 30, 15, 0, time.FixedZone("", 3600))

component Page(form FormState, deleteForm DeleteFormState) {
	<Fields form={form.WithInitial(Form{Name: "first", Password: "initial-secret", Tags: []string{"a"}, Custom: "ok", Starts: &starts})}/>
	<form action={deleteForm.URL} method="post"><input weft:field={deleteForm.Fields.Confirm}></form>
}
component Fields(form FormState) {
	<form method="post" action={form.URL}>
		<input weft:field={form.Fields.Name}>
		<p id={form.Fields.Name.ErrorID()}>{form.Fields.Name.Error()}</p>
		<input weft:field={form.Fields.Password}>
		<p>{form.Values.Password}</p>
		<input weft:field={form.Fields.Email}>
		<input weft:field={form.Fields.Website}>
		<input weft:field={form.Fields.Code}>
		<input weft:field={form.Fields.Count}>
		<p>{form.Fields.Count.Value()}</p>
		<input weft:field={form.Fields.Custom}>
		<input weft:field={form.Fields.Due}><p>{form.Fields.Due.Error()}</p>
		<input weft:field={form.Fields.Starts}><p>{form.Fields.Starts.Error()}</p>
		if form.Values.Starts == nil {
			<p>no start</p>
		}
		<input weft:field={form.Fields.Alarm}><p>{form.Fields.Alarm.Error()}</p>
		<input weft:field={form.Fields.Phone}>
		<input weft:field={form.Fields.Shade}><p>{form.Fields.Shade.Error()}</p>
		<input weft:field={form.Fields.Query}>
		<select weft:field={form.Fields.Tags}>
			<option value="a" selected={form.Fields.Tags.HasValue("a")}>A</option>
			<option value="b" selected={form.Fields.Tags.HasValue("b")}>B</option>
		</select>
		<p>{form.Error}</p>
	</form>
}
`
	dirPage := routeFile(t, dir, "app/entries/[id]/page.weft", strings.ReplaceAll(source, "#", "`"))
	routeFile(t, dir, "app/token.go", `package app
import "errors"

type Token string

func (t *Token) UnmarshalText(raw []byte) error {
	if string(raw) != "ok" {
		return errors.New("custom error with raw input")
	}
	*t = Token(raw)
	return nil
}

func (t Token) MarshalText() ([]byte, error) { return []byte(t), nil }
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "app", "route_*_weft.go"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("generated file: %v, %v", paths, err)
	}
	goCode, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"ParseInt(integer, 10, 64)", "ParseOptionalFormText(&values.Date, raw)", "CheckFormText(raw", "values.Validate(&errs)", "values.Password = redacted.Password"} {
		if !bytes.Contains(goCode, []byte(expected)) {
			t.Errorf("generated Go missing %q", expected)
		}
	}

	routeFile(t, dir, "app/forms_test.go", `package app
import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func TestForms(t *testing.T) {
	h := Routes(route.Options{})
	const path = "/entries/a%2Fb"
	if got := Action.EntriesByID("a/b").Default(); got != path { t.Fatal(got) }
	if got := Action.EntriesByID("a/b").Delete(); got != path+"?action=delete" { t.Fatal(got) }
	if got := Action.EntriesByID("").Delete(); got != "" { t.Fatal(got) }

	request := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := request("GET", path, nil)
	body := w.Body.String()
	for _, want := range []string{
		"name=\"display\"", "value=\"first\"", "minlength=\"2\"", "maxlength=\"5\"", " required",
		"type=\"number\"", "min=\"1\"", "max=\"9\"", "step=\"2\"", "type=\"email\"", "type=\"url\"",
		"pattern=\"[A-Z]{3}\"", "type=\"password\"", " multiple", "value=\"a\" selected", "value=\"ok\"",
		"-Due\" type=\"date\" min=\"2026-01-05\" max=\"2026-12-28\" step=\"7\">",
		"type=\"datetime-local\" value=\"2026-07-01T09:30:15\">", "type=\"time\" min=\"08:00\" max=\"18:30\" step=\"900\">",
		"type=\"tel\" pattern=", "type=\"color\">", "type=\"search\">",
	} {
		if w.Code != 200 || !strings.Contains(body, want) { t.Errorf("GET missing %q: %d %s", want, w.Code, body) }
	}
	if strings.Contains(body, "initial-secret") { t.Fatal(body) }

	payload := func() url.Values {
		return url.Values{
			"display": {"Go👋"}, "password": {"secret-token"}, "email": {"x+y@localhost"},
			"website": {"https://example.test/path"}, "code": {"ABC"}, "checked": {""}, "count": {"3.0e0"},
			"big": {"9007199254740993"}, "unsigned": {"2"}, "price": {".3"}, "intopt": {"-1"},
			"bigopt": {"-2"}, "unsignedopt": {"4"}, "priceopt": {".25"}, "tags": {"a", "b"},
			"custom": {"ok"}, "date": {"2026-12-06T00:00:00Z"}, "due": {"2026-01-19"}, "starts": {"2026-12-06T18:30"},
			"alarm": {"08:15"}, "phone": {"+31 6"}, "shade": {"#1E90ff"}, "query": {"x"}, "unexpected": {"ignored", "ignored"},
		}
	}
	if w := request("POST", path, payload()); w.Code != 303 || w.Header().Get("Location") != path {
		t.Fatalf("valid POST: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	values := payload()
	for _, key := range []string{"intopt", "bigopt", "unsignedopt", "priceopt", "date", "due", "starts", "alarm", "shade"} { values.Set(key, "") }
	values.Set("display", "noopt")
	if w := request("POST", path, values); w.Code != 303 { t.Fatalf("optional values: %d %s", w.Code, w.Body.String()) }

	for _, tc := range []struct{ key, value, message string }{
		{"display", "é", "Enter at least 2 characters."},
		{"display", "👋👋👋", "Enter at most 5 characters."},
		{"display", "toolong", "Enter at most 5 characters."},
		{"display", "hook", "hook rejected"},
		{"display", "taken", "&lt;already taken&gt;"},
		{"display", "wrong", "<p>Unrecognized field error.</p>"},
		{"display", "<a>", "value=\"&lt;a&gt;\""},
		{"email", "@example.test", "aria-invalid"},
		{"website", "/relative", "aria-invalid"},
		{"code", "XABCD", "aria-invalid"},
		{"count", "abc", "<p>abc</p>"},
		{"count", "2", "<p>2</p>"},
		{"count", "11", "aria-invalid"},
		{"big", "9007199254740992", "Go👋"},
		{"price", "0.35", "Go👋"},
		{"custom", "bad-secret-message", "aria-invalid"},
		{"checked", "", "Go👋"},
		{"due", "19-01-2026", "value=\"19-01-2026\""},
		{"due", "2026-01-19T00:00:00Z", "Enter a date."},
		{"due", "2026-01-04", "Enter a later date."},
		{"due", "2026-12-29", "Enter an earlier date."},
		{"due", "2026-01-20", "required step"},
		{"starts", "2026-12-06", "<p>Enter a date and time.</p><p>no start</p>"},
		{"alarm", "07:45", "Enter a later time."},
		{"alarm", "08:20", "required step"},
		{"phone", "call me", "aria-invalid"},
		{"shade", "red", "Enter a color such as"},
		{"tags", "", "aria-invalid"},
	} {
		values := payload()
		if tc.value == "" { values.Del(tc.key) } else { values.Set(tc.key, tc.value) }
		if tc.value == "<a>" { values.Set("count", "abc") }
		w := request("POST", path, values)
		body := w.Body.String()
		if w.Code != 422 || !strings.Contains(body, tc.message) || strings.Contains(body, "secret-token") ||
			strings.Contains(body, "custom error with raw input") || !strings.Contains(body, "name=\"confirm\"") {
			t.Errorf("%s=%q: %d %s", tc.key, tc.value, w.Code, body)
		}
	}
	english := h
	h = Routes(route.Options{FormMessage: func(r *http.Request, p route.FormProblem) string {
		if p.Rule == "pattern" { return "" }
		return r.Method + " " + p.Rule + "|" + p.Type + "|" + p.Limit
	}})
	for _, tc := range []struct{ key, value, message string }{
		{"display", "", "POST required||"},
		{"display", "é", "POST minlength||2"},
		{"display", "toolong", "POST maxlength||5"},
		{"display", "hook", "hook rejected"},
		{"due", "2026-01-04", "POST min|date|2026-01-05"},
		{"due", "2026-12-29", "POST max|date|2026-12-28"},
		{"due", "2026-01-20", "POST step|date|7"},
		{"alarm", "x", "POST type|time|"},
		{"shade", "red", "POST type|color|"},
	} {
		values := payload()
		values.Set(tc.key, tc.value)
		if w := request("POST", path, values); w.Code != 422 || !strings.Contains(w.Body.String(), tc.message) {
			t.Errorf("%s=%q in other words: %d %s", tc.key, tc.value, w.Code, w.Body.String())
		}
	}
	h = english
	values = payload()
	values.Add("display", "duplicate")
	w = request("POST", path, values)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Submit only one value") {
		t.Fatalf("duplicate scalar: %d %s", w.Code, w.Body.String())
	}

	w = request("POST", path+"?action=delete", nil)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "value=\"first\"") || !strings.Contains(w.Body.String(), "name=\"confirm\"") {
		t.Fatalf("other form lost initial values: %d %s", w.Code, w.Body.String())
	}
	w = request("POST", path+"?action=delete", url.Values{"confirm": {"on"}})
	if w.Code != 303 || w.Header().Get("Location") != path { t.Fatalf("delete: %d %v", w.Code, w.Header()) }
}
`)
	if output, err := goCommand(t, dir, "test", "-count=1", "./app"); err != nil {
		t.Fatalf("generated actions: %v\n%s", err, output)
	}

	write(t, dirPage, []byte(strings.Replace(strings.ReplaceAll(source, "#", "`"), "weft:field={form.Fields.Name}", "weft:field={form.Fields.Typo}", 1)))
	stderr.Reset()
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	if output, err := goCommand(t, dir, "test", "./app"); err == nil || !strings.Contains(output, "form.Fields.Typo undefined") {
		t.Fatalf("expected Go to reject a mistyped field: %v\n%s", err, output)
	}
}

func TestFormErrorHandleBuildDiagnostics(t *testing.T) {
	const source = `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Form struct {
	Title string
}

func action(_ *http.Request, _ Params, _ Form, errs *route.FormErrors) error {
	errs.SetField(FormFieldNames().Title, "Invalid title.")
	return nil
}

component Page() { <p>New note</p> }
`
	for _, tc := range []struct{ name, call, diagnostic string }{
		{"typo", `errs.SetField(FormFieldNames().Titel, "Invalid title.")`, ".Titel undefined"},
		{"string setter", `errs.SetField("title", "Invalid title.")`, "as route.Field value in argument to errs.SetField"},
		{"string getter", `_ = errs.Field("title")`, "as route.Field value in argument to errs.Field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempModule(t)
			const original = `errs.SetField(FormFieldNames().Title, "Invalid title.")`
			line := 1 + strings.Count(source[:strings.Index(source, original)], "\n")
			routeFile(t, dir, "app/entries/[id]/page.weft", strings.Replace(source, original, tc.call, 1))
			var stderr bytes.Buffer
			if status := RunGen([]string{dir}, &stderr); status != 0 {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			output, err := goCommand(t, dir, "build", "./app")
			position := "entries/[id]/page.weft:" + strconv.Itoa(line) + ":"
			if err == nil || !strings.Contains(output, position) || !strings.Contains(output, tc.diagnostic) {
				t.Fatalf("expected %s at %s, got %v\n%s", tc.diagnostic, position, err, output)
			}
		})
	}
}

func TestRouteFormUploadGolden(t *testing.T) {
	fixtureDir := filepath.Join("testdata", "route_upload")
	var stderr bytes.Buffer
	if *update {
		if status := RunGen([]string{fixtureDir}, &stderr); status != 0 {
			t.Fatalf("gen status %d: %s", status, &stderr)
		}
	}
	if status := RunGen([]string{"-check", fixtureDir}, &stderr); status != 0 {
		t.Fatalf("golden fixture out of date (run go test ./compiler -run TestRouteFormUploadGolden -update): %s", &stderr)
	}
	generated, err := filepath.Glob(filepath.Join(fixtureDir, "app", "route_*_weft.go"))
	if err != nil || len(generated) != 1 {
		t.Fatalf("expected 1 generated route file, got %v (%v)", generated, err)
	}
	got := string(read(t, generated[0]))
	for _, want := range []string{
		`Enctype   string`,
		`s.Enctype = "multipart/form-data"`,
		`Type:     "file"`,
		`Accept:   "image/png,image/jpeg"`,
		`Accept:   "image/*"`,
		`Multiple: true`,
		`SingleFormFile(files["avatar"], true, 2000000`,
		`MultiFormFiles(files["photos"], false, 5242880`,
		`FormUploads = []__weftRoute.UploadField{`,
		`{Name: "avatar", MaxSize: 2000000}`,
		`{Name: "photos", MaxSize: 5242880}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("golden route file missing %q", want)
		}
	}
	routes := string(read(t, filepath.Join(fixtureDir, "app", "routes_weft.go")))
	if !strings.Contains(routes, "Uploads: map[string][]weftRouting.UploadField{") {
		t.Error("route table does not pass the upload fields to the router")
	}
}

func TestGeneratedRouteFileUploads(t *testing.T) {
	dir := tempModule(t)
	const source = `package app
import (
	"bytes"
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Form struct {
	Caption string       #required:"true" maxlength:"60"#
	Avatar  route.File   #accept:"image/png,image/jpeg" maxsize:"2KB" required:"true"#
	Photos  []route.File #accept:"image/*" maxsize:"2KB"#
}

func action(_ *http.Request, _ Params, f Form, _ *route.FormErrors) error {
	if f.Caption == "" || f.Avatar.Empty() || f.Avatar.ContentType != "image/png" {
		panic("unexpected single file state")
	}
	data, err := f.Avatar.Bytes()
	if err != nil || !bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4e, 0x47}) {
		panic("avatar bytes unreadable")
	}
	for _, p := range f.Photos {
		if p.Empty() || (p.ContentType != "image/png" && p.ContentType != "image/jpeg") {
			panic("unexpected multi file state")
		}
	}
	return nil
}

type OnlyForm struct {
	Doc route.File #accept:"text/plain" required:"true"#
}

func actionOnly(_ *http.Request, _ Params, f OnlyForm, _ *route.FormErrors) error {
	if f.Doc.Empty() || f.Doc.ContentType != "text/plain" {
		panic("unexpected doc state")
	}
	return nil
}

type PlainForm struct {
	Note string #required:"true"#
}

func actionPlain(_ *http.Request, _ Params, _ PlainForm, _ *route.FormErrors) error {
	return nil
}

component Page(form FormState, onlyForm OnlyFormState, plainForm PlainFormState) {
	<form method="post" action={form.URL} enctype={form.Enctype} id="upload">
		<input weft:field={form.Fields.Caption}>
		<p id={form.Fields.Caption.ErrorID()}>{form.Fields.Caption.Error()}</p>
		<input weft:field={form.Fields.Avatar}>
		<p id={form.Fields.Avatar.ErrorID()}>{form.Fields.Avatar.Error()}</p>
		<input weft:field={form.Fields.Photos}>
		<p id={form.Fields.Photos.ErrorID()}>{form.Fields.Photos.Error()}</p>
	</form>
	<form method="post" action={onlyForm.URL} enctype={onlyForm.Enctype} id="only">
		<input weft:field={onlyForm.Fields.Doc}>
	</form>
	<form method="post" action={plainForm.URL} enctype={plainForm.Enctype} id="plain">
		<input weft:field={plainForm.Fields.Note}>
	</form>
}
`
	routeFile(t, dir, "app/page.weft", strings.ReplaceAll(source, "#", "`"))
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	routeFile(t, dir, "app/upload_test.go", `package app

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

var testPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

var testJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}

func TestUploads(t *testing.T) {
	h := Routes(route.Options{})

	// GET verifies enctype and generated file input attributes.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	for _, want := range []string{
		"enctype=\"multipart/form-data\" id=\"upload\"",
		"enctype=\"multipart/form-data\" id=\"only\"",
		"enctype=\"application/x-www-form-urlencoded\" id=\"plain\"",
		"name=\"avatar\"",
		"type=\"file\"",
		"accept=\"image/png,image/jpeg\"",
		"accept=\"image/*\"",
		" multiple",
		" required",
	} {
		if w.Code != 200 || !strings.Contains(body, want) {
			t.Fatalf("GET missing %q: %d %s", want, w.Code, body)
		}
	}
	if strings.Contains(body, "type=\"file\" value=") {
		t.Fatalf("file input unexpectedly emitted value attribute: %s", body)
	}

	postMultipart := func(path string, fn func(*multipart.Writer)) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fn(mw)
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, path, &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	addFile := func(mw *multipart.Writer, field, filename, ct string, data []byte) {
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q; filename=%q", field, filename))
		hdr.Set("Content-Type", ct)
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(data); err != nil {
			t.Fatal(err)
		}
	}

	// Valid single + multiple upload.
	w = postMultipart("/", func(mw *multipart.Writer) {
		_ = mw.WriteField("caption", "Summer")
		addFile(mw, "avatar", "me.png", "image/png", testPNG)
		addFile(mw, "photos", "one.png", "image/png", testPNG)
		addFile(mw, "photos", "two.jpg", "image/jpeg", testJPEG)
	})
	if w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("valid upload: %d %v %s", w.Code, w.Header(), w.Body.String())
	}

	// File-only form works without text fields.
	w = postMultipart(Action.Root().Only(), func(mw *multipart.Writer) {
		addFile(mw, "doc", "readme.txt", "text/plain", []byte("hello world"))
	})
	if w.Code != 303 {
		t.Fatalf("only-file form: %d %s", w.Code, w.Body.String())
	}

	// Spoofed Content-Type fails accept with 422, preserves caption, does not echo file.
	w = postMultipart("/", func(mw *multipart.Writer) {
		_ = mw.WriteField("caption", "KeepMe")
		addFile(mw, "avatar", "spoof.png", "image/png", []byte("SECRET_SPOOF_TEXT"))
	})
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Choose a file of an accepted type.") ||
		!strings.Contains(w.Body.String(), "value=\"KeepMe\"") || strings.Contains(w.Body.String(), "SECRET_SPOOF_TEXT") {
		t.Fatalf("spoof response: %d %s", w.Code, w.Body.String())
	}

	// Oversize single file (> 2KB) fails with 422 and preserves caption.
	bigPNG := make([]byte, 3000)
	copy(bigPNG, testPNG)
	w = postMultipart("/", func(mw *multipart.Writer) {
		_ = mw.WriteField("caption", "StillHere")
		addFile(mw, "avatar", "big.png", "image/png", bigPNG)
	})
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Choose a smaller file.") ||
		!strings.Contains(w.Body.String(), "value=\"StillHere\"") {
		t.Fatalf("oversize response: %d %s", w.Code, w.Body.String())
	}

	// Empty file part fails required with 422.
	w = postMultipart("/", func(mw *multipart.Writer) {
		_ = mw.WriteField("caption", "NoFile")
		addFile(mw, "avatar", "", "application/octet-stream", nil)
	})
	if w.Code != 422 || !strings.Contains(w.Body.String(), "This field is required.") ||
		!strings.Contains(w.Body.String(), "value=\"NoFile\"") {
		t.Fatalf("empty file response: %d %s", w.Code, w.Body.String())
	}

	// Urlencoded submission to upload form with required file produces 422 field error, not a crash.
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"caption": {"FromUrlEncoded"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "This field is required.") ||
		!strings.Contains(w.Body.String(), "value=\"FromUrlEncoded\"") {
		t.Fatalf("urlencoded to upload form: %d %s", w.Code, w.Body.String())
	}

	// File part sent for non-file field on upload form returns 415.
	w = postMultipart("/", func(mw *multipart.Writer) {
		addFile(mw, "caption", "wrong.png", "image/png", testPNG)
	})
	if w.Code != 415 {
		t.Fatalf("file on non-file field: %d %s", w.Code, w.Body.String())
	}

	// File part sent to form without file fields returns 415.
	w = postMultipart(Action.Root().Plain(), func(mw *multipart.Writer) {
		addFile(mw, "note", "wrong.png", "image/png", testPNG)
	})
	if w.Code != 415 {
		t.Fatalf("file on non-upload form: %d %s", w.Code, w.Body.String())
	}
}
`)
	if output, err := goCommand(t, dir, "test", "-race", "-count=1", "./app"); err != nil {
		t.Fatalf("generated upload tests failed: %v\n%s", err, output)
	}
}
