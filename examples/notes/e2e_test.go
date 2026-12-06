package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/examples/notes/webassets"
)

func TestE2ENotesHTTP(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		path string
		code int
		body string
		js   bool
	}{
		{app.Path.Root(), 200, "<h1>Notebook</h1>", false},
		{app.Path.Notes(), 200, "Notebook index", false},
		{app.Path.NotesByID("welcome"), 200, "<title>Welcome</title>", true},
		{app.Path.NotesByID("absent"), 404, "<h1>Note not found</h1>", false},
		{app.Path.About(), 200, "<h1>About</h1>", false},
		{app.Path.DocsBySlugParts("a/b", "c"), 200, "<li>a/b</li><li>c</li>", false},
		{"/absent", 404, "<h1>Page not found</h1>", false},
	} {
		res, err := server.Client().Get(server.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		value := string(body)
		if res.StatusCode != tc.code || !strings.Contains(value, tc.body) || !strings.Contains(value, "rel=\"stylesheet\"") ||
			strings.Contains(value, "<script") != tc.js || strings.Contains(value, "modulepreload") != tc.js {
			t.Errorf("%s: %s %s", tc.path, res.Status, value)
		}
		if !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'; style-src 'self'") {
			t.Errorf("missing CSP on %s", tc.path)
		}
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+app.Path.Notes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST: %s", res.Status)
	}
}

func TestE2EChromeNotes(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the notes Chrome E2E")
	}
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	var mu sync.Mutex
	requests := make(map[string][]string)
	statuses := make(map[string]int64)
	var csp []string
	chromedp.ListenTarget(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventRequestWillBeSent:
			if strings.HasPrefix(e.Request.URL, server.URL+"/assets/") && strings.HasSuffix(e.Request.URL, ".js") {
				requests[e.DocumentURL] = append(requests[e.DocumentURL], strings.TrimPrefix(e.Request.URL, server.URL))
			}
		case *network.EventResponseReceived:
			if e.Type == network.ResourceTypeDocument {
				statuses[e.Response.URL] = e.Response.Status
			}
		case *runtime.EventBindingCalled:
			if e.Name == "reportCSP" {
				csp = append(csp, e.Payload)
			}
		}
	})
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	run(runtime.Enable(), network.Enable(), network.SetCacheDisabled(true), runtime.AddBinding("reportCSP"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				document.addEventListener("securitypolicyviolation", event => reportCSP(event.violatedDirective + ": " + event.blockedURI))
			`).Do(ctx)
			return err
		}))

	check := func(path, heading string, status int64, scripts bool) {
		t.Helper()
		var location, got string
		run(chromedp.WaitVisible("main h1", chromedp.ByQuery),
			chromedp.Poll("document.readyState === 'complete' && document.querySelector('main h1')?.textContent === "+strconv.Quote(heading), nil),
			chromedp.Location(&location), chromedp.Text("main h1", &got, chromedp.ByQuery))
		want := server.URL + path
		mu.Lock()
		defer mu.Unlock()
		if location != want || got != heading || statuses[want] != status {
			t.Errorf("navigation to %s: %s %d %q", want, location, statuses[want], got)
		}
		if !scripts && len(requests[want]) != 0 {
			t.Errorf("unexpected JavaScript requests on %s: %v", want, requests[want])
		}
		if scripts {
			for _, url := range webassets.Build.Manifest().Entries {
				if strings.HasSuffix(url, ".js") && !slices.Contains(requests[want], url) {
					t.Errorf("missing route script %s on %s: %v", url, want, requests[want])
				}
			}
			for _, urls := range webassets.Build.Manifest().Preloads {
				for _, url := range urls {
					if !slices.Contains(requests[want], url) {
						t.Errorf("missing route chunk %s on %s: %v", url, want, requests[want])
					}
				}
			}
		}
	}

	run(chromedp.Navigate(server.URL + app.Path.Root()))
	check(app.Path.Root(), "Notebook", 200, false)
	run(chromedp.Click(`nav a[href="/notes"]`, chromedp.ByQuery))
	check(app.Path.Notes(), "Notes", 200, false)
	run(chromedp.Click(`main li a[href="/notes/welcome"]`, chromedp.ByQuery))
	check(app.Path.NotesByID("welcome"), "Welcome", 200, true)
	var layouts int
	run(chromedp.Evaluate(`document.querySelectorAll("nav + main > section > article[data-note]").length`, &layouts))
	if layouts != 1 {
		t.Errorf("nested layouts missing: found %d articles", layouts)
	}
	run(chromedp.Click("article button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("article output").textContent === "1"`, nil))

	run(chromedp.Navigate(server.URL + app.Path.NotesByID("absent")))
	check(app.Path.NotesByID("absent"), "Note not found", 404, false)
	run(chromedp.Click(`nav a[href="/docs/getting-started/links"]`, chromedp.ByQuery))
	check(app.Path.DocsBySlugParts("getting-started", "links"), "Docs", 200, false)
	var links string
	run(chromedp.Text("main ol li:nth-child(2)", &links, chromedp.ByQuery))
	if links != "links" {
		t.Errorf("wrong catch-all content %q", links)
	}
	run(chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
	check(app.Path.About(), "About", 200, false)
	mu.Lock()
	defer mu.Unlock()
	if len(csp) != 0 {
		t.Errorf("CSP violations: %v", csp)
	}
}
