package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/stream/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

// Styles from data reach a late section, an island whose state changes, and a
// page after a click on a link: with the typed attr() of CSS, without JavaScript,
// and with the script for browsers that have no typed attr().
func TestE2EChromeStyles(t *testing.T) {
	if testing.Short() || os.Getenv("CHROME_PATH") == "" {
		t.Skip("set CHROME_PATH and run without -short")
	}
	open := make(chan struct{})
	close(open)
	t.Cleanup(app.SetControls(app.Controls{
		WaitSlow: waitGate(open), WaitFast: waitGate(open), WaitRows: waitGate(open), WaitBroken: waitGate(open),
	}))
	handler := newHandler(nil)

	for _, mode := range []string{"attr", "no script", "old browser"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "old browser" && strings.HasSuffix(r.URL.Path, ".css") {
					// Such a browser skips the block, because of its condition.
					rec := httptest.NewRecorder()
					r.Header.Del("Accept-Encoding")
					handler.ServeHTTP(rec, r)
					w.Header().Set("Content-Type", "text/css")
					_, _ = io.WriteString(w, strings.ReplaceAll(rec.Body.String(), "@supports", "@supports (no:no) and "))
					return
				}
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			b := navtest.New(t, 60*time.Second)
			switch mode {
			case "no script":
				b.Run(emulation.SetScriptExecutionDisabled(true))
			case "old browser":
				b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
					_, err := page.AddScriptToEvaluateOnNewDocument(`CSS.supports = () => false`).Do(ctx)
					return err
				}))
			}

			const read = `[...document.querySelectorAll(".meter")].map((e) => {
				const s = getComputedStyle(e);
				return s.backgroundSize + " " + s.backgroundImage.replace(/^linear-gradient\((.*?\)).*$/, "$1");
			}).join(", ") + " | " + getComputedStyle(document.querySelector("#shell-counter")).borderLeftWidth
				+ " | " + document.querySelectorAll("[style]").length`
			expect := func(count, inline string) {
				t.Helper()
				var got string
				b.Eval(read, &got)
				want := "78% 3px rgb(37, 99, 235), 32% 3px oklch(0.6 0.1 180) | " + count + " | " + inline
				if got != want {
					t.Errorf("got %s, want %s", got, want)
				}
			}
			inline := "0"
			if mode == "old browser" {
				inline = "3"
			}
			b.Run(chromedp.Navigate(server.URL+"/about"), chromedp.Navigate(server.URL+"/"))
			b.WaitJS(`document.querySelectorAll(".meter").length === 2`)
			expect("0px", inline)
			if mode == "no script" {
				return
			}

			b.Run(chromedp.Click("#shell-counter button", chromedp.ByQuery), chromedp.Click("#shell-counter button", chromedp.ByQuery))
			b.WaitJS(`document.querySelector("#shell-counter output").textContent === "2"`)
			expect("4px", inline)

			// A value cannot load a file.
			var loaded string
			b.Eval(`(() => {
				const e = document.querySelector(".meter"), read = () => getComputedStyle(e).backgroundImage;
				e.setAttribute("data-style-color", "red) , url(/x.png), linear-gradient(red");
				return new Promise((done) => setTimeout(() => done(read()), 50));
			})()`, &loaded)
			if strings.Contains(loaded, "url") {
				t.Errorf("a value loads a file: %s", loaded)
			}

			// A page without styles from data does not load their code.
			b.Load(server.URL + "/about")
			var linked bool
			b.Eval(`!!document.querySelector('[href*="weft-route-style"], [src*="weft-route-style"]')`, &linked)
			if linked {
				t.Error("a page without styles from data loads their code")
			}
			b.Mark()
			b.Run(chromedp.Click(`nav a[href="/"]`, chromedp.ByQuery))
			b.WaitJS(`document.querySelectorAll(".meter").length === 2 && !document.documentElement.hasAttribute("data-weft-pending")`)
			expect("0px", inline)
			if !b.Marked() {
				t.Error("the link loaded a new page")
			}
			if problems := b.Problems(); len(problems) != 0 {
				t.Errorf("problems: %v", problems)
			}
		})
	}
}
