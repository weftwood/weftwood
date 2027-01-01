package main

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

// TestE2EChromeFormKeepsQuery sends a form of a page with a query in its address, and
// goes back and forward between two such pages.
func TestE2EChromeFormKeepsQuery(t *testing.T) {
	b := navtest.New(t, time.Minute)
	setMotion(b, "reduce")
	srv := navtest.NewServer(newHandler())
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	page := server.URL + app.Path.Invoices()
	first, second := page+`?q=a%20"b"&page=1`, page+"?page=2"
	const form, name, item = "#new-invoice", "#new-invoice input[name=customer]", `#new-invoice input[name="lines.0.name"]`
	shows := func(step, url, customer string) {
		t.Helper()
		var got struct{ URL, Customer string }
		b.Eval(`({URL: location.href, Customer: document.querySelector("`+name+`").value})`, &got)
		if got.URL != url || got.Customer != customer || !b.Marked() {
			t.Errorf("%s: %q at %s (same document: %t), want %q at %s", step, got.Customer, got.URL, b.Marked(), customer, url)
		}
	}
	b.Load(first)
	b.Mark()
	b.WaitJS(`performance.getEntriesByType("resource").some((e) => e.name.includes("/chunks/fields-") && e.responseEnd)`)
	var address, action string
	b.Eval(`location.href`, &address) // as Chrome writes it
	b.Run(chromedp.SendKeys(name, "One", chromedp.ByQuery))
	if err := b.Navigate(second); err != "" {
		t.Fatal(err)
	}
	shows("another page", second, "")
	b.Run(chromedp.SendKeys(name, "Two", chromedp.ByQuery))
	b.Do(chromedp.Evaluate(`history.back(); true`, nil))
	shows("Back", address, "One")
	b.Do(chromedp.Evaluate(`history.forward(); true`, nil))
	shows("Forward", second, "Two")
	b.Do(chromedp.Evaluate(`history.back(); true`, nil))

	// An error, and the same form again.
	b.Eval(`document.querySelector("`+form+`").action`, &action)
	if action != address {
		t.Errorf("the form goes to %s, want %s", action, address)
	}
	b.Run(chromedp.SendKeys(item, "sold out", chromedp.ByQuery), chromedp.SendKeys(`#new-invoice input[name="lines.0.qty"]`, "1", chromedp.ByQuery))
	b.Do(chromedp.Click(form+" button[type=submit]", chromedp.ByQuery))
	shows("error", address, "One")
	var again, focus string
	b.Eval(`document.querySelector("`+form+`").action`, &again)
	b.Eval(`document.activeElement.name`, &focus)
	if again != action || focus != "lines.0.name" {
		t.Errorf("after an error: the form goes to %s, want %s; the focus is on %q", again, action, focus)
	}

	// Saved: the same filtered page.
	b.Run(chromedp.SetValue(item, "Bolt", chromedp.ByQuery))
	b.Do(chromedp.Click(form+" button[type=submit]", chromedp.ByQuery))
	shows("saved", address, "")
	if srv.Posts() != 2 {
		t.Errorf("%d posts, want 2", srv.Posts())
	}
	noProblems(t, b, "query")
}
