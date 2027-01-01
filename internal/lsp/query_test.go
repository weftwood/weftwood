package lsp

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRouteQueryLSPAndCheck(t *testing.T) {
	t.Run("weft check accepts valid Query and catches bad tag and bad link field", func(t *testing.T) {
		good := newProject(t, `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct {
	Text   string `+"`name:\"q\"`"+`
	Status string `+"`oneof:\"open paid\"`"+`
	Page   int    `+"`default:\"1\" min:\"1\"`"+`
}

type Data struct{ Out string }

func load(r *http.Request, _ Params, q Query) (Data, error) {
	return Data{Out: q.Text + q.Status}, nil
}

component Page(data Data, query Query) {
	<a href={Path.InvoicesWith(Query{Text: query.Text, Page: 2})}>{data.Out}</a>
}
-- app/page.weft --
package app

component Page() {
	<a href={Path.InvoicesWith(InvoicesQuery{Status: "open"})}>Open</a>
}
`)
		var out bytes.Buffer
		if code := Check([]string{good.root}, &out, &out); code != 0 {
			t.Fatalf("weft check failed (%d):\n%s", code, out.String())
		}

		badTag := newProject(t, `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct {
	Page int `+"`defualt:\"1\"`"+`
}

type Data struct{}

func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{}, nil }

component Page() { <p>ok</p> }
`)
		out.Reset()
		if code := Check([]string{badTag.root}, &out, &out); code != 1 || !strings.Contains(out.String(), "WEFT0036") {
			t.Fatalf("expected WEFT0036, got code=%d:\n%s", code, out.String())
		}

		badLink := newProject(t, `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct {
	Status string `+"`oneof:\"open paid\"`"+`
}

type Data struct{}

func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{}, nil }

component Page() { <p>ok</p> }
-- app/page.weft --
package app

component Page() {
	<a href={Path.InvoicesWith(InvoicesQuery{Statuz: "open"})}>Open</a>
}
`)
		out.Reset()
		if code := Check([]string{badLink.root}, &out, &out); code != 1 || !strings.Contains(out.String(), "unknown field Statuz") {
			t.Fatalf("expected unknown field Statuz, got code=%d:\n%s", code, out.String())
		}
	})

	t.Run("rename refusals", func(t *testing.T) {
		for _, tc := range []struct {
			name, to, want, files string
		}{
			{"Query type", "Filter", "the router knows Query by its name, so it must keep it", `
-- app/invoices/page.weft --
package app

import "net/http"

type «Query» struct { Text string }
type Data struct{}
func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{}, nil }
component Page(data Data, query Query) { <p>{query.Text}</p> }
`},
			{"query prop", "q", "the router knows query by its name, so it must keep it", `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct { Text string }
type Data struct{}
func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{}, nil }
component Page(data Data, «query» Query) { <p>{query.Text}</p> }
`},
			{"untagged Query field", "State", `Status also names the field "status" in the browser; give it the tag ` + "`name:\"status\"`" + ` to keep that name there, then rename it`, `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct { «Status» string }
type Data struct{}
func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{}, nil }
component Page(data Data, query Query) { <p>{query.Status}</p> }
`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := newProject(t, tc.files)
				m := p.marks[0]
				_, msg := p.rename(m.path, m.start, tc.to)
				if msg != tc.want {
					t.Fatalf("got %q, want %q", msg, tc.want)
				}
			})
		}
	})

	t.Run("rename tagged Query field across files", func(t *testing.T) {
		p := newProject(t, `
-- app/invoices/page.weft --
package app

import "net/http"

type Query struct {
	«Text» string `+"`name:\"q\"`"+`
}
type Data struct{ Out string }
func load(r *http.Request, _ Params, q Query) (Data, error) { return Data{Out: q.«Text»}, nil }
component Page(data Data, query Query) {
	<a href={Path.InvoicesWith(Query{«Text»: query.«Text»})}>{data.Out}</a>
}
-- app/page.weft --
package app

component Page() {
	<a href={Path.InvoicesWith(InvoicesQuery{«Text»: "hi"})}>Invoices</a>
}
`)
		p.check("Search")
	})

	t.Run("page without load", func(t *testing.T) {
		p := newProject(t, `
-- app/find/page.weft --
package app

type Query struct {
	«Text» string `+"`name:\"q\"`"+`
	Page int
}

component Page(query Query) {
	<a href={Path.FindWith(Query{«Text»: query.«Text», Page: 2})}>{query.Page}</a>
}
-- app/page.weft --
package app

component Page() {
	<a href={Path.FindWith(FindQuery{«Text»: "hi"})}>Find</a>
}
`)
		var out bytes.Buffer
		if code := Check([]string{p.root}, &out, &out); code != 0 {
			t.Fatalf("weft check failed (%d):\n%s", code, out.String())
		}
		page := filepath.Join(p.root, "app/find/page.weft")
		src := p.files[page]
		p.open(page, src)
		p.change(page, strings.Replace(src, "{query.Page}", "{query.Missing}", 1))
		p.wait(page, func(list []diagnostic) bool { return len(list) > 0 && strings.Contains(list[0].Message, "Missing") })
		p.change(page, src)
		p.wait(page, none)
		if got := p.definition(page, src, "{query.Pa|ge}"); got != "page.weft:Page:5" {
			t.Errorf("definition: %q", got)
		}
		if got := p.complete(page, strings.Replace(src, "{query.Page}", "{query.|}", 1)); !slices.Contains(got, "Text") || !slices.Contains(got, "Page") {
			t.Errorf("completion: %v", got)
		}
		p.change(page, src)
		p.check("Search")
	})
}
