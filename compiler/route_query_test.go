package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouteQueryMistakes(t *testing.T) {
	const page = "package app\nimport \"net/http\"\ntype Data struct{}\n" +
		"func load(r *http.Request, p Params, q Query) (Data, error) { return Data{}, nil }\ncomponent Page(query Query) { <p>ok</p> }\n"
	for _, test := range []struct{ name, query, code, message string }{
		{"no type", "", querySchemaError, "declare type Query struct"},
		{"alias", "type Q struct{}; type Query = Q", querySchemaError, "named, non-generic struct"},
		{"no struct", "type Query string", querySchemaError, "named, non-generic struct"},
		{"unexported", "type Query struct{ page int }", querySchemaError, "page must start with an uppercase letter"},
		{"embedded", "type Query struct{ Data }", querySchemaError, "cannot embed"},
		{"map", "type Query struct{ M map[string]string }", querySchemaError, "M: a query value is a string, bool,"},
		{"other type", "type Query struct{ M Data }", querySchemaError, "M: a query value is"},
		{"other slice", "type Query struct{ IDs []int }", querySchemaError, "IDs: a query value is"},
		{"array", "type Query struct{ IDs [2]string }", querySchemaError, "IDs: a query value is"},
		{"typo", "type Query struct{ Page int `defualt:\"1\"` }", querySchemaError, `Page: the tag defualt:"1" does not work for the type int`},
		{"syntax", "type Query struct{ Page int `default=1` }", querySchemaError, "invalid struct tag"},
		{"min of a string", "type Query struct{ Q string `min:\"1\"` }", querySchemaError, `the tag min:"1" does not work for the type string`},
		{"oneof of a number", "type Query struct{ N int `oneof:\"1 2\"` }", querySchemaError, "oneof"},
		{"default of a bool", "type Query struct{ B bool `default:\"true\"` }", querySchemaError, "default"},
		{"default not in oneof", "type Query struct{ S string `oneof:\"a b\" default:\"c\"` }", querySchemaError, `the default "c" is not a value`},
		{"default below min", "type Query struct{ N int `default:\"1\" min:\"2\"` }", querySchemaError, `the default "1" is not a value`},
		{"default no number", "type Query struct{ N int `default:\"one\"` }", querySchemaError, `the default "one" is not a value`},
		{"min no number", "type Query struct{ N int `min:\"one\"` }", querySchemaError, "min must be a number"},
		{"same name", "type Query struct{ A string; B string `name:\"a\"` }", querySchemaError, `A and B have the same name "a"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", strings.Replace(page, "type Data", test.query+"\ntype Data", 1))
			checkQueryError(t, dir, test.code, test.message)
		})
	}
	t.Run("layout", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/page.weft", "package app\ncomponent Page() { <p>ok</p> }\n")
		routeFile(t, dir, "app/layout.weft", strings.Replace(page, "type Data", "type Query struct{}\ntype Data", 1)+
			"component Layout() { <main>{children}</main> }\n")
		checkQueryError(t, dir, routeLoaderError, "expected func load(r *http.Request, p Params) (Data, error)")
	})
	t.Run("same link", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/invoices/page.weft", strings.Replace(page, "type Data", "type Query struct{}\ntype Data", 1))
		routeFile(t, dir, "app/invoices/with/page.weft", "package app\ncomponent Page() { <p>ok</p> }\n")
		var stderr bytes.Buffer
		if status := RunGen([]string{dir}, &stderr); status != 1 || !strings.Contains(stderr.String(),
			"WEFT0018: route /invoices/with and the Query of /invoices would both generate the typed link Path.InvoicesWith") {
			t.Errorf("status %d: %s", status, &stderr)
		}
	})
	t.Run("other third argument", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/page.weft", strings.Replace(page, "q Query", "q string", 1))
		checkQueryError(t, dir, routeLoaderError, "q Query) (Data, error)")
	})
}

func checkQueryError(t *testing.T, dir, code, message string) {
	t.Helper()
	var stderr bytes.Buffer
	if status := RunGen([]string{"-json", dir}, &stderr); status != 1 {
		t.Fatalf("status %d: %s", status, &stderr)
	}
	var d Diagnostic
	if err := json.NewDecoder(&stderr).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d.Code != code || d.Line < 3 || !strings.Contains(d.Message, message) {
		t.Errorf("got %+v, want %s with %q", d, code, message)
	}
}

func TestRouteQuery(t *testing.T) {
	dir := tempModule(t)
	write := func(name, src string) { routeFile(t, dir, name, strings.ReplaceAll(src, "#", "`")) }
	write("ui/pager.weft", `package ui

import "net/url"

component Pager(Query url.Values) {
	<p id="pager">{Query.Encode()}</p>
}
`)
	write("app/invoices/page.weft", `package app

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"fixture/ui"
	"github.com/weftwood/weftwood/route"
)

type Query struct {
	Text   string #name:"q"#
	Status string #oneof:"open paid"#
	Page   int #default:"1" min:"1"#
	Since  time.Time
	Desc   bool
}

type Data struct {
	Summary string
	Late    route.Later[string]
}

func load(r *http.Request, _ Params, q Query) (Data, error) {
	return Data{
		Summary: fmt.Sprintf("[%s] [%s] %d %t", q.Text, q.Status, q.Page, q.Desc),
		Late:    route.Go(r, func(context.Context) (string, error) { return "late " + q.Status, nil }),
	}, nil
}

func metadata(_ Params, data Data) route.Metadata { return route.Metadata{Title: data.Summary} }

type Form struct{ Note string #required:"true"# }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

func next(q Query) string {
	q.Page++
	return Path.InvoicesWith(q)
}

component Page(data Data, query Query, form FormState) {
	<p>{data.Summary}</p>
	<a href={next(query)}>Next</a>
	<ui.Pager Query={route.QueryValues(query)} />
	<form method="post" action={form.URL}><input aria-label="Note" weft:field={form.Fields.Note}><button>Save</button></form>
	await late := data.Late { <p>{late}</p> } pending { <p>wait</p> }
}
`)
	write("app/export/route.weft", `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

func GET(w http.ResponseWriter, r *http.Request, _ Params) error {
	return route.JSON(w, 200, route.ReadQuery[InvoicesQuery](r).Page)
}
`)
	write("app/orgs/[query]/[...rest]/page.weft", `package app

import "net/http"

type Query struct{ Tab string }

type Data struct{ Text string }

func load(_ *http.Request, p Params, q Query) (Data, error) { return Data{p.Query + q.Tab}, nil }

component Page(data Data) { <p>{data.Text}</p> }
`)
	// Without a third argument, Query is a type like any other.
	write("app/page.weft", `package app

import "net/http"

type Query struct{ M map[string]int }

type Data struct{ Q Query }

func load(*http.Request, Params) (Data, error) { return Data{Q: Query{M: map[string]int{"a": 7}}}, nil }

component Page(data Data) { <p>{data.Q.M["a"]}</p> }
`)
	write("app/query_test.go", `package app

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func Test(t *testing.T) {
	h := Routes(route.Options{})
	for address, want := range map[string][]string{
		"/":                        {"<p>7</p>"},
		"/invoices":                {"[] [] 1 false</p>", "href=\"/invoices?page=2\"", "<p id=\"pager\"></p>", "late "},
		"/invoices?page=x&status=x": {"[] [] 1 false</p>"},
		Path.InvoicesWith(InvoicesQuery{Text: "a&b", Status: "open", Page: 3, Desc: true}): {
			"[a&amp;b] [open] 3 true</p>", "href=\"/invoices?q=a%26b&amp;status=open&amp;page=4&amp;desc=true\"",
			"<p id=\"pager\">desc=true&amp;page=3&amp;q=a%26b&amp;status=open</p>", "late open", "<title>[a&amp;b]"},
		"/export?page=5": {"5"},
		Path.OrgsByQueryByRestPartsWith("a", []string{"b", "c"}, OrgsByQueryByRestPartsQuery{Tab: "x"}): {"<p>ax</p>"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", address, nil))
		for _, want := range want {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: %d, no %s in\n%s", address, w.Code, want, w.Body)
			}
		}
	}
	if link := Path.OrgsByQueryByRestPartsWith("", nil, OrgsByQueryByRestPartsQuery{Tab: "x"}); link != "" {
		t.Error(link)
	}
	// A form with errors keeps the values of the page.
	r := httptest.NewRequest("POST", "/invoices?page=3", strings.NewReader("note="))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 422 || !strings.Contains(w.Body.String(), " 3 false</p>") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	run := func() (string, error) {
		cmd := exec.Command("go", "test", "./...")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "typo.go"), []byte("package app\n\nvar _ = Path.InvoicesWith(InvoicesQuery{Statuz: \"open\"})\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err == nil || !strings.Contains(out, "unknown field Statuz") {
		t.Errorf("a typo in a link: %v\n%s", err, out)
	}
}
