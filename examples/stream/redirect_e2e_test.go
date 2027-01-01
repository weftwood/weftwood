package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/stream/app"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/route"
)

// Another service answers that the session has ended, once gate is open.
func endSession(t *testing.T, gate <-chan struct{}) {
	quick := make(chan struct{})
	close(quick)
	never := waitGate(nil)
	t.Cleanup(app.SetControls(app.Controls{
		WaitSlow: func(ctx context.Context) error {
			if err := waitGate(gate)(ctx); err != nil {
				return err
			}
			return route.Redirect("/about?next=/&a=%22", http.StatusSeeOther)
		},
		WaitFast: waitGate(quick), WaitRows: never, WaitBroken: never,
	}))
}

const signedOut = `location.search === "?next=/&a=%22" && !!document.querySelector("#about-copy") && document.readyState === "complete" &&
	!document.documentElement.matches("[data-weft-late],[data-weft-hold],[data-weft-pending]")`

// Records what a person would see of a failure, also in a page that is then left.
const watchFailure = `new MutationObserver(() => {
	if (document.querySelector("#slow-section .failed") || document.documentElement.hasAttribute("data-weft-late")) console.error("failure shown");
}).observe(document, { subtree: true, childList: true, attributes: true }); true`

func streamServer(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.Server {
	srv := httptest.NewServer(wrap(newHandler(func(_ *http.Request, status int, err error) { t.Errorf("reported %d: %v", status, err) })))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections) // a failed test leaves the page open
	return srv
}

func TestE2EChromeStreamRedirect(t *testing.T) {
	for name, wrap := range map[string]func(http.Handler) http.Handler{
		"patching": func(h http.Handler) http.Handler { return h }, "without patching": withoutPatching,
	} {
		for _, enhanced := range []bool{false, true} {
			kind := "/first load"
			if enhanced {
				kind = "/enhanced"
			}
			t.Run(name+kind, func(t *testing.T) {
				b := navtest.New(t, 60*time.Second)
				gate := make(chan struct{})
				endSession(t, gate)
				srv := streamServer(t, wrap)
				b.Load(srv.URL + "/about")
				var before, after int
				b.Eval(`history.length`, &before)
				if enhanced {
					b.Mark()
					b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
				} else {
					b.Eval(`document.querySelector("#stream-link").dataset.weftNav = "off"; document.querySelector("#stream-link").click()`, nil)
				}
				// An earlier section is there and its island runs.
				b.WaitJS(`location.pathname === "/" && !!document.querySelector("#slow-section .pending") && (() => {
					const out = document.querySelector("#late-counter output");
					if (out?.textContent === "10") document.querySelector("#late-counter button").click();
					return out?.textContent === "11";
				})()`)
				b.Eval(watchFailure, nil)
				close(gate)
				b.WaitJS(signedOut)
				if enhanced && !b.Marked() {
					t.Error("full load")
				}
				b.Eval(`history.length`, &after)
				if after != before+1 {
					t.Errorf("%d history entries, was %d", after, before)
				}
				// Back leads to the page before, not through the one that redirects.
				b.Eval(`history.back()`, nil)
				b.WaitJS(`location.pathname === "/about" && location.search === "" && document.readyState === "complete"`)
				if p := b.Problems(); len(p) != 0 {
					t.Error(p)
				}
			})
		}
	}
}

// A section that redirects must not take people away from the page that they have
// gone to since, also while the browser still parses the first response.
func TestE2EChromeStreamRedirectAfterLeaving(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	gate := make(chan struct{})
	endSession(t, gate)
	srv := streamServer(t, func(h http.Handler) http.Handler { return h })
	go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
	b.WaitJS(`(() => {
		const button = document.querySelector("#shell-counter button");
		if (button && document.querySelector("#shell-counter output").textContent === "0") button.click();
		return document.querySelector("#shell-counter output")?.textContent === "1";
	})()`)
	b.Mark()
	b.Run(chromedp.Click("#about-link", chromedp.ByQuery))
	b.WaitJS(`!!document.querySelector("#about-copy") && document.readyState === "loading"`)
	b.Eval(`navigation.addEventListener("navigate", (e) => console.error("goes to " + e.destination.url)); true`, nil)
	close(gate)
	b.WaitJS(`document.readyState === "complete" && !document.querySelector("weft-late,noscript[title]")`)
	if !b.Marked() || !strings.HasSuffix(b.Location(), "/about") {
		t.Errorf("taken to %s", b.Location())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Error(p)
	}
}

// The second click ends the first navigation, whose page then redirects.
func TestE2EChromeStreamRedirectSecondClick(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	var running atomic.Int32
	t.Cleanup(app.SetControls(app.Controls{WaitSlow: func(ctx context.Context) error {
		running.Add(1)
		defer running.Add(-1)
		<-ctx.Done()
		return route.Redirect("/about?wrong", http.StatusSeeOther)
	}}))
	srv := streamServer(t, func(h http.Handler) http.Handler { return h })
	b.Load(srv.URL + "/about")
	b.Mark()
	b.Run(chromedp.Click("#stream-link", chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/" && !!document.querySelector("#slow-section .pending") && !document.documentElement.hasAttribute("data-weft-pending")`)
	waitRunning(t, &running, 1)
	b.Do(chromedp.Click("#about-link", chromedp.ByQuery))
	waitRunning(t, &running, 0)
	if problem := b.Navigate("/about?stay"); problem != "" {
		t.Error(problem)
	}
	if !b.Marked() || !strings.HasSuffix(b.Location(), "/about?stay") {
		t.Errorf("taken to %s", b.Location())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Error(p)
	}
}

// Resting on the link loads the page ahead. The person stays until the click.
func TestE2EChromeStreamRedirectPrefetch(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	gate := make(chan struct{})
	close(gate)
	endSession(t, gate)
	var ahead, loads atomic.Int32
	srv := streamServer(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r)
			if r.URL.Path == "/" {
				loads.Add(1)
			} else if r.Header.Get("Weft-Nav") == "prefetch" {
				ahead.Add(1)
			}
		})
	})
	b.Load(srv.URL + "/about")
	b.Mark()
	b.Eval(`document.querySelector("#stream-link").dispatchEvent(new PointerEvent("pointerover", { bubbles: true })); true`, nil)
	waitRunning(t, &ahead, 1) // the address that the prefetch was sent to
	if !strings.HasSuffix(b.Location(), "/about") {
		t.Fatalf("the prefetch went to %s", b.Location())
	}
	b.Do(chromedp.Evaluate(`document.querySelector("#stream-link").click()`, nil))
	b.WaitJS(signedOut)
	if !b.Marked() || loads.Load() != 1 {
		t.Errorf("same page %v, %d loads", b.Marked(), loads.Load())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Error(p)
	}
}

// Without scripts, the page reloads itself and waits. That answer, or the <meta> in
// the stream, leads to the target.
func TestE2EChromeStreamRedirectJavaScriptDisabled(t *testing.T) {
	for _, only := range []string{"", "reload", "stream"} {
		t.Run(only, func(t *testing.T) {
			b := navtest.New(t, 60*time.Second)
			gate := make(chan struct{})
			endSession(t, gate)
			var waited atomic.Int32
			srv := streamServer(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.Contains(r.URL.RawQuery, "weft-late=wait") {
						waited.Add(1)
					}
					r.Header.Del("Accept-Encoding")
					h.ServeHTTP(editWriter{w, func(p []byte) []byte {
						s := string(p)
						if cut := strings.Contains(s, "weft-late=wait"); only == "stream" && cut || only == "reload" && !cut {
							s = strings.ReplaceAll(s, `http-equiv="refresh"`, "")
						}
						return []byte(s)
					}}, r)
				})
			})
			b.Run(emulation.SetScriptExecutionDisabled(true))
			go func() { _ = chromedp.Run(b.Ctx, chromedp.Navigate(srv.URL+"/")) }()
			b.WaitJS(`!!document.querySelector("#slow-section .pending")`)
			close(gate)
			b.WaitJS(signedOut)
			if only == "reload" && waited.Load() != 1 || only == "stream" && waited.Load() != 0 {
				t.Errorf("%d reloads", waited.Load())
			}
		})
	}
}

func TestE2EStreamRedirectHTTP(t *testing.T) {
	gate := make(chan struct{})
	close(gate)
	endSession(t, gate)
	srv := streamServer(t, func(h http.Handler) http.Handler { return h })
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(srv.URL + "/?weft-late=wait")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/about?next=/&a=%22" {
		t.Errorf("%d %v", res.StatusCode, res.Header)
	}
}
