package main

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
)

// TestE2EChromeAuthNav proves enhanced navigation never shows a stale
// signed-in state: signing in or out changes the root layout's output, so its
// shell hash changes and the whole layout is replaced, without a full load.
// Every step is compared with a native load in a plain tab (same cookies).
func TestE2EChromeAuthNav(t *testing.T) {
	b := navtest.New(t, 90*time.Second)
	fresh := b.Tab(true)
	srv, _ := newTestServer(t, handlerOptions{})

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

	// Signing up changes the header: the root layout is replaced.
	b.Do(chromedp.SetValue(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.SetValue(`form input[name="password"]`, "analytical-engine-1843", chromedp.ByQuery),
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
