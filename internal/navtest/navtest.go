// Package navtest drives Chrome for enhanced-navigation end-to-end tests.
//
// It is imported only by tests. A Browser records CSP violations, uncaught
// exceptions, and console errors, and offers a canonical DOM serialization so
// a page reached by enhanced navigation can be compared with a fresh load of
// the same URL.
package navtest

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// helpers is installed in every document before page scripts run. It is not
// subject to the page CSP.
const helpers = `
document.addEventListener("securitypolicyviolation", (e) => weftProblem("csp " + e.violatedDirective + ": " + e.blockedURI));
globalThis.__weftCanon = () => {
  document.activeElement?.blur?.();
  const out = [];
  const head = (h) => {
    out.push("title=" + JSON.stringify(document.title));
    const pick = (sel, f) => [...h.querySelectorAll(sel)].map(f);
    out.push(...pick("meta[name]", (m) => "meta " + m.name + "=" + m.content).sort());
    out.push(...pick("meta[property],link[rel=canonical],link[rel=alternate],script[type*=json]", (e) => e.outerHTML));
    out.push(...pick("link[rel=stylesheet]", (l) => "css " + new URL(l.href).pathname));
    out.push(...pick("script[src]", (s) => "js " + new URL(s.src).pathname).sort());
    out.push(...pick("link[rel=modulepreload]", (l) => "preload " + new URL(l.href).pathname).sort());
  };
  const walk = (n, skipText) => {
    if (n.nodeType === 1) {
      if (n.hasAttribute("data-weft-announcer")) return;
      const attrs = [...n.attributes].map((a) => a.name + "=" + JSON.stringify(a.value)).sort();
      let state = "";
      if (n.matches("input,textarea,select")) state = " value=" + JSON.stringify(n.value);
      if (n.matches("input[type=checkbox],input[type=radio]")) state += " checked=" + n.checked;
      out.push("<" + n.localName + (attrs.length ? " " + attrs.join(" ") : "") + state + ">");
      if (n.localName === "head") head(n);
      // Island state (an <output>) may legitimately differ from a fresh load.
      else for (const c of n.childNodes) walk(c, skipText || n.localName === "output");
      out.push("</" + n.localName + ">");
    } else if (n.nodeType === 3) {
      if (!skipText) out.push(JSON.stringify(n.data));
    } else if (n.nodeType === 8) out.push("<!--" + n.data + "-->");
  };
  walk(document.documentElement, false);
  return out.join("\n");
};
`

// Browser is one Chrome tab plus the problems seen in it.
type Browser struct {
	T   *testing.T
	Ctx context.Context

	mu       *sync.Mutex
	problems *[]string
	plain    bool
}

// New starts Chrome (CHROME_PATH) or skips the test when Chrome is not
// configured or -short is set.
func New(t *testing.T, timeout time.Duration) *Browser {
	t.Helper()
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the Chrome E2E")
	}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	// CI has no GPU, and Chrome then needs this flag to offer WebGL.
	options = append(options, chromedp.ExecPath(chrome), chromedp.Flag("enable-unsafe-swiftshader", true),
		chromedp.WSURLReadTimeout(time.Minute)) // the first start on a busy CI machine takes more than the usual 20 s
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc, chromedp.WithBrowserOption(chromedp.WithDialTimeout(time.Minute)))
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	t.Cleanup(cancel)
	b := &Browser{T: t, Ctx: ctx, mu: new(sync.Mutex), problems: new([]string)}
	b.setup()
	return b
}

// Tab opens another tab in the same browser (same cookies). A plain tab
// hides the Navigation API, so links and forms navigate natively there, as
// in a browser without enhanced navigation.
func (b *Browser) Tab(plain bool) *Browser {
	ctx, cancel := chromedp.NewContext(b.Ctx)
	b.T.Cleanup(cancel)
	tab := &Browser{T: b.T, Ctx: ctx, mu: b.mu, problems: b.problems, plain: plain}
	tab.setup()
	return tab
}

func (b *Browser) setup() {
	chromedp.ListenTarget(b.Ctx, func(event any) {
		switch e := event.(type) {
		case *runtime.EventBindingCalled:
			if e.Name == "weftProblem" {
				b.add(e.Payload)
			}
		case *runtime.EventExceptionThrown:
			b.add("exception " + e.ExceptionDetails.Error())
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.APITypeError {
				var parts []string
				for _, arg := range e.Args {
					parts = append(parts, strings.Trim(string(arg.Value), `"`)+arg.Description)
				}
				b.add("console.error " + strings.Join(parts, " "))
			}
		case *page.EventJavascriptDialogOpening:
			b.add("dialog " + e.Message)
			go chromedp.Run(b.Ctx, page.HandleJavaScriptDialog(false))
		}
	})
	// Focus emulation makes focus and blur behave as in a focused window.
	b.Run(runtime.Enable(), page.Enable(), runtime.AddBinding("weftProblem"), emulation.SetFocusEmulationEnabled(true),
		chromedp.ActionFunc(func(ctx context.Context) error {
			script := helpers
			if b.plain {
				script = `Object.defineProperty(globalThis, "navigation", { value: undefined }); delete globalThis.NavigateEvent;` + script
			}
			_, err := page.AddScriptToEvaluateOnNewDocument(script).Do(ctx)
			return err
		}))
}

func (b *Browser) add(problem string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	*b.problems = append(*b.problems, problem)
}

// Problems returns and clears the recorded CSP violations, exceptions,
// console errors, and dialogs.
func (b *Browser) Problems() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := *b.problems
	*b.problems = nil
	return p
}

// Run runs actions and fails the test on error.
func (b *Browser) Run(actions ...chromedp.Action) {
	b.T.Helper()
	if err := chromedp.Run(b.Ctx, actions...); err != nil {
		b.T.Fatal(err)
	}
}

// Eval evaluates expr (awaiting a returned promise) into out.
func (b *Browser) Eval(expr string, out any) {
	b.T.Helper()
	b.Run(chromedp.Evaluate(expr, out, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
		return p.WithAwaitPromise(true)
	}))
}

// Load performs a full document load and waits until it settles.
func (b *Browser) Load(url string) {
	b.T.Helper()
	b.Run(chromedp.Navigate(url))
	b.Settle()
}

// Settle waits for the document to finish loading and for any enhanced
// navigation and its animation to finish. What is being animated ignores clicks.
func (b *Browser) Settle() {
	b.T.Helper()
	b.WaitJS(`document.readyState === "complete" && !document.documentElement.hasAttribute("data-weft-pending") && !globalThis.navigation?.transition && !document.activeViewTransition`)
}

// Do runs actions that start one navigation (a click or a form submit) and
// waits until it finishes, whether enhanced or a full load.
func (b *Browser) Do(actions ...chromedp.Action) {
	b.T.Helper()
	b.Eval(`globalThis.__weftDo = 1; globalThis.__weftNav = globalThis.navigation && new Promise((done) => {
		navigation.addEventListener("navigatesuccess", () => done(), { once: true });
		navigation.addEventListener("navigateerror", () => done(), { once: true });
		setTimeout(done, 1e4); // a click that hit nothing
	}); true`, nil)
	b.Run(actions...)
	if b.plain {
		// Native navigation: wait for the next document.
		b.WaitJS(`!globalThis.__weftDo && document.readyState === "complete"`)
		return
	}
	// A full load replaces the document (and the promise) before it settles.
	_ = chromedp.Run(b.Ctx, chromedp.Evaluate(`globalThis.__weftNav`, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
		return p.WithAwaitPromise(true)
	}))
	b.Settle()
}

// WaitJS waits until expr is true, tolerating the errors CDP reports while a
// document is being replaced by a full load.
func (b *Browser) WaitJS(expr string) {
	b.T.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		if chromedp.Run(b.Ctx, chromedp.Evaluate(expr, &ok)) == nil && ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	b.T.Fatalf("timed out waiting for %s (at %s)", expr, b.Location())
}

// WaitURL waits until a full load of url has finished.
func (b *Browser) WaitURL(url string) {
	b.T.Helper()
	b.WaitJS(fmt.Sprintf(`location.href === %q && document.readyState === "complete"`, url))
}

// Navigate starts an enhanced navigation with the Navigation API (as a link
// click would) and waits for it. It returns "" on success or the rejection.
func (b *Browser) Navigate(url string) string {
	b.T.Helper()
	var res string
	b.Eval(fmt.Sprintf(`navigation.navigate(%q).finished.then(() => "", (e) => String(e))`, url), &res)
	b.Settle()
	return res
}

// Canon serializes the document for parity comparisons.
func (b *Browser) Canon() string {
	b.T.Helper()
	var s string
	b.Eval(`__weftCanon()`, &s)
	return s
}

// Mark tags the current document; Marked reports whether the tag survived
// (it does not survive a full load).
func (b *Browser) Mark() { b.Eval(`globalThis.__weftProbe = 1`, nil) }

// Marked reports whether the current document is the one Mark tagged.
func (b *Browser) Marked() bool {
	var ok bool
	b.Eval(`globalThis.__weftProbe === 1`, &ok)
	return ok
}

// Location returns the current URL.
func (b *Browser) Location() string {
	var s string
	b.Run(chromedp.Location(&s))
	return s
}

// Diff returns a short description of the first difference between two
// canonical serializations, or "".
func Diff(a, b string) string {
	if a == b {
		return ""
	}
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range max(len(x), len(y)) {
		var l, r string
		if i < len(x) {
			l = x[i]
		}
		if i < len(y) {
			r = y[i]
		}
		if l != r {
			return fmt.Sprintf("line %d:\n  enhanced: %s\n  fresh:    %s", i+1, l, r)
		}
	}
	return "length differs"
}

// Server wraps a handler with request counting, gates that hold responses,
// connection drops, and a deploy-skew switch.
type Server struct {
	mu    sync.Mutex
	posts int
	gates map[string]chan struct{}
	drops map[string]int
	count map[string]int
	skew  bool
	next  http.Handler
}

// NewServer wraps next.
func NewServer(next http.Handler) *Server {
	return &Server{next: next, gates: map[string]chan struct{}{}, drops: map[string]int{}, count: map[string]int{}}
}

// Posts returns the number of POST requests that reached the app.
func (s *Server) Posts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posts
}

// Count returns how many GET requests for path arrived of one kind: "prefetch"
// and "nav" come from enhanced navigation, "load" is any other request, and
// "canceled" counts held requests the browser gave up on.
func (s *Server) Count(kind, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count[kind+" "+path]
}

// Hold makes requests for "METHOD path" wait until the returned release
// function is called.
func (s *Server) Hold(key string) (release func()) {
	ch := make(chan struct{})
	s.mu.Lock()
	s.gates[key] = ch
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.gates, key)
			s.mu.Unlock()
			close(ch)
		})
	}
}

// Drop closes the connection for the next n enhanced-navigation requests
// (those sending Weft-Nav: 1) for "METHOD path", or the next n prefetches for
// "PREFETCH path". Full loads are not dropped, so a fallback to a full load
// can be observed.
func (s *Server) Drop(key string, n int) {
	s.mu.Lock()
	s.drops[key] = n
	s.mu.Unlock()
}

// Skew makes HTML responses report a different build id, as after a deploy.
func (s *Server) Skew(on bool) {
	s.mu.Lock()
	s.skew = on
	s.mu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	s.mu.Lock()
	gate := s.gates[key]
	kind := "load"
	switch r.Header.Get("Weft-Nav") {
	case "1":
		kind = "nav"
	case "prefetch":
		kind = "prefetch"
	}
	if r.Method == http.MethodGet {
		s.count[kind+" "+r.URL.Path]++
	}
	dropKey := key
	if kind == "prefetch" {
		dropKey = "PREFETCH " + r.URL.Path
	}
	drop := kind != "load" && s.drops[dropKey] > 0
	if drop {
		s.drops[dropKey]--
	}
	skew := s.skew
	if r.Method == http.MethodPost && !drop {
		s.posts++
	}
	s.mu.Unlock()
	if drop {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			conn.(*net.TCPConn).SetLinger(0)
			conn.Close()
		}
		return
	}
	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			s.mu.Lock()
			s.count["canceled "+r.URL.Path]++
			s.mu.Unlock()
			return
		}
	}
	if !skew {
		s.next.ServeHTTP(w, r)
		return
	}
	// The rewrite needs readable HTML, so ask for an uncompressed page. A real
	// deploy changes the ETag too, so a cached copy never answers.
	r = r.Clone(r.Context())
	r.Header.Del("Accept-Encoding")
	r.Header.Del("If-None-Match")
	rec := &skewWriter{ResponseWriter: w}
	s.next.ServeHTTP(rec, r)
	rec.flush()
}

// skewWriter rewrites the weft-build meta value in buffered HTML.
type skewWriter struct {
	http.ResponseWriter
	status int
	body   []byte
}

func (w *skewWriter) WriteHeader(code int) { w.status = code }
func (w *skewWriter) Write(p []byte) (int, error) {
	w.body = append(w.body, p...)
	return len(p), nil
}

func (w *skewWriter) flush() {
	body := string(w.body)
	if i := strings.Index(body, `<meta name="weft-build" content="`); i >= 0 {
		start := i + len(`<meta name="weft-build" content="`)
		body = body[:start] + "ffffffffffffffff" + body[start+16:]
	}
	h := w.Header()
	h.Del("Content-Length")
	h.Del("ETag")
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write([]byte(body))
}
