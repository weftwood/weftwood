package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/examples/live/app"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/serve"
)

func bid(t *testing.T, id, name string, amount int) {
	t.Helper()
	if err := app.PlaceBid(id, name, amount); err != nil {
		t.Fatal(err)
	}
}

// streams counts the live requests that a handler gets and has open.
type streams struct {
	http.Handler
	open, stream, once atomic.Int32
}

func (s *streams) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("weft-live") {
	case "stream":
		s.stream.Add(1)
	case "once":
		s.once.Add(1)
	default:
		s.Handler.ServeHTTP(w, r)
		return
	}
	s.open.Add(1)
	defer s.open.Add(-1)
	s.Handler.ServeHTTP(w, r)
}

func (s *streams) wait(t *testing.T, open int32) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.open.Load() != open; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d open streams, want %d", s.open.Load(), open)
		}
	}
}

func newServer(t *testing.T) (*httptest.Server, *streams) {
	s := &streams{Handler: newHandler(func(r *http.Request, status int, err error) {
		t.Errorf("%s %s: %d %v", r.Method, r.URL, status, err)
	})}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv, s
}

func noProblems(t *testing.T, b *navtest.Browser) {
	t.Helper()
	if p := b.Problems(); len(p) > 0 {
		t.Fatalf("problems in the browser: %q", p)
	}
}

const connected = `document.documentElement.dataset.weftLive === "on"`

func highest(amount string) string {
	return `document.querySelector("#highest").textContent === "` + amount + `"`
}

func TestE2EChromeLiveKeepsWhatVisitorsDid(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	srv, _ := newServer(t)
	app.Sell("vase", "Glass vase")
	bid(t, "vase", "Ada", 10)
	b.Load(srv.URL + "/auctions/vase")
	b.WaitJS(connected)
	b.Run(
		chromedp.Click(".watch"), chromedp.Click("summary"),
		chromedp.SendKeys("#notes", "a gift"), chromedp.SendKeys("#notes", kb.ArrowLeft+kb.ArrowLeft),
	)
	b.Eval(`{
		const by = (s) => document.querySelector(s);
		globalThis.nodes = [by("#bids"), by(".watch"), by("#notes"), by("details"), by("#bid-1"), by("#highest")];
		by("#bids").classList.add("from-a-script"); true }`, nil)
	bid(t, "vase", "Grace", 25)
	b.WaitJS(highest("$25"))
	bid(t, "vase", "Alan", 30)
	b.WaitJS(highest("$30"))

	var got struct {
		Same                      []bool
		Pressed, Note, Items, Sum string
		Open, Focus, Class        bool
		Caret                     int
	}
	b.Eval(`{
		const by = (s) => document.querySelector(s), now = [by("#bids"), by(".watch"), by("#notes"), by("details"), by("#bid-1"), by("#highest")];
		({ Same: now.map((n, i) => n === nodes[i]), Pressed: by(".watch").getAttribute("aria-pressed"),
			Note: by("#notes").value, Items: by("ol").textContent, Sum: by("summary").textContent, Open: by("details").open,
			Focus: document.activeElement === by("#notes"), Class: by("#bids").className === "from-a-script", Caret: by("#notes").selectionStart }) }`, &got)
	for i, same := range got.Same {
		if !same {
			t.Errorf("node %d was replaced", i)
		}
	}
	if got.Pressed != "true" || got.Note != "a gift" || got.Caret != 4 || !got.Open || !got.Focus || !got.Class ||
		got.Items != "$30 by Alan$25 by Grace$10 by Ada" || got.Sum != "3 bids" {
		t.Errorf("after two updates: %+v", got)
	}
	// The island still works.
	b.Run(chromedp.Click(".watch"))
	b.WaitJS(`document.querySelector(".watch").getAttribute("aria-pressed") === "false"`)
	noProblems(t, b)
}

func TestE2EChromeLiveNavigation(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	srv, s := newServer(t)
	app.Sell("chair", "Oak chair")
	app.Sell("table", "Oak table")
	b.Load(srv.URL + "/")
	b.WaitJS(connected)

	// Rows of a table, one of which moves to the top.
	b.Eval(`globalThis.link = document.querySelector("#row-chair a"); link.focus(); true`, nil)
	bid(t, "chair", "Ada", 5000)
	b.WaitJS(`document.querySelector("tbody tr").id === "row-chair" && document.querySelector("#row-chair").textContent.includes("$5000")`)
	b.WaitJS(`document.activeElement === link && document.querySelector("#row-chair a") === link`)

	// The count in the layout has changed since then, but the layout stays.
	b.WaitJS(`document.querySelector("nav a").getAttribute("aria-current") === "page"`)
	b.Eval(`globalThis.first = 1; globalThis.header = document.querySelector("header"); true`, nil)
	b.Do(chromedp.Click("#row-chair a"))
	b.WaitJS(highest("$5000") + ` && first === 1 && header.isConnected && !document.querySelector("nav a").hasAttribute("aria-current")`)
	b.WaitJS(connected)
	s.wait(t, 1)
	bid(t, "chair", "Alan", 5001)
	b.WaitJS(highest("$5001"))

	// The form's page has new blocks, too.
	b.Run(chromedp.SendKeys("input[name=name]", "Grace"), chromedp.SendKeys("input[name=amount]", "5005"))
	b.Do(chromedp.Submit("form"))
	b.WaitJS(highest("$5005") + ` && first === 1`)
	s.wait(t, 1)
	bid(t, "chair", "Ada", 5010)
	b.WaitJS(highest("$5010"))

	// Back shows what has changed meanwhile and restores aria-current="page".
	b.Do(chromedp.Evaluate(`navigation.traverseTo(navigation.entries()[0].key); true`, nil))
	b.WaitJS(`document.querySelector("#row-chair")?.textContent.includes("$5010") && first === 1 && document.querySelector("nav a").getAttribute("aria-current") === "page"`)
	bid(t, "table", "Ada", 6000)
	b.WaitJS(`document.querySelector("tbody tr").id === "row-table"`)
	s.wait(t, 1)

	// An auction that ends.
	b.Do(chromedp.Click("#row-table a"))
	b.WaitJS(connected)
	app.Close("table")
	b.WaitJS(connected)
	bid(t, "chair", "Alan", 7000)
	b.WaitJS(`!document.querySelector("#row-table") && ` + highest("$6000"))
	noProblems(t, b)
}

func TestE2EChromeLivePause(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	srv, s := newServer(t)
	app.Sell("rug", "Wool rug")
	b.Load(srv.URL + "/auctions/rug")
	b.WaitJS(connected)
	b.Run(chromedp.Click("[data-weft-pause]"))
	b.WaitJS(`document.documentElement.dataset.weftLive === "paused" && document.querySelector("[data-weft-pause]").getAttribute("aria-pressed") === "true"`)
	s.wait(t, 0)
	bid(t, "rug", "Ada", 9)
	// It stays paused on other pages.
	b.Do(chromedp.Click("nav a"))
	b.WaitJS(`document.documentElement.dataset.weftLive === "paused" && document.querySelector("[data-weft-pause]").getAttribute("aria-pressed") === "true"`)
	bid(t, "rug", "Alan", 11)
	time.Sleep(200 * time.Millisecond)
	b.WaitJS(`document.querySelector("#row-rug").textContent.includes("$9")`)
	b.Run(chromedp.Click("[data-weft-pause]"))
	b.WaitJS(connected + ` && document.querySelector("#row-rug").textContent.includes("$11")`)
	noProblems(t, b)
}

func TestE2EChromeLiveHidden(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	srv, s := newServer(t)
	app.Sell("lens", "Old lens")
	hide := func(hidden string) {
		b.Eval(`Object.defineProperty(document, "hidden", { value: `+hidden+`, configurable: true });
			document.dispatchEvent(new Event("visibilitychange")); true`, nil)
	}
	fast(b)
	b.Load(srv.URL + "/auctions/lens")
	b.WaitJS(connected)
	hide("true")
	s.wait(t, 0)
	bid(t, "lens", "Ada", 9)
	hide("false")
	b.WaitJS(highest("$9"))
	noProblems(t, b)
}

// fast makes ten seconds of the page's timers pass in half a second.
func fast(b *navtest.Browser) {
	b.Run(chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(
			`{ const later = setTimeout; globalThis.setTimeout = (f, ms, ...a) => later(f, ms / 20, ...a); }`).Do(ctx)
		return err
	}))
}

// holding answers like a proxy that sends a response once it is complete.
func holding(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &holder{header: make(http.Header), status: 200}
		next.ServeHTTP(rec, r)
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
	})
}

type holder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *holder) Header() http.Header         { return h.header }
func (h *holder) WriteHeader(status int)      { h.status = status }
func (h *holder) Write(b []byte) (int, error) { return h.body.Write(b) }
func (h *holder) Flush()                      {}

func TestE2EChromeLiveBehindHoldingProxy(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	s := &streams{Handler: newHandler(nil)}
	srv := httptest.NewServer(holding(s))
	t.Cleanup(srv.Close)
	app.Sell("map", "Sea map")
	fast(b)
	b.Load(srv.URL + "/auctions/map")
	bid(t, "map", "Ada", 9)
	b.WaitJS(connected + " && " + highest("$9"))
	bid(t, "map", "Alan", 12)
	b.WaitJS(highest("$12"))
	if s.stream.Load() < 1 || s.once.Load() < 2 {
		t.Errorf("%d streams and %d polls", s.stream.Load(), s.once.Load())
	}
	noProblems(t, b)
}

func TestE2EChromeLiveRestart(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	app.Sell("book", "First edition")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	start := func(ln net.Listener) (stop func()) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- serve.Serve(ctx, ln, newHandler(nil), serve.Options{}) }()
		return func() {
			begin := time.Now()
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
			if took := time.Since(begin); took > 2*time.Second {
				t.Errorf("the open stream held up the shutdown for %v", took)
			}
		}
	}
	stop := start(ln)
	b.Load("http://" + addr + "/auctions/book")
	b.WaitJS(connected)
	b.Eval(`globalThis.first = 1; true`, nil)
	stop()
	bid(t, "book", "Ada", 9)
	b.WaitJS(`document.documentElement.dataset.weftLive === "off"`)
	if ln, err = net.Listen("tcp", addr); err != nil {
		t.Fatal(err)
	}
	stop = start(ln)
	b.WaitJS(connected + " && first === 1 && " + highest("$9"))
	stop()
	for _, p := range b.Problems() {
		if !strings.Contains(p, "ERR_") {
			t.Errorf("problem in the browser: %s", p)
		}
	}
}
