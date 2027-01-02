# Testing

The `webtest` package tests an app the way a person uses it, islands included, without
a browser. A test takes milliseconds and needs nothing installed.

```go
func TestCounter(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.Click("Increase")
	page.Within("output").See("4")
}
```

`webtest.Open` calls the app's handler directly, with no server or port. It parses the
page, loads its scripts from the handler and runs them in a small browser written in Go.
Only tests use it: the app's binary gets no new dependencies.

## Run the tests

```sh
go tool weft test                  # builds the app, then runs go test ./...
go tool weft test ./... -run Login # with arguments for go test
```

Islands run from the scripts in `webassets/`, as they do in production. After an edit to
an island, plain `go test` still runs the old script until you run `weft build`.
`weft test` does both.

## Find things by their words

Steps name things as a person sees them, not by CSS class:

| Step | Finds |
| --- | --- |
| `page.Click("Add to cart")` | a button, link, tab, menu item, checkbox or `<summary>` by its text or `aria-label` |
| `page.Fill("Email", "ada@example.com")` | a field by its label, or by placeholder, title, name or id |
| `page.Choose("Size", "Large")` | an option of a list, or a radio button in a group with that legend |
| `page.Check("Remember me")`, `page.Uncheck(...)` | a checkbox or switch |
| `page.Attach("Photo", "cat.png", data)` | a file field |
| `page.Press("Enter")` | the field or button that has the focus. Also `Escape`, `Tab`, `ArrowDown`, `Control+k` |

`Click("Cart")` also finds "Cart (3)" when nothing is called just "Cart". If two things
have the same name, the step fails and lists them. `Within` narrows the
page to one element, by a CSS selector and the text it shows:

```go
page.Within("li", "Buy milk").Click("Remove")
```

A step does what a person's click does: it moves the focus, sends the same events, does
not press a disabled or hidden button, and does not reach behind an open dialog.

## Check the page

```go
page.See("Saved")          // whole words: See("4") does not match 14
page.DontSee("Loading")
page.At("/orders?new=1")   // the address
page.Status(422)
```

What a field holds is not part of the text. `page.Text()`, `page.Value("Email")`, `page.Title()`, `page.URL()`, `page.Header("Vary")`, `page.Cookie("session")`
and `page.HTML()` return what they name, and `page.Body()` the response as the app sent
it, for downloads and the like. `Cookie` also sees `HttpOnly` cookies.

When a step fails, the message says what is there instead:

```text
main_test.go:12: Click("Sell"): no button or link is called "Sell"; there are button "Buy now", link "Cart"

    The page at /shop (status 200) shows:
        Shop
        Buy now
```

A test also fails when a script on the page throws an error, an island does not start,
the handler panics, or the page's Content-Security-Policy blocks one of its scripts or
forms.

## Forms

Forms are sent as a browser sends them, with their hidden fields, cookies and the headers
that protect against cross-site requests. Redirects are followed.

A browser does not send a form with, for example, an empty required field, and neither
does `Click`: it fails and says which field. To test the server's own check, turn that
off:

```go
page.SkipBrowserChecks()
page.Click("Send")
page.Status(422)
```

## Visitors and links from emails

Each `webtest.Open` is a new visitor without cookies. `page.Open` goes to another address
as the same visitor. It accepts a full link, such as one from an email that a
[`mail.Recorder`](mail.md) holds:

```go
page.Open(link) // https://shop.example/confirm?token=...
```

`page.Back()`, `page.Forward()` and `page.Reload()` work like the browser's buttons.
`Forward` fails the test when there is no next page.

To send a request header on every request of a visitor, such as `Accept-Language` for
[another language](languages.md), pass `webtest.WithHeader`:

```go
page := webtest.Open(t, newHandler(), "/", webtest.WithHeader("Accept-Language", "de"))
```

## Waiting

There is nothing to wait for by hand. Steps and checks wait for requests that the page has
sent, and give the page up to five seconds for the rest, such as a delayed message.
Timers run on the page's own clock, so those seconds take no time in the test.
`page.Wait(time.Minute)` moves that clock.

The app's own work, such as a background job, runs in real time.

## What needs a real browser

- Layout: every element has the size 0. Of the CSS, only `display` and `visibility` are
  used, for a mouse and a window 1280 pixels wide, in light mode.
- `canvas` and WebGL, so also [shaders](shaders.md) and most packages for charts and maps
- Images and fonts, which are not loaded, and new tabs, which open in the same page
- Web workers, WebSocket, `Intl`, dates in local formats, and `await` outside a function
- [Navigation without page loads](navigation.md): links and forms load whole pages here,
  so an island in a layout starts again on each page.

Test those [in Chrome](#a-test-in-chrome). When a page uses something that is missing, the test fails and names
it. To test the rest of such a page here, leave the island out. Its HTML from the server
stays as it is:

```go
page := webtest.Open(t, newHandler(), "/sales", webtest.SkipIslands("Chart"))
```

The clicks, keys, form fields, selectors and other browser features in `webtest` are
themselves tested against Chrome, which has to give the same answers.

## A test in Chrome

[chromedp](https://github.com/chromedp/chromedp) drives a Chrome that is installed on the
computer. Weftwood's own tests use this version:

```sh
go get github.com/chromedp/chromedp@v0.15.1
```

This test is for the page that `weft new` makes. It starts the app on a free port, presses a
button and waits for the result:

```go
// chrome_test.go
package main

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestCounterInChrome(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if chrome == "" {
		t.Skip("set CHROME_PATH to the program file of Chrome")
	}
	server := httptest.NewServer(newHandler())
	defer server.Close()

	options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(chrome))
	ctx, stop := chromedp.NewExecAllocator(t.Context(), options...)
	defer stop()
	ctx, closeTab := chromedp.NewContext(ctx)
	defer closeTab()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	err := chromedp.Run(ctx,
		chromedp.Navigate(server.URL),
		chromedp.Click(`button[aria-label="Increase"]`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("output").textContent === "4"`, nil),
	)
	if err != nil {
		t.Fatal(err)
	}
}
```

Without `CHROME_PATH` the test is skipped. To run it on a Mac:

```sh
export CHROME_PATH='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
go tool weft test ./... -run Chrome
```

On Linux the path is often `/usr/bin/google-chrome`. `chromedp.Poll` checks again until the
expression is true. Use it after every step, since nothing else waits for the page.

Only the test imports chromedp. It is in `go.mod`, but not in the app that you build.
