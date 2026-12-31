package webtest_test

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/weftwood/weftwood/webtest"
)

// recorder is a testing.TB that keeps what a failing test would print.
type recorder struct {
	testing.TB
	errors, logs []string
	cleanups     []func()
}

func (r *recorder) Helper()                   {}
func (r *recorder) Log(a ...any)              { r.logs = append(r.logs, fmt.Sprint(a...)) }
func (r *recorder) Error(a ...any)            { r.errors = append(r.errors, fmt.Sprint(a...)) }
func (r *recorder) Errorf(f string, a ...any) { r.errors = append(r.errors, fmt.Sprintf(f, a...)) }
func (r *recorder) Fatal(a ...any)            { r.Error(a...); runtime.Goexit() }
func (r *recorder) Fatalf(f string, a ...any) {
	r.Errorf(f, a...)
	runtime.Goexit()
}
func (r *recorder) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }

// record runs fn as a test would and returns its failures and logs.
func record(fn func(testing.TB)) (failures, logs string) {
	r := &recorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			for _, f := range r.cleanups {
				f()
			}
		}()
		fn(r)
	}()
	<-done
	return strings.Join(r.errors, "\n"), strings.Join(r.logs, "\n")
}

// app serves pages from a map of path to HTML; a value that starts with "js:"
// is a script.
func app(pages map[string]string) *http.ServeMux {
	mux := http.NewServeMux()
	for path, body := range pages {
		if path == "/" {
			path = "/{$}"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			if js, ok := strings.CutPrefix(body, "js:"); ok {
				w.Header().Set("Content-Type", "text/javascript")
				_, _ = io.WriteString(w, js)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>T</title>"+body)
		})
	}
	return mux
}

func TestFailures(t *testing.T) {
	const page = `<h1>Shop</h1><p>4.50 left, 14 sold, Adams</p>
<button>Buy now</button><button disabled>Refund</button><button hidden>Secret</button>
<a href="/a">Open</a><a href="/b">Open</a>
<form action="/x"><label>Email <input name="email" type="email" required maxlength="20"></label>
<label>Age <input name="age" type="number"></label><label>Code <input name="code" readonly></label>
<label>Size <select name="size"><option>S</option><option>M</option></select></label>
<label><input type="radio" name="pay" value="card"> Card</label><button>Send</button></form>
<ul><li>One</li><li>Two</li></ul><p hidden>Behind</p>`
	for _, c := range []struct {
		name string
		do   func(*webtest.Page)
		want []string
	}{
		{"missing button", func(p *webtest.Page) { p.Click("Sell") }, []string{`Click("Sell"): no button or link is called "Sell"; there are button "Buy now", button "Refund", link "Open"`, "The page at / (status 200) shows:\n    Shop"}},
		{"disabled", func(p *webtest.Page) { p.Click("Refund") }, []string{`button "Refund" is disabled`}},
		{"hidden", func(p *webtest.Page) { p.Click("Secret") }, []string{`button "Secret" is on the page but not visible`}},
		{"two links", func(p *webtest.Page) { p.Click("Open") }, []string{`2 buttons and links are called "Open": <a href="/a"></a> <a href="/b"></a>; use Within to choose one`}},
		{"missing text", func(p *webtest.Page) { p.See("Welcome") }, []string{`See("Welcome"): it is not on the page`}},
		{"part of a number", func(p *webtest.Page) { p.See("4") }, []string{"only part of a longer word or number"}},
		{"part of a decimal", func(p *webtest.Page) { p.See("50") }, []string{"only part of a longer word or number"}},
		{"part of a name", func(p *webtest.Page) { p.See("Adam") }, []string{`"4.50 left, 14 sold, Adams"`[20:]}},
		{"capitals", func(p *webtest.Page) { p.See("shop") }, []string{`with other capital letters: "Shop"`}},
		{"hidden text", func(p *webtest.Page) { p.See("Behind") }, []string{"on the page but not visible"}},
		{"unwanted text", func(p *webtest.Page) { p.DontSee("Shop") }, []string{`DontSee("Shop"): it is on the page`}},
		{"missing field", func(p *webtest.Page) { p.Fill("Phone", "1") }, []string{`no field is called "Phone"; there are field "Email", field "Age"`}},
		{"not a number", func(p *webtest.Page) { p.Fill("Age", "old") }, []string{`a browser does not accept "old" in "Age" (type=number)`}},
		{"read-only", func(p *webtest.Page) { p.Fill("Code", "1") }, []string{`field "Code" is read-only`}},
		{"too long", func(p *webtest.Page) { p.Fill("Email", strings.Repeat("a", 21)) }, []string{`takes at most 20 characters`, "SkipBrowserChecks"}},
		{"list", func(p *webtest.Page) { p.Fill("Size", "M") }, []string{"use Choose"}},
		{"missing option", func(p *webtest.Page) { p.Choose("Size", "L") }, []string{`"Size" has no option "L"; it has "S", "M"`}},
		{"empty required", func(p *webtest.Page) { p.Click("Send") }, []string{`the browser did not send the form: "Email": Please fill out this field.`, "SkipBrowserChecks"}},
		{"wrong address", func(p *webtest.Page) { p.At("/shop") }, []string{`At("/shop"): the page is at /`}},
		{"wrong status", func(p *webtest.Page) { p.Status(404) }, []string{"the status is 200"}},
		{"nothing within", func(p *webtest.Page) { p.Within("li", "Three").See("Three") }, []string{`nothing on the page matches li with "Three"`}},
		{"several within", func(p *webtest.Page) { p.Within("li").See("One") }, []string{"2 elements match li"}},
		{"bad selector", func(p *webtest.Page) { p.Within("li[").See("One") }, []string{"not a valid selector"}},
		{"bad key", func(p *webtest.Page) { p.Press("Super+k") }, []string{`unknown key "Super"`}},
		{"uncheck radio", func(p *webtest.Page) { p.Check("Card"); p.Uncheck("Card") }, []string{"is a radio button"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := record(func(tb testing.TB) { c.do(webtest.Open(tb, app(map[string]string{"/": page}), "/")) })
			for _, want := range c.want {
				if !strings.Contains(got, strings.Trim(want, `"`)) && !strings.Contains(got, want) {
					t.Errorf("got\n%s\nwant %q", got, want)
				}
			}
			if got == "" {
				t.Error("the test did not fail")
			}
		})
	}
}

func TestScriptErrors(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"thrown", `throw new Error("boom")`, "JavaScript error on /: Error: boom\n    at /s.js:1"},
		{"in a listener", `document.querySelector("button").addEventListener("click", () => { null.x })`, "TypeError: Cannot read property 'x' of null"},
		{"in a timer", `setTimeout(() => { throw new RangeError("late") }, 1)`, "RangeError: late"},
		{"in a promise", `Promise.reject(new Error("lost"))`, "Unhandled promise rejection: Error: lost"},
		{"missing global", `new WebGLRenderingThing()`, "If WebGLRenderingThing works in a browser, webtest does not have it"},
		{"formatter", `const f = new Intl.NumberFormat("en"); document.title = "loaded"; f.format(1)`, "webtest has no Intl.NumberFormat; test this part in Chrome"},
		{"known gap", `new WebSocket("wss://x")`, "webtest has no WebSocket; test this part in Chrome"},
		{"syntax", `let = = 1`, "https://example.com/s.js:1:"},
		{"missing module", `import "/nope.js"`, "GET /nope.js answered 404"},
		{"bare import", `import "react"`, `Failed to resolve module specifier "react"`},
		{"await", `await 1; export {}`, "cannot run a module with await outside a function"},
		{"endless", `for (;;);`, "JavaScript ran for more than"},
		{"failed island", `document.body.dataset.island = "body"; document.body.dispatchEvent(new CustomEvent("weftwood:island-error", { bubbles: true, detail: new Error("no module") }))`, "island body: Error: no module"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "endless" {
				webtest.SetPatience(t, 200*time.Millisecond)
			}
			got, _ := record(func(tb testing.TB) {
				page := webtest.Open(tb, app(map[string]string{"/": `<button type="button">Go</button><script type="module" src="/s.js"></script>`, "/s.js": "js:" + c.script}), "/")
				page.Click("Go")
			})
			if !strings.Contains(got, c.want) {
				t.Errorf("got\n%s\nwant %q", got, c.want)
			}
		})
	}
	t.Run("handled", func(t *testing.T) {
		got, logs := record(func(tb testing.TB) {
			webtest.Open(tb, app(map[string]string{"/": `<script type="module" src="/s.js"></script>`, "/s.js": `js:Promise.reject(1).catch(() => {}); console.warn("careful", { a: 1 }); addEventListener("error", (e) => e.preventDefault()); setTimeout(() => { throw 1 })`}), "/")
		})
		if got != "" || !strings.Contains(logs, `console.warn: careful {"a":1}`) {
			t.Errorf("failures %q, logs %q", got, logs)
		}
	})
}

func TestSkipIslands(t *testing.T) {
	const start = `js:new Intl.NumberFormat("en");
		const run = () => { for (const el of document.querySelectorAll("[data-island]")) {
			if (el.dataset.island.endsWith("Chart")) throw new Error("no canvas");
			el.append(" started");
		} };
		run();
		document.querySelector("button").addEventListener("click", () => { document.querySelector("#late").innerHTML = '<p data-island="Chart">late chart</p>'; run(); });`
	pages := app(map[string]string{
		"/": `<div data-island="weftRoute12ab_Chart">12 sales<p data-island="Legend">legend</p></div><p data-island="BarChart2">bars</p>
			<div id="late"></div><button type="button">More</button><script type="module" src="/s.js"></script>`,
		"/s.js": start,
	})
	page := webtest.Open(t, pages, "/", webtest.SkipIslands("Chart"))
	page.See("12 sales")
	page.See("legend started")
	page.See("bars started")
	page.Click("More")
	page.See("late chart")

	if got, _ := record(func(tb testing.TB) { webtest.Open(tb, pages, "/") }); !strings.Contains(got, "no canvas") {
		t.Errorf("without the option: %s", got)
	}
	got, _ := record(func(tb testing.TB) { webtest.Open(tb, pages, "/", webtest.SkipIslands("Chart", "Chrat")) })
	if got != `SkipIslands("Chrat"): there was no such island on the pages of this test` {
		t.Errorf("a wrong name: %s", got)
	}
}

func TestPolicy(t *testing.T) {
	const page = `<script>window.ran = 1</script><script nonce="n1">window.nonce = 1</script><button type="button" onclick="document.title = 'x'">B</button><form action="https://other.example/x"><button>Send</button></form>`
	for _, c := range []struct {
		policy string
		want   []string
	}{
		{"", nil},
		{"script-src 'unsafe-inline'", nil},
		{"script-src 'self'", []string{"blocks this inline script: window.ran = 1", "blocks this inline script: window.nonce = 1", `blocks onclick="document.title = 'x'" on <button>`}},
		{"default-src 'self' 'nonce-n1'", []string{"blocks this inline script: window.ran = 1", "blocks onclick"}},
		{"form-action 'self'", []string{"(form-action) blocks a form sent to https://other.example/x"}},
	} {
		got, _ := record(func(tb testing.TB) {
			h := app(map[string]string{"/": page})
			p := webtest.Open(tb, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.policy != "" {
					w.Header().Set("Content-Security-Policy", c.policy)
				}
				h.ServeHTTP(w, r)
			}), "/")
			p.Click("B")
			p.Click("Send")
		})
		if n := strings.Count(got, "Content-Security-Policy"); n != len(c.want) {
			t.Errorf("%s: %d reports, want %d:\n%s", c.policy, n, len(c.want), got)
		}
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: got\n%s\nwant %q", c.policy, got, want)
			}
		}
	}
}

func TestRequests(t *testing.T) {
	mux := app(map[string]string{"/": `<a href="/show#part">Show</a><a href="/away">Pay</a><a href="mailto:a@b.c">Mail</a>
<form method="post" action="/login"><label>Name <input name="name"></label><button name="how" value="fast">Log in</button></form>
<form method="post" action="/again"><input type="hidden" name="k" value="v"><button>Again</button></form><form action="/find"><label>Find <input name="q"></label></form>`})
	show := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<pre>%s</pre>", html.EscapeString(fmt.Sprintf("%s %s body=%s cookie=%s site=%s origin=%s referer=%s tls=%v type=%s",
			r.Method, r.URL, body, r.Header.Get("Cookie"), r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin"), r.Header.Get("Referer"), r.TLS != nil, r.Header.Get("Content-Type"))))
	}
	mux.HandleFunc("/show", show)
	mux.HandleFunc("/find", show)
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "__Host-id", Value: r.FormValue("name") + r.FormValue("how"), Path: "/", Secure: true, HttpOnly: true})
		http.Redirect(w, r, "/show?in", http.StatusSeeOther)
	})
	mux.HandleFunc("/again", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/show?again", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://pay.example/c/1?x=2", http.StatusSeeOther)
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "plain <b>text</b>") })
	mux.HandleFunc("/none", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/crash", func(http.ResponseWriter, *http.Request) { panic("out of cheese") })
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", 302) })

	page := webtest.Open(t, mux, "/")
	page.See("Log in")
	page.Click("Show")
	page.At("/show#part")
	page.See("GET /show body= cookie= site=same-origin origin= referer=https://example.com/ tls=true type=")
	page.Back()
	page.At("/")
	page.Fill("Name", "Ada")
	page.Click("Log in")
	page.At("/show?in")
	page.See("GET /show?in body= cookie=__Host-id=Adafast site=same-origin origin= referer=https://example.com/")
	page.Open("https://app.test/")
	page.Click("Again")
	page.See("POST /show?again body=k=v cookie=__Host-id=Adafast site=same-origin origin=https://example.com referer=https://example.com/ tls=true type=application/x-www-form-urlencoded")
	page.Open("/")
	page.Click("Mail")
	page.Fill("Find", "a b&ü")
	page.Press("Enter")
	page.At("/find?q=a+b%26%C3%BC")
	page.Open("/none")
	page.At("/find?q=a+b%26%C3%BC")
	page.Open("/text")
	page.See("plain <b>text</b>")
	page.Open("/")
	page.Click("Pay")
	page.At("https://pay.example/c/1?x=2")

	// Someone else has no cookies.
	webtest.Open(t, mux, "/show").See("GET /show body= cookie= site=none origin= referer= tls=true")

	for path, want := range map[string]string{"/crash": "the app panicked: out of cheese", "/loop": "more than 20 redirects"} {
		if got, _ := record(func(tb testing.TB) { webtest.Open(tb, mux, path) }); !strings.Contains(got, want) {
			t.Errorf("%s: %s", path, got)
		}
	}
	// The stack points at the handler that panicked.
	if got, _ := record(func(tb testing.TB) { webtest.Open(tb, mux, "/crash") }); !strings.Contains(got, "webtest_test.go") {
		t.Errorf("no stack: %s", got)
	}
}

func TestTime(t *testing.T) {
	started := time.Now()
	mux := app(map[string]string{"/": `<p id="p">Start</p><button type="button">Save</button><script type="module" src="/s.js"></script>`,
		"/s.js": `js:const p = document.querySelector("#p"), at = Date.now(); let n = 0;
document.querySelector("button").onclick = async () => {
  p.textContent = "Saving";
  const r = await fetch("/save", { method: "POST" });
  p.textContent = "Saved " + await r.text();
  setTimeout(() => { p.textContent = "Idle after " + Math.round((Date.now() - at) / 1000); }, 3000);
};
const s = new EventSource("/feed"); s.onmessage = (e) => { document.title = e.data; document.body.dataset.feed = e.data; const q = document.createElement("i"); q.textContent = e.data; document.body.append(q); };`})
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(30 * time.Millisecond)
		_, _ = io.WriteString(w, "it")
	})
	mux.HandleFunc("GET /feed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		select {
		case <-time.After(100 * time.Millisecond):
			_, _ = io.WriteString(w, "data: news\n\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
		}
		<-r.Context().Done()
	})
	page := webtest.Open(t, mux, "/")
	page.Click("Save")
	page.See("Saved it")
	page.DontSee("Saved it")
	page.See("Idle after 3")
	page.Within("i").See("news")
	page.Wait(time.Hour)
	if d := time.Since(started); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(5 * time.Second)
			_, _ = io.WriteString(w, "<p>Slow page</p>")
		})
		webtest.Open(t, mux, "/").See("Slow page")
	})
}

func TestSlowApp(t *testing.T) {
	webtest.SetPatience(t, 100*time.Millisecond)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	got, _ := record(func(tb testing.TB) { webtest.Open(tb, mux, "/") })
	if !strings.Contains(got, "GET / did not finish within 100ms") || !strings.Contains(got, "there is no page") {
		t.Error(got)
	}
}

func TestStateLives(t *testing.T) {
	page := webtest.Open(t, app(map[string]string{
		"/":     `<a href="/b">Next</a><script type="module" src="/s.js"></script>`,
		"/b":    `<p id="o"></p><script src="/c.js"></script>`,
		"/s.js": `js:localStorage.setItem("a", "kept"); sessionStorage.b = "too"; document.cookie = "c=1"; document.cookie = "d=2; path=/elsewhere"`,
		"/c.js": `js:document.getElementById("o").textContent = [localStorage.a, sessionStorage.getItem("b"), document.cookie, document.referrer, history.length].join(" ")`,
	}), "/")
	page.Click("Next")
	page.See("kept too c=1 https://example.com/ 2")
}

func TestStyles(t *testing.T) {
	mux := app(map[string]string{
		"/": `<link rel="stylesheet" href="/print.css" media="print"><link rel="stylesheet" href="/a.css"><p class="a">One</p><p class="b">Two</p><button type="button">Load</button><script type="module" src="/s.js"></script>`,
		"/s.js": `js:document.querySelector("button").onclick = () => {
  const l = document.createElement("link"); l.rel = "stylesheet"; l.href = "/b.css";
  l.onload = () => { document.title = "loaded"; }; document.head.append(l); };`,
	})
	for path, css := range map[string]string{"/print.css": "p { display: none }", "/a.css": ".a { display: none }", "/b.css": ".b { display: none } p.a { display: block }"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, css)
		})
	}
	page := webtest.Open(t, mux, "/")
	page.DontSee("One")
	page.See("Two")
	page.Click("Load")
	page.See("One")
	page.DontSee("Two")
	if got := page.Title(); got != "loaded" {
		t.Errorf("title = %q", got)
	}
}

func TestDownload(t *testing.T) {
	mux := app(map[string]string{"/": `<a href="/export.csv" download>Export</a>`})
	mux.HandleFunc("GET /export.csv", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = io.WriteString(w, "a,b\n1,  2\n")
	})
	page := webtest.Open(t, mux, "/")
	page.Click("Export")
	page.Status(200)
	if got := string(page.Body()); got != "a,b\n1,  2\n" || page.Header("Content-Type") != "text/csv" {
		t.Errorf("got %q", got)
	}
	page.Back()
	page.See("Export")
}

func TestHandlerThatStays(t *testing.T) {
	webtest.SetPatience(t, 50*time.Millisecond)
	stop := make(chan struct{})
	defer close(stop)
	got, _ := record(func(tb testing.TB) {
		webtest.Open(tb, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }), "/")
	})
	if !strings.Contains(got, "a handler still runs") {
		t.Error(got)
	}
}

func TestDialogCoversThePage(t *testing.T) {
	const page = `<button type="button" command="show-modal" commandfor="d">Ask</button><button type="button">Behind</button>
<dialog id="d"><p>Sure?</p><button type="button" command="close" commandfor="d">Yes</button></dialog>`
	h := app(map[string]string{"/": page})
	p := webtest.Open(t, h, "/")
	p.Click("Ask")
	p.See("Sure?")
	p.Click("Yes")
	p.DontSee("Sure?")
	p.Click("Behind")
	got, _ := record(func(tb testing.TB) {
		p := webtest.Open(tb, h, "/")
		p.Click("Ask")
		p.Click("Behind")
	})
	if !strings.Contains(got, `button "Behind" is behind the open dialog`) {
		t.Error(got)
	}
}

func TestModules(t *testing.T) {
	page := webtest.Open(t, app(map[string]string{
		"/":            `<p id="o"></p><script type="module" src="/a.js"></script><script type="module" src="/b.js"></script>`,
		"/a.js":        `js:import { add, n } from "./lib/n.js"; add(); add(); window.a = n;`,
		"/b.js":        `js:import * as lib from "/lib/n.js"; import def from "./lib/n.js"; lib.add(); const late = await_(); async function await_() { const m = await import("./lib/late.js"); document.querySelector("#o").textContent = [window.a, lib.n, def, m.url, window.runs].join(" "); }`,
		"/lib/n.js":    `js:window.runs = (window.runs || 0) + 1; export let n = 0; export const add = () => { n++; }; export default "def";`,
		"/lib/late.js": `js:import { add } from "./n.js"; add(); export const url = new URL(import.meta.url).pathname;`,
	}), "/")
	page.See("2 4 def /lib/late.js 1")
}

// Leaving a page ends its requests.
func TestLeaving(t *testing.T) {
	mux := app(map[string]string{"/": `<a href="/b">Next</a><script type="module" src="/s.js"></script>`, "/b": "<p>Other</p>", "/s.js": `js:new EventSource("/feed")`})
	left := make(chan struct{})
	mux.HandleFunc("GET /feed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(left)
	})
	page := webtest.Open(t, mux, "/")
	page.Click("Next")
	page.See("Other")
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Error("the request of the page before still runs")
	}
}

func TestResponseURL(t *testing.T) {
	page := webtest.Open(t, app(map[string]string{
		"/":     `<p id="o"></p><script type="module" src="/s.js"></script>`,
		"/s.js": `js:const r = await_(); async function await_() { const r = await fetch("/data?x=1#part"); document.querySelector("#o").textContent = r.url; }`,
		"/data": "x",
	}), "/")
	page.See("https://example.com/data?x=1")
	page.DontSee("#part")
}

// The type of a file comes from its name, and a step that waits may end on
// another page than it began.
func TestAttachAfterNavigation(t *testing.T) {
	mux := app(map[string]string{
		"/":     `<script type="module" src="/s.js"></script>`,
		"/s.js": `js:setTimeout(() => { location.href = "/b"; }, 2000)`,
		"/b":    `<form method="post" action="/up" enctype="multipart/form-data"><label>File <input type="file" name="f"></label><button>Send</button></form>`,
	})
	mux.HandleFunc("POST /up", func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("f")
		if err != nil {
			t.Error(err)
			return
		}
		b, _ := io.ReadAll(f)
		fmt.Fprintf(w, "<p>%s %s %q</p>", h.Filename, h.Header.Get("Content-Type"), b)
	})
	page := webtest.Open(t, mux, "/")
	page.Attach("File", "a.png", []byte("not a picture"))
	page.Click("Send")
	page.See(`a.png image/png "not a picture"`)
}

// What is in a template is not on the page, even if its labels, names and ids are
// also those of fields, as with the blank row of a list in a form.
func TestTemplateIsNotThere(t *testing.T) {
	const blank = `<template data-weft-rows="lines"><p>Line 1<label for="a">Line 1 item</label><input id="a" name="item" value="blank">
		<label><input type="checkbox" name="paid" checked>Paid</label><button>Add line</button></p></template>`
	page := webtest.Open(t, app(map[string]string{
		"/": `<form action="/sent">` + blank + `<label for="a">Line 1 item</label><input id="a" name="item" value="Bolt">
			<label><input type="checkbox" name="paid">Paid</label><button>Add line</button>` + blank + `</form>`,
		"/sent": `<p>Sent.</p>`,
	}), "/")
	if got := page.Value("Line 1 item") + page.Value("item") + page.Value("Paid"); got != "BoltBoltfalse" {
		t.Errorf("values %q", got)
	}
	if got := page.Text(); strings.Count(got, "Line 1") != 1 || strings.Count(got, "Add line") != 1 {
		t.Errorf("text %q", got)
	}
	page.Fill("Line 1 item", "Nut")
	page.Click("Add line")
	page.See("Sent.")
	if got := page.URL(); got != "/sent?item=Nut" {
		t.Errorf("sent %s", got)
	}

	failures, _ := record(func(t testing.TB) {
		webtest.Open(t, app(map[string]string{"/": `<form>` + blank + `</form>`}), "/").Fill("Line 1 item", "Nut")
	})
	if failures == "" {
		t.Error("Fill found a field in a template")
	}
}
