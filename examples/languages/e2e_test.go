package main

import (
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
)

const (
	english = `document.documentElement.lang === "en" && document.querySelector("header a").textContent === "Town events" &&
		document.querySelector("header button").textContent === "Deutsch" && document.querySelector("h1").textContent === "Concert in the park" &&
		document.title === "Concert in the park – Town events" && document.documentElement.dataset.weftFailedText.startsWith("This")`
	german = `document.documentElement.lang === "de" && document.querySelector("header a").textContent === "Was ist los" &&
		document.querySelector("header button").textContent === "English" && document.querySelector("h1").textContent === "Konzert im Park" &&
		document.title === "Konzert im Park – Was ist los" && document.documentElement.dataset.weftFailedText.startsWith("Das")`
	button = `header button`
)

func TestE2EChromeSwitch(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	b := navtest.New(t, 2*time.Minute)
	fresh := b.Tab(false)
	same := func(step string) {
		t.Helper()
		fresh.Load(b.Location())
		if diff := navtest.Diff(fresh.Canon(), b.Canon()); diff != "" {
			t.Errorf("%s: the page is not like a fresh one:\n%s", step, diff)
		}
	}

	b.Load(server.URL + "/en")
	b.Mark()
	b.Do(chromedp.Click(`a[href="/en/events/park-concert"]`, chromedp.ByQuery))
	b.WaitJS(english)
	b.Eval(`globalThis.header = document.querySelector("header"); true`, nil)

	b.Do(chromedp.Click(button, chromedp.ByQuery))
	b.WaitURL(server.URL + "/de/events/park-concert")
	b.WaitJS(german)
	same("after the switch")

	// Other links keep the header, as its texts stay the same.
	b.Eval(`globalThis.header = document.querySelector("header"); true`, nil)
	b.Do(chromedp.Click(`main a[href="/de"]`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector("h1").textContent === "Veranstaltungen" && header.isConnected`)
	b.Do(chromedp.NavigateBack())
	b.WaitJS(german)

	b.Do(chromedp.NavigateBack())
	b.WaitURL(server.URL + "/en/events/park-concert")
	b.WaitJS(english)
	same("after Back")

	b.Do(chromedp.NavigateForward())
	b.WaitJS(german)

	// A form with errors stays German, and the switch works from there.
	b.Run(chromedp.SetValue(`[name=seats]`, "2", chromedp.ByQuery))
	b.Eval(`document.querySelector("main form").noValidate = true`, nil)
	b.Do(chromedp.Click(`main form button[type=submit]`, chromedp.ByQuery))
	b.WaitJS(german + ` && document.querySelector("main [role=alert]").textContent === "Bitte ausfüllen."`)
	b.Do(chromedp.Click(button, chromedp.ByQuery))
	b.WaitURL(server.URL + "/en/events/park-concert")
	b.WaitJS(english + ` && !document.querySelector("main [role=alert]")`)

	if !b.Marked() {
		t.Error("the switch caused a full load")
	}
	if problems := b.Problems(); len(problems) != 0 {
		t.Errorf("problems in the browser: %q", problems)
	}
}

// To look at the pages: LANGUAGES_SHOTS=/tmp go test ./examples/languages -run Layout
func TestE2EChromeLayout(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	b := navtest.New(t, time.Minute)
	for name, path := range map[string]string{"list": "/de", "event": "/de/events/park-concert", "missing": "/de/x"} {
		for width, size := range map[int64]string{390: "390", 1280: "1280"} {
			b.Run(emulation.SetDeviceMetricsOverride(width, 900, 1, false))
			b.Load(server.URL + path)
			var wide bool
			if b.Eval(`document.documentElement.scrollWidth > innerWidth`, &wide); wide {
				t.Errorf("%s scrolls sideways at %s px", path, size)
			}
			if dir := os.Getenv("LANGUAGES_SHOTS"); dir != "" {
				var shot []byte
				b.Run(chromedp.FullScreenshot(&shot, 100))
				if err := os.WriteFile(dir+"/languages-"+name+"-"+size+".png", shot, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
