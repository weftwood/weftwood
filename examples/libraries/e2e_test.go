package main

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/weftwood/weftwood/internal/navtest"
)

// drawn is true when a canvas has something on it.
const drawn = `((canvas) => {
	const copy = document.createElement("canvas")
	copy.width = canvas.width
	copy.height = canvas.height
	const context = copy.getContext("2d")
	context.drawImage(canvas, 0, 0)
	return context.getImageData(0, 0, copy.width, copy.height).data.some((v) => v)
})`

var pages = []struct{ link, ready string }{
	{"/", drawn + `(document.querySelector(".uplot canvas"))`},
	{"/editor", `document.querySelector(".editor").shadowRoot.querySelector(".cm-line").textContent === "const answer = 42"
		&& document.querySelector("output").textContent === "2" && document.querySelector("textarea").hidden`},
	{"/map", `document.querySelectorAll(".leaflet-tile-loaded").length > 1
		&& document.querySelector(".leaflet-marker-icon").naturalWidth > 0
		&& getComputedStyle(document.querySelector(".leaflet-marker-icon")).position === "absolute"`},
	{"/globe", `document.querySelector("section").getAttribute("aria-busy") === "false"
		&& getComputedStyle(document.querySelector(".maplibregl-ctrl-top-right")).position === "absolute"`},
}

func TestE2ELibraries(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	b := navtest.New(t, 2*time.Minute)

	for _, page := range pages {
		b.Load(server.URL + page.link)
		b.WaitJS(page.ready)
	}

	// Every package also starts and stops on enhanced navigation.
	b.Mark()
	for range 2 {
		for _, page := range pages {
			b.Do(chromedp.Click(`nav a[href="`+page.link+`"]`, chromedp.ByQuery))
			b.WaitJS(page.ready)
		}
	}
	if !b.Marked() {
		t.Error("a link caused a full load")
	}
	var styles int
	b.Do(chromedp.Click(`nav a[href="/editor"]`, chromedp.ByQuery))
	b.Eval(`document.head.querySelectorAll("link[rel=stylesheet]").length`, &styles)
	if styles != 1 {
		t.Errorf("the editor page has %d stylesheets, want only the app's", styles)
	}

	// Typing in the editor reaches the form and the island's state.
	b.Run(chromedp.Evaluate(`document.querySelector(".editor").shadowRoot.querySelector(".cm-content").focus()`, nil),
		input.InsertText("// typed\n"))
	b.WaitJS(`document.querySelector("textarea").value === "// typed\nconst answer = 42\n" && document.querySelector("output").textContent === "3"`)

	for _, problem := range b.Problems() {
		t.Error(problem)
	}
}

func TestE2EChartState(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	b := navtest.New(t, time.Minute)
	b.Load(server.URL + "/")
	b.WaitJS(pages[0].ready)
	var before, after string
	b.Eval(`document.querySelector(".uplot canvas").toDataURL()`, &before)
	b.Run(chromedp.Click("section button", chromedp.ByQuery))
	b.WaitJS(`document.querySelector("section button").getAttribute("aria-pressed") === "true"`)
	b.WaitJS(`new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))) && true`)
	b.Eval(`document.querySelector(".uplot canvas").toDataURL()`, &after)
	if before == after {
		t.Error("the chart did not change with the state")
	}
	for _, problem := range b.Problems() {
		t.Error(problem)
	}
}
