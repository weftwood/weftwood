package main

import (
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/compiler/testdata/svg"
	"github.com/weftwood/weftwood/internal/navtest"
)

// A chart in a live block changes in place, and its new elements are SVG elements.
func TestE2EChromeLiveSVG(t *testing.T) {
	stock := func(counts ...int) string {
		var b strings.Builder
		chart := svg.NewChart("Stock", []string{"Mon", "Tue", "Wed"}, counts)
		if err := svg.Draw(&b, svg.DrawProps{Of: chart}, nil); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	b := navtest.New(t, 30*time.Second)
	srv, send := livePage(t, "", stock(9))
	b.Load(srv.URL)
	b.WaitJS(connected)
	b.Eval(`globalThis.was = [document.querySelector("svg"), document.querySelector("circle")]; true`, nil)

	send(stock(9, 2, 5))
	b.WaitJS(arrived(1))
	want(t, b, map[string]string{
		`document.querySelector("svg") === was[0] && document.querySelector("circle") === was[1]`:                         "true",
		`[...document.querySelectorAll("circle")].map((c) => (c instanceof SVGCircleElement) + " " + c.cx.baseVal.value)`: "true 20,true 200,true 380",
		`[...document.querySelectorAll("circle title")].map((c) => (c instanceof SVGTitleElement) + " " + c.textContent)`: "true Mon: 9,true Tue: 2,true Wed: 5",
		`[...document.querySelectorAll("svg text")].map((c) => (c instanceof SVGTextElement) + " " + c.textContent)`:      "true 2",
		`document.querySelector("polyline").points.numberOfItems`:                                                         "3",
		`document.querySelectorAll("circle")[1].getBoundingClientRect().width > 0`:                                        "true",
	})

	send(stock())
	b.WaitJS(arrived(2))
	want(t, b, map[string]string{`document.querySelectorAll("svg *").length`: "1", `document.querySelector("svg") === was[0]`: "true"})
	noProblems(t, b)
}
