package route

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

var markerRE = regexp.MustCompile(`<!--(/?)w:l:([\w-]+)(?::([0-9a-f]{16}))?-->`)

// idStage gives a layout a stable id, as generated route tables do.
func idStage(s Stage, id string) Stage {
	s.ID = id
	return s
}

// headLayout renders a document whose head comes from Document.Head and whose
// header comes from the request (?user=...), like a signed-in header.
func headLayout() Stage {
	return Stage{ID: "root", Prepare: func(r *http.Request, d *Document) (View, error) {
		user := r.URL.Query().Get("user")
		return View{Metadata: Metadata{Title: "Site"}, Render: func(w io.Writer, children render.Children) error {
			io.WriteString(w, "<!doctype html><html><head>")
			if err := d.Head(w); err != nil {
				return err
			}
			io.WriteString(w, "</head><body><header>")
			render.Text(w, user)
			io.WriteString(w, "</header><main>")
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</main></body></html>")
			return err
		}}, nil
	}}
}

func titled(title, body string) Stage {
	return Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Metadata: Metadata{Title: title}, Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, body)
			return err
		}}, nil
	}}
}

func navRouter(nav bool) http.Handler {
	section := idStage(wrapper("<section>", "</section>"), "section")
	return New(Options{Navigation: nav}, []Endpoint{
		{Pattern: "/a", Page: titled("A", "<h1>A</h1>"), Layouts: []Stage{headLayout(), section}},
		{Pattern: "/b", Page: titled("B", "<h1>B</h1><p>other</p>"), Layouts: []Stage{headLayout(), section}},
		{Pattern: "/top", Page: titled("Top", "<h1>Top</h1>"), Layouts: []Stage{headLayout()}},
		{Pattern: "/twice", Page: markup("x"), Layouts: []Stage{headLayout(), idStage(Stage{Prepare: func(*http.Request, *Document) (View, error) {
			return View{Render: func(w io.Writer, children render.Children) error {
				if err := children(w); err != nil {
					return err
				}
				return children(w)
			}}, nil
		}}, "twice")}},
		{Pattern: "/never", Page: markup("x"), Layouts: []Stage{headLayout(), idStage(markup("<p>no children</p>"), "never")}},
		{Pattern: "/unsafe", Page: markup("x"), Layouts: []Stage{idStage(wrapper("<div>", "</div>"), `x--><script>`)}},
	}, Endpoint{})
}

func get(t *testing.T, h http.Handler, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range header {
		r.Header[k] = v
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type marker struct{ close, id, hash string }

func markers(body string) []marker {
	var out []marker
	for _, m := range markerRE.FindAllStringSubmatch(body, -1) {
		out = append(out, marker{m[1], m[2], m[3]})
	}
	return out
}

func TestNavMarkers(t *testing.T) {
	off := get(t, navRouter(false), "/a", nil).Body.String()
	if strings.Contains(off, "w:l:") {
		t.Fatalf("markers without Navigation: %s", off)
	}
	h := navRouter(true)
	a := get(t, h, "/a", nil).Body.String()
	m := markers(a)
	if len(m) != 4 || m[0].id != "root" || m[1].id != "section" || m[2] != (marker{"/", "section", ""}) || m[3] != (marker{"/", "root", ""}) ||
		m[0].hash == "" || m[1].hash == "" {
		t.Fatalf("markers: %+v in %s", m, a)
	}
	// Markers wrap exactly the children slot.
	if !strings.Contains(a, "<main><!--w:l:root:"+m[0].hash+"--><section><!--w:l:section:"+m[1].hash+"--><h1>A</h1><!--/w:l:section--></section><!--/w:l:root--></main>") {
		t.Fatalf("marker placement: %s", a)
	}
	// Removing the markers gives the output without Navigation, except the
	// weft-build meta (absent here: no Assets).
	if markerRE.ReplaceAllString(a, "") != off {
		t.Fatalf("markers changed the page:\n%s\n%s", markerRE.ReplaceAllString(a, ""), off)
	}

	// Page content and title (in the head) do not change layout hashes.
	b := markers(get(t, h, "/b", nil).Body.String())
	if b[0].hash != m[0].hash || b[1].hash != m[1].hash {
		t.Fatalf("hash depends on the page or head: %+v vs %+v", b, m)
	}
	// A different header changes the root hash only.
	u := markers(get(t, h, "/a?user=ada", nil).Body.String())
	if u[0].hash == m[0].hash || u[1].hash != m[1].hash {
		t.Fatalf("header change: %+v vs %+v", u, m)
	}
	// Hashes are stable across requests.
	if again := markers(get(t, h, "/a", nil).Body.String()); again[0] != m[0] || again[1] != m[1] {
		t.Fatalf("unstable: %+v vs %+v", again, m)
	}
	// A layout's own hash excludes nested layouts: /top has no section.
	if top := markers(get(t, h, "/top", nil).Body.String()); len(top) != 2 || top[0].hash != m[0].hash {
		t.Fatalf("top: %+v", top)
	}
	// Layouts rendering children twice or never get no markers of their own.
	twice := get(t, h, "/twice", nil).Body.String()
	if tm := markers(twice); len(tm) != 2 || tm[0].id != "root" || strings.Count(twice, "x") != 2 {
		t.Fatalf("twice: %+v %s", tm, twice)
	}
	if nm := markers(get(t, h, "/never", nil).Body.String()); len(nm) != 2 || nm[0].id != "root" {
		t.Fatalf("never: %+v", nm)
	}
	// Ids that are not plain tokens are never written.
	if body := get(t, h, "/unsafe", nil).Body.String(); strings.Contains(body, "w:l:") || strings.Contains(body, "<script>") {
		t.Fatalf("unsafe id: %s", body)
	}
}

func TestNavForgedHeader(t *testing.T) {
	h := navRouter(true)
	want := get(t, h, "/a", nil)
	for _, v := range []string{"1", "prefetch", "0", "", "b=x;s=root:zz", strings.Repeat("A", 64<<10), "\"><script>alert(1)</script>"} {
		got := get(t, h, "/a", http.Header{"Weft-Nav": {v}})
		if got.Code != 200 || got.Body.String() != want.Body.String() || got.Header().Get("ETag") != want.Header().Get("ETag") {
			t.Fatalf("Weft-Nav %.20q changed the response: %d", v, got.Code)
		}
	}
}

func TestNavRedirect(t *testing.T) {
	target := ""
	h := New(Options{Navigation: true}, []Endpoint{{Pattern: "/form", Page: markup("form"), Actions: map[string]Action{
		"": func(*http.Request, url.Values) (any, error) { return nil, Redirect(target, http.StatusSeeOther) },
	}}}, Endpoint{})
	post := func(nav bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://example.com/form", strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if nav {
			r.Header.Set("Weft-Nav", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		target string
		nav    bool
		code   int
		weft   string
	}{
		{"https://pay.example.net/checkout", true, http.StatusNoContent, "https://pay.example.net/checkout"},
		{"https://pay.example.net/checkout", false, http.StatusSeeOther, ""},
		{"https://example.com/done", true, http.StatusNoContent, "https://example.com/done"}, // scheme differs (request is http)
		{"http://example.com/done", true, http.StatusSeeOther, ""},
		{"/done", true, http.StatusSeeOther, ""},
	} {
		target = tc.target
		w := post(tc.nav)
		if w.Code != tc.code || w.Header().Get("Weft-Redirect") != tc.weft {
			t.Errorf("%s nav=%v: %d Weft-Redirect=%q Location=%q", tc.target, tc.nav, w.Code, w.Header().Get("Weft-Redirect"), w.Header().Get("Location"))
		}
		if tc.weft != "" && (w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store") {
			t.Errorf("%s: Weft-Redirect response headers %v", tc.target, w.Header())
		}
	}
	// A loader's redirect to another site, for a link that is prefetched: the
	// fetch gets an answer it can read instead of a cross-origin error.
	away := New(Options{Navigation: true}, []Endpoint{{Pattern: "/away", Page: Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{}, Redirect("https://pay.example.net/", http.StatusSeeOther)
	}}}}, Endpoint{})
	for header, code := range map[string]int{"1": 204, "prefetch": 204, "": 303} {
		if got := get(t, away, "/away", http.Header{"Weft-Nav": {header}}); got.Code != code || got.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("GET redirect with Weft-Nav %q: %d %v", header, got.Code, got.Header())
		}
	}
	// Without Navigation the header is ignored.
	plain := New(Options{}, []Endpoint{{Pattern: "/form", Page: markup("form"), Actions: map[string]Action{
		"": func(*http.Request, url.Values) (any, error) { return nil, Redirect("https://pay.example.net/", 303) },
	}}}, Endpoint{})
	r := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader(""))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Weft-Nav", "1")
	w := httptest.NewRecorder()
	plain.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Weft-Redirect") != "" {
		t.Fatalf("Navigation off: %d %v", w.Code, w.Header())
	}
}

func BenchmarkNavMarkers(b *testing.B) {
	for _, nav := range []bool{false, true} {
		h := New(Options{Navigation: nav}, []Endpoint{{
			Pattern: "/notes", Page: markup("<h1>Notes</h1>"),
			Layouts: []Stage{idStage(wrapper("<html><body>", "</body></html>"), "a"), idStage(wrapper("<main>", "</main>"), "b"),
				idStage(wrapper("<section>", "</section>"), "c")},
		}}, Endpoint{})
		req := httptest.NewRequest("GET", "/notes", nil)
		name := "off"
		if nav {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			w := &benchmarkWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(w, req)
			}
		})
	}
}
