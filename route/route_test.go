package route

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func markup(text string) Stage {
	return Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, text)
			return err
		}}, nil
	}}
}

func wrapper(before, after string) Stage {
	return Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, children render.Children) error {
			if _, err := io.WriteString(w, before); err != nil {
				return err
			}
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, after)
			return err
		}}, nil
	}}
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestHTTP(t *testing.T) {
	root := wrapper("<main>", "</main>")
	section := wrapper("<section>", "</section>")
	var layoutCalls atomic.Int64
	prepare := section.Prepare
	section.Prepare = func(r *http.Request, d *Document) (View, error) {
		layoutCalls.Add(1)
		return prepare(r, d)
	}
	inner := wrapper("<article>", "</article>")
	brokenLayout := wrapper("<section>secret layout", "</section>")
	brokenLayout.Prepare = func(*http.Request, *Document) (View, error) {
		return View{}, errors.New("private layout error")
	}
	root404 := Boundary{markup("root missing"), 1}
	note404 := Boundary{markup("note missing"), 2}
	note500 := Boundary{markup("note error"), 2}
	notes := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		switch id := r.PathValue("id"); id {
		case "missing":
			return View{}, fmt.Errorf("wrapped: %w", NotFound())
		case "moved":
			return View{}, fmt.Errorf("wrapped: %w", Redirect("/notes/new?q=one", http.StatusSeeOther))
		case "failed":
			return View{}, errors.New("private database error")
		case "panic":
			return View{Render: func(w io.Writer, _ render.Children) error {
				fmt.Fprint(w, "secret partial panic")
				panic("private panic value")
			}}, nil
		case "render-error":
			return View{Render: func(w io.Writer, _ render.Children) error {
				fmt.Fprint(w, "secret partial error")
				return errors.New("private render error")
			}}, nil
		default:
			return markup("dynamic "+id).Prepare(r, d)
		}
	}}
	catchAll := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		return markup(strings.Join(CatchAll(r, 1), "|")).Prepare(r, d)
	}}
	logs := new(logBuffer)
	server := httptest.NewServer(New(Options{Logger: slog.New(slog.NewTextHandler(logs, nil))}, []Endpoint{
		{Pattern: "/{$}", Page: markup("home"), Layouts: []Stage{root}},
		{Pattern: "/notes/{id}", Page: notes, Layouts: []Stage{root, section, inner}, NotFound: note404, Error: note500},
		{Pattern: "/notes/new", Page: markup("new note"), Layouts: []Stage{root, section}},
		{Pattern: "/broken", Page: markup("never shown"), Layouts: []Stage{root, brokenLayout}, Error: note500},
		{Pattern: "/docs/{parts...}", Page: catchAll, Layouts: []Stage{root}},
	}, Endpoint{Layouts: []Stage{root}, NotFound: root404}))
	t.Cleanup(server.Close)
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	for _, tc := range []struct {
		method, path          string
		status                int
		body, allow, location string
	}{
		{http.MethodGet, "/", 200, "<main>home</main>", "", ""},
		{http.MethodGet, "/notes/new", 200, "<main><section>new note</section></main>", "", ""},
		{http.MethodGet, "/notes/a%2Fb", 200, "<main><section><article>dynamic a/b</article></section></main>", "", ""},
		{http.MethodGet, "/notes/%2E%2E", 200, "<main><section><article>dynamic ..</article></section></main>", "", ""},
		{http.MethodGet, "/notes/missing", 404, "<main><section>note missing</section></main>", "", ""},
		{http.MethodGet, "/notes/failed", 500, "<main><section>note error</section></main>", "", ""},
		{http.MethodGet, "/notes/panic", 500, "<main><section>note error</section></main>", "", ""},
		{http.MethodGet, "/notes/render-error", 500, "<main><section>note error</section></main>", "", ""},
		{http.MethodGet, "/notes/moved", 303, "", "", "/notes/new?q=one"},
		{http.MethodGet, "/broken", 500, "<main>note error</main>", "", ""},
		{http.MethodGet, "/docs/a%2Fb/%25/%E2%98%83/%2E%2E", 200, "<main>a/b|%|☃|..</main>", "", ""},
		{http.MethodGet, "/docs", 404, "<main>root missing</main>", "", ""},
		// A trailing slash redirects to the canonical path, like Next.js.
		{http.MethodGet, "/docs/", 308, "", "", "/docs"},
		{http.MethodGet, "/docs/abc/", 308, "", "", "/docs/abc"},
		{http.MethodGet, "/notes/missing/", 308, "", "", "/notes/missing"},
		{http.MethodGet, "/notes/new/?q=a%20b&r=1", 308, "", "", "/notes/new?q=a%20b&r=1"},
		{http.MethodGet, "/notes/a%2Fb/", 308, "", "", "/notes/a%2Fb"},
		{http.MethodPost, "/notes/new/", 308, "", "", "/notes/new"},
		// Never an off-site or dot-segment redirect.
		{http.MethodGet, "//host/", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "//host//", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "/notes//", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "/notes/../x/", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "/unknown", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "//host/notes", 404, "<main>root missing</main>", "", ""},
		{http.MethodGet, "/notes/../", 404, "<main>root missing</main>", "", ""},
		{http.MethodHead, "/notes/new", 200, "", "", ""},
		{http.MethodHead, "/notes/missing", 404, "", "", ""},
		{http.MethodHead, "/notes/panic", 500, "", "", ""},
		{http.MethodPost, "/notes/new", 405, "", "GET, HEAD", ""},
		{http.MethodOptions, "/notes/missing", 405, "", "GET, HEAD", ""},
		{http.MethodPost, "/unknown", 404, "<main>root missing</main>", "", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, server.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			before := layoutCalls.Load()
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.status || res.Header.Get("Allow") != tc.allow || res.Header.Get("Location") != tc.location ||
				(tc.location == "" && string(body) != tc.body) {
				t.Fatalf("got %s, Allow %q, Location %q, body %q", res.Status, res.Header.Get("Allow"), res.Header.Get("Location"), body)
			}
			if tc.method == http.MethodHead && res.ContentLength <= 0 {
				t.Fatal("HEAD lost the rendered content length")
			}
			if layoutCalls.Load()-before > 1 {
				t.Fatal("ran the same layout loader again while rendering a boundary")
			}
		})
	}
	for _, want := range []string{"private database error", "private panic value", "private render error", "private layout error"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing server log %q", want)
		}
	}
}

func TestRootCatchAllAndBrokenBoundary(t *testing.T) {
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		if slices.Equal(CatchAll(r, 0), []string{"bad"}) {
			return View{}, NotFound()
		}
		return markup("caught").Prepare(r, d)
	}}
	bad := Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error {
			fmt.Fprint(w, "must be discarded")
			return errors.New("boundary failed")
		}}, nil
	}}
	handler := New(Options{Logger: slog.New(slog.DiscardHandler)},
		[]Endpoint{{Pattern: "/{all...}", Page: page, NotFound: Boundary{Stage: bad}}}, Endpoint{})
	for path, status := range map[string]int{"/": 404, "/one": 200, "/one/two": 200, "/bad": 500} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status || strings.Contains(w.Body.String(), "discarded") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestRedirectURL(t *testing.T) {
	for _, location := range []string{"//example.com", "/\\example.com", "javascript:alert(1)", "https:example.com", "/a\r\nb"} {
		var target redirect
		if errors.As(Redirect(location, 303), &target) {
			t.Errorf("accepted %q", location)
		}
	}
	var target redirect
	if errors.As(Redirect("/", 200), &target) || !errors.As(Redirect("https://example.com/", 307), &target) {
		t.Fatal("invalid redirect status or URL validation")
	}
}

func BenchmarkThreeLayouts(b *testing.B) {
	const body = "<html><body><main><section><h1>Notes</h1></section></main></body></html>"
	length := strconv.Itoa(len(body))
	routed := New(Options{}, []Endpoint{{
		Pattern: "/notes", Page: markup("<h1>Notes</h1>"),
		Layouts: []Stage{wrapper("<html><body>", "</body></html>"), wrapper("<main>", "</main>"), wrapper("<section>", "</section>")},
	}}, Endpoint{})
	hand := http.NewServeMux()
	hand.HandleFunc("/notes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", length)
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, body)
	})
	for _, tc := range []struct {
		name    string
		handler http.Handler
	}{{"Router", routed}, {"ServeMux", hand}} {
		req := httptest.NewRequest("GET", "/notes", nil)
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Body.String() != body || w.Header().Get("Content-Length") != length {
			b.Fatalf("%s: %d, %v, %s", tc.name, w.Code, w.Header(), w.Body)
		}
		b.Run(tc.name, func(b *testing.B) {
			w := &benchmarkWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				tc.handler.ServeHTTP(w, req)
			}
		})
	}
}

type benchmarkWriter struct{ header http.Header }

func (w *benchmarkWriter) Header() http.Header               { return w.header }
func (w *benchmarkWriter) Write(p []byte) (int, error)       { return len(p), nil }
func (w *benchmarkWriter) WriteString(s string) (int, error) { return len(s), nil }
func (w *benchmarkWriter) WriteHeader(int)                   {}
