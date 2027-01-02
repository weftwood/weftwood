// Package webtest tests an app the way a person uses it, without a browser.
//
//	func TestCounter(t *testing.T) {
//		page := webtest.Open(t, newHandler(), "/")
//		page.Click("Increase")
//		page.See("4")
//	}
//
// It calls the app's handler directly, keeps cookies, follows links and
// redirects, fills in and sends forms, and runs the page's JavaScript, islands
// included, in a small browser written in Go. Such a test takes milliseconds
// and needs nothing installed.
//
// Things are found by the words a person sees: the text of a button or link,
// the label of a field. When something is not there yet, a step waits for it.
// Timers run on a clock of the page's own, so a wait of seconds on the page
// takes no time in the test.
//
// There is no layout, and no WebGL, canvas, worker or WebSocket: test what
// depends on those in a real browser.
package webtest

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"
)

// Page is a page open in a browser of its own. Its methods fail the test when
// they cannot do what they say, and when the page's JavaScript throws an
// error. Use a Page only in the test's own goroutine.
type Page struct {
	b     *browser
	scope [][]string
}

// Option changes what a visitor of Open gets.
type Option func(*browser)

// SkipIslands leaves out islands that need a real browser, such as a chart. Their
// HTML from the server stays as it is, and the rest of the page works. The test
// fails if a name is on none of the pages that it opens.
func SkipIslands(names ...string) Option {
	return func(b *browser) {
		for _, name := range names {
			b.skip[name] = false
		}
	}
}

// Open visits path as a new visitor, with no cookies. Two calls are two
// visitors.
func Open(t testing.TB, app http.Handler, path string, options ...Option) *Page {
	t.Helper()
	p := &Page{b: newBrowser(t, app), scope: [][]string{}}
	for _, option := range options {
		option(p.b)
	}
	p.Open(path)
	return p
}

// Open goes to path as if it were typed in the address bar. Of a full address,
// such as a link in an email, it uses the path and the query.
func (p *Page) Open(path string) {
	p.b.t.Helper()
	u, err := url.Parse(path)
	if err != nil {
		p.b.t.Fatalf("Open(%q): %v", path, err)
	}
	u = origin.ResolveReference(&url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery, Fragment: u.Fragment})
	p.b.next = &navigation{url: u.String(), method: http.MethodGet, typed: true}
	p.b.settle()
	p.report()
	if p.b.page == nil {
		p.b.t.Fatalf("Open(%q): there is no page", path)
	}
}

// Back goes back, as the browser's button does.
func (p *Page) Back() {
	p.b.t.Helper()
	p.b.next = &navigation{traverse: -1}
	p.b.settle()
	p.report()
}

// Click clicks the button, link, tab, checkbox or other control called name. If
// none has exactly that name, one whose name contains it is enough.
func (p *Page) Click(name string) {
	p.b.t.Helper()
	p.step(fmt.Sprintf("Click(%q)", name), "click", name)
}

// Fill replaces the text of a field. A field is found by its label, or by its
// placeholder, title, name or id.
func (p *Page) Fill(field, value string) {
	p.b.t.Helper()
	p.step(fmt.Sprintf("Fill(%q)", field), "fill", field, value)
}

// Choose picks an option of a list or of a group of radio buttons. A group is
// found by its legend or name.
func (p *Page) Choose(field, option string) {
	p.b.t.Helper()
	p.step(fmt.Sprintf("Choose(%q, %q)", field, option), "choose", field, option)
}

// Check turns a checkbox or switch on. One that is on stays on.
func (p *Page) Check(field string) {
	p.b.t.Helper()
	p.step(fmt.Sprintf("Check(%q)", field), "check", field, true)
}

// Uncheck turns a checkbox or switch off.
func (p *Page) Uncheck(field string) {
	p.b.t.Helper()
	p.step(fmt.Sprintf("Uncheck(%q)", field), "check", field, false)
}

// Attach chooses a file for a file field. As in a browser, the type sent with
// it comes from the ending of its name.
func (p *Page) Attach(field, filename string, content []byte) {
	p.b.t.Helper()
	media, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(filename)), ";")
	p.step(fmt.Sprintf("Attach(%q, %q)", field, filename), "attach", field, filename, media, content)
}

// Press presses a key in the field or on the button that has the focus: Enter,
// Escape, Tab, ArrowDown, a, Control+k.
func (p *Page) Press(key string) {
	p.b.t.Helper()
	b := p.b
	b.settle()
	w := b.win
	_, err := w.do("press", key)
	if b.settle(); err == nil && b.win == w {
		_, err = w.do("release")
	}
	p.finish(fmt.Sprintf("Press(%q)", key), err)
}

// See checks that the page shows text, as whole words: "4" does not match 14.
// What a field holds is not part of the text; see Value.
func (p *Page) See(text string) {
	p.b.t.Helper()
	err := p.b.until(func() error {
		why, err := p.b.win.do("sees", p.scope, text)
		if err == nil && why.String() != "" {
			err = &failure{why.String(), true}
		}
		return err
	})
	if err != nil {
		p.report()
		p.b.t.Fatalf("See(%q): %v%s", text, err, p.where())
	}
	p.report()
}

// DontSee checks that the page does not show text. Text that is about to go
// away gets the time to do so.
func (p *Page) DontSee(text string) {
	p.b.t.Helper()
	err := p.b.until(func() error {
		why, err := p.b.win.do("sees", p.scope, text)
		if err == nil && why.String() == "" {
			err = &failure{"it is on the page", true}
		}
		return err
	})
	if err != nil {
		p.report()
		p.b.t.Fatalf("DontSee(%q): %v%s", text, err, p.where())
	}
	p.report()
}

// At checks the address: a path such as "/login", with the query if there is
// one, or a full address after a redirect to another site.
func (p *Page) At(path string) {
	p.b.t.Helper()
	err := p.b.until(func() error {
		if got := p.URL(); got != path {
			return &failure{"the page is at " + got, true}
		}
		return nil
	})
	if err != nil {
		p.report()
		p.b.t.Fatalf("At(%q): %v%s", path, err, p.where())
	}
	p.report()
}

// Status checks the HTTP status of the page.
func (p *Page) Status(code int) {
	p.b.t.Helper()
	p.b.settle()
	p.report()
	if got := p.b.page.status; got != code {
		p.b.t.Fatalf("Status(%d): the status is %d%s", code, got, p.where())
	}
}

// Within narrows the page to the one element that matches a CSS selector and,
// if text is given, shows it:
//
//	page.Within("li", "Buy milk").Click("Remove")
func (p *Page) Within(selector string, text ...string) *Page {
	step := []string{selector, strings.Join(text, " ")}
	return &Page{b: p.b, scope: append(append([][]string{}, p.scope...), step)}
}

// Wait lets time pass on the page's clock.
func (p *Page) Wait(d time.Duration) {
	p.b.t.Helper()
	b := p.b
	b.settle()
	end := b.clock + d
	for b.win.tick(end) {
		b.settle()
	}
	b.clock = max(b.clock, end)
	b.settle()
	p.report()
}

// SkipBrowserChecks makes the browser send forms that it would stop, such as
// one with an empty required field, to test the server's own checks.
func (p *Page) SkipBrowserChecks() { p.b.skipChecks = true }

// Text returns the text a person sees.
func (p *Page) Text() string {
	p.b.t.Helper()
	return p.read("Text()", "text")
}

// Value returns what a field holds: its text, the chosen option, or "true" or
// "false" for a checkbox.
func (p *Page) Value(field string) string {
	p.b.t.Helper()
	return p.read(fmt.Sprintf("Value(%q)", field), "value", field)
}

// HTML returns the page's current markup.
func (p *Page) HTML() string {
	p.b.t.Helper()
	return p.read("HTML()", "html")
}

// Body returns the response that brought the page, as the app sent it. It is
// for what is not a page, such as a download.
func (p *Page) Body() []byte { return p.b.page.body }

// Title returns the page's title.
func (p *Page) Title() string {
	p.b.t.Helper()
	p.b.settle()
	v, err := p.b.win.do("title")
	p.finish("Title()", err)
	return v.String()
}

// URL returns the address: path and query on the app, or a full address on
// another site.
func (p *Page) URL() string {
	u := *p.b.url
	if sameOrigin(&u) {
		u.Scheme, u.Host = "", ""
	}
	return u.String()
}

// Header returns a header of the response that brought the page.
func (p *Page) Header(name string) string { return p.b.page.header.Get(name) }

func (p *Page) step(what, action string, args ...any) {
	p.b.t.Helper()
	p.b.blocked = ""
	err := p.b.until(func() error {
		_, err := p.b.win.do(action, append([]any{p.scope}, args...)...)
		return err
	})
	p.finish(what, err)
}

func (p *Page) read(what, action string, args ...any) string {
	p.b.t.Helper()
	out := ""
	err := p.b.until(func() error {
		v, err := p.b.win.do(action, append([]any{p.scope}, args...)...)
		if err == nil {
			out = v.String()
		}
		return err
	})
	p.finish(what, err)
	return out
}

func (p *Page) finish(what string, err error) {
	p.b.t.Helper()
	if err == nil {
		p.b.settle()
		if p.b.blocked != "" {
			err = &failure{p.b.blocked, false}
		}
	}
	p.report()
	if err != nil {
		p.b.t.Fatalf("%s: %v%s", what, err, p.where())
	}
}

// report passes on what the page logged and what went wrong on it.
func (p *Page) report() {
	p.b.t.Helper()
	for _, n := range p.b.notes {
		p.b.t.Log(n)
	}
	for _, e := range p.b.problems {
		p.b.t.Error(e)
	}
	p.b.notes, p.b.problems = nil, nil
}

// where describes the open page, for a failure message.
func (p *Page) where() string {
	if p.b.win == nil {
		return ""
	}
	text := ""
	if v, err := p.b.win.do("text", p.scope); err == nil {
		text = v.String()
	} else if v, err := p.b.win.do("text", [][]string{}); err == nil {
		text = v.String()
	}
	if r := []rune(text); len(r) > 1500 {
		text = string(r[:1500]) + " ..."
	}
	return fmt.Sprintf("\n\nThe page at %s (status %d) shows:\n    %s", p.URL(), p.b.page.status, strings.ReplaceAll(text, "\n", "\n    "))
}

// WithHeader sets a request header sent on every request that this visitor
// makes, overriding defaults such as Accept-Language or User-Agent. Call it
// more than once for several headers; a second call with the same name
// replaces the first. It panics if name is empty.
func WithHeader(name, value string) Option {
	if strings.TrimSpace(name) == "" {
		panic("webtest: WithHeader requires a header name")
	}
	return func(b *browser) {
		if b.extra == nil {
			b.extra = http.Header{}
		}
		b.extra.Set(name, value)
	}
}

// Forward goes forward, as the browser's button does. It fails the test if
// there is no next page in the history.
func (p *Page) Forward() {
	p.b.t.Helper()
	p.b.settle()
	if p.b.at+1 >= len(p.b.entries) {
		p.report()
		p.b.t.Fatalf("Forward(): there is no next page%s", p.where())
	}
	p.b.next = &navigation{traverse: 1}
	p.b.settle()
	p.report()
}

// Reload asks the app for the current address again, with GET even if a form
// led to the page. Cookies and the rest of the history stay.
func (p *Page) Reload() {
	p.b.t.Helper()
	p.b.settle()
	if p.b.page == nil {
		p.report()
		p.b.t.Fatalf("Reload(): there is no page")
	}
	p.b.next = &navigation{url: p.b.url.String(), method: http.MethodGet, replace: true, reload: true}
	p.b.settle()
	p.report()
}

// Cookie returns the value of the cookie named name that the browser holds
// for the current page, including HttpOnly cookies, or "" if there is none.
func (p *Page) Cookie(name string) string {
	p.b.t.Helper()
	p.b.settle()
	p.report()
	for _, c := range p.b.jar.Cookies(p.b.url) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}
