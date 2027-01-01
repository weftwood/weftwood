package compiler

import (
	"bytes"
	"strings"
	"testing"
)

// TestFormURLKeepsQuery sends the forms of every kind of page from difficult addresses.
func TestFormURLKeepsQuery(t *testing.T) {
	dir := tempModule(t)
	file := func(name, src string) { routeFile(t, dir, name, quoted(src)) }
	// page has a default and a named action, and %s for more.
	page := func(extra string) string {
		return `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

` + extra + `
type Form struct{ Name string #required:"true"# }

func action(r *http.Request, _ Params, _ Form, _ *route.FormErrors) error { Seen = "Default " + r.URL.RawQuery; return nil }

type BulkForm struct{ Name string #required:"true"# }

func actionBulk(r *http.Request, _ Params, _ BulkForm, _ *route.FormErrors) error { Seen = "Bulk " + r.URL.RawQuery; return nil }

component Page(form FormState, bulkForm BulkFormState) {
	<form method="post" action={form.URL}><input weft:field={form.Fields.Name} aria-label="Name"></form>
	<form method="post" action={bulkForm.URL}><input weft:field={bulkForm.Fields.Name} aria-label="Name"></form>
}
`
	}
	file("app/seen.go", "package app\n\n// Seen is the query that the last action got.\nvar Seen string\n")
	file("app/plain/page.weft", page(""))
	file("app/list/page.weft", page("type Query struct{ Q string }\n\ntype Data struct{}\n\n"+
		"func load(_ *http.Request, _ Params, _ Query) (Data, error) { return Data{}, nil }\n"))
	file("app/items/[id]/page.weft", page(""))
	file("app/files/[...rest]/page.weft", page(""))
	file("components/shared.weft", `package components

import "github.com/weftwood/weftwood/route"

type Line struct{ Name string #required:"true"# }

//weft:form
type OrderForm struct {
	Name  string #required:"true"#
	Lines []Line #minrows:"1" maxrows:"3"#
}

//weft:form
type FileForm struct {
	Name string #required:"true"#
	Doc  route.File #accept:"text/plain" maxsize:"1KB"#
}

component Order(Form OrderFormState) {
	<form method="post" action={Form.URL}>
		<input weft:field={Form.Fields.Name} aria-label="Name">
		for _, row := range Form.Fields.Lines.Rows {
			<input weft:field={row.Name} aria-label="Line">
		}
		<button weft:add={Form.Fields.Lines}>Add</button>
	</form>
}
`)
	file("app/shared/page.weft", `package app

import (
	"net/http"

	"fixture/components"
	"github.com/weftwood/weftwood/route"
)

type Form = components.OrderForm

func action(r *http.Request, _ Params, _ Form, _ *route.FormErrors) error { Seen = "Default " + r.URL.RawQuery; return nil }

type FileForm = components.FileForm

func actionFile(r *http.Request, _ Params, _ FileForm, _ *route.FormErrors) error { Seen = "File " + r.URL.RawQuery; return nil }

component Page(form FormState, fileForm FileFormState) {
	<components.Order Form={form} />
	<form method="post" action={fileForm.URL} enctype={fileForm.Enctype}>
		<input weft:field={fileForm.Fields.Name} aria-label="Name"><input weft:field={fileForm.Fields.Doc} aria-label="File">
	</form>
}
`)
	file("app/live/page.weft", `package app

import (
	"context"
	"net/http"

	"github.com/weftwood/weftwood/route"
)

var price = route.NewLive("price", func(context.Context, int) (int, error) { return 7, nil })

type Data struct{ Price route.Live[int] }

func load(r *http.Request, _ Params) (Data, error) {
	p, err := price.Get(r, 1)
	return Data{p}, err
}

type Form struct{ Name string #required:"true"# }

func action(r *http.Request, _ Params, _ Form, _ *route.FormErrors) error { Seen = "Default " + r.URL.RawQuery; return nil }

component Page(data Data, form FormState) {
	live p := data.Price {
		<form method="post" action={form.URL}><b>{p}</b><input name="name" aria-label="Name"></form>
	}
}
`)
	// A page from before form.URL had the query adds the one that it needs.
	file("app/token/page.weft", `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct{ Query string }

func load(r *http.Request, _ Params) (Data, error) { return Data{"token=" + r.URL.Query().Get("token")}, nil }

type Form struct{}

func action(r *http.Request, _ Params, _ Form, _ *route.FormErrors) error { Seen = r.URL.Query().Get("token"); return nil }

type OtherForm struct{}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState, otherForm OtherFormState) {
	<form method="post" action={form.URL + "?" + data.Query}></form>
	<form method="post" action={otherForm.URL}></form>
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	file("app/url_test.go", `package app

import (
	"bufio"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

var (
	action_ = regexp.MustCompile(#<form method="post" action="([^"]*)"#)
	handler = Routes(route.Options{})
)

func send(method, target, kind string, values url.Values) *httptest.ResponseRecorder {
	var body string
	if values != nil {
		body = values.Encode()
	}
	if kind == "multipart" {
		body, kind = "--x\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\n"+values.Get("name")+"\r\n--x--\r\n", "multipart/form-data; boundary=x"
	} else {
		kind = "application/x-www-form-urlencoded"
	}
	// As from the network, so that Go reads the address like a server.
	r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(method + " " + target + " HTTP/1.1\r\nHost: x\r\n\r\n")))
	if err != nil {
		panic(err)
	}
	r.Body, r.ContentLength = http.NoBody, int64(len(body))
	if method == "POST" {
		r.Body = httptest.NewRequest("POST", "/", strings.NewReader(body)).Body
	}
	r.Header.Set("Content-Type", kind)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func actions(w *httptest.ResponseRecorder) (raw, urls []string) {
	for _, m := range action_.FindAllStringSubmatch(w.Body.String(), -1) {
		raw, urls = append(raw, m[1]), append(urls, html.UnescapeString(m[1]))
	}
	return raw, urls
}

func TestURLs(t *testing.T) {
	for _, page := range []struct {
		path  string
		names []string
	}{
		{"/plain", []string{"", "bulk"}}, {"/list", []string{"", "bulk"}}, {"/items/a%2Fb%3Fc", []string{"", "bulk"}},
		{"/files/a/b%20c/d", []string{"", "bulk"}}, {"/shared", []string{"", "file"}}, {"/live", []string{""}},
	} {
		for _, test := range [][2]string{
			{"", ""}, {"?", ""}, {"?q=steel&page=2", "q=steel&page=2"}, {"?b=2&a=1&b=1&b=", "b=2&a=1&b=1&b="},
			{"?q=\"<script>'", "q=\"<script>'"}, {"?a;b=1&q=%zz", "a;b=1&q=%zz"}, {"?a=%20+&&b=%61", "a=%20+&&b=%61"},
			{"?q=" + strings.Repeat("%C3%A9", 1400), "q=" + strings.Repeat("%C3%A9", 1400)},
			{"?action=bulk", ""}, {"?action=x&q=1&action=bulk", "q=1"}, {"?%61ction=x&q=1&a%63tion=file", "q=1"},
		} {
			query, kept := test[0], test[1]
			w := send("GET", page.path+query, "", nil)
			raw, urls := actions(w)
			if w.Code != 200 || len(urls) != len(page.names) {
				t.Fatalf("%s%.40s: %d %s", page.path, query, w.Code, w.Body)
			}
			back := page.path
			if kept != "" {
				back += "?" + kept
			}
			for i, name := range page.names {
				if want := route.ActionURL(back, name); urls[i] != want {
					t.Errorf("%s%.40s: the form goes to %.80s, want %.80s", page.path, query, urls[i], want)
				}
				kind := ""
				if name == "file" {
					kind = "multipart"
				}
				w := send("POST", urls[i], kind, url.Values{})
				if again, _ := actions(w); w.Code != 422 || !reflect.DeepEqual(again, raw) {
					t.Errorf("%s%.40s %s: after an error (%d) %.90q, want %.90q", page.path, query, name, w.Code, again, raw)
				}
				w = send("POST", urls[i], kind, url.Values{"name": {"x"}, "lines.0.name": {"x"}})
				if w.Code != 303 || w.Header().Get("Location") != back {
					t.Errorf("%s%.40s %s: %d to %.80s, want 303 to %.80s", page.path, query, name, w.Code, w.Header().Get("Location"), back)
				}
				method, selector := "Default", ""
				if name != "" {
					method, selector = strings.ToUpper(name[:1])+name[1:], "action="+name
				}
				if want := method + " " + strings.Trim(kept+"&"+selector, "&"); Seen != want {
					t.Errorf("%s%.40s: the action saw %.80q, want %.80q", page.path, query, Seen, want)
				}
			}
			if page.path == "/shared" {
				w := send("POST", urls[0], "", url.Values{"lines.0.name": {""}, "_weft_row": {"add:lines"}})
				if again, _ := actions(w); w.Code != 200 || !reflect.DeepEqual(again, raw) || !strings.Contains(w.Body.String(), "lines.1.name") {
					t.Errorf("%.40s: after a new row (%d) %.90q, want %.90q", query, w.Code, again, raw)
				}
			}
			if page.path == "/live" {
				// As live.js asks for the blocks of the page.
				address := page.path + query + "&weft-live=once"
				if query == "" || query == "?" {
					address = page.path + "?&weft-live=once"
				}
				r := httptest.NewRequest("GET", "/live", nil)
				r.URL.RawQuery = strings.SplitN(address, "?", 2)[1]
				r.Header.Set("Weft-Live", "1")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				body := strings.NewReplacer(#\"#, #"#, #\u0026#, "&", #\u003c#, "<", #\u003e#, ">").Replace(w.Body.String())
				if !strings.Contains(body, #action="#+raw[0]+#"#) {
					t.Errorf("%.40s: the live block has another address than %.80s: %.300s", query, raw[0], body)
				}
			}
		}
	}
	if got := Action.Plain().Bulk(); got != "/plain?action=bulk" {
		t.Error(got)
	}
}

func TestOwnQuery(t *testing.T) {
	_, urls := actions(send("GET", "/token?token=abc&x=1", "", nil))
	if want := []string{"/token?token=abc", "/token?token=abc&x=1&action=other"}; !reflect.DeepEqual(urls, want) {
		t.Fatalf("%q, want %q", urls, want)
	}
	if send("POST", urls[0], "", nil); Seen != "abc" {
		t.Errorf("the action got the token %q", Seen)
	}
}
`)
	if out, err := goCommand(t, dir, "test", "./app"); err != nil {
		t.Fatalf("%v\n%s", err, strings.TrimSpace(out))
	}
}
