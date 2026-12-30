package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/client"
	"github.com/weftwood/weftwood/internal/navtest"
)

// livePage serves a page with one live block, and returns a function that sends
// new markup for it. It is for what the app of this example does not have.
func livePage(t *testing.T, before, block string) (*httptest.Server, func(html string)) {
	t.Helper()
	patches := make(chan string, 10)
	mux := http.NewServeMux()
	for path, js := range map[string]string{
		"/index.js": client.Source, "/live.js": client.LiveSource,
		"/start.js": `import { startLive } from "./live.js"; startLive();`,
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(js))
		})
	}
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Weft-Live") == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><title>t</title><link rel="icon" href="data:,"><script type="module" src="/start.js"></script><body>%s<!--w:v:a-->%s<!--/w:v:a:h0-->`, before, block)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for html := ":\n\n"; ; {
			_, _ = w.Write([]byte(html))
			w.(http.Flusher).Flush()
			select {
			case html = <-patches:
			case <-r.Context().Done():
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	n := 0
	return srv, func(html string) {
		n++
		patches <- fmt.Sprintf("data: [\"a\",\"h%d\",%q]\n\n", n, html+fmt.Sprintf(`<i id="n">%d</i>`, n))
	}
}

func arrived(n int) string {
	return fmt.Sprintf(`document.querySelector("#n")?.textContent === "%d"`, n)
}

func want(t *testing.T, b *navtest.Browser, checks map[string]string) {
	t.Helper()
	for js, want := range checks {
		var got string
		b.Eval("String("+js+")", &got)
		if got != want {
			t.Errorf("%s is %q, want %q", js, got, want)
		}
	}
}

// Once a field has been used, its attributes no longer change what it shows.
func TestE2EChromeLiveFields(t *testing.T) {
	b := navtest.New(t, 30*time.Second)
	fields := func(text, area string, checked, second bool) string {
		on := func(yes bool, attr string) string {
			if yes {
				return " " + attr
			}
			return ""
		}
		return `<input id="text" value="` + text + `"><textarea id="area">` + area + `</textarea><input id="check" type="checkbox"` + on(checked, "checked") + `>` +
			`<input id="r1" name="r" type="radio"` + on(!second, "checked") + `><input id="r2" name="r" type="radio"` + on(second, "checked") + `>` +
			`<select id="list"><option value="1">1<option value="2"` + on(second, "selected") + `>2</select>`
	}
	srv, send := livePage(t, "", fields("one", "a", false, false))
	b.Load(srv.URL)
	b.WaitJS(connected)
	b.Run(
		chromedp.SendKeys("#area", "mine "),
		chromedp.Click("#check"),
		chromedp.Click("#r2"),
		chromedp.SetValue("#list", "2"),
		chromedp.SendKeys("#text", " typed"),
	)
	// What the server did not change stays, and so does the field with the cursor.
	send(fields("two", "a", false, false))
	b.WaitJS(arrived(1))
	want(t, b, map[string]string{"text.value.includes('typed')": "true", "area.value.includes('mine')": "true", "check.checked": "true", "r2.checked": "true", "list.value": "2"})

	b.Eval("text.blur()", nil)
	send(fields("three", "b", true, true))
	b.WaitJS(arrived(2))
	want(t, b, map[string]string{"text.value": "three", "area.value": "b", "check.checked": "true", "r2.checked": "true", "list.value": "2"})
	send(fields("four", "", false, false))
	b.WaitJS(arrived(3))
	want(t, b, map[string]string{"text.value": "four", "area.value": "", "check.checked": "false", "r1.checked": "true", "r2.checked": "false", "list.value": "1"})
	noProblems(t, b)
}

func TestE2EChromeLiveAddedNodes(t *testing.T) {
	b := navtest.New(t, 30*time.Second)
	const rest = ` <input name="note"> <details><summary>More</summary><p>text</p></details> <x-badge></x-badge> `
	srv, send := livePage(t, `<script>customElements.define("x-badge", class extends HTMLElement { connectedCallback() { this.innerHTML ||= "<b>own</b>"; } });</script>`,
		rest+`<svg><circle id="c" r="5"/><use></use></svg>`)
	b.Load(srv.URL)
	b.WaitJS(connected)
	b.Run(chromedp.Click("summary"), chromedp.SendKeys("input", "keep me"))
	b.Eval(`globalThis.was = [...document.querySelectorAll("input, details, x-badge")]; true`, nil)

	// Nothing has an ID. What is as before keeps its state after something new.
	send(` <p>New</p>` + rest + `<svg><circle id="c" r="5"/><use xlink:href="#c"></use></svg>`)
	b.WaitJS(arrived(1))
	want(t, b, map[string]string{
		`[...document.querySelectorAll("input, details, x-badge")].every((n, i) => n === was[i])`: "true",
		`document.activeElement === was[0] && was[0].value`:                                       "keep me",
		`was[1].open`:      "true",
		`was[2].innerHTML`: "<b>own</b>",
		`document.querySelector("use").href.baseVal`: "#c", // needs the namespace
	})
	noProblems(t, b)
}
