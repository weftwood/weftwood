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
		{"invalid step", "type Form struct{ Name int `step:\"0\"` }\n" + action, page, formSchemaError, "step must be positive", 6},
		{"invalid range", "type Form struct{ Name float64 `min:\"1.5\" max:\"1.4\"` }\n" + action, page, formSchemaError, "min must be at most max", 6},
		{"duplicate name", "type Form struct{ Name string; Other string `name:\"name\"` }\n" + action, page, formSchemaError, "is repeated", 6},
		{"unsupported anonymous type", "type Form struct{ Name map[int]string }\n" + action, page, formSchemaError, "form field type", 6},
		{"misplaced field", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <div weft:field={form.Fields.Name}></div> }\n", formControlError, "server-rendered input", 8},
		{"duplicate managed attribute", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <input name=\"name\" weft:field={form.Fields.Name}> }\n", formControlError, "supplies the name", 8},
		{"textarea content", "type Form struct{ Name string }\n" + action, "component Page(form FormState) { <textarea weft:field={form.Fields.Name}>text</textarea> }\n", formControlError, "gets its content", 8},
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
		if f.IntOpt != nil || f.BigOpt != nil || f.UnsignedOpt != nil || f.PriceOpt != nil || f.Date != nil {
			panic("empty option was populated")
		}
		return nil
	}
	if f.Name == "" || f.Password != "secret-token" || !f.Checked || f.Count != 3 ||
		f.Big != 9007199254740993 || f.Unsigned != 2 || f.Price != .3 ||
		f.IntOpt == nil || *f.IntOpt != -1 || f.BigOpt == nil || *f.BigOpt != -2 ||
		f.UnsignedOpt == nil || *f.UnsignedOpt != 4 || f.PriceOpt == nil || *f.PriceOpt != .25 ||
		len(f.Tags) != 2 || f.Tags[1] != "b" || f.Custom != "ok" || f.Date == nil || f.Date.Year() != 2026 {
		panic("decoded values differ from submission")
	}
	return nil
}

type DeleteForm struct { Confirm bool #required:"true"# }
func actionDelete(_ *h.Request, p Params, _ DeleteForm, _ *r.FormErrors) error {
	return r.Redirect(Path.EntriesByID(p.ID), h.StatusSeeOther)
}

component Page(form FormState, deleteForm DeleteFormState) {
	<Fields form={form.WithInitial(Form{Name: "first", Password: "initial-secret", Tags: []string{"a"}, Custom: "ok"})}/>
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
			"custom": {"ok"}, "date": {"2026-12-06T00:00:00Z"}, "unexpected": {"ignored", "ignored"},
		}
	}
	if w := request("POST", path, payload()); w.Code != 303 || w.Header().Get("Location") != path {
		t.Fatalf("valid POST: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	values := payload()
	for _, key := range []string{"intopt", "bigopt", "unsignedopt", "priceopt", "date"} { values.Set(key, "") }
	values.Set("display", "noopt")
	if w := request("POST", path, values); w.Code != 303 { t.Fatalf("optional values: %d %s", w.Code, w.Body.String()) }

	for _, tc := range []struct{ key, value, message string }{
		{"display", "é", "Enter a longer value."},
		{"display", "👋👋👋", "Enter a shorter value."},
		{"display", "toolong", "Enter a shorter value."},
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
