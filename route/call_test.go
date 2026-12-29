package route

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

type callInput struct {
	Name string `json:"name"`
	Tags []string
}

func TestServerFunctions(t *testing.T) {
	user := NewKey[string]()
	guard := Stage{ID: "guard", Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Guard", "1")
		c, err := r.Cookie("user")
		if err != nil {
			return View{}, Redirect("/login?next=here", http.StatusSeeOther)
		}
		user.Set(r, c.Value)
		return View{Render: func(io.Writer, render.Children) error { return nil }}, nil
	}}
	page := Stage{Prepare: func(*http.Request, *Document) (View, error) {
		t.Error("the page itself ran")
		return View{}, nil
	}}
	var reported []error
	calls := map[string]Call{
		"join": ServerFunc(func(r *http.Request, in callInput, n int8) ([]string, error) {
			who, _ := user.Get(r)
			SetCookie(r, &http.Cookie{Name: "seen", Value: "1"})
			return append(in.Tags, who, in.Name, strings.Repeat("x", int(n))), nil
		}),
		"nothing": ServerFunc(func(*http.Request) error { return nil }),
		"empty":   ServerFunc(func(*http.Request) ([]string, error) { return nil, nil }),
		"missing": ServerFunc(func(*http.Request) error { return NotFound() }),
		"denied":  ServerFunc(func(*http.Request) (int, error) { return 1, Status(http.StatusForbidden) }),
		"moved":   ServerFunc(func(*http.Request) error { return Redirect("/new", http.StatusSeeOther) }),
		"broken": ServerFunc(func(r *http.Request) error {
			SetCookie(r, &http.Cookie{Name: "seen", Value: "1"})
			return errors.New("secret detail")
		}),
		"header": ServerFunc(func(r *http.Request) error {
			Header(r).Set("Weft-Redirect", "javascript:alert(1)")
			return nil
		}),
		"panic": ServerFunc(func(*http.Request) error { panic("secret detail") }),
	}
	h := New(Options{
		MaxFormBytes: 100, Logger: slog.New(slog.DiscardHandler),
		OnError: func(_ *http.Request, _ int, err error) { reported = append(reported, err) },
	}, []Endpoint{
		{Pattern: "/notes/{id}", Page: page, Layouts: []Stage{guard}, Calls: calls},
		{Pattern: "/plain", Page: page},
	}, Endpoint{Calls: map[string]Call{"nothing": calls["nothing"]}})

	for _, c := range []struct {
		path, call, body, cookie string
		status                   int
		want                     string // the start of the body
		location                 string
		reports                  int
	}{
		{"/notes/1", "join", `[{"name":"<b>","Tags":["a"]},2]`, "ann", 200, `["a","ann","\u003cb\u003e","xx"]`, "", 0},
		{"/notes/1?q=x", "nothing", `[]`, "ann", 204, "", "", 0},
		{"/notes/1", "empty", `[]`, "ann", 200, "[]", "", 0},
		{"/notes/1", "missing", `[]`, "ann", 404, "Not Found", "", 0},
		{"/notes/1", "denied", `[]`, "ann", 403, "Forbidden", "", 0},
		{"/notes/1", "moved", `[]`, "ann", 204, "", "/new", 0},
		{"/notes/1", "broken", `[]`, "ann", 500, "Internal Server Error", "", 1},
		{"/notes/1", "panic", `[]`, "ann", 500, "Internal Server Error", "", 1},
		{"/notes/1", "join", `[{"name":"a","Tags":["a"]},2]`, "", 204, "", "/login?next=here", 0},
		{"/notes/1", "join", `[{"name":"a","Tags":["a"]},200]`, "ann", 400, "argument 2: want an integer that fits int8", "", 0},
		{"/notes/1", "join", `[{"name":"a"},2]`, "ann", 400, "argument 1: Tags is missing", "", 0},
		{"/notes/1", "join", `[]`, "ann", 400, "got 0 arguments, want 2", "", 0},
		{"/notes/1", "join", `{`, "ann", 400, "the arguments are not", "", 0},
		{"/notes/1", "join", `["` + strings.Repeat("x", 100) + `"]`, "ann", 413, "cannot read", "", 0},
		{"/notes/1", "other", `[]`, "ann", 404, "this page has no such", "", 0},
		{"/notes/1", "other", `[]`, "", 204, "", "/login?next=here", 0},
		{"/notes/1", "header", `[]`, "ann", 204, "", "", 0},
		{"/plain", "nothing", `[]`, "ann", 404, "this page has no such", "", 0},
		{"/nowhere", "nothing", `[]`, "ann", 204, "", "", 0},
	} {
		reported = nil
		r := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		r.Header.Set("Weft-Call", c.call)
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: "user", Value: c.cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != c.status || !strings.HasPrefix(body, c.want) || c.want == "" && body != "" ||
			w.Header().Get("Weft-Redirect") != c.location || len(reported) != c.reports {
			t.Errorf("%s %s %s: %d %q, redirect %q, %d reports", c.path, c.call, c.body, w.Code, body, w.Header().Get("Weft-Redirect"), len(reported))
		}
		if strings.Contains(body, "secret") {
			t.Errorf("%s shows the error: %s", c.call, body)
		}
		guarded := strings.HasPrefix(c.path, "/notes/")
		if h := w.Header(); (h.Get("X-Guard") != "") != guarded || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s %s: headers %v", c.path, c.call, c.body, h)
		}
		if cookie := w.Header().Get("Set-Cookie"); (cookie != "") != (c.call == "join" && c.status == 200) {
			t.Errorf("%s: cookie %q", c.call, cookie)
		}
	}

	// A form or a link of another site cannot send the header.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/plain", strings.NewReader("[]")))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("without the header: %d", w.Code)
	}
}

func TestServerFuncSignature(t *testing.T) {
	for _, fn := range []any{
		func() error { return nil },
		func(string) error { return nil },
		func(*http.Request) {},
		func(*http.Request) string { return "" },
		func(*http.Request, ...string) error { return nil },
		"text",
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%T is accepted", fn)
				}
			}()
			ServerFunc(fn)
		}()
	}
}
