package route

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/timing"
	"github.com/weftwood/weftwood/render"
)

func traceLabels(t Trace) string {
	var labels []string
	for _, s := range t.Spans {
		labels = append(labels, timing.Span(s).Label())
	}
	return strings.Join(labels, "|")
}

func admin(stage Stage) Stage {
	return Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		if r.Header.Get("Admin") != "" {
			SendTiming(r)
		}
		return stage.Prepare(r, d)
	}}
}

func TestTrace(t *testing.T) {
	var traces []Trace
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		defer Time(r.Context(), "payment")()
		if r.URL.Path == "/books/broken" {
			return View{}, errors.New("broken")
		}
		return markup(strings.Repeat("a long page ", 300)).Prepare(r, d)
	}}
	hello := ServerFunc(func(*http.Request) (string, error) { return "hello", nil })
	h := New(Options{
		OnTrace: func(_ *http.Request, tr Trace) { traces = append(traces, tr) },
		OnError: func(*http.Request, int, error) {},
	}, []Endpoint{
		{Pattern: "/books/{id}", Page: page, Layouts: []Stage{admin(wrapper("<a>", "</a>")), wrapper("<b>", "</b>")},
			Calls: map[string]Call{"Hello": hello},
			Actions: map[string]Action{
				"":     func(*http.Request, url.Values) (any, error) { return nil, nil },
				"edit": func(*http.Request, url.Values) (any, error) { return "a problem", nil },
			}},
		{Pattern: "/api", Layouts: []Stage{admin(wrapper("", ""))}, Handlers: map[string]Handler{
			"GET": func(w http.ResponseWriter, r *http.Request) error { return JSON(w, http.StatusOK, "hello") },
		}},
		{Pattern: "/socket", Handlers: map[string]Handler{
			"GET": func(w http.ResponseWriter, r *http.Request) error {
				_, _, err := http.NewResponseController(w).Hijack()
				if err == nil && len(traces) == 0 {
					t.Error("no trace while the socket is open")
				}
				return err
			},
		}},
	}, Endpoint{Layouts: []Stage{wrapper("", "")}})

	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	for _, test := range []struct {
		method, url string
		header      http.Header
		pattern     string
		status      int
		labels      string
	}{
		{"GET", "/books/1", nil, "/books/{id}", 200, "layout 1|layout 2|load|payment|render"},
		{"HEAD", "/books/1", nil, "/books/{id}", 200, "layout 1|layout 2|load|payment|render"},
		{"GET", "/books/1", http.Header{"Accept-Encoding": {"gzip"}}, "/books/{id}", 200, "layout 1|layout 2|load|payment|render|gzip"},
		{"GET", "/books/broken", nil, "/books/{id}", 500, ""},
		{"POST", "/books/1", form, "/books/{id}", 303, "layout 1|layout 2|action"},
		{"POST", "/books/1?action=edit", form, "/books/{id}", 422, "layout 1|layout 2|action edit|load|payment|render"},
		{"POST", "/books/1", http.Header{callHeader: {"Hello"}}, "/books/{id}", 200, "layout 1|layout 2|call Hello"},
		{"POST", "/books/1", http.Header{callHeader: {"Other"}}, "/books/{id}", 404, "layout 1|layout 2"},
		{"GET", "/api", nil, "/api", 200, "layout 1|handler"},
		{"GET", "/socket", nil, "/socket", 101, ""},
		{"GET", "/nothing", nil, "", 404, ""},
	} {
		for _, isAdmin := range []bool{false, true} {
			traces = nil
			body := ""
			if test.header.Get(callHeader) != "" {
				body = "[]"
			}
			r := httptest.NewRequest(test.method, test.url, strings.NewReader(body))
			for name, value := range test.header {
				r.Header[name] = value
			}
			if isAdmin {
				r.Header.Set("Admin", "1")
			}
			w := socketRecorder{httptest.NewRecorder()}
			h.ServeHTTP(w, r)
			name := test.method + " " + test.url
			if len(traces) != 1 {
				t.Fatalf("%s: %d traces", name, len(traces))
			}
			got := traces[0]
			if got.Pattern != test.pattern || got.Status != test.status || got.Duration <= 0 || got.Start.IsZero() {
				t.Errorf("%s: %+v", name, got)
			}
			if test.labels != "" && traceLabels(got) != test.labels {
				t.Errorf("%s: got %s, want %s", name, traceLabels(got), test.labels)
			}
			header := w.Header().Get("Server-Timing")
			if want := isAdmin && test.pattern != "" && test.pattern != "/socket"; (header != "") != want {
				t.Errorf("%s, admin %v: Server-Timing is %q", name, isAdmin, header)
			}
			if isAdmin && test.status == 303 && !strings.Contains(header, "action;dur=") {
				t.Errorf("%s: no action in %q", name, header)
			}
		}
	}
}

type socketRecorder struct{ *httptest.ResponseRecorder }

func (socketRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, other := net.Pipe()
	other.Close()
	conn.Close()
	return conn, nil, nil
}

// A shared cache must not hand the times of an administrator to others. The
// page itself stays public.
func TestSendTimingIsPrivate(t *testing.T) {
	page := admin(Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		CacheControl(r, Public(time.Minute, time.Minute))
		return markup("hello").Prepare(r, d)
	}})
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{})
	get := func(name, value string) http.Header {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(name, value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Header()
	}
	if got := get("Admin", "1"); got.Get("Cache-Control") != PrivateNoCache || !strings.Contains(got.Get("Server-Timing"), "render;dur=") {
		t.Errorf("administrator: %v", got)
	}
	if got := get("Other", "1"); !strings.HasPrefix(got.Get("Cache-Control"), "public") || got.Get("Server-Timing") != "" {
		t.Errorf("visitor: %v", got)
	}
}

func TestTraceStream(t *testing.T) {
	grace := lateGrace
	lateGrace = time.Millisecond
	t.Cleanup(func() { lateGrace = grace })
	release := make(chan struct{})
	traces := make(chan Trace, 1)
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		later := Go(r, func(ctx context.Context) (string, error) {
			defer Time(ctx, "archive")()
			<-release
			return "done", nil
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			text := func(s string) func(io.Writer) error {
				return func(w io.Writer) error { _, err := io.WriteString(w, s); return err }
			}
			return Await(w, later, text("ready"), text("waiting"), nil)
		}}, nil
	}}
	srv := httptest.NewServer(New(Options{OnTrace: func(_ *http.Request, tr Trace) { traces <- tr }},
		[]Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{admin(documentStage())}}}, Endpoint{}))
	defer srv.Close()
	r, _ := http.NewRequest("GET", srv.URL, nil)
	r.Header.Set("Admin", "1")
	res, err := srv.Client().Do(r) // returns with the first part of the page
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if h := res.Header.Get("Server-Timing"); !strings.Contains(h, "render;dur=") || strings.Contains(h, "late") {
		t.Errorf("first part: %q", h)
	}
	select {
	case tr := <-traces:
		t.Fatalf("trace before the end: %+v", tr)
	default:
	}
	close(release)
	if body, err := io.ReadAll(res.Body); err != nil || !strings.Contains(string(body), "ready") {
		t.Fatalf("%s %v", body, err)
	}
	if got := traceLabels(<-traces); !strings.Contains(got, "|late route/timing_test.go:") || !strings.Contains(got, "|archive") {
		t.Errorf("got %s", got)
	}
}

func documentStage() Stage {
	return Stage{Prepare: func(_ *http.Request, d *Document) (View, error) {
		return View{Render: func(w io.Writer, children render.Children) error {
			_, _ = io.WriteString(w, "<!doctype html><html><head>")
			d.Head(w)
			_, _ = io.WriteString(w, "</head><body>")
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</body></html>")
			return err
		}}, nil
	}}
}

// The times of a live request end when the connection is open, and a source
// still cannot see the values of the request.
func TestTraceLive(t *testing.T) {
	type secret struct{}
	source := NewLive("trace-live", func(ctx context.Context, key string) (string, error) {
		if ctx.Value(secret{}) != nil {
			t.Error("the source sees a value of the request")
		}
		defer Time(ctx, "source")()
		return key, nil
	})
	page := Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		v, err := source.Get(r, "a")
		return View{Render: func(w io.Writer, _ render.Children) error {
			return LiveBlock(w, v, "p", func(w io.Writer) error { _, err := io.WriteString(w, LiveValue(v)); return err })
		}}, err
	}}
	traces := make(chan Trace, 2)
	h := New(Options{OnTrace: func(_ *http.Request, tr Trace) { traces <- tr }}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), secret{}, true)))
	}))
	defer srv.Close()
	r, _ := http.NewRequest("GET", srv.URL+"/?weft-live=stream", nil)
	r.Header.Set(liveHeader, "000000000000:old")
	res, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case tr := <-traces:
		if tr.Status != 200 || !strings.Contains(traceLabels(tr), "source") {
			t.Errorf("got %+v", tr)
		}
	case <-time.After(5 * time.Second):
		t.Error("no trace while the connection is open")
	}
	res.Body.Close()
	srv.Close() // waits for the handler
	if len(traces) != 0 {
		t.Error("a second trace at the end")
	}
}

func TestTimingOff(t *testing.T) {
	t.Setenv("WEFT_DEV", "1") // only a build for weft dev looks at it
	r := httptest.NewRequest("GET", "/", nil)
	SendTiming(r)
	if n := testing.AllocsPerRun(100, func() { Time(r.Context(), "payment")() }); n != 0 {
		t.Errorf("Time makes %v allocations", n)
	}
	w := httptest.NewRecorder()
	New(Options{}, []Endpoint{{Pattern: "/{$}", Page: markup("hello")}}, Endpoint{}).ServeHTTP(w, r)
	if got := w.Header().Get("Server-Timing"); (got != "") != underDev() {
		t.Errorf("Server-Timing is %q", got)
	}
}

func TestTimingUnderDevKeepsCaching(t *testing.T) {
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		CacheControl(r, "public, max-age=60")
		return markup("hello").Prepare(r, d)
	}}
	rt := &router{dev: true}
	w := httptest.NewRecorder()
	rt.serve(w, httptest.NewRequest("GET", "/", nil), &Endpoint{Page: page}, false)
	if w.Header().Get("Cache-Control") != "public, max-age=60" || !strings.HasPrefix(w.Header().Get("Server-Timing"), "total;") {
		t.Errorf("got %v", w.Header())
	}
}

func TestSlowLine(t *testing.T) {
	got := slowLine(httptest.NewRequest("GET", "/books?token=secret", nil), 242*time.Millisecond, []timing.Span{
		{Name: "layout", Detail: "1", Duration: time.Millisecond, Count: 1},
		{Name: "load", Duration: 238 * time.Millisecond, Count: 1},
		{Name: "query", Detail: "app/books.go:19", Duration: 235 * time.Millisecond, Count: 15},
		{Name: "render", Duration: 2 * time.Millisecond, Count: 1},
	})
	if want := "slow: GET /books took 242 ms (load 238 ms, 15x query app/books.go:19 235 ms, render 2 ms)"; got != want {
		t.Errorf("got %s", got)
	}
}

func BenchmarkTrace(b *testing.B) {
	for name, opts := range map[string]Options{"off": {}, "on": {OnTrace: func(*http.Request, Trace) {}}} {
		b.Run(name, func(b *testing.B) {
			h := New(opts, []Endpoint{{Pattern: "/{$}", Page: markup("hello"), Layouts: []Stage{wrapper("<a>", "</a>")}}}, Endpoint{})
			r := httptest.NewRequest("GET", "/", nil)
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(httptest.NewRecorder(), r)
			}
		})
	}
}
