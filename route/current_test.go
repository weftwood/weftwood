package route

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

func currentLayout(navHTML string) Stage {
	return Stage{
		ID:      "root",
		Current: true,
		Prepare: func(_ *http.Request, d *Document) (View, error) {
			return View{
				Metadata: Metadata{Title: "App"},
				Render: func(w io.Writer, children render.Children) error {
					_, _ = io.WriteString(w, "<!doctype html><html><head>")
					if err := d.Head(w); err != nil {
						return err
					}
					_, _ = io.WriteString(w, "</head><body><nav>"+navHTML+"</nav><main>")
					if err := children(w); err != nil {
						return err
					}
					_, err := io.WriteString(w, "</main></body></html>")
					return err
				},
			}, nil
		},
	}
}

func TestCurrentPageAndSection(t *testing.T) {
	nav := `<a data-weft-current="section" href="/">Home</a>` +
		`<a data-weft-current="section" href="/docs">Docs</a>` +
		`<a data-weft-current="" href="/docs/routing">Routing</a>` +
		`<a data-weft-current="" href="/docs/./routing">Dots</a>` +
		`<a data-weft-current="" href="/docs/v1.0">Version</a>` +
		`<a data-weft-current="" href="routing">Relative</a>` +
		`<a data-weft-current="" href="/benchmarks?tab=1&amp;sort=asc#top">Bench</a>` +
		`<a data-weft-current="" href="/trail/">Trail</a>` +
		`<a data-weft-current="section" href="/trail/">TrailSec</a>` +
		`<a data-weft-current="" href="/trail//">DoubleSlash</a>` +
		`<a data-weft-current="" href="/notes/café">Cafe</a>` +
		`<a data-weft-current="" href="/notes/a%2Fb">SlashSeg</a>` +
		`<a data-weft-current="" href="https://other.example/docs">OtherOrigin</a>` +
		`<a data-weft-current="" href="//other.example/docs">ProtoRel</a>` +
		`<a data-weft-current="" href="///other.example/docs">TripleSlash</a>` +
		`<a data-weft-current="" href="///docs">HostDocs</a>` +
		`<a data-weft-current="" href="mailto:hi@example.com">Mail</a>` +
		`<a data-weft-current="" href="http://example.com:80/docs">SameOrigin</a>` +
		`<a data-weft-current="" href="#ZgotmplZ">Blocked</a>` +
		`<a data-weft-current="" href="#sec">HashOnly</a>`

	layout := currentLayout(nav)
	h := New(Options{Navigation: true}, []Endpoint{
		{Pattern: "/{$}", Page: markup("<h1>Home</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/docs", Page: markup("<h1>Docs</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/docs/routing", Page: markup("<h1>Routing</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/docsearch", Page: markup("<h1>Search</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/benchmarks", Page: markup("<h1>Bench</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/trail", Page: markup("<h1>Trail</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/trail/sub", Page: markup("<h1>TrailSub</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/notes/{id}", Page: markup("<h1>Note</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/notes/a/b", Page: markup("<h1>AB</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/docs/{slug...}", Page: markup("<h1>Doc</h1>"), Layouts: []Stage{layout}},
		{Pattern: "/{slug}", Page: markup("<h1>Top</h1>"), Layouts: []Stage{layout}},
	}, Endpoint{
		Layouts:  []Stage{layout},
		NotFound: Boundary{Stage: markup("<h1>404</h1>"), Layouts: 1},
	})

	fetch := func(target string) (int, string, string) {
		t.Helper()
		w := get(t, h, target, nil)
		m := markers(w.Body.String())
		hash := ""
		if len(m) > 0 {
			hash = m[0].hash
		}
		return w.Code, w.Body.String(), hash
	}

	_, homeBody, rootHash := fetch("/")
	if rootHash == "" {
		t.Fatalf("missing layout marker hash in %s", homeBody)
	}

	cases := []struct {
		target string
		status int
		want   []string // substrings that must appear
		absent []string // substrings that must NOT appear
	}{
		{
			"/", 200,
			[]string{`href="/" aria-current="page"`},
			[]string{`href="/docs" aria-current=`, `href="#ZgotmplZ" aria-current=`, `href="#sec" aria-current=`},
		},
		{
			"/docs", 200,
			[]string{
				`href="/docs" aria-current="page"`,
				`href="http://example.com:80/docs" aria-current="page"`,
			},
			[]string{
				`href="/" aria-current=`,
				`href="/docs/routing" aria-current=`,
				`href="https://other.example/docs" aria-current=`,
				`href="//other.example/docs" aria-current=`,
				`href="///other.example/docs" aria-current=`,
				`href="///docs" aria-current=`,
				`href="mailto:hi@example.com" aria-current=`,
			},
		},
		{
			"/docs/routing", 200,
			[]string{
				`href="/docs" aria-current="true"`,
				`href="/docs/routing" aria-current="page"`,
				`href="/docs/./routing" aria-current="page"`,
				`href="routing" aria-current="page"`,
			},
			[]string{`href="/" aria-current=`},
		},
		{"/docs/v1.0", 200, []string{`href="/docs" aria-current="true"`, `href="/docs/v1.0" aria-current="page"`}, nil},
		{
			"/docsearch", 200,
			nil,
			[]string{`aria-current=`},
		},
		{
			"/benchmarks?other=2", 200,
			[]string{`href="/benchmarks?tab=1&amp;sort=asc#top" aria-current="page"`},
			[]string{`href="/docs" aria-current=`},
		},
		{
			"/trail", 200,
			[]string{
				`data-weft-current="" href="/trail/" aria-current="page"`,
				`data-weft-current="section" href="/trail/" aria-current="page"`,
			},
			[]string{`href="/trail//" aria-current=`},
		},
		{
			"/trail/sub", 200,
			[]string{`data-weft-current="section" href="/trail/" aria-current="true"`},
			[]string{`data-weft-current="" href="/trail/" aria-current=`},
		},
		{
			"/notes/caf%C3%A9", 200,
			[]string{`href="/notes/café" aria-current="page"`},
			nil,
		},
		{
			"/notes/caf%c3%a9", 200,
			[]string{`href="/notes/café" aria-current="page"`},
			nil,
		},
		{
			"/notes/a%2fb", 200,
			[]string{`href="/notes/a%2Fb" aria-current="page"`},
			nil,
		},
		{
			"/notes/a/b", 200,
			nil,
			[]string{`href="/notes/a%2Fb" aria-current=`},
		},
		{
			"/docs%2Frouting", 200,
			nil,
			[]string{`href="/docs" aria-current=`},
		},
		{
			"/docs/caf%C3%A9", 200,
			[]string{`href="/docs" aria-current="true"`},
			nil,
		},
		{
			"/missing/page", 404,
			nil,
			[]string{`aria-current=`},
		},
		{
			"/docs/missing/not-found-here", 200, // catch-all matches /docs/{slug...}
			[]string{`href="/docs" aria-current="true"`},
			nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			code, body, hash := fetch(tc.target)
			if code != tc.status {
				t.Fatalf("status %d, want %d", code, tc.status)
			}
			if hash != rootHash {
				t.Errorf("layout hash changed on %s: got %s, want %s", tc.target, hash, rootHash)
			}
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("%s: missing %q in:\n%s", tc.target, w, body)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(body, a) {
					t.Errorf("%s: unexpected %q in:\n%s", tc.target, a, body)
				}
			}
		})
	}

	// Prefetch response must be byte-for-byte identical to a normal GET.
	normal := get(t, h, "/docs/routing", nil)
	prefetch := get(t, h, "/docs/routing", http.Header{"Weft-Nav": {"prefetch"}})
	if prefetch.Code != 200 || prefetch.Body.String() != normal.Body.String() ||
		prefetch.Header().Get("ETag") != normal.Header().Get("ETag") {
		t.Errorf("prefetch differed from GET: code=%d etag=%q vs %q", prefetch.Code, prefetch.Header().Get("ETag"), normal.Header().Get("ETag"))
	}
}

func TestCurrent404BoundaryAnd422Form(t *testing.T) {
	layout := currentLayout(`<a data-weft-current="" href="/form">Form</a><a data-weft-current="section" href="/docs">Docs</a>`)
	h := New(Options{Navigation: true}, []Endpoint{
		{
			Pattern: "/form",
			Layouts: []Stage{layout},
			Page:    markup("<h1>Form</h1>"),
			Actions: map[string]Action{
				"save": func(*http.Request, url.Values) (any, error) {
					return "invalid", nil // non-nil state triggers 422 re-render
				},
			},
		},
		{
			Pattern: "/docs/missing",
			Layouts: []Stage{layout},
			Page: Stage{Prepare: func(*http.Request, *Document) (View, error) {
				return View{}, NotFound()
			}},
			NotFound: Boundary{Stage: markup("<h1>Missing</h1>"), Layouts: 1},
		},
	}, Endpoint{
		Layouts:  []Stage{layout},
		NotFound: Boundary{Stage: markup("<h1>Root 404</h1>"), Layouts: 1},
	})

	// 404 from loader must NOT mark /docs as current.
	nf := get(t, h, "/docs/missing", nil)
	if nf.Code != 404 || strings.Contains(nf.Body.String(), "aria-current=") {
		t.Errorf("404 boundary: code=%d body=%s", nf.Code, nf.Body.String())
	}

	// 422 form re-render MUST mark /form as aria-current="page" and keep the same layout hash.
	getHash := markers(get(t, h, "/form", nil).Body.String())[0].hash
	r := httptest.NewRequest(http.MethodPost, "http://example.com/form?action=save", strings.NewReader("name=x"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 422 {
		t.Fatalf("422 form: got status %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `href="/form" aria-current="page"`) {
		t.Errorf("422 missing aria-current: %s", w.Body.String())
	}
	if postHash := markers(w.Body.String())[0].hash; postHash != getHash {
		t.Errorf("422 changed layout hash: %s vs %s", postHash, getHash)
	}
}

func TestCurrentStreamedLateSection(t *testing.T) {
	oldGrace := lateGrace
	lateGrace = 10 * time.Millisecond
	t.Cleanup(func() { lateGrace = oldGrace })

	layout := currentLayout(`<a data-weft-current="" href="/slow">Slow</a>`)
	release := make(chan struct{})
	page := Stage{
		Current: true,
		Prepare: func(r *http.Request, _ *Document) (View, error) {
			later := Go(r, func(ctx context.Context) (string, error) {
				<-release
				return "/slow", nil
			})
			return View{Render: func(w io.Writer, _ render.Children) error {
				return Await(w, later,
					func(w io.Writer) error {
						_, err := io.WriteString(w, `<a data-weft-current="" href="`+AwaitValue(later)+`">Late</a>`)
						return err
					},
					func(w io.Writer) error {
						_, err := io.WriteString(w, `<a data-weft-current="" href="/slow">Pending</a>`)
						return err
					},
					nil,
				)
			}}, nil
		},
	}
	h := New(Options{Navigation: true}, []Endpoint{{Pattern: "/slow", Layouts: []Stage{layout}, Page: page}}, Endpoint{})

	go func() {
		time.Sleep(40 * time.Millisecond)
		close(release)
	}()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com/slow", nil))
	if rec.Header().Get("Weft-Late") != "1" {
		t.Fatalf("expected streamed response, headers: %v", rec.Header())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`href="/slow" aria-current="page">Slow</a>`,
		`href="/slow" aria-current="page">Pending</a>`,
		`href="/slow" aria-current="page">Late</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("streamed body missing %q:\n%s", want, body)
		}
	}
}

func TestCurrentLiveBlock(t *testing.T) {
	oldGap := liveGap
	liveGap = 5 * time.Millisecond
	t.Cleanup(func() { liveGap = oldGap })

	val := "v1"
	src := NewLive("cur-live-test", func(context.Context, struct{}) (string, error) {
		return val, nil
	})
	page := Stage{
		Live:    true,
		Current: true,
		Prepare: func(r *http.Request, _ *Document) (View, error) {
			l, err := src.Get(r, struct{}{})
			return View{Render: func(w io.Writer, _ render.Children) error {
				return LiveBlock(w, l, "p:1", func(w io.Writer) error {
					v := LiveValue(l)
					_, err := io.WriteString(w, `<a data-weft-current="" href="/live">`+v+`</a><a data-weft-current="" href="/other">Other</a>`)
					return err
				})
			}}, err
		},
	}
	h := New(Options{Navigation: true}, []Endpoint{{Pattern: "/live", Page: page}}, Endpoint{})

	// Initial render resolves aria-current inside the live block.
	init := get(t, h, "/live", nil).Body.String()
	if !strings.Contains(init, `href="/live" aria-current="page">v1</a>`) || strings.Contains(init, `href="/other" aria-current=`) {
		t.Fatalf("initial live render: %s", init)
	}

	// Live SSE update resolves aria-current for the page URL as well.
	val = "v2"
	r := httptest.NewRequest(http.MethodGet, "http://example.com/live?weft-live=once", nil)
	r.Header.Set(liveHeader, "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	sse := w.Body.String()
	if !strings.Contains(sse, `href=\"/live\" aria-current=\"page\">v2</a>`) || strings.Contains(sse, `href=\"/other\" aria-current=`) {
		t.Fatalf("live SSE update: %s", sse)
	}
}

func TestCurrentMarkerSafety(t *testing.T) {
	// User-controlled text, attributes, and island wire JSON must never be
	// mistaken for compiler-emitted weft:current markers.
	spoof := ` data-weft-current="" href="/docs" data-weft-current="section" href="/docs"`
	page := Stage{
		Current: true,
		Prepare: func(*http.Request, *Document) (View, error) {
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, _ = io.WriteString(w, `<p title="`)
				_ = render.Text(w, spoof)
				_, _ = io.WriteString(w, `">`)
				_ = render.Text(w, spoof)
				_, _ = io.WriteString(w, `</p>`)
				type dto struct{ Note string }
				state, err := render.WireState(dto{Note: spoof})
				if err != nil {
					return err
				}
				if err := render.IslandOpen(w, "div", "Card", render.OnLoad, state); err != nil {
					return err
				}
				_, err = io.WriteString(w, `</div><a data-weft-current="" href="/docs">Real</a>`)
				return err
			}}, nil
		},
	}
	h := New(Options{}, []Endpoint{{Pattern: "/docs", Page: page}}, Endpoint{})
	body := get(t, h, "/docs", nil).Body.String()
	if n := strings.Count(body, `aria-current="page"`); n != 1 {
		t.Fatalf("got %d aria-current markers, want 1 (only the real link):\n%s", n, body)
	}
	if !strings.Contains(body, `<a data-weft-current="" href="/docs" aria-current="page">Real</a>`) {
		t.Fatalf("real link not marked:\n%s", body)
	}
}

func TestCurrentUntouchedWhenStageUnused(t *testing.T) {
	// Pages whose stages do not set Current: true skip scanning completely.
	page := markup(`<a data-weft-current="" href="/docs">Manual</a>`)
	h := New(Options{}, []Endpoint{{Pattern: "/docs", Page: page}}, Endpoint{})
	body := get(t, h, "/docs", nil).Body.String()
	if strings.Contains(body, "aria-current=") {
		t.Fatalf("stage without Current: true was modified: %s", body)
	}
}

func BenchmarkMarkCurrent(b *testing.B) {
	page := []byte("<html><body><nav>")
	for i := range 60 {
		page = fmt.Appendf(page, `<li><a class="item" data-weft-current="" href="/docs/guide-%d">Guide</a></li>`, i)
	}
	page = append(page, "</nav>"+strings.Repeat("<p>Text of the guide.</p>\n", 1000)...)
	rb := &renderBuf{hasher: sha256.New()}
	var req request
	req.init(&router{}, httptest.NewRequest(http.MethodGet, "/docs/guide-30", nil), rb)
	b.ReportAllocs()
	for b.Loop() {
		req.buf.Reset()
		req.buf.Write(page)
		req.markCurrent(req.buf)
	}
}
