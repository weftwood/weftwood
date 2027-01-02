package webtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"iter"
	"maps"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// browser is one visitor: cookies, history and the page that is open.
type browser struct {
	t       testing.TB
	app     http.Handler
	ctx     context.Context
	running sync.WaitGroup

	jar      *cookiejar.Jar
	cookieMu sync.Mutex
	httpOnly map[string]bool
	extra    http.Header
	storage  map[string]*store
	sheets   map[string]string

	// clock is how far timers have moved time forward.
	clock   time.Duration
	started time.Time

	page     *response
	url      *url.URL
	win      *window
	entries  []entry
	at       int
	referrer string

	next       *navigation
	skip       map[string]bool // islands to leave out: true once there was one
	skipChecks bool
	quietForms bool // set by tests of this package
	blocked    string
	problems   []string
	notes      []string
}

// entry is a place in the history.
type entry struct {
	url   *url.URL
	state string
	win   *window
}

type navigation struct {
	url, method, contentType          string
	body                              []byte
	replace, reload, form, noReferrer bool
	traverse                          int
	typed                             bool
}

func newBrowser(t testing.TB, app http.Handler) *browser {
	ctx, cancel := context.WithCancel(context.Background())
	jar, _ := cookiejar.New(nil)
	b := &browser{
		t: t, app: app, ctx: ctx, jar: jar, httpOnly: map[string]bool{}, started: time.Now(), url: origin, at: -1,
		storage: map[string]*store{"local": {}, "session": {}}, sheets: map[string]string{}, skip: map[string]bool{},
	}
	t.Cleanup(func() {
		for _, name := range slices.Sorted(maps.Keys(b.skip)) {
			if !b.skip[name] {
				t.Errorf("SkipIslands(%q): there was no such island on the pages of this test", name)
			}
		}
		cancel()
		done := make(chan struct{})
		go func() { b.running.Wait(); close(done) }()
		timeout := time.NewTimer(patience)
		defer timeout.Stop()
		select {
		case <-done:
		case <-timeout.C:
			t.Errorf("a handler still runs %v after the visitor left; it should stop when the request's context is done", patience)
		}
	})
	return b
}

// skipped reports whether an island is one that the test leaves out. In a route
// file, a prefix makes its name different from those of other pages.
func (b *browser) skipped(island string) bool {
	for name := range b.skip {
		if island == name || strings.HasPrefix(island, "weftRoute") && strings.HasSuffix(island, "_"+name) {
			b.skip[name] = true
			return true
		}
	}
	return false
}

func (b *browser) time() time.Time { return time.Now().Add(b.clock) }

// problem records something wrong on the page. The method the test called
// reports it, so that the failure points at the test's own line.
func (b *browser) problem(format string, args ...any) {
	b.problems = append(b.problems, fmt.Sprintf(format, args...))
}

func (b *browser) note(format string, args ...any) {
	b.notes = append(b.notes, fmt.Sprintf(format, args...))
}

// push adds a place to the history, or replaces the current one.
func (b *browser) push(e entry, replace bool) {
	if !replace || b.at < 0 {
		b.entries = append(b.entries[:b.at+1], entry{})
		b.at++
	}
	b.entries[b.at] = e
	b.url = e.url
}

// follow does what the page asked for: go to another address.
func (b *browser) follow() bool {
	nav := b.next
	if nav == nil {
		return false
	}
	b.next = nil
	if nav.traverse != 0 {
		b.travel(nav.traverse)
		return true
	}
	u, err := url.Parse(nav.url)
	if err != nil {
		b.problem("the page went to an address that is not valid: %v", err)
		return true
	}
	switch u.Scheme {
	case "http", "https":
	default:
		b.note("the page opened %s", nav.url)
		return true
	}
	if nav.form && b.win != nil && !b.win.policy.allows("form-action", nav.url, "") {
		b.problem("the page's Content-Security-Policy (form-action) blocks a form sent to %s", nav.url)
		return true
	}
	if nav.method == http.MethodGet && !nav.reload && !nav.typed && !nav.form && u.Fragment != "" && sameDocument(u, b.url) {
		old := b.url
		b.push(entry{url: u, win: b.win}, nav.replace || u.String() == old.String())
		b.win.script(func() error {
			_, err := b.win.fire(goja.Undefined(), b.win.vm.ToValue("hashchange"), goja.Undefined(), b.win.vm.ToValue(old.String()), b.win.vm.ToValue(u.String()))
			return err
		})
		return true
	}
	site := "same-origin"
	if nav.typed {
		site = "none"
	}
	header := b.headers("document", "navigate", site, acceptDoc)
	header.Set("Sec-Fetch-User", "?1")
	header.Set("Upgrade-Insecure-Requests", "1")
	if nav.noReferrer {
		header.Del("Referer")
	}
	if nav.method == http.MethodPost {
		header.Set("Origin", origin.Scheme+"://"+origin.Host)
		header.Set("Content-Type", nav.contentType)
	}
	b.open(request{method: nav.method, url: u, header: header, body: nav.body, cookies: true}, nav.replace || nav.reload)
	return true
}

func sameDocument(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Host == b.Host && a.EscapedPath() == b.EscapedPath() && a.RawQuery == b.RawQuery
}

func (b *browser) travel(n int) {
	to := b.at + n
	if to < 0 || to >= len(b.entries) {
		return
	}
	from := b.entries[b.at]
	b.at = to
	e := b.entries[to]
	if e.win == from.win && e.win != nil {
		b.url = e.url
		e.win.script(func() error {
			_, err := e.win.fire(goja.Undefined(), e.win.vm.ToValue("popstate"), e.win.vm.ToValue(e.state))
			return err
		})
		return
	}
	b.open(request{method: http.MethodGet, url: e.url, header: b.headers("document", "navigate", "same-origin", acceptDoc), cookies: true}, true)
	b.entries[b.at].state = e.state
}

// open loads a page in place of the current one.
func (b *browser) open(req request, replace bool) {
	referrer := req.header.Get("Referer")
	res, err := b.visit(req)
	if err != nil {
		b.problem("%v", err)
		return
	}
	if res.status == http.StatusNoContent || res.status == http.StatusResetContent {
		return
	}
	if b.win != nil {
		b.win.close()
	}
	b.page, b.referrer = res, referrer
	b.blocked = ""
	// A redirect to the page that is open, or the same address again, does
	// not add to the history.
	b.push(entry{url: res.url}, replace || b.at >= 0 && res.url.String() == b.url.String())
	w := b.newWindow(res.header.Values("Content-Security-Policy"))
	b.win = w
	b.entries[b.at].win = w
	media, _, _ := mime.ParseMediaType(res.header.Get("Content-Type"))
	body := res.body
	if media != "text/html" && media != "application/xhtml+xml" {
		text := ""
		if strings.HasPrefix(media, "text/") || strings.HasSuffix(media, "json") || strings.HasSuffix(media, "xml") {
			text = html.EscapeString(string(body))
		}
		body = []byte("<pre>" + text + "</pre>")
	}
	w.script(func() error { _, err := w.load(goja.Undefined(), w.tree(parseDocument(body, b.skipped))); return err })
}

// visit sends req. A redirect to another site ends there, with an empty page.
func (b *browser) visit(req request) (*response, error) {
	if !sameOrigin(req.url) {
		return &response{url: req.url, status: http.StatusOK, header: http.Header{"Content-Type": {"text/html"}}}, nil
	}
	res, err := b.get(req)
	if outside := (*outsideError)(nil); errors.As(err, &outside) {
		return &response{url: outside.url, status: http.StatusOK, header: http.Header{"Content-Type": {"text/html"}}}, nil
	}
	return res, err
}

// ---------- waiting ----------

// soon is how far timers run on their own after each step: enough for
// setTimeout(0), animation frames and the like.
const soon = 50 * time.Millisecond

// settle lets the page finish what the last step started: requests, short
// timers, and pages it goes to.
func (b *browser) settle() {
	limit, end := b.clock+soon, b.clock+10*soon
	for rounds := 0; rounds < 10_000; rounds++ {
		if b.follow() {
			limit = min(b.clock+soon, end)
			continue
		}
		w := b.win
		if w == nil {
			return
		}
		if w.deliver() {
			limit = min(b.clock+soon, end)
			continue
		}
		if w.tick(limit) {
			continue
		}
		if !w.await(false, patience) {
			return
		}
	}
}

// await waits in real time for the app to answer a request, or, with streams,
// to send something on one that stays open.
func (w *window) await(streams bool, limit time.Duration) bool {
	const quiet = 200 * time.Millisecond
	deadline := time.Now().Add(limit)
	for {
		waiting := false
		until := deadline
		for c := range w.calls {
			switch {
			case streams, !c.headed && time.Since(c.started) < patience:
				waiting = true
			case !c.headed || c.stream:
			case time.Since(c.heard) < quiet:
				waiting = true
				if t := c.heard.Add(quiet); t.Before(until) {
					until = t
				}
			}
		}
		if !waiting || !time.Now().Before(deadline) {
			return false
		}
		timeout := time.NewTimer(max(time.Until(until), time.Millisecond))
		select {
		case <-w.notify:
			timeout.Stop()
			return true
		case <-timeout.C:
		}
	}
}

// until repeats try until it succeeds, letting up to five seconds pass on the
// page's clock, and in real time while the app is still answering.
func (b *browser) until(try func() error) error {
	const wait = 5 * time.Second
	b.settle()
	limit, deadline := b.clock+wait, time.Now().Add(wait)
	for {
		err := try()
		var f *failure
		if err == nil || errors.As(err, &f) && !f.wait {
			return err
		}
		switch w := b.win; {
		case w == nil:
			return err
		case w.tick(limit):
		case len(w.calls) > 0 && w.await(true, time.Until(deadline)):
		default:
			return err
		}
		b.settle()
	}
}

// failure is a step that could not be done. wait marks one that may work
// after a while.
type failure struct {
	message string
	wait    bool
}

func (f *failure) Error() string { return f.message }

// do calls one of the functions in js/6_act.js.
func (w *window) do(name string, args ...any) (goja.Value, error) {
	fn, ok := goja.AssertFunction(w.act.Get(name))
	if !ok {
		panic("webtest: no action " + name)
	}
	values := make([]goja.Value, len(args))
	for i, a := range args {
		if p, ok := a.([]byte); ok {
			a = w.vm.NewArrayBuffer(bytes.Clone(p))
		}
		values[i] = w.vm.ToValue(a)
	}
	var out goja.Value
	err := w.run(func() (err error) { out, err = fn(goja.Undefined(), values...); return err })
	if ex := (*goja.Exception)(nil); errors.As(err, &ex) {
		if o, ok := ex.Value().(*goja.Object); ok {
			if wait := o.Get("wait"); wait != nil && !goja.IsUndefined(wait) {
				return nil, &failure{o.Get("message").String(), wait.ToBoolean()}
			}
		}
		return nil, &failure{w.explain(ex.Value(), ""), false}
	}
	return out, err
}

// ---------- storage ----------

// store is localStorage or sessionStorage: strings in the order they came.
type store struct {
	keys   []string
	values map[string]string
}

func (s *store) all() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, k := range s.keys {
			if !yield(k, s.values[k]) {
				return
			}
		}
	}
}

func (s *store) set(k, v string) {
	if s.values == nil {
		s.values = map[string]string{}
	}
	if _, ok := s.values[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.values[k] = v
}

func (s *store) remove(k string) {
	if _, ok := s.values[k]; ok {
		delete(s.values, k)
		s.keys = append([]string{}, s.keys...)
		for i, x := range s.keys {
			if x == k {
				s.keys = append(s.keys[:i], s.keys[i+1:]...)
				break
			}
		}
	}
}
