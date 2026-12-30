package webtest

import (
	"bytes"
	"container/heap"
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

//go:embed js/*.js
var sources embed.FS

// program is the browser half of this package, compiled once.
var program = sync.OnceValue(func() *goja.Program {
	files, err := fs.Glob(sources, "js/*.js")
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	b.WriteString("(function (host, global) { \"use strict\";\n")
	for _, name := range files {
		src, err := sources.ReadFile(name)
		if err != nil {
			panic(err)
		}
		b.Write(src)
	}
	b.WriteString("\n})")
	return goja.MustCompile("webtest.js", b.String(), false)
})

// window is one loaded page: its document and its scripts.
type window struct {
	b      *browser
	vm     *goja.Runtime
	policy policy
	ctx    context.Context
	close  context.CancelFunc

	load, fire, rejected, report goja.Callable
	act                          *goja.Object

	depth    int
	timers   timers
	timerID  int64
	timerSeq int64
	modules  map[string]*goja.Object
	rejects  map[*goja.Promise]goja.Value
	order    []*goja.Promise

	// Work from handler goroutines waits here for the test's goroutine.
	mu     sync.Mutex
	queue  []func()
	notify chan struct{}
	calls  map[*call]bool
}

func (b *browser) newWindow(policies []string) *window {
	ctx, cancel := context.WithCancel(b.ctx)
	w := &window{
		b: b, vm: goja.New(), policy: parsePolicies(policies), ctx: ctx, close: cancel,
		modules: map[string]*goja.Object{}, rejects: map[*goja.Promise]goja.Value{},
		notify: make(chan struct{}, 1), calls: map[*call]bool{},
	}
	vm := w.vm
	vm.SetTimeSource(b.time)
	vm.SetPromiseRejectionTracker(func(p *goja.Promise, op goja.PromiseRejectionOperation) {
		if op == goja.PromiseRejectionReject {
			w.rejects[p] = p.Result()
			w.order = append(w.order, p)
		} else {
			delete(w.rejects, p)
		}
	})
	main, err := vm.RunProgram(program())
	if err != nil {
		panic(err)
	}
	start, _ := goja.AssertFunction(main)
	got, err := start(goja.Undefined(), w.host(), vm.GlobalObject())
	if err != nil {
		panic(fmt.Sprintf("webtest: %v", err))
	}
	api := got.ToObject(vm)
	w.load, _ = goja.AssertFunction(api.Get("load"))
	w.fire, _ = goja.AssertFunction(api.Get("fire"))
	w.rejected, _ = goja.AssertFunction(api.Get("rejected"))
	w.report, _ = goja.AssertFunction(api.Get("report"))
	w.act = api.Get("act").ToObject(vm)
	return w
}

// run calls fn, which runs page code. Page code that does not end is stopped.
func (w *window) run(fn func() error) error {
	if w.depth > 0 {
		return fn()
	}
	w.depth++
	stopped := make(chan struct{})
	stop := time.AfterFunc(patience, func() { w.vm.Interrupt("timeout"); close(stopped) })
	err := fn()
	if !stop.Stop() {
		<-stopped
		w.vm.ClearInterrupt()
	}
	w.depth--
	if interrupted := (*goja.InterruptedError)(nil); errors.As(err, &interrupted) {
		w.b.problem("the page's JavaScript ran for more than %v and was stopped\n%s", patience, stackOf(interrupted.String()))
		err = nil
	}
	w.unhandled()
	return err
}

func (w *window) unhandled() {
	for len(w.order) > 0 {
		order := w.order
		w.order = nil
		for _, p := range order {
			if reason, ok := w.rejects[p]; ok {
				delete(w.rejects, p)
				if _, err := w.rejected(goja.Undefined(), reason, w.vm.ToValue(p)); err != nil {
					w.b.problem("%v", err)
				}
			}
		}
	}
}

// script runs fn and reports what it throws as the page's error.
func (w *window) script(fn func() error) {
	if err := w.run(fn); err != nil {
		w.fail(err)
	}
}

func (w *window) fail(err error) {
	if ex := (*goja.Exception)(nil); errors.As(err, &ex) {
		// The page's own error listeners come first.
		_, err = w.report(goja.Undefined(), ex.Value())
	}
	if err != nil {
		w.b.problem("%v", err)
	}
}

var (
	notDefined  = regexp.MustCompile(`^ReferenceError: (\w+) is not defined`)
	notFunction = regexp.MustCompile(`^TypeError: (Object has no member '\w+'|.* is not a function)`)
)

// explain describes an error thrown by the page.
func (w *window) explain(v goja.Value, prefix string) string {
	text, stack := v.String(), ""
	if o, ok := v.(*goja.Object); ok {
		if s := o.Get("stack"); s != nil && !goja.IsUndefined(s) {
			stack = stackOf(s.String())
		}
	}
	hint := ""
	if m := notDefined.FindStringSubmatch(text); m != nil {
		hint = fmt.Sprintf("\nIf %s works in a browser, webtest does not have it: test this part in Chrome.", m[1])
	} else if notFunction.MatchString(text) {
		hint = "\nIf this works in a browser, webtest does not have that function: test this part in Chrome."
	}
	return "JavaScript error on " + w.b.url.RequestURI() + ": " + prefix + text + stack + hint
}

var stackLine = regexp.MustCompile(`(?m)^\s*at .*$`)

// stackOf keeps the first lines of a stack that belong to the page.
func stackOf(stack string) string {
	var out strings.Builder
	n := 0
	for _, line := range stackLine.FindAllString(stack, -1) {
		if strings.Contains(line, "webtest.js") || strings.Contains(line, "(native)") {
			continue
		}
		if n++; n > 5 {
			break
		}
		out.WriteString("\n    " + strings.TrimSpace(strings.Replace(line, origin.Scheme+"://"+origin.Host, "", 1)))
	}
	return out.String()
}

// ---------- timers ----------

type timer struct {
	id     int64
	at     time.Duration
	seq    int64
	every  time.Duration
	fn     goja.Callable
	active bool
}

type timers []*timer

func (t timers) Len() int { return len(t) }
func (t timers) Less(i, j int) bool {
	return t[i].at < t[j].at || t[i].at == t[j].at && t[i].seq < t[j].seq
}
func (t timers) Swap(i, j int) { t[i], t[j] = t[j], t[i] }
func (t *timers) Push(x any)   { *t = append(*t, x.(*timer)) }
func (t *timers) Pop() any {
	old := *t
	x := old[len(old)-1]
	*t = old[:len(old)-1]
	return x
}

func (w *window) schedule(t *timer) {
	w.timerSeq++
	t.seq = w.timerSeq
	heap.Push(&w.timers, t)
}

// next returns when the next timer is due.
func (w *window) next() (time.Duration, bool) {
	for len(w.timers) > 0 && !w.timers[0].active {
		heap.Pop(&w.timers)
	}
	if len(w.timers) == 0 {
		return 0, false
	}
	return w.timers[0].at, true
}

// tick moves the clock to the next timer and runs it, unless it is due after
// limit.
func (w *window) tick(limit time.Duration) bool {
	at, ok := w.next()
	if !ok || at > limit {
		return false
	}
	t := heap.Pop(&w.timers).(*timer)
	w.b.clock = max(w.b.clock, at)
	if t.every > 0 {
		t.at = w.b.clock + t.every
		w.schedule(t)
	} else {
		t.active = false
	}
	w.script(func() error { _, err := t.fn(goja.Undefined()); return err })
	return true
}

// ---------- requests from scripts ----------

// call is a request made by fetch or EventSource. Its fields other than the
// callbacks belong to the test's goroutine.
type call struct {
	w                     *window
	cancel                context.CancelFunc
	onHead, onData, onEnd goja.Callable
	// stream marks a response that stays open; nothing waits for its end.
	stream  bool
	headed  bool
	started time.Time
	heard   time.Time
	name    string
}

func (w *window) post(fn func()) {
	w.mu.Lock()
	w.queue = append(w.queue, fn)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

// deliver runs what handler goroutines sent, and reports whether there was
// anything.
func (w *window) deliver() bool {
	w.mu.Lock()
	queue := w.queue
	w.queue = nil
	w.mu.Unlock()
	for _, fn := range queue {
		if w.ctx.Err() != nil {
			break
		}
		fn()
	}
	return len(queue) > 0
}

func (c *call) live(fn func() error) {
	c.w.post(func() {
		if c.w.calls[c] {
			c.heard = time.Now()
			c.w.script(fn)
		}
	})
}

func (c *call) head(u *url.URL, redirected bool, status int, header http.Header) {
	c.live(func() error {
		c.headed = true
		vm := c.w.vm
		pairs := []any{}
		for name, values := range header {
			if name == "Set-Cookie" {
				continue
			}
			for _, v := range values {
				pairs = append(pairs, vm.NewArray(name, v))
			}
		}
		at := *u
		at.Fragment, at.RawFragment = "", ""
		o := vm.NewObject()
		_ = o.Set("url", at.String())
		_ = o.Set("status", status)
		_ = o.Set("statusText", http.StatusText(status))
		_ = o.Set("headers", vm.NewArray(pairs...))
		_ = o.Set("redirected", redirected)
		_ = o.Set("type", "basic")
		_, err := c.onHead(goja.Undefined(), o)
		return err
	})
}

func (c *call) data(p []byte) {
	p = bytes.Clone(p)
	c.live(func() error {
		_, err := c.onData(goja.Undefined(), c.w.vm.ToValue(c.w.vm.NewArrayBuffer(p)))
		return err
	})
}

func (c *call) end(err error) {
	c.live(func() error {
		delete(c.w.calls, c)
		message := goja.Undefined()
		if err != nil {
			var crash *panicError
			if errors.As(err, &crash) || errors.Is(err, errOutside) {
				c.w.b.problem("%s: %v", c.name, err)
			}
			message = c.w.vm.ToValue("Failed to fetch")
		}
		_, err := c.onEnd(goja.Undefined(), message)
		return err
	})
}

func (w *window) fetch(f goja.FunctionCall) goja.Value {
	vm := w.vm
	o := f.Argument(0).ToObject(vm)
	u, err := url.Parse(o.Get("url").String())
	if err != nil {
		panic(vm.NewTypeError("Failed to fetch"))
	}
	site := "same-origin"
	if !sameOrigin(u) {
		site = "cross-site"
	}
	method := o.Get("method").String()
	header := w.b.headers("empty", "cors", site, "*/*")
	if method != http.MethodGet && method != http.MethodHead {
		header.Set("Origin", origin.Scheme+"://"+origin.Host)
	}
	vm.ForOf(o.Get("headers"), func(pair goja.Value) bool {
		p := pair.ToObject(vm)
		name := http.CanonicalHeaderKey(p.Get("0").String())
		// Names a script may not set.
		if !strings.HasPrefix(name, "Sec-") && name != "Cookie" && name != "Host" && name != "Origin" && name != "Referer" && name != "Content-Length" {
			header.Set(name, p.Get("1").String())
		}
		return true
	})
	var body []byte
	if ab, ok := o.Get("body").Export().(goja.ArrayBuffer); ok {
		body = bytes.Clone(ab.Bytes())
	}
	ctx, cancel := context.WithCancel(w.ctx)
	c := &call{w: w, cancel: cancel, stream: o.Get("stream").ToBoolean(), started: time.Now(), heard: time.Now(), name: method + " " + u.RequestURI()}
	c.onHead, _ = goja.AssertFunction(f.Argument(1))
	c.onData, _ = goja.AssertFunction(f.Argument(2))
	c.onEnd, _ = goja.AssertFunction(f.Argument(3))
	w.calls[c] = true
	req := request{method: method, url: u, header: header, body: body, redirect: o.Get("redirect").String(), cookies: o.Get("credentials").ToBoolean()}
	w.b.running.Go(func() {
		defer cancel()
		w.b.serve(ctx, req, c)
	})
	return vm.ToValue(func() { delete(w.calls, c); cancel() })
}

// ---------- what the scripts in js/ ask for ----------

func (w *window) host() *goja.Object {
	vm, b := w.vm, w.b
	h := vm.NewObject()
	set := func(name string, v any) {
		if err := h.Set(name, v); err != nil {
			panic(err)
		}
	}
	buffer := func(p []byte) goja.Value { return vm.ToValue(vm.NewArrayBuffer(p)) }
	bytesOf := func(v goja.Value) []byte {
		if ab, ok := v.Export().(goja.ArrayBuffer); ok {
			return ab.Bytes()
		}
		return nil
	}
	set("userAgent", userAgent)
	set("referrer", b.referrer)
	set("url", func() string { return b.url.String() })
	set("now", func() float64 { return float64(b.time().Sub(b.started).Microseconds()) / 1000 })
	set("fail", func(v goja.Value, prefix string) { b.problem("%s", w.explain(v, prefix)) })
	set("log", func(level, text string) { b.note("console.%s: %s", level, text) })
	set("skipChecks", func() bool { return b.skipChecks })
	set("blocked", func(field, message string) {
		if b.quietForms {
			return
		}
		b.blocked = fmt.Sprintf("the browser did not send the form: %q: %s\nTo test the server's own check, call SkipBrowserChecks first.", field, message)
	})
	set("cookies", b.scriptCookies)
	set("setCookie", func(s string) {
		if c, err := http.ParseSetCookie(s); err == nil && !c.HttpOnly {
			b.setCookies(b.url, []*http.Cookie{c})
		}
	})
	set("storage", func(name string) goja.Value {
		o := vm.NewObject()
		for k, v := range b.storage[name].all() {
			_ = o.Set(k, v)
		}
		return o
	})
	set("setStorage", func(name, key string, v goja.Value) {
		if goja.IsUndefined(v) {
			b.storage[name].remove(key)
		} else {
			b.storage[name].set(key, v.String())
		}
	})
	set("navigate", func(o *goja.Object) {
		get := func(k string) goja.Value {
			if v := o.Get(k); v != nil {
				return v
			}
			return goja.Undefined()
		}
		nav := &navigation{
			url: get("url").String(), method: get("method").String(),
			replace: get("replace").ToBoolean(), reload: get("reload").ToBoolean(), form: get("form").ToBoolean(), noReferrer: get("noReferrer").ToBoolean(),
		}
		if v := get("type"); !goja.IsUndefined(v) {
			nav.contentType = v.String()
		}
		nav.body = bytes.Clone(bytesOf(get("body")))
		b.next = nav
	})
	set("traverse", func(n int) { b.next = &navigation{traverse: n} })
	set("historyLength", func() int { return len(b.entries) })
	set("state", func() string { return b.entries[b.at].state })
	set("setHistory", func(rawURL, state string, replace bool) {
		if u, err := url.Parse(rawURL); err == nil {
			b.push(entry{url: u, state: state, win: w}, replace)
		}
	})
	set("setTimer", func(f goja.FunctionCall) goja.Value {
		fn, _ := goja.AssertFunction(f.Argument(0))
		// Browsers delay repeated short timers; one millisecond keeps a timer
		// that starts itself again from holding the clock still.
		ms := time.Duration(min(max(f.Argument(1).ToFloat(), 1), 1e10) * float64(time.Millisecond))
		w.timerID++
		t := &timer{id: w.timerID, at: b.clock + ms, fn: fn, active: true}
		if f.Argument(2).ToBoolean() {
			t.every = ms
		}
		w.schedule(t)
		return vm.ToValue(t.id)
	})
	set("clearTimer", func(id int64) {
		for _, t := range w.timers {
			if t.id == id {
				t.active = false
			}
		}
	})
	set("fetch", w.fetch)
	set("runScript", w.runScript)
	set("inlineHandler", w.inlineHandler)
	set("media", mediaMatches)
	set("displayRules", w.displayRules)
	set("parseDocument", func(s string) goja.Value { return w.tree(parseDocument([]byte(s), w.b.skipped)) })
	set("parseFragment", func(s, tag, ns string) goja.Value { return w.tree(parseFragment(s, tag, ns, w.b.skipped)) })
	set("parseURL", func(input, base string) goja.Value {
		if parts := parseURL(input, base); parts != nil {
			return vm.NewArray(parts...)
		}
		return goja.Null()
	})
	set("unescape", unescape)
	set("encode", func(s string) goja.Value { return buffer([]byte(s)) })
	set("decode", func(v goja.Value) string { return strings.ToValidUTF8(string(bytesOf(v)), "\uFFFD") })
	set("random", func(n int) goja.Value {
		p := make([]byte, n)
		_, _ = rand.Read(p)
		return buffer(p)
	})
	set("base64", func(v goja.Value) string { return base64.StdEncoding.EncodeToString(bytesOf(v)) })
	set("atob", func(s string) goja.Value {
		s = strings.Map(func(r rune) rune {
			if strings.ContainsRune(" \t\r\n\f", r) {
				return -1
			}
			return r
		}, s)
		p, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil {
			return goja.Null()
		}
		var out strings.Builder
		for _, c := range p {
			out.WriteRune(rune(c))
		}
		return vm.ToValue(out.String())
	})
	return h
}

func (w *window) tree(list []any) goja.Value { return w.vm.NewArray(list...) }
