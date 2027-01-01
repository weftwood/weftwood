package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/stream/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

func waitGate(gate <-chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func TestE2EStreamHTTP(t *testing.T) {
	closed := make(chan struct{})
	close(closed)
	restore := app.SetControls(app.Controls{
		WaitSlow:   waitGate(closed),
		WaitFast:   waitGate(closed),
		WaitRows:   waitGate(closed),
		WaitBroken: waitGate(closed),
	})
	t.Cleanup(restore)

	var errCount atomic.Int32
	srv := httptest.NewServer(newHandler(func(*http.Request, int, error) { errCount.Add(1) }))
	t.Cleanup(srv.Close)

	// /about must not stream and must not load weft-route-late.
	res, err := srv.Client().Get(srv.URL + "/about")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Weft-Late") != "" || strings.Contains(string(body), "weft-route-late") {
		t.Fatalf("/about unexpected response: %d header=%v body=%s", res.StatusCode, res.Header, body)
	}
	if res.Header.Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Fatalf("/about CSP = %q", res.Header.Get("Content-Security-Policy"))
	}

	// /?weft-late=wait returns complete HTML without streaming.
	res, err = srv.Client().Get(srv.URL + "/?weft-late=wait")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	html := string(body)
	if res.StatusCode != 200 || res.Header.Get("Weft-Late") != "" {
		t.Fatalf("/?weft-late=wait status=%d header=%v", res.StatusCode, res.Header)
	}
	for _, want := range []string{"Live Report", "Quarterly archive reconciled", "Quick section ready", "Could not load alerts.", "12,480"} {
		if !strings.Contains(html, want) {
			t.Errorf("/?weft-late=wait missing %q", want)
		}
	}
	if errCount.Load() != 1 {
		t.Fatalf("expected 1 late error reported, got %d", errCount.Load())
	}
}

var markers = regexp.MustCompile(`<\?((?:start|end) name="[^"]*")>`)

// withoutPatching sends the markers of late sections as comments. That is what
// browsers without <template for> make of them, so the late module has to do
// the work in Chrome too.
func withoutPatching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("Accept-Encoding")
		next.ServeHTTP(editWriter{w, func(b []byte) []byte { return markers.ReplaceAll(b, []byte("<!--?$1-->")) }}, r)
	})
}

type editWriter struct {
	http.ResponseWriter
	edit func([]byte) []byte
}

func (w editWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w editWriter) WriteHeader(status int) {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(status)
}

func (w editWriter) Write(b []byte) (int, error) {
	if _, err := w.ResponseWriter.Write(w.edit(b)); err != nil {
		return 0, err
	}
	return len(b), nil
}

func TestE2EChromeStreamInitialLoad(t *testing.T) {
	testInitialLoad(t, func(h http.Handler) http.Handler { return h })
}

func TestE2EChromeStreamInitialLoadWithoutPatching(t *testing.T) {
	testInitialLoad(t, withoutPatching)
}

func testInitialLoad(t *testing.T, wrap func(http.Handler) http.Handler) {
	b := navtest.New(t, 60*time.Second)

	slowGate := make(chan struct{})
	fastGate := make(chan struct{})
	rowsGate := make(chan struct{})
	brokenGate := make(chan struct{})
	t.Cleanup(app.SetControls(app.Controls{
		WaitSlow:   waitGate(slowGate),
		WaitFast:   waitGate(fastGate),
		WaitRows:   waitGate(rowsGate),
		WaitBroken: waitGate(brokenGate),
	}))
	var errCount atomic.Int32
	srv := httptest.NewServer(wrap(newHandler(func(_ *http.Request, status int, _ error) {
		if status == http.StatusInternalServerError {
			errCount.Add(1)
		}
	})))
	t.Cleanup(srv.Close)

	// Start navigating without blocking on the full load event (stream stays open).
	go func() {
		_ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/"))
	}()

	// Shell and shell island must become visible and interactive BEFORE any gate is released.
	b.WaitJS(`document.querySelector("#shell-counter button") !== null && document.querySelector("#slow-section .pending") !== null`)

	// Wait for shell island to activate, then click it twice while sections are pending.
	b.WaitJS(`(() => {
		const btn = document.querySelector("#shell-counter button");
		const out = document.querySelector("#shell-counter output");
		if (!btn || !out) return false;
		if (out.textContent === "0") btn.click();
		return out.textContent === "1";
	})()`)
	b.Run(chromedp.Click("#shell-counter button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#shell-counter output")?.textContent === "2"`)

	// Confirm slow section is still pending.
	var slowStillPending bool
	b.Eval(`document.querySelector("#slow-section .pending") !== null`, &slowStillPending)
	if !slowStillPending {
		t.Fatal("slow section resolved before its gate opened")
	}

	// Release fast section FIRST (written SECOND in markup) -> out-of-order arrival.
	close(fastGate)
	b.WaitJS(`document.querySelector("#fast-section .ready")?.textContent === "Quick section ready"`)
	b.Eval(`document.querySelector("#slow-section .pending") !== null`, &slowStillPending)
	if !slowStillPending {
		t.Fatal("slow section should still be pending after fast section arrived")
	}

	// Late island inside fast section must activate and work while slow section is still pending.
	b.WaitJS(`document.querySelector("#late-counter output")?.textContent === "10"`)
	b.Run(chromedp.Click("#late-counter button", chromedp.ByQuery))
	b.Run(chromedp.Click("#late-counter button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#late-counter output")?.textContent === "12"`)

	// Release broken section -> failed block replaces pending markup.
	close(brokenGate)
	b.WaitJS(`document.querySelector("#broken-section .failed")?.textContent === "Could not load alerts."`)

	// Release table rows -> <tr> elements inserted into <tbody>.
	close(rowsGate)
	b.WaitJS(`document.querySelectorAll("#metrics-body tr").length === 2`)
	var cells []string
	b.Eval(`[...document.querySelectorAll("#metrics-body td")].map(td => td.textContent)`, &cells)
	if strings.Join(cells, "|") != "Requests|12,480|P99 Latency|18 ms" {
		t.Fatalf("unexpected table cells: %v", cells)
	}

	// Release slow section -> document finishes cleanly.
	close(slowGate)
	b.WaitJS(`document.querySelector("#slow-section .ready")?.textContent === "Quarterly archive reconciled" && document.readyState === "complete"`)

	// Verify state preserved, no stray templates/markers, no failed attribute, no problems.
	var checks struct {
		ShellOut  string
		LateOut   string
		Templates int
		Markers   int
		Failed    bool
	}
	b.Eval(`({
		ShellOut: document.querySelector("#shell-counter output")?.textContent || "",
		LateOut: document.querySelector("#late-counter output")?.textContent || "",
		Templates: document.querySelectorAll("template").length,
		Markers: document.querySelectorAll("weft-late").length,
		Failed: document.documentElement.matches("[data-weft-late],[data-weft-hold]"),
	})`, &checks)
	if checks.ShellOut != "2" || checks.LateOut != "12" || checks.Templates != 0 || checks.Markers != 0 || checks.Failed {
		t.Fatalf("unexpected final state: %+v", checks)
	}
	if errCount.Load() != 1 {
		t.Fatalf("expected 1 late 500 error reported, got %d", errCount.Load())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("browser problems: %v", p)
	}
}

func TestE2EChromeStreamEnhancedNavAndCancelMidStream(t *testing.T) {
	b := navtest.New(t, 60*time.Second)

	srv := httptest.NewServer(newHandler(func(*http.Request, int, error) {}))
	t.Cleanup(srv.Close)

	// Start on fast /about page and tag document to verify enhanced nav (no full reload).
	b.Load(srv.URL + "/about")
	b.Mark()

	// Part 1: enhanced nav to / shows shell early and fills late sections as gates open.
	slowGate := make(chan struct{})
	fastGate := make(chan struct{})
	rowsGate := make(chan struct{})
	brokenGate := make(chan struct{})
	restore := app.SetControls(app.Controls{
		WaitSlow:   waitGate(slowGate),
		WaitFast:   waitGate(fastGate),
		WaitRows:   waitGate(rowsGate),
		WaitBroken: waitGate(brokenGate),
	})
	defer restore()

	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	// Navigation pending state must finish AT SHELL TIME while all gates are still closed.
	b.WaitJS(`location.pathname === "/" && document.querySelector("#shell-counter button") !== null && !document.documentElement.hasAttribute("data-weft-pending")`)
	if !b.Marked() {
		t.Fatal("expected enhanced navigation, got full reload")
	}
	var title string
	b.Eval(`document.title`, &title)
	if title != "Weftwood Streaming" {
		t.Fatalf("title = %q, want Weftwood Streaming", title)
	}
	// Shell island works immediately while slow sections are still pending.
	b.Run(chromedp.Click("#shell-counter button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#shell-counter output")?.textContent === "1"`)

	// Release fast section -> late island works while slow section is still pending.
	close(fastGate)
	b.WaitJS(`document.querySelector("#late-counter button") !== null`)
	b.Run(chromedp.Click("#late-counter button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#late-counter output")?.textContent === "11"`)

	close(brokenGate)
	close(rowsGate)
	close(slowGate)
	b.WaitJS(`document.querySelector("#slow-section .ready")?.textContent === "Quarterly archive reconciled" && document.querySelectorAll("#metrics-body tr").length === 2`)
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("enhanced nav problems: %v", p)
	}

	// Part 2: navigate back to /about, then to / with a fresh held gate, then navigate away mid-stream!
	b.Do(chromedp.Click("#about-link", chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/about" && document.querySelector("#about-copy") !== null`)

	// Resting on the link also starts and cancels this work, so count what runs.
	var running atomic.Int32
	hold := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	})
	app.SetControls(app.Controls{
		WaitSlow: func(ctx context.Context) error {
			running.Add(1)
			defer running.Add(-1)
			select {
			case <-hold:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		WaitFast:   waitGate(hold),
		WaitRows:   waitGate(hold),
		WaitBroken: waitGate(hold),
	})

	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/" && document.querySelector("#slow-section .pending") !== null && !document.documentElement.hasAttribute("data-weft-pending")`)
	waitRunning(t, &running, 1)

	// Navigate away to /about mid-stream.
	b.Do(chromedp.Click("#about-link", chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/about" && document.querySelector("#about-copy") !== null`)
	if !b.Marked() {
		t.Fatal("navigating away mid-stream caused a full reload")
	}

	// Server work must be cancelled!
	waitRunning(t, &running, 0)

	// No stray content or failed marker on /about.
	var bodyText string
	var failedAttr bool
	b.Eval(`document.body.textContent`, &bodyText)
	b.Eval(`document.documentElement.hasAttribute("data-weft-late")`, &failedAttr)
	if strings.Contains(bodyText, "Quarterly archive") || strings.Contains(bodyText, "Loading archive") || failedAttr {
		t.Fatalf("stray stream state on /about: failed=%v text=%q", failedAttr, bodyText)
	}
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("cancel mid-stream problems: %v", p)
	}
}

// A link or a form that redirects to a page with late sections, as after saving.
// Correcting the URL ends the browser's navigation while the page still streams.
func TestE2EChromeStreamAfterRedirect(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	pages := newHandler(func(*http.Request, int, error) {})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/go" {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		pages.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	var running atomic.Int32
	gate := make(chan struct{})
	wait := func(ctx context.Context) error {
		running.Add(1)
		defer running.Add(-1)
		return waitGate(gate)(ctx)
	}
	t.Cleanup(app.SetControls(app.Controls{WaitSlow: wait}))

	b.Load(srv.URL + "/about")
	b.Mark()
	follow := func() {
		t.Helper()
		b.Eval(`navigation.navigate("/go").finished.catch(() => {}); true`, nil)
		b.WaitJS(`location.pathname === "/" && document.querySelector("#slow-section .pending") !== null && !document.documentElement.hasAttribute("data-weft-pending")`)
		waitRunning(t, &running, 1)
	}
	follow()
	b.Do(chromedp.Click("#about-link", chromedp.ByQuery))
	waitRunning(t, &running, 0) // leaving cancels the work
	follow()
	close(gate)
	b.WaitJS(`document.querySelector("#slow-section .ready")?.textContent === "Quarterly archive reconciled"`)
	if !b.Marked() {
		t.Fatal("full load")
	}
	if p := b.Problems(); len(p) != 0 {
		t.Fatal(p)
	}
}

func waitRunning(t *testing.T, running *atomic.Int32, want int32) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); running.Load() != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d slow functions are running, want %d", running.Load(), want)
		}
	}
}

// The browser is still parsing the first page's response when another page
// replaces it. Sections that arrive afterwards must not appear in the new page.
func TestE2EChromeStreamLeaveFirstPageEarly(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	gate := make(chan struct{})
	t.Cleanup(app.SetControls(app.Controls{
		WaitSlow: waitGate(gate), WaitFast: waitGate(gate), WaitRows: waitGate(gate), WaitBroken: waitGate(gate),
	}))
	srv := httptest.NewServer(newHandler(func(*http.Request, int, error) {}))
	t.Cleanup(srv.Close)

	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`(() => {
		const button = document.querySelector("#shell-counter button");
		if (button && document.querySelector("#shell-counter output").textContent === "0") button.click();
		return document.querySelector("#shell-counter output")?.textContent === "1";
	})()`)
	b.Mark()
	b.Run(chromedp.Click("#about-link", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#about-copy") !== null && document.readyState === "loading"`)
	var before, after string
	b.Eval(`document.body.innerHTML`, &before)
	close(gate)
	b.WaitJS(`document.readyState === "complete"`)
	b.Eval(`document.body.innerHTML`, &after)
	if after != before {
		t.Fatalf("late sections changed the new page:\n%s\nwas:\n%s", after, before)
	}
	if !b.Marked() {
		t.Fatal("the page was reloaded")
	}

	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#slow-section .ready") !== null && !document.documentElement.hasAttribute("data-weft-late")`)
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("browser problems: %v", p)
	}
}

// Chrome puts the sections in place without the late module.
func TestE2EChromeStreamWithoutLateModule(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	gate := make(chan struct{})
	t.Cleanup(app.SetControls(app.Controls{WaitSlow: waitGate(gate)}))
	pages := newHandler(func(*http.Request, int, error) {})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "weft-route-late") {
			http.NotFound(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections) // a failed test leaves the page open

	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`!!document.querySelector("#fast-section .ready") && !!document.querySelector("#broken-section .failed") &&
		document.querySelectorAll("#metrics-body tr").length === 2 && !!document.querySelector("#slow-section .pending")`)
	close(gate)
	b.WaitJS(`!!document.querySelector("#slow-section .ready")`)
	b.WaitJS(`(() => {
		if (document.querySelector("#late-counter output").textContent === "10") document.querySelector("#late-counter button").click();
		return document.querySelector("#late-counter output").textContent === "11";
	})()`)
}

// Chrome shows a section while it is arriving. The late module and the island's
// code can start at that moment, but the island must wait for its end.
func TestE2EChromeStreamIslandArrivesInParts(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	half, rest := make(chan struct{}), make(chan struct{})
	pages := newHandler(func(*http.Request, int, error) {})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "weft-route-late") {
			<-half
		}
		if r.URL.Path == "/" {
			r.Header.Del("Accept-Encoding")
			out := w
			w = editWriter{w, func(p []byte) []byte {
				island, output, ok := strings.Cut(string(p), "<output>")
				if !ok || !strings.Contains(island, "late-counter") {
					return p
				}
				_, _ = io.WriteString(out, island)
				_ = http.NewResponseController(out).Flush()
				close(half)
				select {
				case <-rest:
				case <-r.Context().Done():
				}
				return []byte("<output>" + output)
			}}
		}
		pages.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections) // a failed test leaves the page open

	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`!!document.querySelector("#late-counter button") && !document.querySelector("weft-late")`)
	b.Eval(`Promise.all([...document.querySelectorAll("script[type=module]")].map((s) => import(s.src))).then(() => new Promise((r) => setTimeout(r, 50))).then(() => true)`, nil)
	b.Eval(`document.querySelector("#late-counter button").click()`, nil)
	close(rest)
	b.WaitJS(`document.querySelector("#late-counter output")?.textContent === "10" && !document.documentElement.hasAttribute("data-weft-hold")`)
	b.Run(chromedp.Click("#late-counter button", chromedp.ByQuery), chromedp.Click("#shell-counter button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#late-counter output").textContent === "11" && document.querySelector("#shell-counter output").textContent === "1"`)
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("browser problems: %v", p)
	}
}

// A visitor who leaves while half of a section is here must not take its waiting
// islands to the next page.
func TestE2EChromeStreamLeaveInsideSection(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	var loads atomic.Int32
	again := make(chan struct{})
	later := func(ctx context.Context) error {
		if loads.Load() > 1 {
			return waitGate(again)(ctx)
		}
		select {
		case <-time.After(60 * time.Millisecond):
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	t.Cleanup(app.SetControls(app.Controls{WaitSlow: later, WaitFast: later, WaitRows: later, WaitBroken: later}))
	pages := newHandler(func(*http.Request, int, error) {})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && loads.Add(1) == 1 {
			r.Header.Del("Accept-Encoding")
			out := w
			w = editWriter{w, func(p []byte) []byte {
				if island, _, ok := strings.Cut(string(p), "<output>"); ok && strings.Contains(island, "late-counter") {
					_, _ = io.WriteString(out, island)
					_ = http.NewResponseController(out).Flush()
					<-r.Context().Done()
				}
				return p
			}}
		}
		pages.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections)

	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`document.documentElement.hasAttribute("data-weft-hold") && !!document.querySelector("#late-counter button")`)
	b.Mark()
	b.Run(chromedp.Click("#about-link", chromedp.ByQuery))
	b.WaitJS(`!!document.querySelector("#about-copy")`)
	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	b.WaitJS(`(() => {
		const output = document.querySelector("#shell-counter output");
		if (output?.textContent === "0") document.querySelector("#shell-counter button").click();
		return output?.textContent === "1";
	})()`)
	if !b.Marked() {
		t.Fatal("the page was reloaded")
	}
	close(again)
	b.WaitJS(`!!document.querySelector("#slow-section .ready")`)
}

func TestE2EChromeStreamJavaScriptDisabled(t *testing.T) {
	b := navtest.New(t, 60*time.Second)

	// The page streams, so Chrome shows each section in its place. At the end it
	// follows <noscript><meta http-equiv="refresh" content="0;url=/?weft-late=wait"></noscript>,
	// which other browsers need.
	gate := make(chan struct{})
	t.Cleanup(app.SetControls(app.Controls{WaitSlow: waitGate(gate)}))
	srv := httptest.NewServer(newHandler(func(*http.Request, int, error) {}))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections) // a failed test leaves the page open

	b.Run(emulation.SetScriptExecutionDisabled(true))
	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`location.search === "" && document.readyState === "loading" && !!document.querySelector("#slow-section .pending") &&
		!!document.querySelector("#fast-section .ready") && !!document.querySelector("#broken-section .failed") &&
		document.querySelector("#metrics-body").innerText.includes("12,480")`)
	close(gate)

	// Poll via DOM retrieval (Eval still works with CDP even with page JS disabled,
	// or we can wait for location.search and DOM text via chromedp.Text).
	deadline := time.Now().Add(10 * time.Second)
	for {
		var loc, body string
		if chromedp.Run(b.Ctx, chromedp.Location(&loc), chromedp.Text("body", &body, chromedp.ByQuery)) == nil &&
			strings.Contains(loc, "weft-late=wait") &&
			strings.Contains(body, "Quarterly archive reconciled") {
			for _, want := range []string{"Live Report", "Quick section ready", "Could not load alerts.", "12,480", "18 ms"} {
				if !strings.Contains(body, want) {
					t.Fatalf("no-JS page missing %q:\n%s", want, body)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			var loc, body string
			_ = chromedp.Run(b.Ctx, chromedp.Location(&loc), chromedp.Text("body", &body, chromedp.ByQuery))
			t.Fatalf("timed out waiting for no-JS refresh (loc=%q body=%q)", loc, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestE2EChromeStreamBrokenMidStreamNav(t *testing.T) {
	b := navtest.New(t, 60*time.Second)

	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	t.Cleanup(app.SetControls(app.Controls{
		WaitSlow:   waitGate(hold),
		WaitFast:   waitGate(hold),
		WaitRows:   waitGate(hold),
		WaitBroken: waitGate(hold),
	}))

	dropNow := make(chan struct{})
	base := newHandler(func(*http.Request, int, error) {})
	// Wrap handler: on Weft-Nav: 1 for /, wait until client has rendered the shell, then abort TCP.
	breaking := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && r.Header.Get("Weft-Nav") == "1" {
			sw := &dropAfterShellWriter{ResponseWriter: w, dropNow: dropNow}
			base.ServeHTTP(sw, r)
			return
		}
		base.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(breaking)
	t.Cleanup(srv.Close)

	b.Load(srv.URL + "/about")
	b.Mark()
	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/" && document.querySelector("#slow-section .pending") !== null && !document.documentElement.hasAttribute("data-weft-pending")`)
	close(dropNow)

	b.WaitJS(`document.documentElement.getAttribute("data-weft-late") === "failed"`)
	if !b.Marked() {
		t.Fatal("broken stream should not reload the page")
	}
	var hasPending bool
	b.Eval(`document.querySelector("#slow-section .pending") !== null`, &hasPending)
	if !hasPending {
		t.Fatal("broken stream should leave pending markup in place")
	}
}

type dropAfterShellWriter struct {
	http.ResponseWriter
	dropNow <-chan struct{}
	once    sync.Once
}

func (w *dropAfterShellWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	w.once.Do(func() {
		go func() {
			<-w.dropNow
			if conn, _, err := http.NewResponseController(w.ResponseWriter).Hijack(); err == nil {
				if tcp, ok := conn.(*net.TCPConn); ok {
					_ = tcp.SetLinger(0)
				}
				_ = conn.Close()
			}
		}()
	})
}

// Text comes back in the shell at once, and in a late section when that arrives, also
// after people left before that.
func TestE2EChromeStreamBackKeepsFields(t *testing.T) {
	for name, wrap := range map[string]func(http.Handler) http.Handler{
		"patching": func(h http.Handler) http.Handler { return h }, "without patching": withoutPatching,
	} {
		t.Run(name, func(t *testing.T) {
			b := navtest.New(t, 60*time.Second)
			closed := make(chan struct{})
			close(closed)
			var mu sync.Mutex
			gate := closed
			t.Cleanup(app.SetControls(app.Controls{
				WaitSlow: func(ctx context.Context) error {
					mu.Lock()
					g := gate
					mu.Unlock()
					return waitGate(g)(ctx)
				},
				WaitFast: waitGate(closed), WaitRows: waitGate(closed), WaitBroken: waitGate(closed),
			}))
			hold := func() (release func()) {
				g := make(chan struct{})
				mu.Lock()
				gate = g
				mu.Unlock()
				return sync.OnceFunc(func() { close(g) })
			}
			pages := newHandler(func(*http.Request, int, error) {})
			srv := httptest.NewServer(wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					pages.ServeHTTP(w, r)
					return
				}
				r.Header.Del("Accept-Encoding")
				pages.ServeHTTP(editWriter{w, func(p []byte) []byte {
					p = []byte(strings.Replace(string(p), "</h1>", `</h1><form id="shell"><input name="a"></form>`, 1))
					return []byte(strings.Replace(string(p), "Quarterly archive reconciled</p>", `Quarterly archive reconciled</p><form id="late"><input name="a"></form>`, 1))
				}}, r)
			})))
			t.Cleanup(srv.Close)
			// It is there before the module for fields, as calc.js can be.
			b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
				_, err := page.AddScriptToEvaluateOnNewDocument(`addEventListener("weft:change", () => globalThis.last = document.querySelector("#late input")?.value)`).Do(ctx)
				return err
			}))
			b.Load(srv.URL + "/")
			b.Mark()
			b.WaitJS(`!!document.querySelector("#late input") && performance.getEntriesByType("resource").some((e) => e.name.includes("/chunks/fields-") && e.responseEnd)`)
			time.Sleep(50 * time.Millisecond)
			b.Eval(`document.querySelector("#shell input").value = "shell"; document.querySelector("#late input").value = "late"; true`, nil)
			step := func(code string) { b.Do(chromedp.Evaluate(code, nil)) }
			const link, back = `document.querySelector("nav a[href='/about']").click()`, `history.back()`
			step(link)

			release := hold()
			t.Cleanup(release)
			step(back)
			b.WaitJS(`document.querySelector("#shell input").value === "shell" && !document.querySelector("#late")`)
			step(link) // before the section is there
			release()
			release = hold()
			t.Cleanup(release)
			step(back)
			b.Eval(`document.querySelector("#shell input").value = "changed"; true`, nil)
			release()
			b.WaitJS(`!!document.querySelector("#late input")`)
			var got string
			b.Eval(`[...document.querySelectorAll("form input[name=a]")].map((e) => e.value) + "," + last`, &got)
			if got != "changed,late,late" || !b.Marked() {
				t.Errorf("the fields are %q, same document %v", got, b.Marked())
			}
			if p := b.Problems(); len(p) != 0 {
				t.Error(p)
			}
		})
	}
}
