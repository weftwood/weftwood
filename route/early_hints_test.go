package route

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/render"
)

var hintAssets = assets.FromFS(fstest.MapFS{"manifest.json": {Data: []byte(`{
	"entries": {
		"app": "/assets/app-A.js",
		"weft-route-live": "/assets/live-A.js",
		"weft-route-rows": "/assets/rows-A.js",
		"weft-route-calc": "/assets/calc-A.js",
		"weft-route-style": "/assets/vars-A.js",
		"weft-route-nav": "/assets/nav-A.js",
		"weft-route-start": "/assets/start-A.js",
		"style": "/assets/style-A.css"
	},
	"preloads": {"app": ["/assets/dep-B.js"]},
	"styles": {"style": "/assets/style-A.css"}
}`)}})

// hintPage is a page whose load waits on release, so a test can see whether a
// 103 arrived before the loader finished.
func hintPage(release <-chan struct{}, miss *strings.Builder) Stage {
	return Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
		select {
		case <-release:
		case <-time.After(10 * time.Second):
			miss.WriteString("load finished before any 103 response")
		}
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, "<main>hello</main>")
			return err
		}}, nil
	}}
}

func hintHandler(t *testing.T, opts Options) *httptest.Server {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return httptest.NewServer(New(opts, []Endpoint{{
		Pattern: "/{$}",
		Page: Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := io.WriteString(w, "<main>ok</main>")
				return err
			}}, nil
		}},
	}}, Endpoint{}))
}

// trace1xx collects the 1xx responses a client sees, in order.
type trace1xx struct {
	mu     sync.Mutex
	codes  []int
	links  []http.Header
	got1xx chan struct{}
	once   sync.Once
}

func (tr *trace1xx) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{Got1xxResponse: func(code int, h textproto.MIMEHeader) error {
		tr.mu.Lock()
		tr.codes = append(tr.codes, code)
		hh := http.Header{}
		for k, vs := range h {
			hh[k] = append([]string(nil), vs...)
		}
		tr.links = append(tr.links, hh)
		tr.mu.Unlock()
		tr.once.Do(func() { close(tr.got1xx) })
		return nil
	}}
}

func (tr *trace1xx) early() []http.Header {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.links)
}

func doTrace(t *testing.T, url string, tr *trace1xx, mutate func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(req)
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), tr.trace()))
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestEarlyHintsBeforeLoad(t *testing.T) {
	var miss strings.Builder
	tr := &trace1xx{got1xx: make(chan struct{})}
	page := hintPage(tr.got1xx, &miss)
	srv := httptest.NewServer(New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{}))
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), tr.trace()))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if miss.Len() != 0 {
		t.Fatal(miss.String())
	}
	want := []string{
		"</assets/style-A.css>; rel=preload; as=style",
		"</assets/dep-B.js>; rel=modulepreload",
		"</assets/app-A.js>; rel=modulepreload",
		"</assets/start-A.js>; rel=modulepreload",
	}
	early := tr.early()
	if len(early) != 1 || tr.codes[0] != http.StatusEarlyHints {
		t.Fatalf("got %d 1xx responses (%v), want one 103", len(early), tr.codes)
	}
	if got := early[0]["Link"]; !slices.Equal(got, want) {
		t.Errorf("Link headers = %q, want %q", got, want)
	}
	if got := resp.Header.Get("Link"); got != "" {
		t.Errorf("the 200 response carries Link %q", got)
	}
	if !strings.Contains(string(body), "<main>hello</main>") {
		t.Errorf("body = %q", body)
	}
}

func TestEarlyHintsAllEntries(t *testing.T) {
	page := Stage{Entry: "app", Live: true, Rows: true, Calc: true, Style: true,
		Prepare: func(*http.Request, *Document) (View, error) {
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := io.WriteString(w, "hi")
				return err
			}}, nil
		}}
	tr := &trace1xx{got1xx: make(chan struct{})}
	srv := httptest.NewServer(New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"},
		Navigation: true, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{}))
	defer srv.Close()

	resp := doTrace(t, srv.URL+"/", tr, nil)
	if got := resp.Header.Get("Link"); got != "" {
		t.Errorf("the 200 response carries Link %q", got)
	}
	want := []string{
		"</assets/style-A.css>; rel=preload; as=style",
		"</assets/dep-B.js>; rel=modulepreload",
		"</assets/app-A.js>; rel=modulepreload",
		"</assets/live-A.js>; rel=modulepreload",
		"</assets/rows-A.js>; rel=modulepreload",
		"</assets/calc-A.js>; rel=modulepreload",
		"</assets/vars-A.js>; rel=modulepreload",
		"</assets/nav-A.js>; rel=modulepreload",
	}
	early := tr.early()
	if len(early) != 1 || tr.codes[0] != http.StatusEarlyHints {
		t.Fatalf("got %d 1xx responses (%v), want one 103", len(early), tr.codes)
	}
	if got := early[0]["Link"]; !slices.Equal(got, want) {
		t.Errorf("Link headers = %q, want %q", got, want)
	}
}

func TestEarlyHintsOffByDefault(t *testing.T) {
	tr := &trace1xx{got1xx: make(chan struct{})}
	srv := hintHandler(t, Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}})
	defer srv.Close()
	doTrace(t, srv.URL+"/", tr, nil)
	if len(tr.early()) != 0 {
		t.Errorf("EarlyHints=false sent %d 1xx responses", len(tr.early()))
	}
}

func TestEarlyHintsSkips(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opts   Options
		page   Stage
		url    string
		method string
		header string
		value  string
	}{
		{"Weft-Nav", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/", http.MethodGet, "Weft-Nav", "1"},
		{"If-None-Match", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/", http.MethodGet, "If-None-Match", `"abc"`},
		{"HEAD", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/", http.MethodHead, "", ""},
		{"POST", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/", http.MethodPost, "", ""},
		{"unmatched", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/missing", http.MethodGet, "", ""},
		{"route.weft handler", Options{Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true},
			Stage{Entry: "app"}, "/api", http.MethodGet, "", ""},
		{"no assets", Options{EarlyHints: true}, Stage{Entry: "app"}, "/", http.MethodGet, "", ""},
		{"no resolved assets", Options{Assets: hintAssets, EarlyHints: true}, Stage{}, "/", http.MethodGet, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &trace1xx{got1xx: make(chan struct{})}
			endpoints := []Endpoint{{Pattern: "/{$}", Page: tc.page, Actions: map[string]Action{
				"": func(*http.Request, url.Values) (any, error) {
					return nil, Redirect("/", http.StatusSeeOther)
				},
			}}}
			if tc.name == "route.weft handler" {
				endpoints = append(endpoints, Endpoint{Pattern: "/api", Handlers: map[string]Handler{
					http.MethodGet: func(w http.ResponseWriter, _ *http.Request) error {
						_, err := io.WriteString(w, "ok")
						return err
					},
				}})
			}
			opts := tc.opts
			opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
			srv := httptest.NewServer(New(opts, endpoints, Endpoint{}))
			defer srv.Close()
			mutate := func(req *http.Request) {
				req.Method = tc.method
				if tc.header != "" {
					req.Header.Set(tc.header, tc.value)
				}
			}
			doTrace(t, srv.URL+tc.url, tr, mutate)
			if len(tr.early()) != 0 {
				t.Errorf("sent %d 1xx responses, want none", len(tr.early()))
			}
		})
	}
}

func TestEarlyHintsNoLeakOnError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"redirect", Redirect("/next", 303), 303},
		{"not found", NotFound(), 404},
		{"error", errors.New("boom"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
				return View{}, tc.err
			}}
			tr := &trace1xx{got1xx: make(chan struct{})}
			srv := httptest.NewServer(New(Options{
				Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
				Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{}))
			defer srv.Close()
			resp := doTrace(t, srv.URL+"/", tr, nil)
			if len(tr.early()) != 1 {
				t.Errorf("got %d 1xx responses, want 1 before load failed", len(tr.early()))
			}
			if resp.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if got := resp.Header.Get("Link"); strings.Contains(got, "modulepreload") || strings.Contains(got, "as=style") {
				t.Errorf("the final %d response carries preload Link %q", tc.status, got)
			}
		})
	}
}

func TestEarlyHintsSecureHeaders(t *testing.T) {
	tr := &trace1xx{got1xx: make(chan struct{})}
	var miss strings.Builder
	handler := SecureHeaders(New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: hintPage(tr.got1xx, &miss)}}, Endpoint{}),
		SecureHeadersOptions{ContentSecurityPolicy: "default-src 'self'"})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	resp := doTrace(t, srv.URL+"/", tr, nil)
	if miss.Len() != 0 {
		t.Fatal(miss.String())
	}
	if len(tr.early()) != 1 {
		t.Fatalf("got %d 1xx responses, want 1", len(tr.early()))
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != "default-src 'self'" {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
}

func TestEarlyHintsKeepsOuterLink(t *testing.T) {
	tr := &trace1xx{got1xx: make(chan struct{})}
	router := New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, "hi")
			return err
		}}, nil
	}}}}, Endpoint{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", "</api>; rel=alternate")
		router.ServeHTTP(w, r)
	}))
	defer srv.Close()

	resp := doTrace(t, srv.URL+"/", tr, nil)
	if len(tr.early()) != 1 {
		t.Fatalf("got %d 1xx responses, want 1", len(tr.early()))
	}
	if got := earlyLink(tr); !slices.Contains(got, "</assets/app-A.js>; rel=modulepreload") {
		t.Errorf("the 103 response carries Link %q", got)
	}
	if got := resp.Header.Get("Link"); got != "</api>; rel=alternate" {
		t.Errorf("the final response carries Link %q, want %q", got, "</api>; rel=alternate")
	}
}

func earlyLink(tr *trace1xx) []string {
	early := tr.early()
	if len(early) == 0 {
		return nil
	}
	return early[0]["Link"]
}

// statusWriter records every WriteHeader code, so a test can see whether a 103
// was sent on a protocol that ResponseRecorder would hide.
type statusWriter struct {
	header http.Header
	codes  []int
	body   bytes.Buffer
}

func (w *statusWriter) Header() http.Header         { return w.header }
func (w *statusWriter) Write(p []byte) (int, error) { return w.body.Write(p) }
func (w *statusWriter) WriteHeader(code int)        { w.codes = append(w.codes, code) }

func TestEarlyHintsHTTP10(t *testing.T) {
	router := New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, "<main>hello</main>")
			return err
		}}, nil
	}}}}, Endpoint{})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.ProtoMajor, req.ProtoMinor = 1, 0
	w := &statusWriter{header: make(http.Header)}
	router.ServeHTTP(w, req)
	if slices.Contains(w.codes, http.StatusEarlyHints) {
		t.Errorf("HTTP/1.0 got codes %v, want no 103", w.codes)
	}
	if !slices.Contains(w.codes, http.StatusOK) {
		t.Errorf("HTTP/1.0 got codes %v, want a 200", w.codes)
	}
	if !strings.Contains(w.body.String(), "<main>hello</main>") {
		t.Errorf("body = %q", w.body.String())
	}
}

// TestEarlyHintsOnlyLinkHeader checks that the 103 response carries only the
// preload Link headers, while the final response keeps every header outer
// middleware set before the router ran.
func TestEarlyHintsOnlyLinkHeader(t *testing.T) {
	want := []string{
		"</assets/style-A.css>; rel=preload; as=style",
		"</assets/dep-B.js>; rel=modulepreload",
		"</assets/app-A.js>; rel=modulepreload",
		"</assets/start-A.js>; rel=modulepreload",
	}
	router := New(Options{
		Assets: hintAssets, Styles: []string{"style"}, Scripts: []string{"app"}, EarlyHints: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, []Endpoint{{Pattern: "/{$}", Page: Stage{Entry: "app", Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, "<main>hi</main>")
			return err
		}}, nil
	}}}}, Endpoint{})
	outer := func(w http.ResponseWriter) {
		w.Header().Set("Set-Cookie", "sid=secret; Path=/")
		w.Header().Set("X-Request-Id", "req-123")
		w.Header().Set("Vary", "Accept-Language")
		w.Header().Set("Link", "</api>; rel=alternate")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outer(w)
		router.ServeHTTP(w, r)
	}))
	defer srv.Close()

	tr := &trace1xx{got1xx: make(chan struct{})}
	resp := doTrace(t, srv.URL+"/", tr, nil)
	early := tr.early()
	if len(early) != 1 {
		t.Fatalf("got %d 1xx responses, want 1", len(early))
	}
	if len(early[0]) != 1 {
		t.Errorf("the 103 response has headers %v, want only Link", early[0])
	}
	if got := early[0]["Link"]; !slices.Equal(got, want) {
		t.Errorf("the 103 response carries Link %q, want %q", got, want)
	}
	for _, key := range []string{"Set-Cookie", "X-Request-Id", "Vary"} {
		if got := early[0].Get(key); got != "" {
			t.Errorf("the 103 response leaks %s: %q", key, got)
		}
	}
	if slices.Contains(early[0]["Link"], "</api>; rel=alternate") {
		t.Errorf("the 103 response leaks the outer Link")
	}
	if got, want := resp.Header.Get("Set-Cookie"), "sid=secret; Path=/"; got != want {
		t.Errorf("the final response carries Set-Cookie %q, want %q", got, want)
	}
	if got, want := resp.Header.Get("X-Request-Id"), "req-123"; got != want {
		t.Errorf("the final response carries X-Request-Id %q, want %q", got, want)
	}
	if got, want := resp.Header.Get("Link"), "</api>; rel=alternate"; got != want {
		t.Errorf("the final response carries Link %q, want %q", got, want)
	}
	for _, l := range want {
		if slices.Contains(resp.Header.Values("Link"), l) {
			t.Errorf("the final response leaks the 103 preload link %q", l)
		}
	}

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(string(raw), "\r\n\r\n")
	if len(blocks) < 2 {
		t.Fatalf("raw response has %d blocks: %q", len(blocks), raw)
	}
	lines := strings.Split(blocks[0], "\r\n")
	if lines[0] != "HTTP/1.1 103 Early Hints" {
		t.Fatalf("first raw block starts with %q, want the 103 line", lines[0])
	}
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "Link: ") {
			t.Errorf("the raw 103 block carries a non-Link header: %q", line)
		}
	}
	if got := strings.SplitN(blocks[1], "\r\n", 2)[0]; got != "HTTP/1.1 200 OK" {
		t.Errorf("second raw block starts with %q, want the 200 line", got)
	}
	if !strings.Contains(blocks[1], "Set-Cookie: sid=secret; Path=/") {
		t.Errorf("the raw 200 block lacks Set-Cookie: %q", blocks[1])
	}
	if !strings.Contains(blocks[1], "X-Request-Id: req-123") {
		t.Errorf("the raw 200 block lacks X-Request-Id: %q", blocks[1])
	}
}
