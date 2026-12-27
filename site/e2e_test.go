package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	cdplog "github.com/chromedp/cdproto/log"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestE2EChrome checks what webtest cannot see: the shader, the widths and the
// console.
func TestE2EChrome(t *testing.T) {
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	var chrome string
	for _, name := range []string{os.Getenv("CHROME_PATH"), "google-chrome", "chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if path, err := exec.LookPath(name); name != "" && err == nil {
			chrome = path
			break
		}
	}
	if chrome == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH")
	}
	app := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Weft-Call") != "" {
			time.Sleep(150 * time.Millisecond) // Enter comes before the answer
		}
		app.ServeHTTP(w, r)
	}))
	defer server.Close()
	alloc, cancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chrome), chromedp.Flag("enable-unsafe-swiftshader", true))...)
	defer cancel()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var mu sync.Mutex
	var problems []string
	chromedp.ListenTarget(ctx, func(ev any) {
		mu.Lock()
		defer mu.Unlock()
		switch ev := ev.(type) {
		case *cdpruntime.EventExceptionThrown:
			problems = append(problems, ev.ExceptionDetails.Error())
		case *cdplog.EventEntryAdded:
			if ev.Entry.Level == cdplog.LevelError {
				problems = append(problems, ev.Entry.Text+" "+ev.Entry.URL)
			}
		}
	})
	run := func(name string, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	for _, width := range []int64{360, 800, 1440, 2560} {
		for _, path := range []string{"/", "/docs", "/docs/routing", "/docs/compiler", "/search?q=cookie", "/benchmarks"} {
			var over, title int
			run(path, emulation.SetDeviceMetricsOverride(width, 900, 1, width < 500), chromedp.Navigate(server.URL+path),
				chromedp.Evaluate(`document.documentElement.scrollWidth - document.documentElement.clientWidth`, &over),
				chromedp.Evaluate(`Math.round(document.querySelector("h1").getBoundingClientRect().height / parseFloat(getComputedStyle(document.querySelector("h1")).lineHeight))`, &title))
			if over > 0 {
				t.Errorf("%s at %d px scrolls sideways by %d px", path, width, over)
			}
			if title > 3 {
				t.Errorf("%s at %d px: the title has %d lines", path, width, title)
			}
		}
	}

	var at string
	var open bool
	run("the loom", emulation.SetDeviceMetricsOverride(1440, 900, 1, false), chromedp.Navigate(server.URL),
		chromedp.WaitVisible(`canvas[data-shader="ready"]`),
		chromedp.Click(`.draft-cell:nth-child(3)`),
		chromedp.WaitVisible(`.draft-cell:nth-child(3)[aria-pressed="true"]`))
	// chromedp.KeyEvent types the character even when the page cancels the key.
	press := func(key, text string) chromedp.Action {
		return input.DispatchKeyEvent(input.KeyDown).WithKey(key).WithText(text)
	}
	run("search", press("/", "/"), chromedp.WaitVisible(`dialog[open] input`),
		chromedp.SendKeys(`dialog input`, "co"), chromedp.WaitVisible(`dialog li a`),
		chromedp.SendKeys(`dialog input`, "okie"), press("Enter", "\r"), chromedp.WaitVisible(`.guide`),
		chromedp.Evaluate(`!!document.querySelector("dialog[open]")`, &open),
		chromedp.Evaluate(`location.pathname`, &at))
	if at != "/docs/routing" || open {
		t.Errorf("search went to %s, dialog open: %v", at, open)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, p := range problems {
		t.Error("console: ", p)
	}
}
