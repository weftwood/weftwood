package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

const submitForms = `<h1>Forms</h1>
<form id="order" method="post" action="/forms?action=order">
	<input id="item" name="item" aria-label="Item">
	<button id="send">Order</button>
	<button id="draft" formaction="/forms?action=draft">Draft</button>
</form>
<form id="other" method="post" action="/forms?action=other"><button id="send-other">Other</button></form>
<form id="search" method="get" action="/forms"><input id="q" name="q" aria-label="Search"></form>
<p id="found">%s</p>
<dialog id="box"><form id="in-box" method="post" action="/forms?action=box">
	<button id="send-box">Save</button><button id="cancel" formmethod="dialog">Cancel</button>
</form></dialog>`

// submitServer has a page with forms, in the layout of the app. Each POST takes 700 ms.
type submitServer struct {
	next http.Handler
	mu   sync.Mutex
	ran  map[string]int // the actions, and the POST requests to pages of the app
	drop bool
}

func (s *submitServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	post := r.Method == http.MethodPost
	s.mu.Lock()
	drop := post && s.drop
	s.mu.Unlock()
	if post && !drop {
		name := r.URL.Path
		if name == "/forms" {
			name = r.URL.Query().Get("action")
		}
		s.mu.Lock()
		s.ran[name]++
		s.mu.Unlock()
	}
	if post {
		if r.URL.Path == "/forms" {
			r.ParseForm()
		}
		time.Sleep(700 * time.Millisecond)
	}
	if drop {
		panic(http.ErrAbortHandler)
	}
	if r.URL.Path != "/forms" {
		s.next.ServeHTTP(w, r)
		return
	}
	status := http.StatusOK
	if post {
		if r.PostForm.Get("item") != "bad" {
			http.Redirect(w, r, "/forms", http.StatusSeeOther)
			return
		}
		status = http.StatusUnprocessableEntity
	}
	q := r.URL.Query().Get("q")
	if q == "s" {
		time.Sleep(700 * time.Millisecond) // the first of two searches is the slow one
	}
	shell := httptest.NewRecorder()
	about := httptest.NewRequest("GET", app.Path.About(), nil)
	s.next.ServeHTTP(shell, about)
	body := shell.Body.String()
	start, end := strings.Index(body, "<h1>"), strings.Index(body, "<!--/w:l:")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprint(w, body[:start], fmt.Sprintf(submitForms, q), body[end:])
}

func (s *submitServer) take() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	ran := maps.Clone(s.ran)
	clear(s.ran)
	return ran
}

// TestE2EChromeDoubleSubmit presses buttons and Enter like a person: 100 ms apart, while
// the first answer takes 700 ms. Unlike two submits within one script, the second one
// would abort the first request.
func TestE2EChromeDoubleSubmit(t *testing.T) { doubleSubmit(t, "") }

// TestE2EChromeDoubleSubmitSafari runs the code for Safari, which sends forms from a
// submit listener, in Chrome.
func TestE2EChromeDoubleSubmitSafari(t *testing.T) {
	doubleSubmit(t, `Object.defineProperty(Navigator.prototype, "vendor", { value: "Apple Computer, Inc." })`)
}

func doubleSubmit(t *testing.T, script string) {
	b := navtest.New(t, 2*time.Minute)
	b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(script).Do(ctx)
		return err
	}))
	b.Run(emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}))
	srv := &submitServer{next: newHandler(), ran: make(map[string]int)}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	click := func(id string) chromedp.Action { return chromedp.Click("#"+id, chromedp.ByQuery) }
	pause := chromedp.Sleep(100 * time.Millisecond)
	load := func(path string) {
		b.Load(server.URL + path)
		b.Mark()
		srv.take()
	}
	want := func(t *testing.T, step string, ran map[string]int) {
		t.Helper()
		b.Settle()
		if got := srv.take(); !maps.Equal(got, ran) {
			t.Errorf("%s: the server got %v, want %v", step, got, ran)
		}
		if !b.Marked() {
			t.Errorf("%s: the page was loaded again", step)
		}
	}
	// twice sends the form twice, and once more when the first answer is there.
	twice := func(t *testing.T, item string, press ...chromedp.Action) {
		t.Helper()
		for _, step := range []string{"first", "again"} {
			b.Run(chromedp.SetValue("#item", item, chromedp.ByQuery), chromedp.Focus("#item", chromedp.ByQuery))
			b.Run(press...)
			want(t, step, map[string]int{"order": 1})
		}
	}
	enter := chromedp.KeyEvent(kb.Enter)

	t.Run("click", func(t *testing.T) { load("/forms"); twice(t, "pen", click("send"), pause, click("send")) })
	t.Run("Enter", func(t *testing.T) { load("/forms"); twice(t, "pen", enter, pause, enter) })
	t.Run("422", func(t *testing.T) { load("/forms"); twice(t, "bad", enter, pause, enter, pause, click("send")) })
	t.Run("another button", func(t *testing.T) { load("/forms"); twice(t, "pen", click("send"), pause, click("draft")) })

	t.Run("dropped", func(t *testing.T) {
		load("/forms")
		srv.mu.Lock()
		srv.drop = true
		srv.mu.Unlock()
		b.Run(click("send"), pause, click("send"))
		b.WaitJS(`!!document.querySelector("#order [data-weft-failed]")`)
		srv.mu.Lock()
		srv.drop = false
		srv.mu.Unlock()
		b.Problems() // Chrome logs the failed request
		srv.take()
		twice(t, "pen", click("send"), pause, click("send"))
	})

	t.Run("replaced by a link", func(t *testing.T) {
		load("/forms")
		// As in a layout that stays, the next page still has the same form.
		b.Eval(`document.querySelector("nav").append(document.getElementById("order")); true`, nil)
		b.Run(click("send"), pause, click("send"), pause, chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
		b.WaitJS(`location.pathname === "/about"`)
		want(t, "before the link", map[string]int{"order": 1})
		b.Run(click("send"), pause, click("send"))
		want(t, "after the link", map[string]int{"order": 1})
	})

	t.Run("another form", func(t *testing.T) {
		load("/forms")
		b.Run(click("send"), pause, click("send"), pause, click("send-other"))
		want(t, "both", map[string]int{"order": 1, "other": 1})
	})

	t.Run("cancel in a dialog", func(t *testing.T) {
		load("/forms")
		b.Eval(`document.getElementById("box").showModal(); true`, nil)
		b.Run(click("send-box"), pause, click("send-box"), click("cancel"))
		var open bool
		b.Eval(`document.getElementById("box").open`, &open)
		if open {
			t.Error("the dialog did not close while its form was sent")
		}
		want(t, "dialog", map[string]int{"box": 1})
	})

	t.Run("GET form", func(t *testing.T) {
		load("/forms")
		b.Run(chromedp.SendKeys("#q", "s"+kb.Enter, chromedp.ByQuery), pause, chromedp.SendKeys("#q", "teel"+kb.Enter, chromedp.ByQuery))
		b.WaitJS(`document.getElementById("found").textContent !== ""`)
		time.Sleep(800 * time.Millisecond)
		var found string
		b.Run(chromedp.Text("#found", &found, chromedp.ByQuery))
		if found != "steel" || b.Location() != server.URL+"/forms?q=steel" {
			t.Errorf("the page shows %q at %s", found, b.Location())
		}
	})

	t.Run("listener of an island", func(t *testing.T) {
		load("/forms")
		b.Eval(`globalThis.seen = []; document.getElementById("order").addEventListener("submit", (e) => seen.push(e.defaultPrevented)); true`, nil)
		b.Run(click("send"), pause, click("send"))
		var seen string
		b.Eval(`seen.join()`, &seen)
		if seen != "false,true" {
			t.Errorf("the listener saw defaultPrevented %s, want false,true", seen)
		}
		want(t, "listener", map[string]int{"order": 1})
		// One that sends the form itself decides itself.
		load("/forms")
		b.Eval(`globalThis.seen = []; document.getElementById("order").addEventListener("submit", (e) => { seen.push(e.defaultPrevented); e.preventDefault(); }); true`, nil)
		b.Run(click("send"), pause, click("send"))
		b.Eval(`seen.join()`, &seen)
		if seen != "false,false" {
			t.Errorf("the own listener saw defaultPrevented %s, want false,false", seen)
		}
		want(t, "own listener", map[string]int{})
	})

	rows := func(want int) {
		b.WaitJS(fmt.Sprintf(`document.querySelectorAll("#new-invoice .invoice-row").length === %d`, want))
	}
	add, remove := chromedp.Click(`#new-invoice button[value^="add:"]`, chromedp.ByQuery), chromedp.Click(`#new-invoice button[value^="remove:"]`, chromedp.ByQuery)
	t.Run("rows with rows.js", func(t *testing.T) {
		load(app.Path.Invoices())
		b.Run(add, pause, add)
		rows(3)
		b.Run(remove)
		rows(2)
		want(t, "rows.js", map[string]int{})
	})
	t.Run("rows without rows.js", func(t *testing.T) {
		load(app.Path.Invoices())
		for n, press := range []chromedp.Action{add, add, remove} {
			b.Eval(`document.querySelectorAll("[data-weft-rows]").forEach((t) => t.remove()); true`, nil)
			b.Run(press, pause, press)
			want(t, "without rows.js", map[string]int{app.Path.Invoices(): 1})
			rows([]int{2, 3, 2}[n])
		}
	})
	noProblems(t, b, "double submit")
}
