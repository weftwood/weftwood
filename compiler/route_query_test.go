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
		{"min NaN", "type Query struct{ N int `min:\"NaN\"` }", querySchemaError, "N: min must be a number"},
		{"max Inf", "type Query struct{ N int `max:\"Inf\"` }", querySchemaError, "N: max must be a number"},
		{"min above max", "type Query struct{ N int `min:\"10\" max:\"5\"` }", querySchemaError, "N: min must not be greater than max"},
		{"empty oneof", "type Query struct{ S string `oneof:\"\"` }", querySchemaError, "S: oneof must list at least one value"},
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
	t.Run("layout without load", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/page.weft", "package app\ncomponent Page() { <p>ok</p> }\n")
		routeFile(t, dir, "app/layout.weft", "package app\ntype Query struct{}\ncomponent Layout(query Query) { <main>{children}</main> }\n")
		checkQueryError(t, dir, routeComponentError, `invalid route prop "query"`)
	})
	t.Run("load without the query", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/page.weft", strings.Replace(strings.Replace(page, ", q Query", "", 1), "type Data", "type Query struct{}\ntype Data", 1))
		checkQueryError(t, dir, routeComponentError, "add it as the third argument: func load(r *http.Request, p Params, q Query) (Data, error)")
	})
	for _, test := range []struct{ name, query, message string }{
		{"no load, no type", "", "declare type Query struct in this page file"},
		{"no load, wrong tag", "type Query struct{ Page int `defualt:\"1\"` }", `the tag defualt:"1"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			routeFile(t, dir, "app/page.weft", "package app\n\n"+test.query+"\ncomponent Page(query Query) { <p>ok</p> }\n")
			checkQueryError(t, dir, querySchemaError, test.message)
		})
	}
	t.Run("same link without load", func(t *testing.T) {
		dir := t.TempDir()
		routeFile(t, dir, "app/a/page.weft", "package app\ntype Query struct{}\ncomponent Page(query Query) { <p>ok</p> }\n")
		routeFile(t, dir, "app/a/with/page.weft", "package app\ncomponent Page() { <p>ok</p> }\n")
		var stderr bytes.Buffer
		if status := RunGen([]string{dir}, &stderr); status != 1 || !strings.Contains(stderr.String(), "typed link Path.AWith") {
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

// A page that only shows its address needs no load.
func TestRouteQueryWithoutLoad(t *testing.T) {
	dir := tempModule(t)
	write := func(name, src string) { routeFile(t, dir, name, strings.ReplaceAll(src, "#", "`")) }
	const query = `type Query struct {
	Text string   #name:"q"#
	Sort string   #oneof:"name date" default:"name"#
	Page int      #default:"1" min:"1"#
	Tags []string #name:"tag"#
}
`
	write("app/find/[id]/page.weft", `package app

import (
	"net/http"
	"strings"

	"github.com/weftwood/weftwood/route"
)

`+query+`
func metadata(p Params) route.Metadata { return route.Metadata{Title: "Find " + p.ID} }

type Form struct{ Note string #required:"true"# }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(query Query, form FormState) {
	<p>[{query.Text}] {query.Sort} {query.Page} {strings.Join(query.Tags, "+")}</p>
	<form method="post" action={form.URL}><input aria-label="Note" weft:field={form.Fields.Note}><button>Save</button></form>
}
`)
	// With load, the page is the same.
	write("app/loaded/page.weft", `package app

import (
	"net/http"
	"strings"
)

`+query+`
type Data struct{}

func load(*http.Request, Params, Query) (Data, error) { return Data{}, nil }

component Page(query Query) { <p>[{query.Text}] {query.Sort} {query.Page} {strings.Join(query.Tags, "+")}</p> }
`)
	write("app/plain/page.weft", "package app\n\n"+strings.Replace(query, "Page ", "Side ", 1)+`
component Page(query Query) { <p>[{query.Text}] {query.Sort} {query.Side}</p> }
`)
	write("app/page.weft", `package app

type MenuProps struct{ ID string }

island component Menu(props MenuProps) {
	state open = false
	<nav><a href={Path.FindByIDWith("7", FindByIDQuery{Text: "x y"})}>Find</a><button on:click={() => open.set(true)}>{open}</button></nav>
}

component Page() {
	<Menu ID="7" />
	<a href={Path.PlainWith(PlainQuery{Side: 2})}>Plain</a>
}
`)
	// A Query that no prop takes is a type like any other.
	write("app/own/page.weft", `package app

type Query struct{ M map[string]int }

func own() Query { return Query{M: map[string]int{"a": 7}} }

component Page() { <p>{own().M["a"]}</p> }
`)
	write("app/export/route.weft", `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

func GET(w http.ResponseWriter, r *http.Request, _ Params) error {
	return route.JSON(w, 200, route.ReadQuery[PlainQuery](r).Side)
}
`)
	write("app/query_test.go", `package app

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func Test(t *testing.T) {
	h := Routes(route.Options{})
	get := func(address, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", address, nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for address, want := range map[string]string{
		"":                                  "<p>[] name 1 </p>",
		"?q=a%26b&sort=date&page=3&tag=x&tag=y": "<p>[a&amp;b] date 3 x+y</p>",
		"?sort=size&page=-2&q=a&q=b":        "<p>[a] name 1 </p>",
		"?page=x":                           "<p>[] name 1 </p>",
	} {
		page, loaded := get("/find/7"+address, ""), get("/loaded"+address, "")
		for _, w := range []*httptest.ResponseRecorder{page, loaded} {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: %d, no %s in\n%s", address, w.Code, want, w.Body)
			}
		}
		if a, b := page.Header()["Cache-Control"], loaded.Header()["Cache-Control"]; !reflect.DeepEqual(a, b) || a[0] != route.PrivateNoCache {
			t.Errorf("%s: cached as %v, and as %v with load", address, a, b)
		}
	}
	if body := get("/find/7", "").Body.String(); !strings.Contains(body, "<title>Find 7") {
		t.Errorf("no title in %s", body)
	}
	// Nobody sees the page of another query.
	first := get("/plain?q=one", "")
	if w := get("/plain?q=two", first.Header().Get("Etag")); w.Code != 200 || !strings.Contains(w.Body.String(), "[two]") {
		t.Errorf("after another query: %d %s", w.Code, w.Body)
	}
	home := get("/", "").Body.String()
	for _, want := range []string{"/find/7?q=x+y", "/plain?side=2"} {
		if !strings.Contains(strings.ReplaceAll(home, "%20", "+"), want) {
			t.Errorf("no %s in %s", want, home)
		}
	}
	if got := get("/own?m=1", "").Body.String(); !strings.Contains(got, "<p>7</p>") {
		t.Error(got)
	}
	if got := get("/export?side=4", "").Body.String(); !strings.Contains(got, "4") {
		t.Error(got)
	}
	post := func(address, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", address, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for address, want := range map[string]string{"/find/7?page=3&q=z": "<p>[z] name 3 </p>", "/find/7": "<p>[] name 1 </p>"} {
		if w := post(address, "note="); w.Code != 422 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s with errors: %d, no %s in %s", address, w.Code, want, w.Body)
		}
		if w := post(address, "note=ok"); w.Code != http.StatusSeeOther {
			t.Errorf("%s: %d %s", address, w.Code, w.Body)
		}
	}
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	table := string(read(t, filepath.Join(dir, "app", routeGoFile)))
	if strings.Contains(table, "OwnWith") || strings.Contains(table, "ExportWith") {
		t.Errorf("a link for a Query that the router does not know:\n%s", table)
	}
}
