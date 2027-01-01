package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaxItemsDiagnostics(t *testing.T) {
	const (
		header = "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\n"
		page   = "func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }\ncomponent Page() { <p>x</p> }\n"
		number = "IDs: maxitems must be a number from 1 to 1000"
		list   = "F: maxitems requires a []string field"
	)
	for _, tc := range []struct {
		name, declaration string
		line, column      int // of the tag; 0 if the form is fine
		message           string
	}{
		{"one", "type Form struct { IDs []string #maxitems:\"1\"# }\n", 0, 0, ""},
		{"most", "type Form struct { IDs []string #maxitems:\"1000\" required:\"true\"# }\n", 0, 0, ""},
		{"too many", "type Form struct { IDs []string #maxitems:\"1001\"# }\n", 6, 33, number},
		{"zero", "type Form struct { IDs []string #maxitems:\"0\"# }\n", 6, 33, number},
		{"negative", "type Form struct { IDs []string #maxitems:\"-1\"# }\n", 6, 33, number},
		{"text", "type Form struct { IDs []string #maxitems:\"many\"# }\n", 6, 33, number},
		{"empty", "type Form struct { IDs []string #maxitems:\"\"# }\n", 6, 33, number},
		{"past the integers", "type Form struct { IDs []string #maxitems:\"99999999999999999999\"# }\n", 6, 33, number},
		{"string", "type Form struct { F string #maxitems:\"5\"# }\n", 6, 29, list},
		{"bool", "type Form struct { F bool #maxitems:\"5\"# }\n", 6, 27, list},
		{"int", "type Form struct { F int #maxitems:\"5\"# }\n", 6, 26, list},
		{"files", "type Form struct { F []route.File #maxitems:\"5\"# }\n", 6, 35, list},
		{"rows", "type Line struct { Name string }\ntype Form struct { F []Line #maxitems:\"5\"# }\n", 7, 29, "F: maxitems does not apply to rows; they have name, minrows and maxrows"},
		{"in rows", "type Line struct { Name string; IDs []string #maxitems:\"1000\"# }\ntype Form struct { Lines []Line #maxrows:\"10\"# }\n", 0, 0, ""},
		{"in too many rows", "type Line struct { Name string; IDs []string #maxitems:\"1000\"# }\ntype Form struct { Lines []Line #maxrows:\"11\"# }\n", 6, 46, "IDs: maxitems 1000 in each of 11 rows is more than 10000 values; use a lower maxitems here or a lower maxrows on Lines"},
		{"in rows without a tag", "type Line struct { Name string; IDs []string #maxitems:\"101\"# }\ntype Form struct { Lines []Line }\n", 6, 46, "in each of 100 rows"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", quoted(header+tc.declaration+page))
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); (status == 0) != (tc.line == 0) {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			// The editor says the same.
			pkg, err := AnalyzePackage(filepath.Join(dir, "app"), os.ReadFile)
			if err != nil {
				t.Fatal(err)
			}
			list := pkg.Files[0].Diagnostics
			if tc.line == 0 {
				if len(list) != 0 || stderr.Len() != 0 {
					t.Fatalf("got %+v, %s", list, &stderr)
				}
				return
			}
			var diag Diagnostic
			if err := json.NewDecoder(&stderr).Decode(&diag); err != nil {
				t.Fatal(err)
			}
			for _, d := range append(list, diag) {
				if d.Code != formSchemaError || d.Line != tc.line || d.Column != tc.column || !strings.Contains(d.Message, tc.message) {
					t.Errorf("got %+v", d)
				}
			}
			if len(list) != 1 {
				t.Errorf("the editor finds %+v", list)
			}
		})
	}
}

func TestMaxItemsFormat(t *testing.T) {
	src := quoted("package app\n\ntype Form struct {\n\tIDs []string   #maxitems:\"300\"#\n\tName string #required:\"true\"#\n}\n\ncomponent Page() {\n\t<p>x</p>\n}\n")
	want := quoted("package app\n\ntype Form struct {\n\tIDs  []string #maxitems:\"300\"#\n\tName string   #required:\"true\"#\n}\n\ncomponent Page() {\n\t<p>x</p>\n}\n")
	got, diags := Format("page.weft", []byte(src), os.ReadFile)
	if len(diags) != 0 || string(got) != want {
		t.Errorf("%v\n%s", diags, got)
	}
}

func TestGeneratedMaxItems(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "weft.json", `{}`)
	routeFile(t, dir, "components/forms.weft", quoted(`package components

type Grant struct {
	Role   string
	Rights []string #maxitems:"40"#
}

//weft:form
type TickForm struct {
	IDs []string #name:"ids" maxitems:"300"#
}

//weft:form
type GrantForm struct {
	IDs    []string #name:"ids" maxitems:"300"#
	Grants []Grant  #maxrows:"5"#
}

//weft:form
type PlainForm struct {
	IDs []string #name:"ids"#
}
`))
	actions := ""
	for _, name := range []string{"Tick", "Grant", "File", "Plain", "One", "Shared", "SharedGrant", "SharedPlain"} {
		actions += "func action" + name + "(_ *http.Request, _ Params, form " + name + "Form, _ *route.FormErrors) error { Got = form.IDs; Saved++; return nil }\n"
	}
	routeFile(t, dir, "app/page.weft", quoted(`package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
	"fixture/components"
)

var (
	Got    []string
	Saved  int
)

type Grant struct {
	Role   string
	Rights []string #maxitems:"40"#
}

type TickForm struct {
	IDs []string #name:"ids" maxitems:"300"#
}

type GrantForm struct {
	IDs    []string #name:"ids" maxitems:"300"#
	Grants []Grant  #maxrows:"5"#
}

type FileForm struct {
	IDs  []string #name:"ids" maxitems:"300"#
	Scan route.File
}

type PlainForm struct {
	IDs []string #name:"ids"#
}

type OneForm struct {
	IDs []string #name:"ids" required:"true" maxitems:"1"#
}

type SharedForm = components.TickForm
type SharedGrantForm = components.GrantForm
type SharedPlainForm = components.PlainForm

`+actions+`
component Page(tickForm TickFormState, grantForm GrantFormState, fileForm FileFormState, oneForm OneFormState, sharedForm SharedFormState, sharedGrantForm SharedGrantFormState) {
	<p>{tickForm.Fields.IDs.Error()}{fileForm.Fields.IDs.Error()}{oneForm.Fields.IDs.Error()}{sharedForm.Fields.IDs.Error()}</p>
	<p>{grantForm.Fields.IDs.Error()}{sharedGrantForm.Fields.IDs.Error()}</p>
	<form method="post" action={tickForm.URL}><label><input type="checkbox" weft:field={tickForm.Fields.IDs} value="v299"> Last</label></form>
	for i, row := range grantForm.Fields.Grants.Rows {
		<p>Row {i}: {row.Rights.Error()}</p>
	}
	for i, row := range sharedGrantForm.Fields.Grants.Rows {
		<p>Row {i}: {row.Rights.Error()}</p>
	}
}
`))
	routeFile(t, dir, "app/items_test.go", quoted(`package app

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func values(n int, extra ...string) url.Values {
	v := make(url.Values)
	for i := range n {
		v.Add("ids", "v"+strconv.Itoa(i))
	}
	for i := 0; i < len(extra); i += 2 {
		v.Add(extra[i], extra[i+1])
	}
	return v
}

func unknown(v url.Values, n int) url.Values {
	for i := range n {
		v.Add("u"+strconv.Itoa(i), "x")
	}
	return v
}

func rights(v url.Values, rows, n int) url.Values {
	for row := range rows {
		at := "grants." + strconv.Itoa(row) + "."
		v.Set(at+"role", "r")
		for i := range n {
			v.Add(at+"rights", strconv.Itoa(i))
		}
	}
	return v
}

func TestItems(t *testing.T) {
	const many, one = "Enter at most 300 values.", "Enter at most 1 value."
	for _, tc := range []struct {
		name, action string
		values       url.Values
		status       int
		text         string
	}{
		{"limit", "tick", values(300), 303, ""},
		{"one more", "tick", values(301), 422, many},
		{"none", "tick", values(0), 303, ""},
		{"limit and other fields", "tick", unknown(values(300), 256), 303, ""},
		{"too many others", "tick", unknown(values(300), 257), 413, ""},
		{"button of rows", "tick", values(1, "_weft_row", "add:grants"), 400, ""},
		{"multipart limit", "file", values(300), 303, ""},
		{"multipart one more", "file", values(301), 422, many},
		{"multipart too many", "file", values(557), 413, ""},
		{"one is enough", "one", values(1), 303, ""},
		{"two for one", "one", values(2), 422, one},
		{"required", "one", values(0), 422, "This field is required."},

		{"no tag", "plain", values(256), 303, ""},
		{"no tag, one more", "plain", values(257), 413, ""},
		{"no tag, button of rows", "plain", values(1, "_weft_row", "add:x"), 400, ""},

		{"with rows", "grant", rights(values(300), 5, 40), 303, ""},
		{"with rows, one more", "grant", rights(values(301), 5, 40), 422, many},
		{"one more in each row", "grant", rights(values(300), 5, 41), 422, "Row 4: Enter at most 40 values."},
		{"with rows, too many", "grant", unknown(rights(values(300), 5, 40), 262), 413, ""},
		{"with rows, add", "grant", values(301, "_weft_row", "add:grants"), 200, ""},

		{"shared limit", "shared", values(300), 303, ""},
		{"shared, one more", "shared", values(301), 422, many},
		{"shared, too many", "shared", values(557), 413, ""},
		{"shared, button of rows", "shared", values(1, "_weft_row", "add:grants"), 400, ""},
		{"shared with rows", "sharedGrant", rights(values(300), 5, 40), 303, ""},
		{"shared, one more in each row", "sharedGrant", rights(values(300), 5, 41), 422, "Row 4: Enter at most 40 values."},
		{"shared with rows, add", "sharedGrant", values(301, "_weft_row", "add:grants"), 200, ""},
		{"shared, no tag", "sharedPlain", values(257), 413, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			Got, Saved = nil, 0
			r := httptest.NewRequest("POST", "/?action="+tc.action, strings.NewReader(tc.values.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.action == "file" {
				var body bytes.Buffer
				form := multipart.NewWriter(&body)
				for name, list := range tc.values {
					for _, v := range list {
						_ = form.WriteField(name, v)
					}
				}
				_ = form.Close()
				r = httptest.NewRequest("POST", "/?action=file", &body)
				r.Header.Set("Content-Type", form.FormDataContentType())
			}
			w := httptest.NewRecorder()
			Routes(route.Options{}).ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.text) {
				t.Errorf("status %d, want %d and %q: %.300s", w.Code, tc.status, tc.text, w.Body)
			}
			if tc.status == http.StatusSeeOther {
				if len(Got) != len(tc.values["ids"]) || Saved != 1 {
					t.Errorf("the action ran %d times and got %d values", Saved, len(Got))
				}
			} else if Saved != 0 {
				t.Error("the action ran")
			}
			if tc.text == "" && strings.Contains(w.Body.String(), "Enter at most") {
				t.Errorf("an error in %s", w.Body)
			}
			if tc.name == "one more" && !strings.Contains(w.Body.String(), #value="v299"#) || tc.name == "one more" && !strings.Contains(w.Body.String(), " checked>") {
				t.Errorf("the boxes lost their ticks: %s", w.Body)
			}
		})
	}
}

func TestMessage(t *testing.T) {
	var got route.FormProblem
	r := httptest.NewRequest("POST", "/?action=tick", strings.NewReader(values(301).Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	Routes(route.Options{FormMessage: func(_ *http.Request, p route.FormProblem) string { got = p; return "Zu viele." }}).ServeHTTP(w, r)
	if want := (route.FormProblem{Rule: "maxitems", Limit: "300", Message: "Enter at most 300 values."}); got != want || !strings.Contains(w.Body.String(), "Zu viele.") {
		t.Errorf("problem %+v: %s", got, w.Body)
	}
}
`))
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen: %s", &stderr)
	}
	routes, err := os.ReadFile(filepath.Join(dir, "app/routes_weft.go"))
	if err != nil {
		t.Fatal(err)
	}
	// 256 as in any form, and 300; with rows, also 5 rows of a role, 40 values and
	// one more, which is an error of that field.
	for _, want := range []string{`"tick":        556,`, `"grant":       766,`} {
		if !strings.Contains(string(routes), want) {
			t.Errorf("no %s in %s", want, routes)
		}
	}
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
