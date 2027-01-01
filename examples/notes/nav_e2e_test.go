package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/animation"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/heapprofiler"
	"github.com/chromedp/cdproto/memory"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

// navRoutes covers every page kind in the notes app: root and nested layouts,
// a parameterized route, a catch-all, a route group, uploads, and both 404
// boundaries.
var navRoutes = []string{
	app.Path.Root(),
	app.Path.Notes(),
	app.Path.NotesByID("welcome"),
	app.Path.NotesByID("absent"),
	app.Path.Attachments(),
	app.Path.About(),
	app.Path.DocsBySlugParts("getting-started", "links"),
	"/absent",
}

// startNav serves the app and opens two tabs, the second without enhanced
// navigation. Page changes are not animated until setMotion says so, because an
// animation ignores clicks.
func startNav(t *testing.T) (*navtest.Server, *httptest.Server, *navtest.Browser, *navtest.Browser) {
	t.Helper()
	b := navtest.New(t, 120*time.Second)
	wrapped := navtest.NewServer(newHandler())
	server := httptest.NewServer(wrapped)
	t.Cleanup(server.Close)
	setMotion(b, "reduce")
	return wrapped, server, b, b.Tab(true)
}

func noProblems(t *testing.T, b *navtest.Browser, step string) {
	t.Helper()
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("%s: %v", step, p)
	}
}

// TestE2EChromeNavParity proves the core invariant: for every ordered pair of
// pages (A, B), the document after an enhanced navigation from A to B equals
// a fresh load of B, and no full load happened. It holds with and without
// animated page changes.
func TestE2EChromeNavParity(t *testing.T) {
	for _, motion := range []string{"no-preference", "reduce"} {
		t.Run(motion, func(t *testing.T) { t.Parallel(); navParity(t, motion) })
	}
}

// setMotion sets the visitor's choice about animations. app.css asks for
// animated page changes unless it is "reduce". They run ten times faster here.
func setMotion(b *navtest.Browser, motion string) {
	b.Run(emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: motion}}),
		animation.Enable(), animation.SetPlaybackRate(10))
}

func navParity(t *testing.T, motion string) {
	_, server, b, fresh := startNav(t)
	setMotion(b, motion)
	want := map[string]string{}
	for _, path := range navRoutes {
		fresh.Load(server.URL + path)
		want[path] = fresh.Canon()
	}
	for _, from := range navRoutes {
		for _, to := range navRoutes {
			b.Load(server.URL + from)
			b.Mark()
			if err := b.Navigate(server.URL + to); err != "" {
				t.Fatalf("%s -> %s: %s", from, to, err)
			}
			if !b.Marked() {
				t.Fatalf("%s -> %s: full load instead of enhanced navigation", from, to)
			}
			if got := b.Location(); got != server.URL+to {
				t.Fatalf("%s -> %s: location %s", from, to, got)
			}
			if d := navtest.Diff(b.Canon(), want[to]); d != "" {
				t.Fatalf("%s -> %s: DOM differs from a fresh load: %s", from, to, d)
			}
			noProblems(t, b, from+" -> "+to)
		}
	}
}

// Chrome 102 to 134 have the Navigation API but do not say which link or button
// was used. Enhanced navigation would lose uploaded files there, so it stays off.
func TestE2EChromeNavOldAPI(t *testing.T) {
	_, server, b, _ := startNav(t)
	b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`delete NavigateEvent.prototype.sourceElement`).Do(ctx)
		return err
	}))
	b.Load(server.URL + app.Path.Root())
	b.Mark()
	b.Run(chromedp.Click(`a[href="`+app.Path.Notes()+`"]`, chromedp.ByQuery))
	b.WaitURL(server.URL + app.Path.Notes())
	if b.Marked() {
		t.Fatal("enhanced navigation ran without NavigateEvent.sourceElement")
	}
	noProblems(t, b, "old Navigation API")
}

// Without the script of an island, the new page would look ready but do nothing.
func TestE2EChromeNavBrokenModule(t *testing.T) {
	b := navtest.New(t, 30*time.Second)
	next := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != app.Path.About() {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Accept-Encoding")
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, strings.Replace(rec.Body.String(), "</head>", `<script type="module" src="/missing.js"></script></head>`, 1))
	}))
	t.Cleanup(server.Close)
	b.Load(server.URL + app.Path.Root())
	b.Mark()
	b.Run(chromedp.Click(`nav a[href="`+app.Path.About()+`"]`, chromedp.ByQuery))
	b.WaitURL(server.URL + app.Path.About())
	b.WaitJS(`!document.documentElement.hasAttribute("data-weft-pending")`)
	if b.Marked() {
		t.Fatal("a page whose module failed was shown without a full load")
	}
}

// A server-rendered shadow root survives enhanced navigation, and scripts in
// the new page's body still do not run.
func TestE2EChromeNavShadowRoot(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	next := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != app.Path.About() {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Accept-Encoding")
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, strings.Replace(rec.Body.String(), "</h1>", `</h1><x-card><template shadowrootmode="open"><b>in shadow</b></template></x-card>`+
			`<script>globalThis.bodyScript = 1</script><script type="module">globalThis.bodyScript = 2</script>`, 1))
	}))
	t.Cleanup(server.Close)
	b.Load(server.URL + app.Path.Root())
	b.Mark()
	if err := b.Navigate(server.URL + app.Path.About()); err != "" {
		t.Fatal(err)
	}
	var got string
	b.Eval(`document.querySelector("x-card")?.shadowRoot?.textContent + " " + globalThis.bodyScript`, &got)
	if !b.Marked() || got != "in shadow undefined" {
		t.Fatalf("shadow root and body script after enhanced navigation = %q", got)
	}
}

// A menu, a dialog, and a dialog that opened as a popover are in the layout, which
// stays. The new page has a closed dialog, whose button must not get the focus.
func TestE2EChromeNavOverlays(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	setMotion(b, "reduce")
	next := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("Accept-Encoding")
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		link := `<a href="` + app.Path.About() + `">About</a>`
		body := strings.Replace(rec.Body.String(), "<main>", `<div id="menu" popover>`+link+`</div><dialog id="modal">`+link+
			`</dialog><dialog id="both" popover>`+link+`</dialog><div id="player" popover="manual">Player</div><main>`, 1)
		body = strings.Replace(body, "<h1", `<dialog><button autofocus>Close</button></dialog><h1`, 1)
		maps.Copy(w.Header(), rec.Header())
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	for id, open := range map[string]string{"menu": "showPopover()", "modal": "showModal()", "both": "showPopover()"} {
		b.Load(server.URL + app.Path.Root())
		b.Mark()
		b.Eval(`document.getElementById("player").showPopover(); document.getElementById("`+id+`").`+open, nil)
		b.Do(chromedp.Click("#"+id+" a", chromedp.ByQuery))
		b.WaitURL(server.URL + app.Path.About())
		var got string
		b.Eval(`[...document.querySelectorAll(":popover-open, :modal")].map(e => e.id) + " " + document.activeElement.tagName`, &got)
		if !b.Marked() || got != "player H1" {
			t.Errorf("%s: open elements and focus after a link = %q, want the player and H1", id, got)
		}
		noProblems(t, b, id)
	}
}

// data-weft-scroll="off" keeps the position and the focus, but only on the same page.
func TestE2EChromeNavScrollOff(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	setMotion(b, "reduce")
	next := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("Accept-Encoding")
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		list := `<div data-weft-scroll="off"><a href="?n=1">Next</a><form><button name="n" value="2">Filter</button></form><a href="` + app.Path.About() + `">About</a></div>`
		tall := strings.Repeat("<br>", 200)
		body := strings.Replace(rec.Body.String(), "</h1>", "</h1>"+tall+list+list+`<a id="top" href="?n=3">Top</a>`+tall, 1)
		maps.Copy(w.Header(), rec.Header())
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	root := server.URL + app.Path.Root()
	for _, tc := range []struct{ name, click, url, want string }{
		{"link", `document.querySelectorAll("[href='?n=1']")[1]`, root + "?n=1", "1000 Next 1"},
		{"form", `document.querySelectorAll("[value='2']")[1]`, root + "?n=2", "1000 Filter 1"},
		{"other page", `document.querySelector("[data-weft-scroll] [href='` + app.Path.About() + `']")`, server.URL + app.Path.About(), "0 About -1"},
		{"other link", `document.querySelector("#top")`, root + "?n=3", "0 Notebook -1"},
	} {
		b.Load(root)
		b.Mark()
		b.Eval(`{ const el = `+tc.click+`; scrollTo(0, 1000); el.focus({ preventScroll: true }); el.click(); }`, nil)
		b.WaitURL(tc.url)
		b.Settle()
		var got string
		b.Eval(`(() => {
			const el = document.activeElement, twins = [...document.querySelectorAll("[data-weft-scroll] :is(a, button)")].filter(e => e.textContent === el.textContent);
			return [scrollY, el.textContent, twins.indexOf(el)].join(" ");
		})()`, &got)
		if !b.Marked() || got != tc.want {
			t.Errorf("%s: position and focus = %q, want %q", tc.name, got, tc.want)
		}
		noProblems(t, b, tc.name)
	}
}

// The message after a saved form shows once: not again after Back, and a page
// loaded ahead of a click does not use it up.
func TestE2EChromeFlash(t *testing.T) {
	srv, server, b, _ := startNav(t)
	const message = `(document.querySelector("article [role=status]")?.textContent ?? "")`
	see := func(where, want string) {
		t.Helper()
		var got string
		b.Eval(message, &got)
		if got != want || !b.Marked() {
			t.Fatalf("%s: message %q, want %q, same document %t", where, got, want, b.Marked())
		}
	}
	const saved = "Your changes are saved."
	b.Load(server.URL + "/notes/welcome")
	b.Mark()
	b.Do(chromedp.Click("#edit-note button", chromedp.ByQuery))
	see("after saving", saved)
	b.Do(chromedp.Click(`section > p > a[href="/notes"]`, chromedp.ByQuery))
	b.Eval(`navigation.back().finished.then(() => "")`, nil)
	b.Settle()
	see("after Back", "")

	// Leave a message behind, then load the page that shows it ahead of a click.
	b.Do(chromedp.Click(`section > p > a[href="/notes"]`, chromedp.ByQuery))
	b.Eval(`fetch("/notes/welcome?action=edit", { method: "POST", redirect: "manual",
		body: new URLSearchParams({ title: "Welcome", text: "Again" }) }).then(() => "")`, nil)
	before := srv.Count("prefetch", "/notes/welcome")
	hover(b, `main li a[href="/notes/welcome"]`)
	waitCount(t, srv, "prefetch", "/notes/welcome", before+1)
	b.Do(chromedp.Click(`main li a[href="/notes/welcome"]`, chromedp.ByQuery))
	see("after a page loaded ahead", saved)
	noProblems(t, b, "messages")
}

// TestE2EChromeNavPreserve proves unchanged layouts keep their DOM nodes and
// island state, changed layouts are replaced, and focus, title announcement,
// and scroll restoration work.
func TestE2EChromeNavPreserve(t *testing.T) {
	_, server, b, _ := startNav(t)
	b.Run(emulation.SetDeviceMetricsOverride(800, 240, 1, false))
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	b.Eval(`document.querySelector("body > nav").__keep = "root";
		document.querySelector("section[aria-label]").__keep = "notes"`, nil)
	b.Run(chromedp.Click(".tally button", chromedp.ByQuery), chromedp.Click(".tally button", chromedp.ByQuery),
		chromedp.Click(".tally button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".tally output").textContent === "3"`, nil))
	b.Eval(`scrollTo(0, 120)`, nil)

	// Same nested layout: both layouts and the Tally island survive.
	b.Do(chromedp.Click(`main li a[href="/notes/welcome"]`, chromedp.ByQuery))
	var state struct {
		Root, Notes, Tally, Title, Announced, Focus string
		Y                                           float64
	}
	read := func() {
		b.Eval(`({
			Root: document.querySelector("body > nav").__keep || "",
			Notes: document.querySelector("section[aria-label]")?.__keep || "",
			Tally: document.querySelector(".tally output")?.textContent || "",
			Title: document.title,
			Announced: document.querySelector("[data-weft-announcer]")?.textContent || "",
			Focus: document.activeElement?.localName + ":" + (document.activeElement?.textContent || "").trim(),
			Y: scrollY,
		})`, &state)
	}
	read()
	if !b.Marked() || state.Root != "root" || state.Notes != "notes" || state.Tally != "3" {
		t.Fatalf("layouts not preserved within /notes: %+v", state)
	}
	if state.Title != "Welcome" || state.Focus != "h1:Welcome" || state.Y != 0 {
		t.Fatalf("title/focus/scroll after push: %+v", state)
	}
	b.Run(chromedp.Poll(`document.querySelector("[data-weft-announcer][role=status][aria-live=polite]").textContent === "Welcome"`, nil))
	b.Run(chromedp.Click("article button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("article output").textContent === "1"`, nil))

	// Back restores scroll and keeps the layouts.
	b.Eval(`navigation.back().finished.then(() => "")`, nil)
	b.Settle()
	read()
	if state.Root != "root" || state.Notes != "notes" || state.Tally != "3" || state.Y != 120 {
		t.Fatalf("back to /notes: %+v", state)
	}

	// Leaving the notes layout replaces it; the root layout survives.
	b.Do(chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
	read()
	if state.Root != "root" || state.Notes != "" || state.Title != "About" {
		t.Fatalf("to /about: %+v", state)
	}
	// Returning re-renders the notes layout from the server (fresh island).
	b.Do(chromedp.Click(`nav a[href="/notes"]`, chromedp.ByQuery))
	read()
	if !b.Marked() || state.Root != "root" || state.Notes != "" || state.Tally != "0" {
		t.Fatalf("back into /notes: %+v", state)
	}
	// A link with a fragment keeps it and scrolls to its target.
	if err := b.Navigate(server.URL + app.Path.NotesByID("welcome") + "#edit-note"); err != "" {
		t.Fatal(err)
	}
	read()
	if loc := b.Location(); !strings.HasSuffix(loc, "/notes/welcome#edit-note") || state.Y == 0 {
		t.Fatalf("fragment: %s %+v", loc, state)
	}
	// Hash links stay native.
	b.Eval(`document.body.insertAdjacentHTML("beforeend", '<a id="hash" href="#weft-x">x</a><p id="weft-x">x</p>')`, nil)
	b.Run(chromedp.Click("#hash", chromedp.ByQuery))
	if loc := b.Location(); !strings.HasSuffix(loc, "/notes/welcome#weft-x") || !b.Marked() {
		t.Fatalf("hash link: %s", loc)
	}
	// The islands of the page stop from the last to the first.
	var stopped string
	b.Eval(`{
		globalThis.stopped = new Set();
		const remove = EventTarget.prototype.removeEventListener;
		EventTarget.prototype.removeEventListener = function (...args) {
			const el = this.closest?.("[data-island]");
			if (el) stopped.add([...document.querySelectorAll("[data-island]")].indexOf(el));
			return remove.apply(this, args);
		};
	}`, nil)
	b.Do(chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
	b.Eval(`[...stopped].join()`, &stopped)
	if stopped != "1,0" {
		t.Fatalf("islands stopped in the order %q", stopped)
	}
	noProblems(t, b, "preserve")
}

// TestE2EChromeNavForms covers 422 re-renders, 303 redirects, double submit,
// network failures, superseded navigations, deploy skew, cross-origin action
// redirects, and marker injection.
func TestE2EChromeNavForms(t *testing.T) {
	srv, server, b, fresh := startNav(t)
	b.Load(server.URL + app.Path.Notes())
	b.Mark()

	// 422: errors render in place and focus the first invalid field.
	b.Do(chromedp.SetValue(`#new-note input[name=title]`, "Welcome", chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, "Body", chromedp.ByQuery),
		chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery))
	var focus string
	b.Eval(`document.activeElement.name + ":" + document.activeElement.getAttribute("aria-invalid")`, &focus)
	if !b.Marked() || focus != "title:true" || srv.Posts() != 1 {
		t.Fatalf("422: focus %q posts %d marked %v", focus, srv.Posts(), b.Marked())
	}

	// Double submit while the POST is held reaches the server once; 303 lands
	// on the created note.
	release := srv.Hold("POST " + app.Path.Notes())
	b.Run(chromedp.SetValue(`#new-note input[name=title]`, "Created", chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, "My note", chromedp.ByQuery))
	b.Eval(`{ const f = document.getElementById("new-note"); f.requestSubmit(); f.requestSubmit();
		document.querySelector("#new-note button[type=submit]").click(); true }`, nil)
	b.Run(chromedp.Poll(`document.getElementById("new-note").hasAttribute("data-weft-pending")`, nil))
	time.Sleep(150 * time.Millisecond)
	var slow bool
	b.Eval(`document.documentElement.hasAttribute("data-weft-slow")`, &slow)
	release()
	b.Settle()
	if !slow || srv.Posts() != 2 || b.Location() != server.URL+app.Path.NotesByID("note-1") || !b.Marked() {
		t.Fatalf("303: slow %v posts %d at %s marked %v", slow, srv.Posts(), b.Location(), b.Marked())
	}
	fresh.Load(server.URL + app.Path.NotesByID("note-1"))
	if d := navtest.Diff(b.Canon(), fresh.Canon()); d != "" {
		t.Fatalf("after 303: %s", d)
	}

	// A dropped POST is not resubmitted: the URL is restored, the form keeps
	// its values, and the form receives weft:error.
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	b.Eval(`document.getElementById("new-note").addEventListener("weft:error", () => globalThis.__failed = 1)`, nil)
	// Chrome silently retries a request whose reused connection drops, so
	// drop every attempt.
	srv.Drop("POST "+app.Path.Notes(), 100)
	posts := srv.Posts()
	b.Do(chromedp.SetValue(`#new-note input[name=title]`, "Dropped", chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, "Lost?", chromedp.ByQuery),
		chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery))
	var dropped struct {
		Failed int
		Title  string
	}
	b.Eval(`({Failed: globalThis.__failed || 0, Title: document.querySelector("#new-note input[name=title]")?.value})`, &dropped)
	if dropped.Failed != 1 || dropped.Title != "Dropped" || srv.Posts() != posts || b.Location() != server.URL+app.Path.Notes() || !b.Marked() {
		t.Fatalf("dropped POST: %+v posts %d->%d at %s", dropped, posts, srv.Posts(), b.Location())
	}
	srv.Drop("POST "+app.Path.Notes(), 0)
	b.Problems() // the failed fetch logs a console error in Chrome

	// A dropped GET falls back to a full load of the same URL.
	srv.Drop("GET "+app.Path.About(), 100)
	b.Eval(`navigation.navigate("/about"); true`, nil)
	// The intercepted navigation commits /about before the fetch fails, so
	// wait for the new document, not just the URL.
	b.WaitJS(`location.pathname === "/about" && document.readyState === "complete" &&
		document.querySelector("main h1")?.textContent === "About" && !globalThis.__weftProbe`)
	srv.Drop("GET "+app.Path.About(), 0)
	b.Problems()

	// A superseded navigation never paints: hold /about, go to /attachments.
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	release = srv.Hold("GET " + app.Path.About())
	b.Eval(`navigation.navigate("/about"); true`, nil)
	if err := b.Navigate(server.URL + app.Path.Attachments()); err != "" {
		t.Fatal(err)
	}
	release()
	time.Sleep(200 * time.Millisecond)
	var h1 string
	b.Run(chromedp.Text("main h1", &h1, chromedp.ByQuery))
	if h1 != "Attachments" || b.Location() != server.URL+app.Path.Attachments() || !b.Marked() {
		t.Fatalf("superseded: %q at %s", h1, b.Location())
	}

	// Deploy skew: a GET becomes a full load of the target.
	srv.Skew(true)
	b.Eval(`navigation.navigate("/about"); true`, nil)
	b.WaitJS(`location.pathname === "/about" && document.readyState === "complete" && !globalThis.__weftProbe`)
	// Skew on POST 303: the mutation happens once, then a full load.
	b.Mark()
	srv.Skew(false)
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	srv.Skew(true)
	posts = srv.Posts()
	b.Run(chromedp.SetValue(`#new-note input[name=title]`, "Skewed", chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, "Body", chromedp.ByQuery),
		chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery))
	b.WaitJS(`location.pathname.startsWith("/notes/note-") && document.readyState === "complete" && !globalThis.__weftProbe`)
	srv.Skew(false)
	if srv.Posts() != posts+1 {
		t.Fatalf("skewed POST reached the server %d times", srv.Posts()-posts)
	}

	// Markers and template tags in user content stay text.
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	evil := "<!--/w:l:e276ac0e29ff9ae6-->"
	b.Do(chromedp.SetValue(`#new-note input[name=title]`, evil, chromedp.ByQuery),
		chromedp.SetValue(`#new-note textarea`, `</template><img src=x onerror=alert(1)><!--w:l:x:0000000000000000-->`, chromedp.ByQuery),
		chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery))
	b.Run(chromedp.Text("main h1", &h1, chromedp.ByQuery))
	if h1 != evil || !b.Marked() {
		t.Fatalf("injection: h1 %q marked %v", h1, b.Marked())
	}
	loc := b.Location()
	if err := b.Navigate(server.URL + app.Path.Notes()); err != "" {
		t.Fatal(err)
	}
	if err := b.Navigate(loc); err != "" {
		t.Fatal(err)
	}
	fresh.Load(loc)
	if d := navtest.Diff(b.Canon(), fresh.Canon()); d != "" {
		t.Fatalf("injection parity: %s", d)
	}
	noProblems(t, b, "forms")
}

// TestE2EChromeNavRedirects checks the Weft-Redirect protocol from the client
// side: http(s) targets leave the site, anything else is refused.
func TestE2EChromeNavRedirects(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>Elsewhere</title><h1>Elsewhere</h1>")
	}))
	t.Cleanup(other.Close)
	notes := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/__out/") && r.Header.Get("Weft-Nav") == "1" {
			target := other.URL + "/landing"
			if r.URL.Path == "/__out/js" {
				target = "javascript:alert(1)"
			}
			w.Header().Set("Weft-Redirect", target)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		notes.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	b.Load(server.URL + app.Path.About())
	b.Mark()
	submit := func(path string) chromedp.Action {
		return chromedp.Evaluate(`{ const f = document.createElement("form"); f.method = "post"; f.action = `+strconv.Quote(path)+`;
			f.addEventListener("weft:error", () => globalThis.__failed = 1);
			document.body.append(f); f.requestSubmit(); true }`, nil)
	}
	b.Do(submit("/__out/js"))
	var failed int
	b.Eval(`globalThis.__failed || 0`, &failed)
	if failed != 1 || !b.Marked() || b.Location() != server.URL+app.Path.About() {
		t.Fatalf("javascript: redirect not refused: failed %d at %s", failed, b.Location())
	}
	noProblems(t, b, "refused redirect")
	b.Run(submit("/__out/ok"))
	b.WaitURL(other.URL + "/landing")
	// The form's own address is not in the history, so one step leads back.
	b.Eval(`history.back(); true`, nil)
	b.WaitURL(server.URL + app.Path.About())
}

// drafts says what nav.js and fields.js keep of the form for notes: which history
// entries have text that was typed and not saved.
type drafts struct {
	form  int         // the form on the page, which is the same one after an error
	typed bool        // it has text
	kept  []keptDraft // of the last 20 entries that were left, the latest at the end
	forms int
}

type keptDraft struct {
	entry string
	form  int // 0 without text
}

// leave is for a page that is replaced.
func (d *drafts) leave(entry string) {
	d.kept = slices.DeleteFunc(d.kept, func(k keptDraft) bool { return k.entry == entry })
	k := keptDraft{entry: entry}
	if d.typed {
		k.form = d.form
	}
	d.kept = append(d.kept, k)
	d.kept = d.kept[max(0, len(d.kept)-20):]
}

// arrive is for a page with a new form, which gets the text of the entry after Back.
func (d *drafts) arrive(entry string, back bool) {
	d.forms++
	d.form = d.forms
	d.typed = back && slices.ContainsFunc(d.kept, func(k keptDraft) bool { return k.entry == entry && k.form != 0 })
}

// saved forgets a form that was sent.
func (d *drafts) saved() {
	for i := range d.kept {
		if d.kept[i].form == d.form {
			d.kept[i].form = 0
		}
	}
}

// TestE2EChromeNavRandomWalk takes a seeded random walk over links, history,
// forms, and islands. After every step the page must equal a fresh load, with the text
// that people typed before if they went back, island clicks must count exactly once, and
// nothing may be logged.
func TestE2EChromeNavRandomWalk(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("WEFT_NAV_SEED"); s != "" {
		seed, _ = strconv.ParseUint(s, 10, 64)
	}
	rng := rand.New(rand.NewPCG(seed, seed))
	motion := []string{"no-preference", "reduce"}[rng.IntN(2)]
	t.Logf("seed %d, motion %s (rerun with WEFT_NAV_SEED=%d)", seed, motion, seed)
	srv, server, b, fresh := startNav(t)
	setMotion(b, motion)
	b.Load(server.URL + app.Path.Root())
	b.Mark()
	steps := 80
	if s := os.Getenv("WEFT_NAV_STEPS"); s != "" {
		steps, _ = strconv.Atoi(s)
	}
	created, restored := 0, 0
	fresh.Load(server.URL + app.Path.Root())
	want := fresh.Canon()
	var draft drafts
	draft.arrive("", false)
	keeps := false // fields.js is there, which loads after the first page with a field
	entry := func() (key string) {
		b.Eval(`navigation.currentEntry.key`, &key)
		return key
	}
	for i := range steps {
		if !keeps {
			b.Eval(`!!document.querySelector("input,textarea,select")`, &keeps)
			if keeps {
				b.WaitJS(`performance.getEntriesByType("resource").some((e) => e.name.includes("/chunks/fields-") && e.responseEnd)`)
				time.Sleep(50 * time.Millisecond)
			}
		}
		left := entry()
		var links []string
		b.Eval(`[...document.querySelectorAll("a[href]")].filter(a => a.closest("[data-weft-announcer]") === null && !a.hash).map(a => a.getAttribute("href"))`, &links)
		var forms []string
		b.Eval(`[...document.querySelectorAll("form[id]")].map(f => f.id)`, &forms)
		var step string
		before := b.Location()
		var replay []chromedp.Action // replays a 422 natively in the plain tab
		switch r := rng.IntN(10); {
		case r < 5 && len(links) != 0:
			href := links[rng.IntN(len(links))]
			step = "click " + href
			click := chromedp.Evaluate(`[...document.querySelectorAll("a[href]")].find(a => a.getAttribute("href") === `+strconv.Quote(href)+`).click(); true`, nil)
			if href == app.Path.NotesExportCsv() {
				b.Run(click, chromedp.Sleep(100*time.Millisecond)) // no navigation to wait for
			} else {
				b.Do(click)
			}
		case r == 5 || r == 6:
			step = "back"
			if r == 6 {
				step = "forward"
			}
			var moved bool
			b.Eval(`navigation.canGo`+map[bool]string{true: "Back", false: "Forward"}[r == 5]+` &&
				navigation.`+step+`().finished.then(() => true, () => true)`, &moved)
			if !moved {
				continue
			}
		case (r == 7 || r == 9) && slices.Contains(forms, "new-note"):
			valid := rng.IntN(2) == 0
			title := "Welcome"
			if valid {
				created++
				title = "Walk " + strconv.Itoa(created)
			}
			step = "create " + title
			fill := []chromedp.Action{chromedp.SetValue(`#new-note input[name=title]`, title, chromedp.ByQuery),
				chromedp.SetValue(`#new-note textarea`, "walk", chromedp.ByQuery),
				chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery)}
			if !valid {
				replay = fill
			}
			b.Do(fill...)
		case r == 8:
			sel := ".tally"
			if rng.IntN(2) == 0 {
				sel = "article"
			}
			var count string
			b.Eval(`document.querySelector(`+strconv.Quote(sel+" output")+`)?.textContent ?? ""`, &count)
			if count == "" {
				continue
			}
			step = "island " + sel
			b.Run(chromedp.Click(sel+" button", chromedp.ByQuery))
			n, _ := strconv.Atoi(count)
			b.Run(chromedp.Poll(`document.querySelector(`+strconv.Quote(sel+" output")+`).textContent === `+strconv.Quote(strconv.Itoa(n+1)), nil,
				chromedp.WithPollingTimeout(2*time.Second)))
			time.Sleep(30 * time.Millisecond)
			var after string
			b.Eval(`document.querySelector(`+strconv.Quote(sel+" output")+`).textContent`, &after)
			if after != strconv.Itoa(n+1) {
				t.Fatalf("step %d %s: island counted %s -> %s", i, step, count, after)
			}
		default:
			continue
		}
		b.Settle()
		if !b.Marked() {
			t.Fatalf("step %d %s: full load happened", i, step)
		}
		loc := b.Location()
		// An island click and a download do not navigate: the page must still
		// equal the last expected document, such as a form with errors (island
		// outputs are not compared).
		if strings.HasSuffix(step, app.Path.NotesExportCsv()) {
			if loc != before {
				t.Fatalf("step %d %s: went to %s", i, step, loc)
			}
		} else if !strings.HasPrefix(step, "island") {
			if replay != nil {
				fresh.Load(before)
				fresh.Do(replay...)
			} else {
				fresh.Load(loc)
			}
			if got := fresh.Location(); got != loc {
				t.Fatalf("step %d %s: enhanced at %s, native at %s", i, step, loc, got)
			}
			draft.typed = draft.typed || strings.HasPrefix(step, "create")
			draft.leave(left)
			if replay == nil {
				if strings.HasPrefix(step, "create") {
					draft.saved()
				}
				draft.arrive(entry(), step == "back" || step == "forward")
				if draft.typed {
					restored++
					fresh.Eval(`document.querySelector("#new-note input[name=title]").value = "Welcome"; document.querySelector("#new-note textarea").value = "walk"; true`, nil)
				}
			}
			want = fresh.Canon()
		}
		if d := navtest.Diff(b.Canon(), want); d != "" {
			t.Fatalf("step %d %s at %s: %s", i, step, loc, d)
		}
		noProblems(t, b, fmt.Sprintf("step %d %s", i, step))
	}
	t.Logf("%d steps, %d POSTs, %d times with text after Back", steps, srv.Posts(), restored)
}

// TestE2EChromeNavTransitions checks when page changes are animated, that the
// page works during an animation, and that a cancelled one changes nothing.
func TestE2EChromeNavTransitions(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	next := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/extra.css":
			time.Sleep(100 * time.Millisecond)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, "h1{color:teal}")
		case app.Path.About():
			r.Header.Del("Accept-Encoding")
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, strings.Replace(rec.Body.String(), "</head>", `<link rel="stylesheet" href="/extra.css"></head>`, 1))
		default:
			next.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	// Record each animation: its types, and the page before and after it.
	b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`{
			globalThis.seen = [];
			const start = document.startViewTransition;
			document.startViewTransition = function (o) {
				const from = document.title;
				globalThis.before?.();
				const t = start.call(document, o);
				globalThis.ready = t.ready.then(() => "animated", (e) => e.name);
				globalThis.ended = t.finished;
				t.updateCallbackDone.then(() => seen.push(o.types.join() + ": " + from + " > " + document.title));
				return t;
			};
		}`).Do(ctx)
		return err
	}))
	seen := func(step string, want ...string) {
		t.Helper()
		var got []string
		b.Eval(`seen.splice(0)`, &got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: animations %q, want %q", step, got, want)
		}
		if !b.Marked() {
			t.Fatalf("%s: full load", step)
		}
		noProblems(t, b, step)
	}
	click := func(path string) chromedp.Action {
		return chromedp.Click(`nav a[href="`+path+`"]`, chromedp.ByQuery)
	}

	setMotion(b, "no-preference")
	b.Load(server.URL + app.Path.Root())
	b.Mark()
	b.Do(click(app.Path.Notes()))
	var ready string
	b.Eval(`ready`, &ready)
	if ready != "animated" {
		t.Fatalf("the first animation did not run: %s", ready)
	}
	seen("link", "forward: Notes > Notebook index")
	b.Eval(`navigation.back().finished.then(() => true)`, nil)
	b.Settle()
	seen("back", "back: Notebook index > Notes")
	b.Eval(`navigation.forward().finished.then(() => true)`, nil)
	b.Settle()
	seen("forward", "forward: Notes > Notebook index")

	// A form shown again with its errors is not a page change; its result is.
	submit := func(title string) {
		b.Do(chromedp.SetValue(`#new-note input[name=title]`, title, chromedp.ByQuery),
			chromedp.SetValue(`#new-note textarea`, "text", chromedp.ByQuery),
			chromedp.Click(`#new-note button[type=submit]`, chromedp.ByQuery))
	}
	submit("Welcome")
	seen("422")
	submit("Animated")
	var title string
	b.Run(chromedp.Title(&title))
	seen("form result", "forward: Notebook index > "+title)

	// Links work while an animation is running.
	b.Eval(`document.styleSheets[0].insertRule("::view-transition-group(*), ::view-transition-old(*), ::view-transition-new(*) { animation-duration: 60s }"); true`, nil)
	b.Run(click(app.Path.About()))
	b.WaitJS(`seen.length === 1`)
	b.Eval(`ready`, &ready)
	var running bool
	b.Eval(`document.getAnimations().some((a) => a.effect.pseudoElement?.startsWith("::view-transition") && a.playState === "running")`, &running)
	b.Run(click(app.Path.Root()))
	b.WaitJS(`location.pathname === "/" && seen.length === 2`)
	b.Eval(`document.styleSheets[0].deleteRule(0); true`, nil)
	b.Settle()
	if !running || b.Location() != server.URL+app.Path.Root() {
		t.Fatalf("click during an animation: running %v, at %s", running, b.Location())
	}
	b.Run(chromedp.Title(&title))
	if title != "Notes" {
		t.Fatalf("title after the second click = %q", title)
	}
	b.Eval(`seen.length = 0; true`, nil)

	// Another navigation before the page is swapped leaves the page as it was,
	// without the stylesheet that the new page needed.
	want := b.Canon()
	b.Eval(`globalThis.before = () => { before = null; location.hash = "stay"; }; true`, nil)
	if got := b.Navigate(server.URL + app.Path.About()); !strings.Contains(got, "AbortError") {
		t.Fatalf("cancelled navigation finished with %q", got)
	}
	b.WaitJS(`seen.length === 1`)
	seen("cancelled", "forward: Notes > Notes")
	if d := navtest.Diff(b.Canon(), want); d != "" {
		t.Fatalf("a cancelled navigation changed the page: %s", d)
	}

	// The browser animated a swipe back itself.
	b.Eval(`Object.defineProperty(NavigateEvent.prototype, "hasUAVisualTransition", { get: () => true, configurable: true }); true`, nil)
	b.Do(click(app.Path.Notes()))
	seen("browser's own animation")
	b.Eval(`delete NavigateEvent.prototype.hasUAVisualTransition; true`, nil)

	setMotion(b, "reduce")
	b.Do(click(app.Path.Root()))
	seen("reduced motion")

	// The new page appears together with its stylesheet.
	b.Eval(`new MutationObserver((_, o) => {
		o.disconnect();
		globalThis.color = getComputedStyle(document.querySelector("h1")).color;
	}).observe(document.querySelector("main"), { childList: true }); true`, nil)
	b.Do(click(app.Path.About()))
	var color string
	b.Eval(`color`, &color)
	if color != "rgb(0, 128, 128)" {
		t.Fatalf("the heading of the new page is %s", color)
	}
}

// TestE2EChromeNavLeaks navigates 50 round trips between pages that mount and
// unmount islands and checks that listeners, documents, and nodes do not grow.
func TestE2EChromeNavLeaks(t *testing.T) {
	_, server, b, _ := startNav(t)
	setMotion(b, "no-preference")
	b.Load(server.URL + app.Path.Notes())
	b.Mark()
	counters := func() (docs, nodes, listeners int64) {
		b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
			if err := heapprofiler.CollectGarbage().Do(ctx); err != nil {
				return err
			}
			var err error
			docs, nodes, listeners, err = memory.GetDOMCounters().Do(ctx)
			return err
		}))
		return
	}
	trip := func() {
		for _, path := range []string{app.Path.NotesByID("welcome"), app.Path.About(), app.Path.Notes()} {
			if err := b.Navigate(server.URL + path); err != "" {
				t.Fatal(err)
			}
		}
	}
	for range 5 {
		trip()
	}
	d0, n0, l0 := counters()
	for range 50 {
		trip()
	}
	d1, n1, l1 := counters()
	t.Logf("documents %d->%d nodes %d->%d listeners %d->%d", d0, d1, n0, n1, l0, l1)
	if !b.Marked() || d1 != d0 || l1 != l0 || n1-n0 > 20 {
		t.Fatalf("leak over 150 navigations: documents %d->%d nodes %d->%d listeners %d->%d", d0, d1, n0, n1, l0, l1)
	}
	noProblems(t, b, "leaks")
}

// TestE2EChromeNavTiming measures click to painted content for enhanced and
// full navigation. It only runs with WEFT_NAV_BENCH=1.
func TestE2EChromeNavTiming(t *testing.T) {
	if os.Getenv("WEFT_NAV_BENCH") == "" {
		t.Skip("set WEFT_NAV_BENCH=1 to measure navigation timing")
	}
	_, server, b, _ := startNav(t)
	measure := func(enhanced bool) time.Duration {
		var samples []float64
		for i := range 30 {
			from, to := app.Path.Notes(), app.Path.NotesByID("welcome")
			if i%2 == 1 {
				from, to = to, from
			}
			b.Load(server.URL + from)
			var ms float64
			if enhanced {
				b.Eval(`new Promise((done) => { const t0 = performance.now();
					navigation.navigate(`+strconv.Quote(to)+`).finished.then(() => requestAnimationFrame(() => setTimeout(() => done(performance.now() - t0)))) })`, &ms)
			} else {
				// A full load's paint timeline starts when navigation starts.
				b.Load(server.URL + to)
				b.Eval(`new Promise((done) => new PerformanceObserver((list, obs) => { obs.disconnect(); done(list.getEntries()[0].startTime) }).observe({ type: "paint", buffered: true }))`, &ms)
			}
			if i >= 4 {
				samples = append(samples, ms)
			}
		}
		slices.Sort(samples)
		return time.Duration(samples[len(samples)/2] * float64(time.Millisecond))
	}
	full, enhanced := measure(false), measure(true)
	t.Logf("median click->paint: full load %v, enhanced %v", full, enhanced)
}
