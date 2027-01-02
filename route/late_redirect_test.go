package route

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

type lateFunc = func(context.Context) (string, error)

func text(s string) func(io.Writer) error {
	return func(w io.Writer) error { _, err := io.WriteString(w, s); return err }
}

func awaitText(w io.Writer, l Later[string]) error {
	return Await(w, l, func(w io.Writer) error { return text("[" + AwaitValue(l) + "]")(w) }, text("PENDING"), text("FAILED"))
}

// latePage renders what load starts.
func latePage(load func(r *http.Request) func(io.Writer) error) Stage {
	return Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		show := load(r)
		return View{Render: func(w io.Writer, _ render.Children) error { return show(w) }}, nil
	}}
}

// after returns a late function that waits for gate. A nil gate never opens.
func after(gate <-chan struct{}, value string, err error) lateFunc {
	return func(ctx context.Context) (string, error) {
		select {
		case <-gate:
			return value, err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func opened() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

var login = Redirect("/login?next=%2F", http.StatusSeeOther)

func noErrors(t *testing.T) Options {
	return Options{Navigation: true, OnError: func(_ *http.Request, status int, err error) { t.Errorf("reported %d: %v", status, err) }}
}

func lateHandler(opts Options, page Stage, layouts ...Stage) http.Handler {
	return New(opts, []Endpoint{{
		Pattern: "/shop/cart", Page: page, Layouts: append([]Stage{docLayout()}, layouts...),
		Actions: map[string]Action{"": func(*http.Request, url.Values) (any, error) { return "again", nil }},
	}}, Endpoint{})
}

// Before the headers are sent, the answer is the one that load gives.
func TestLateRedirectBeforeHeaders(t *testing.T) {
	requests := map[string]func() *http.Request{
		"in time": func() *http.Request { return httptest.NewRequest("GET", "/shop/cart", nil) },
		"wait":    func() *http.Request { return httptest.NewRequest("GET", "/shop/cart?weft-late=wait", nil) },
		"head":    func() *http.Request { return httptest.NewRequest("HEAD", "/shop/cart", nil) },
		"form": func() *http.Request {
			r := httptest.NewRequest("POST", "/shop/cart", strings.NewReader("a=b"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return r
		},
		"prefetch": func() *http.Request {
			r := httptest.NewRequest("GET", "/shop/cart", nil)
			r.Header.Set("Weft-Nav", "prefetch")
			return r
		},
	}
	targets := map[string]error{
		"local":      login,
		"relative":   Redirect("login?a=1&b=%22", http.StatusFound),
		"other site": Redirect("https://login.example/?a=1", http.StatusTemporaryRedirect),
		"wrapped":    fmt.Errorf("cart: %w", login),
		"non-ASCII":  Redirect("/für;a,b", http.StatusSeeOther),
		"refused":    Redirect("//evil.example", http.StatusSeeOther),
	}
	for name, request := range requests {
		for kind, target := range targets {
			t.Run(name+"/"+kind, func(t *testing.T) {
				answer := func(late bool) *httptest.ResponseRecorder {
					page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
						SetCookie(r, &http.Cookie{Name: "seen", Value: "1"})
						Header(r).Set("X-Shop", "yes")
						Flash(r, "info", "Please sign in.")
						if !late {
							return View{}, target
						}
						l := Go(r, after(opened(), "", target))
						return View{Render: func(w io.Writer, _ render.Children) error { return awaitText(w, l) }}, nil
					}}
					opts := noErrors(t)
					if kind == "refused" {
						opts.OnError = func(*http.Request, int, error) {}
					}
					w := httptest.NewRecorder()
					lateHandler(opts, page).ServeHTTP(w, request())
					return w
				}
				got, want := answer(true), answer(false)
				if kind == "refused" {
					if got.Header().Get("Location") != "" || got.Code >= 300 && got.Code < 400 {
						t.Fatalf("redirects to an address that Redirect refuses: %d %v", got.Code, got.Header())
					}
					return
				}
				if got.Code != want.Code || got.Body.String() != want.Body.String() || fmt.Sprint(got.Header()) != fmt.Sprint(want.Header()) {
					t.Errorf("got  %d %v %q\nwant %d %v %q", got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
				}
				if got.Header().Get("X-Shop") != "yes" || len(got.Header()["Set-Cookie"]) != 2 {
					t.Errorf("headers and cookies are gone: %v", got.Header())
				}
			})
		}
	}
}

// What is sent once the shell is out, and nothing after it but the end.
func streamed(t *testing.T, h http.Handler, gate chan struct{}) (shell, rest string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/shop/cart")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	shell = readUntil(t, res.Body, shellEnd)
	close(gate)
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return shell, string(b)
}

func leaveFor(id, to string) string {
	return `<noscript for="` + id + `" title="` + to + `"><meta http-equiv="refresh" content="0;url=` + to +
		`"></noscript><weft-late for="` + id + `"></weft-late></body></html>`
}

var startMark = regexp.MustCompile(`<\?start name="([^"]+)">`)

func TestLateRedirectAddressInStream(t *testing.T) {
	for address, want := range map[string]string{
		`/login?a="x"&b=<script>`:       `/login?a=&#34;x&#34;&amp;b=&lt;script&gt;`,
		`/a;b,c?d='e'`:                  `/a;b,c?d=&#39;e&#39;`,
		`login`:                         `/shop/login`,
		`../login#top`:                  `/login#top`,
		`/für`:                          `/f%c3%bcr`,
		`https://login.example/?a=1&b=`: `https://login.example/?a=1&amp;b=`,
	} {
		t.Run(address, func(t *testing.T) {
			gate := make(chan struct{})
			target := Redirect(address, http.StatusSeeOther)
			page := latePage(func(r *http.Request) func(io.Writer) error {
				l := Go(r, after(gate, "", fmt.Errorf("cart: %w", target)))
				return func(w io.Writer) error { return awaitText(w, l) }
			})
			shell, rest := streamed(t, lateHandler(noErrors(t), page), gate)
			id := startMark.FindStringSubmatch(shell)
			if id == nil || rest != leaveFor(id[1], want) {
				t.Errorf("got %s", rest)
			}
		})
	}
	for _, address := range []string{"javascript:alert(1)", "//evil.example", "/a b", `/\evil.example`, "/a\nb", ""} {
		gate := make(chan struct{})
		var reported atomic.Int32
		page := latePage(func(r *http.Request) func(io.Writer) error {
			l := Go(r, after(gate, "", Redirect(address, http.StatusSeeOther)))
			return func(w io.Writer) error { return awaitText(w, l) }
		})
		_, rest := streamed(t, lateHandler(Options{OnError: func(*http.Request, int, error) { reported.Add(1) }}, page), gate)
		if strings.Contains(rest, "refresh") || !strings.Contains(rest, "FAILED") || reported.Load() != 1 {
			t.Errorf("%q: %d reported, %s", address, reported.Load(), rest)
		}
	}
}

// The places where a redirect can be awaited, or not.
func TestLateRedirectPlaces(t *testing.T) {
	never := after(nil, "", nil)
	type show = func(io.Writer) error
	nest := func(outer, inner Later[string]) show {
		return func(w io.Writer) error {
			return Await(w, outer, func(w io.Writer) error { return awaitText(w, inner) }, text("PENDING"), nil)
		}
	}
	cases := []struct {
		name  string
		stays bool
		load  func(r *http.Request, gate chan struct{}) show
	}{
		{"inside another await", false, func(r *http.Request, gate chan struct{}) show {
			return nest(Go(r, after(gate, "", nil)), Go(r, after(opened(), "", login)))
		}},
		{"after another await", false, func(r *http.Request, gate chan struct{}) show {
			next := make(chan struct{})
			// The first try of a page that waits can render pending markup too.
			open := sync.OnceFunc(func() { close(next) })
			inner := Go(r, after(next, "", login))
			outer := Go(r, after(gate, "", nil))
			if r.URL.RawQuery != "" {
				open() // pending markup need not be rendered then
			}
			return func(w io.Writer) error {
				return Await(w, outer, func(w io.Writer) error {
					return Await(w, inner, nil, func(w io.Writer) error { open(); return nil }, text("FAILED"))
				}, nil, nil)
			}
		}},
		{"twice", false, func(r *http.Request, gate chan struct{}) show {
			l := Go(r, after(gate, "", login))
			return func(w io.Writer) error { return errors.Join(awaitText(w, l), awaitText(w, l)) }
		}},
		{"others still run", false, func(r *http.Request, gate chan struct{}) show {
			a, l := Go(r, never), Go(r, after(gate, "", login))
			return func(w io.Writer) error { return errors.Join(awaitText(w, a), awaitText(w, l)) }
		}},
		{"in pending", false, func(r *http.Request, gate chan struct{}) show {
			outer, inner := Go(r, never), Go(r, after(gate, "", login))
			return func(w io.Writer) error {
				return Await(w, outer, text(""), func(w io.Writer) error { return awaitText(w, inner) }, nil)
			}
		}},
		{"not awaited", true, func(r *http.Request, gate chan struct{}) show {
			_ = Go(r, after(opened(), "", login))
			l := Go(r, after(gate, "ok", nil))
			return func(w io.Writer) error { return awaitText(w, l) }
		}},
		{"in pending that was replaced", true, func(r *http.Request, gate chan struct{}) show {
			next := make(chan struct{})
			outer, inner := Go(r, after(gate, "", nil)), Go(r, after(next, "", login))
			return func(w io.Writer) error {
				return Await(w, outer, func(w io.Writer) error { defer close(next); return text("[ok]")(w) },
					func(w io.Writer) error { return awaitText(w, inner) }, nil)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Buffered, as for a browser without scripts.
			gate := opened()
			w := httptest.NewRecorder()
			page := latePage(func(r *http.Request) func(io.Writer) error { return tc.load(r, gate) })
			lateHandler(noErrors(t), page).ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart?weft-late=wait", nil))
			if to := w.Header().Get("Location"); tc.stays != (to == "") || tc.stays != (w.Code == 200) || tc.stays != strings.Contains(w.Body.String(), "[ok]") {
				t.Errorf("buffered: %d to %q: %s", w.Code, to, w.Body)
			}

			gate = make(chan struct{})
			shell, rest := streamed(t, lateHandler(noErrors(t), page), gate)
			if tc.stays {
				if strings.Contains(rest, "refresh") || !strings.Contains(rest, "[ok]") {
					t.Errorf("streamed: %s", rest)
				}
				return
			}
			tail := rest[strings.Index(rest, "<noscript"):]
			known := false
			for _, id := range startMark.FindAllStringSubmatch(shell+rest, -1) {
				known = known || tail == leaveFor(id[1], "/login?next=%2F")
			}
			if !known || strings.Contains(rest, "FAILED") || strings.Count(rest, "refresh") != 1 {
				t.Errorf("streamed: %s\nafter %s", rest, shell)
			}
		})
	}
}

// The first redirect that settles counts, wherever it is on the page.
func TestLateRedirectFirstCounts(t *testing.T) {
	for _, query := range []string{"", "?weft-late=wait"} {
		for _, early := range []bool{true, false} {
			page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				second := make(chan struct{})
				a := Go(r, after(second, "", Redirect("/second", 303)))
				b := Go(r, after(opened(), "", Redirect("/first", 303)))
				settle := func() {
					<-b.box.node.done
					close(second)
					<-a.box.node.done
				}
				if early { // both before the page is rendered
					settle()
				}
				return View{Render: func(w io.Writer, _ render.Children) error {
					err := errors.Join(awaitText(w, a), awaitText(w, b))
					if !early {
						settle()
					}
					return err
				}}, nil
			}}
			w := httptest.NewRecorder()
			lateHandler(noErrors(t), page).ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart"+query, nil))
			if w.Code != 303 || w.Header().Get("Location") != "/first" {
				t.Errorf("%q, early %v: %d to %q", query, early, w.Code, w.Header().Get("Location"))
			}
		}
	}
}

// The other functions are cancelled, also those that the page waits for, and the
// handler does not return before they have.
func TestLateRedirectCancelsOthers(t *testing.T) {
	for _, query := range []string{"", "?weft-late=wait"} {
		for _, late := range []bool{false, true} {
			var running atomic.Int32
			gate := make(chan struct{})
			if !late {
				close(gate)
			}
			page := latePage(func(r *http.Request) func(io.Writer) error {
				running.Add(1)
				slow := Go(r, func(ctx context.Context) (string, error) {
					defer running.Add(-1)
					<-ctx.Done()
					return "", ctx.Err()
				})
				l := Go(r, after(gate, "", login))
				return func(w io.Writer) error { return errors.Join(awaitText(w, slow), awaitText(w, l)) }
			})
			h := lateHandler(noErrors(t), page)
			w := &openOnFlush{ResponseRecorder: httptest.NewRecorder(), gate: gate, done: !late}
			if late && query != "" {
				close(gate)
				w.done = true
			}
			h.ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart"+query, nil))
			if running.Load() != 0 {
				t.Error("the handler returned before the late work")
			}
			if streams := late && query == ""; streams != (w.Code == 200) || streams != strings.Contains(w.Body.String(), "refresh") {
				t.Errorf("%q, late %v: %d %s", query, late, w.Code, w.Body)
			}
		}
	}
}

// openOnFlush lets the work settle once the shell is out.
type openOnFlush struct {
	*httptest.ResponseRecorder
	gate chan struct{}
	done bool
}

func (w *openOnFlush) Flush() {
	w.ResponseRecorder.Flush()
	if !w.done {
		w.done = true
		close(w.gate)
	}
}

// A layout is always waited for, and it is also part of error pages.
func TestLateRedirectInLayout(t *testing.T) {
	layout := Stage{ID: "shop", Prepare: func(r *http.Request, _ *Document) (View, error) {
		SetCookie(r, &http.Cookie{Name: "shop", Value: "1"})
		// The router cancels it when a handler follows.
		l := Go(r, func(context.Context) (string, error) { return "", login })
		return View{Render: func(w io.Writer, children render.Children) error {
			return errors.Join(awaitText(w, l), children(w))
		}}, nil
	}}
	for name, err := range map[string]error{"page": nil, "not found": NotFound(), "status": Status(403)} {
		page := Stage{Prepare: func(*http.Request, *Document) (View, error) {
			return View{Render: func(w io.Writer, _ render.Children) error { return nil }}, err
		}}
		boundary := Boundary{Layouts: 2, Stage: latePage(func(*http.Request) func(io.Writer) error { return text("sorry") })}
		h := New(noErrors(t), []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout(), layout},
			NotFound: boundary, Error: boundary,
			Actions: map[string]Action{"": func(*http.Request, url.Values) (any, error) { return nil, NotFound() }},
		}}, Endpoint{})
		post := httptest.NewRequest("POST", "/", strings.NewReader(""))
		post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, r := range []*http.Request{httptest.NewRequest("GET", "/", nil), post} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 303 || w.Header().Get("Location") != "/login?next=%2F" || w.Header().Get("Set-Cookie") != "shop=1" ||
				strings.Contains(w.Body.String(), "<html") {
				t.Errorf("%s %s: %d %v %s", r.Method, name, w.Code, w.Header(), w.Body)
			}
		}
	}
	h := New(noErrors(t), []Endpoint{{Pattern: "/file", Layouts: []Stage{docLayout(), layout},
		NotFound: Boundary{Layouts: 2, Stage: latePage(func(*http.Request) func(io.Writer) error { return text("sorry") })},
		Handlers: map[string]Handler{"GET": func(http.ResponseWriter, *http.Request) error { return NotFound() }},
	}}, Endpoint{})
	r := httptest.NewRequest("GET", "/file", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Errorf("handler: %d %s", w.Code, w.Body)
	}
}

// A page that is only loaded ahead keeps its flash message and sends nobody away.
func TestLateRedirectPrefetchPending(t *testing.T) {
	page := latePage(func(r *http.Request) func(io.Writer) error {
		l := Go(r, func(ctx context.Context) (string, error) { <-ctx.Done(); return "", login })
		return func(w io.Writer) error { return errors.Join(text(Flashed(r).Text)(w), awaitText(w, l)) }
	})
	r := httptest.NewRequest("GET", "/shop/cart", nil)
	r.Header.Set("Weft-Nav", "prefetch")
	r.AddCookie(&http.Cookie{Name: flashCookie, Value: "aW5mbwpTYXZlZC4"})
	w := httptest.NewRecorder()
	lateHandler(noErrors(t), page).ServeHTTP(w, r)
	if h := w.Header(); w.Code != 204 || w.Body.Len() != 0 || h.Get("Location") != "" || h.Get("Weft-Redirect") != "" || h.Get("Set-Cookie") != "" {
		t.Errorf("%d %v %s", w.Code, h, w.Body)
	}
}

// The live blocks of an open page go on, as they do when late work fails.
func TestLateRedirectInLiveRequest(t *testing.T) {
	source := NewLive("price", func(context.Context, string) (string, error) { return "price", nil })
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		price, err := source.Get(r, "a")
		if err != nil {
			return View{}, err
		}
		l := Go(r, after(opened(), "", login))
		return View{Render: func(w io.Writer, _ render.Children) error {
			block := func(w io.Writer) error { return LiveBlock(w, price, "p", text("live price")) }
			return errors.Join(block(w), Await(w, l, text("ready"), nil, block))
		}}, nil
	}}
	r := httptest.NewRequest("GET", "/shop/cart?weft-live=once", nil)
	r.Header.Set(liveHeader, "1")
	w := httptest.NewRecorder()
	lateHandler(noErrors(t), page).ServeHTTP(w, r)
	if w.Code != 200 || strings.Count(w.Body.String(), "live price") != 2 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestLateRedirectSameBytes(t *testing.T) {
	var bodies []string
	for _, h2 := range []bool{false, true} {
		for _, zipped := range []bool{false, true} {
			gate := make(chan struct{})
			page := latePage(func(r *http.Request) func(io.Writer) error {
				l := Go(r, after(gate, "", login))
				return func(w io.Writer) error { return awaitText(w, l) }
			})
			srv := httptest.NewUnstartedServer(lateHandler(noErrors(t), page))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			t.Cleanup(srv.Close)
			req, _ := http.NewRequest("GET", srv.URL+"/shop/cart", nil)
			req.Header.Set("Accept-Encoding", "identity")
			if zipped {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if (res.ProtoMajor == 2) != h2 || (res.Header.Get("Content-Encoding") == "gzip") != zipped {
				t.Fatalf("%s %v", res.Proto, res.Header)
			}
			body := io.Reader(res.Body)
			if zipped {
				if body, err = gzip.NewReader(body); err != nil {
					t.Fatal(err)
				}
			}
			shell := readUntil(t, body, shellEnd)
			close(gate)
			rest, err := io.ReadAll(body)
			if err != nil {
				t.Fatal(err)
			}
			bodies = append(bodies, regexp.MustCompile(`w:[0-9a-f]{8}`).ReplaceAllString(shell+string(rest), "w:"))
		}
	}
	for _, b := range bodies {
		if b != bodies[0] || !strings.Contains(b, "refresh") {
			t.Errorf("got  %s\nwant %s", b, bodies[0])
		}
	}
}

// flushed calls a function when the shell is out.
type flushed struct {
	*httptest.ResponseRecorder
	do func()
}

func (w *flushed) Flush() {
	if w.do != nil {
		w.do()
		w.do = nil
	}
}

func TestLateRedirectFirstCountsInStream(t *testing.T) {
	var settle func()
	page := latePage(func(r *http.Request) func(io.Writer) error {
		one, two := make(chan struct{}), make(chan struct{})
		a, b := Go(r, after(two, "", Redirect("/second", 303))), Go(r, after(one, "", Redirect("/first", 303)))
		settle = func() {
			close(one)
			<-b.box.node.done
			close(two)
			<-a.box.node.done
		}
		return func(w io.Writer) error { return errors.Join(awaitText(w, a), awaitText(w, b)) }
	})
	w := &flushed{httptest.NewRecorder(), func() { settle() }}
	lateHandler(noErrors(t), page).ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart", nil))
	if b := w.Body.String(); !strings.Contains(b, "url=/first") || strings.Contains(b, "/second") {
		t.Error(b)
	}
}

// A redirect does not wait for the rest of the grace time.
func TestLateRedirectAtOnce(t *testing.T) {
	lateGrace = time.Minute
	defer func() { lateGrace = lateGraceDefault }()
	page := latePage(func(r *http.Request) func(io.Writer) error {
		gate := make(chan struct{})
		never, l := Go(r, after(nil, "", nil)), Go(r, after(gate, "", login))
		return func(w io.Writer) error {
			defer close(gate)
			return errors.Join(awaitText(w, never), awaitText(w, l))
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	lateHandler(noErrors(t), page).ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart", nil).WithContext(ctx))
	if w.Code != 303 || ctx.Err() != nil {
		t.Errorf("%d, %v", w.Code, ctx.Err())
	}
}

// As from load, a panic is an error, whatever comes with it.
func TestLateRedirectWithPanic(t *testing.T) {
	var reported int
	page := latePage(func(r *http.Request) func(io.Writer) error {
		l := Go(r, after(opened(), "", errors.Join(&PanicError{Value: "boom"}, login)))
		return func(w io.Writer) error { return awaitText(w, l) }
	})
	w := httptest.NewRecorder()
	lateHandler(Options{OnError: func(*http.Request, int, error) { reported++ }}, page).ServeHTTP(w, httptest.NewRequest("GET", "/shop/cart", nil))
	if w.Code != 200 || reported != 1 || !strings.Contains(w.Body.String(), "FAILED") {
		t.Errorf("%d, %d reported: %s", w.Code, reported, w.Body)
	}
}
