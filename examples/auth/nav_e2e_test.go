package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/mail"
)

// TestE2EChromeAuthNav proves enhanced navigation never shows a stale
// signed-in state: signing in or out changes the root layout's output, so its
// shell hash changes and the whole layout is replaced, without a full load.
// Every step is compared with a native load in a plain tab (same cookies).
func TestE2EChromeAuthNav(t *testing.T) {
	b := navtest.New(t, 90*time.Second)
	fresh := b.Tab(true)
	var mailbox mail.Recorder
	srv, _ := newTestServer(t, handlerOptions{mail: &mailbox})

	header := func() string {
		var s string
		b.Eval(`document.querySelector(".site-nav").innerText.replace(/\s+/g, " ").trim()`, &s)
		return s
	}
	kept := func() bool {
		var ok bool
		b.Eval(`document.querySelector(".site-header").__keep === 1`, &ok)
		return ok
	}
	parity := func(step string) {
		t.Helper()
		if !b.Marked() {
			t.Fatalf("%s: full load instead of enhanced navigation", step)
		}
		loc := b.Location()
		fresh.Load(loc)
		if d := navtest.Diff(b.Canon(), fresh.Canon()); d != "" {
			t.Fatalf("%s at %s: %s", step, loc, d)
		}
		if p := b.Problems(); len(p) != 0 {
			t.Fatalf("%s: %v", step, p)
		}
	}

	b.Load(srv.URL + "/")
	b.Mark()
	b.Eval(`document.querySelector(".site-header").__keep = 1`, nil)

	// Signed out -> signup: the header is unchanged, so it is kept.
	b.Do(chromedp.Click(`.site-nav a[href="/signup"]`, chromedp.ByQuery))
	if !kept() || header() != "Dashboard Sign in Sign up" {
		t.Fatalf("signup: kept %v header %q", kept(), header())
	}
	parity("signup page")

	b.Do(chromedp.SetValue(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	if b.Location() != srv.URL+"/signup?sent=1" || !kept() {
		t.Fatalf("after asking for a link: %s kept %v", b.Location(), kept())
	}
	parity("signup sent")

	// The link opens as a page load, as it does from a mail client.
	link := mailLink(t, waitMail(t, &mailbox, 1), "/signup/confirm")
	b.Load(link)
	b.Mark()
	b.Eval(`document.querySelector(".site-header").__keep = 1`, nil)

	// A password the server refuses keeps the link and the form.
	b.Eval(`document.querySelector('form input[name="password"]').removeAttribute("minlength")`, nil)
	b.Do(chromedp.SetValue(`form input[name="password"]`, "short", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	var shown string
	b.Eval(`document.querySelector("#account-email").value + " " + document.querySelector('form input[name="password"]').getAttribute("aria-invalid")`, &shown)
	if !b.Marked() || shown != "ada@example.com true" {
		t.Fatalf("short password: marked %v, %q at %s", b.Marked(), shown, b.Location())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("short password: %v", p)
	}

	// Signing up changes the header: the root layout is replaced.
	b.Do(chromedp.SetValue(`form input[name="password"]`, "analytical-engine-1843", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	if b.Location() != srv.URL+"/dashboard" || kept() || header() != "Dashboard ada@example.com Sign out" {
		t.Fatalf("after signup: %s kept %v header %q", b.Location(), kept(), header())
	}
	parity("dashboard")

	// Sign out from the header form.
	b.Do(chromedp.Click(`.site-nav form button[type="submit"]`, chromedp.ByQuery))
	if header() != "Dashboard Sign in Sign up" {
		t.Fatalf("after sign out: %s header %q", b.Location(), header())
	}
	parity("signed out")

	// A protected page redirects (303 through fetch) to the login page.
	b.Do(chromedp.Click(`.site-nav a[href="/dashboard"]`, chromedp.ByQuery))
	var heading string
	b.Run(chromedp.Text("#login-heading", &heading, chromedp.ByQuery))
	if heading == "" {
		t.Fatalf("protected redirect: no login page at %s", b.Location())
	}
	parity("login redirect")

	// Wrong password re-renders in place, focused on the first invalid field.
	b.Do(chromedp.SetValue(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.SetValue(`form input[name="password"]`, "wrong-password-0000", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	if !b.Marked() {
		t.Fatal("bad login: full load")
	}
	if p := b.Problems(); len(p) != 0 {
		t.Fatalf("bad login: %v", p)
	}
	b.Do(chromedp.SetValue(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.SetValue(`form input[name="password"]`, "analytical-engine-1843", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	if header() != "Dashboard ada@example.com Sign out" {
		t.Fatalf("after login: %s header %q", b.Location(), header())
	}
	parity("signed in again")
}

// TestE2EChromeAuthPrefetch checks that pages marked no-store, as every
// signed-in or sign-in page is, are never shown from a prefetch.
func TestE2EChromeAuthPrefetch(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	handler, _ := newTestServer(t, handlerOptions{mail: &mail.Recorder{}})
	counts := navtest.NewServer(handler.Config.Handler)
	srv := httptest.NewServer(counts)
	t.Cleanup(srv.Close)
	b.Load(srv.URL + "/")
	b.Mark()
	for range 2 {
		var x, y float64
		b.Eval(`document.querySelector('.site-nav a[href="/login"]').getBoundingClientRect().x + 5`, &x)
		b.Eval(`document.querySelector('.site-nav a[href="/login"]').getBoundingClientRect().y + 5`, &y)
		b.Run(chromedp.MouseEvent("mouseMoved", x, y))
		time.Sleep(200 * time.Millisecond)
		b.Run(chromedp.MouseEvent("mouseMoved", 1, 500))
	}
	b.Do(chromedp.Click(`.site-nav a[href="/login"]`, chromedp.ByQuery))
	if p, n := counts.Count("prefetch", "/login"), counts.Count("nav", "/login"); p != 1 || n != 1 || !b.Marked() {
		t.Fatalf("no-store page: %d prefetch and %d nav requests, marked %v", p, n, b.Marked())
	}
}

// TestE2EChromeSending checks that the pressed button shows a slow form, and
// that the login form is as it was after the reply.
func TestE2EChromeSending(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	handler, _ := newTestServer(t, handlerOptions{mail: &mail.Recorder{}})
	pages := navtest.NewServer(handler.Config.Handler)
	srv := httptest.NewServer(pages)
	t.Cleanup(srv.Close)
	b.Load(srv.URL + "/login")
	state := func() (s string) {
		b.Eval(`(b => getComputedStyle(b).color + " " + getComputedStyle(b, "::after").animationName + " " + b.offsetWidth)(document.querySelector('form button[type="submit"]'))`, &s)
		return s
	}
	before := state()
	release := pages.Hold("POST /login")
	b.Run(chromedp.SetValue(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.SetValue(`form input[name="password"]`, "not the password", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	b.WaitJS(`document.documentElement.hasAttribute("data-weft-slow") && document.querySelector('form button[type="submit"]').getAnimations({ subtree: true }).every(a => a.animationName)`)
	width := before[strings.LastIndex(before, " "):]
	if got := state(); got != "rgba(0, 0, 0, 0) ui-spin"+width {
		t.Errorf("while sending: %q, before %q", got, before)
	}
	release()
	b.Settle()
	if got := state(); got != before || pages.Posts() != 1 {
		t.Errorf("after the reply: %q, want %q; %d posts", got, before, pages.Posts())
	}
}
