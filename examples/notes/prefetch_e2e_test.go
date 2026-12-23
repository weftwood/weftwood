package main

import (
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

// point returns the middle of the first element matching sel.
func point(b *navtest.Browser, sel string) (x, y float64) {
	b.T.Helper()
	var p struct{ X, Y float64 }
	b.Eval(`(() => { const r = document.querySelector(`+strconv.Quote(sel)+`).getBoundingClientRect();
		return { X: r.x + r.width / 2, Y: r.y + r.height / 2 } })()`, &p)
	return p.X, p.Y
}

// hover moves the mouse onto sel without pressing it.
func hover(b *navtest.Browser, sel string) {
	b.T.Helper()
	x, y := point(b, sel)
	b.Run(input.DispatchMouseEvent(input.MouseMoved, x, y))
}

// rest moves the mouse to a place with no link.
func rest(b *navtest.Browser) {
	b.T.Helper()
	b.Run(input.DispatchMouseEvent(input.MouseMoved, 790, 590))
}

func waitCount(t *testing.T, srv *navtest.Server, kind, path string, want int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); srv.Count(kind, path) < want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s %s: %d requests, want at least %d", kind, path, srv.Count(kind, path), want)
		}
	}
}

// TestE2EChromePrefetch proves that resting on a link or pressing it loads
// its page once, that the click shows that page without another request, and
// that a prefetched page is dropped whenever it could be out of date.
func TestE2EChromePrefetch(t *testing.T) {
	srv, server, b, fresh := startNav(t)
	b.Run(emulation.SetDeviceMetricsOverride(800, 600, 1, false))
	about, files := app.Path.About(), app.Path.Attachments()
	aboutLink, filesLink := `nav a[href="`+about+`"]`, `nav a[href="`+files+`"]`
	// counts are the prefetch and nav requests for path since the last call.
	seen := map[string]int{}
	counts := func(path string) (prefetch, nav int) {
		for _, c := range []struct {
			kind string
			n    *int
		}{{"prefetch", &prefetch}, {"nav", &nav}} {
			total := srv.Count(c.kind, path)
			*c.n = total - seen[c.kind+path]
			seen[c.kind+path] = total
		}
		return
	}
	expect := func(step, path string, prefetch, nav int) {
		t.Helper()
		if p, n := counts(path); p != prefetch || n != nav {
			t.Fatalf("%s: %s got %d prefetch and %d nav requests, want %d and %d", step, path, p, n, prefetch, nav)
		}
	}
	start := func() {
		t.Helper()
		rest(b)
		b.Load(server.URL + app.Path.Notes())
		b.Mark()
		counts(about)
		counts(files)
	}
	arrived := func(step, path string) {
		t.Helper()
		if !b.Marked() || b.Location() != server.URL+path {
			t.Fatalf("%s: at %s, marked %v", step, b.Location(), b.Marked())
		}
		fresh.Load(server.URL + path)
		if d := navtest.Diff(b.Canon(), fresh.Canon()); d != "" {
			t.Fatalf("%s: %s", step, d)
		}
		noProblems(t, b, step)
	}

	// Hover, then click: one request, sent before the click.
	start()
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	time.Sleep(100 * time.Millisecond)
	b.Do(chromedp.Click(aboutLink, chromedp.ByQuery))
	expect("hover and click", about, 1, 0)
	arrived("hover and click", about)

	// The new page's scripts and styles come along, but only those this page
	// does not have yet.
	start()
	var had, fetched []string
	b.Eval(`[...document.head.querySelectorAll("link[href],script[src]")].map((e) => e.href || e.src)`, &had)
	b.Eval(`performance.clearResourceTimings(); true`, nil)
	hover(b, `main li a[href="/notes/welcome"]`)
	assets := `performance.getEntriesByType("resource").filter((e) => e.name.includes("/assets/")).map((e) => e.name)`
	b.WaitJS(assets + `.length > 0`)
	time.Sleep(100 * time.Millisecond)
	b.Eval(assets, &fetched)
	for _, url := range fetched {
		if slices.Contains(had, url) {
			t.Errorf("prefetch loaded %s again", url)
		}
	}

	// A click while the page is still loading joins that request.
	start()
	release := srv.Hold("GET " + about)
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	b.Run(chromedp.Click(aboutLink, chromedp.ByQuery))
	b.WaitJS(`document.documentElement.hasAttribute("data-weft-slow")`)
	release()
	b.Settle()
	expect("click while loading", about, 1, 0)
	arrived("click while loading", about)

	// Passing over a link sends nothing.
	start()
	b.Eval(`{ const over = (s) => document.querySelector(s).dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }));
		over(`+strconv.Quote(aboutLink)+`); over("main"); true }`, nil)
	time.Sleep(200 * time.Millisecond)
	expect("passing over", about, 0, 0)

	// Leaving a link cancels its request, and a later visit asks again.
	release = srv.Hold("GET " + about)
	canceled := srv.Count("canceled", about)
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	rest(b)
	waitCount(t, srv, "canceled", about, canceled+1)
	release()
	if err := b.Navigate(server.URL + about); err != "" {
		t.Fatal(err)
	}
	expect("leaving", about, 1, 1)
	arrived("leaving", about)

	// A newer navigation cancels a joined request, which never paints.
	start()
	release = srv.Hold("GET " + about)
	canceled = srv.Count("canceled", about)
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	b.Run(chromedp.Click(aboutLink, chromedp.ByQuery))
	b.WaitJS(`document.documentElement.hasAttribute("data-weft-pending")`)
	if err := b.Navigate(server.URL + files); err != "" {
		t.Fatal(err)
	}
	waitCount(t, srv, "canceled", about, canceled+1)
	release()
	arrived("superseded", files)

	// A page is used once and for at most ten seconds.
	start()
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	b.Eval(`{ const now = Date.now; Date.now = () => now() + 10001; true }`, nil)
	if err := b.Navigate(server.URL + about); err != "" {
		t.Fatal(err)
	}
	expect("expired", about, 1, 1)

	// Sending a form drops what was loaded before and during it.
	start()
	release = srv.Hold("POST " + app.Path.Notes())
	b.Run(chromedp.SetValue(`#new-note input[name=title]`, "Prefetch", chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, "Body", chromedp.ByQuery))
	b.Eval(`document.getElementById("new-note").requestSubmit(); true`, nil)
	b.WaitJS(`document.getElementById("new-note").hasAttribute("data-weft-pending")`)
	hover(b, filesLink)
	waitCount(t, srv, "prefetch", files, seen["prefetch"+files]+1)
	time.Sleep(100 * time.Millisecond)
	release()
	b.WaitJS(`location.pathname.startsWith("/notes/note-")`)
	b.Settle()
	if err := b.Navigate(server.URL + files); err != "" {
		t.Fatal(err)
	}
	if _, nav := counts(files); nav != 1 {
		t.Fatalf("a page prefetched before a form's effect was shown (%d nav requests)", nav)
	}
	arrived("after a form", files)

	// A failed prefetch is not the visitor's problem.
	start()
	srv.Drop("PREFETCH "+about, 100)
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	time.Sleep(100 * time.Millisecond)
	b.Do(chromedp.Click(aboutLink, chromedp.ByQuery))
	srv.Drop("PREFETCH "+about, 0)
	if _, nav := counts(about); nav != 1 {
		t.Fatalf("after a failed prefetch: %d nav requests", nav)
	}
	arrived("failed prefetch", about)

	// A deploy between the hover and the page's use still reloads.
	start()
	srv.Skew(true)
	hover(b, aboutLink)
	waitCount(t, srv, "prefetch", about, seen["prefetch"+about]+1)
	b.Run(chromedp.Click(aboutLink, chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/about" && document.readyState === "complete" && !globalThis.__weftProbe`)
	srv.Skew(false)
}

// TestE2EChromePrefetchTouch checks a finger: pressing a link loads its page,
// and a press that turns into a scroll drops it.
func TestE2EChromePrefetchTouch(t *testing.T) {
	b := navtest.New(t, 30*time.Second)
	srv := navtest.NewServer(newHandler())
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	b.Run(emulation.SetDeviceMetricsOverride(400, 200, 1, true), emulation.SetTouchEmulationEnabled(true))
	about := app.Path.About()
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	x, y := point(b, `nav a[href="`+about+`"]`)
	touch := func(kind input.TouchType, points ...*input.TouchPoint) chromedp.Action {
		if points == nil {
			points = []*input.TouchPoint{}
		}
		return input.DispatchTouchEvent(kind, points)
	}

	release := srv.Hold("GET " + about)
	b.Run(touch(input.TouchStart, &input.TouchPoint{X: x, Y: y}))
	waitCount(t, srv, "prefetch", about, 1)
	b.Run(touch(input.TouchMove, &input.TouchPoint{X: x, Y: y - 20}), touch(input.TouchMove, &input.TouchPoint{X: x, Y: y - 60}))
	waitCount(t, srv, "canceled", about, 1)
	b.Run(touch(input.TouchEnd))
	release()
	if b.Location() != server.URL+app.Path.Notes() {
		t.Fatalf("a scroll followed the link to %s", b.Location())
	}

	// A tap during the scroll's glide would only stop it, so start again.
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	x, y = point(b, `nav a[href="`+about+`"]`)
	b.Do(touch(input.TouchStart, &input.TouchPoint{X: x, Y: y}), touch(input.TouchEnd))
	if !b.Marked() || b.Location() != server.URL+about || srv.Count("prefetch", about) != 2 || srv.Count("nav", about) != 0 {
		t.Fatalf("tap: at %s, %d prefetch and %d nav requests", b.Location(), srv.Count("prefetch", about), srv.Count("nav", about))
	}
	noProblems(t, b, "touch")
}

// TestE2EChromePrefetchSkips lists the links that wait for the click.
func TestE2EChromePrefetchSkips(t *testing.T) {
	srv, server, b, _ := startNav(t)
	b.Run(emulation.SetDeviceMetricsOverride(800, 600, 1, false))
	about, here := app.Path.About(), app.Path.Notes()
	b.Load(server.URL + here)
	// try rests on a link made from html and reports the prefetches of path.
	try := func(html, path string) int {
		t.Helper()
		before := srv.Count("prefetch", path)
		rest(b)
		b.Eval(`document.querySelector("main").innerHTML = `+strconv.Quote(html)+`; true`, nil)
		hover(b, "main a")
		time.Sleep(150 * time.Millisecond)
		return srv.Count("prefetch", path) - before
	}
	link := func(attrs string) string { return `<p><a href="` + about + `" ` + attrs + `><b>About</b></a></p>` }
	for _, html := range []string{
		link(`data-weft-prefetch="off"`),
		`<div data-weft-prefetch="off">` + link("") + `</div>`,
		link(`data-weft-nav="off"`),
		link(`download`),
		link(`target="_blank"`),
		link(`rel="external"`),
	} {
		if n := try(html, about); n != 0 {
			t.Errorf("%s: %d prefetches", html, n)
		}
	}
	for html, path := range map[string]string{
		`<a href="` + here + `#new-note">here</a>`:                       here,
		`<a href="http://[bad">bad</a>`:                                  here,
		`<a href="/assets/x.html">asset</a>`:                             "/assets/x.html",
		`<a href="mailto:someone@example.com">mail</a>`:                  here,
		`<svg width="50" height="50"><a><text y="20">x</text></a></svg>`: here,
	} {
		if n := try(html, path); n != 0 {
			t.Errorf("%s: %d prefetches", html, n)
		}
	}
	if n := try(link(""), about); n != 1 {
		t.Fatalf("a plain link: %d prefetches", n)
	}
	// Visitors who asked their browser to save data.
	b.Eval(`Object.defineProperty(navigator, "connection", { value: { saveData: true }, configurable: true }); true`, nil)
	if n := try(link(""), about); n != 0 {
		t.Errorf("save-data: %d prefetches", n)
	}
	b.Eval(`delete navigator.connection; true`, nil)
	// A missing page is asked for once, not at every hover.
	missing := `<a href="/absent">absent</a>`
	if a, b := try(missing, "/absent"), try(missing, "/absent"); a != 1 || b != 0 {
		t.Errorf("missing page: %d then %d prefetches", a, b)
	}
	noProblems(t, b, "skips")
}
