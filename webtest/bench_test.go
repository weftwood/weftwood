package webtest_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func BenchmarkOpen(b *testing.B) {
	h := app(map[string]string{"/": "<p>Hello</p>"})
	for b.Loop() {
		webtest.Open(b, h, "/")
	}
}

func BenchmarkBigPage(b *testing.B) {
	var rows strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&rows, `<tr class="row hover:x"><td class="p-2">Item %d</td><td><button class="btn">Remove</button></td></tr>`, i)
	}
	h := app(map[string]string{"/": `<link rel="stylesheet" href="/s.css"><button>Reload</button><table>` + rows.String() + "</table>"})
	h.HandleFunc("GET /s.css", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `.hidden{display:none}.flex{display:flex}.btn{display:inline-flex}.block{display:block}`)
	})
	page := webtest.Open(b, h, "/")
	b.Run("open", func(b *testing.B) {
		for b.Loop() {
			webtest.Open(b, h, "/")
		}
	})
	b.Run("see", func(b *testing.B) {
		for b.Loop() {
			page.See("Item 999")
		}
	})
	b.Run("within", func(b *testing.B) {
		for b.Loop() {
			page.Within("tr", "Item 999").Click("Remove")
		}
	})
	b.Run("click", func(b *testing.B) {
		for b.Loop() {
			page.Click("Reload")
		}
	})
}

// A page with many labelled fields, such as a list with a checkbox in each row.
func BenchmarkLongForm(b *testing.B) {
	for _, n := range []int{300, 3000} {
		h := app(map[string]string{"/": longForm(n), "/x": "Sent"})
		for _, step := range []struct {
			name string
			do   func(*webtest.Page)
		}{
			{"check", func(p *webtest.Page) { p.Check("Row 7"); p.Uncheck("Row 7") }},
			{"fill", func(p *webtest.Page) { p.Fill("Note 7", "x") }},
			{"tab", func(p *webtest.Page) { p.Press("Tab") }},
		} {
			page := webtest.Open(b, h, "/")
			b.Run(fmt.Sprintf("%s/%d", step.name, n), func(b *testing.B) {
				for b.Loop() {
					step.do(page)
				}
			})
		}
		b.Run(fmt.Sprintf("send/%d", n), func(b *testing.B) {
			for b.Loop() {
				webtest.Open(b, h, "/").Click("Send")
			}
		})
	}
}

// longForm has n fields: checkboxes, text fields with the label beside them, and
// pairs of radio buttons.
func longForm(n int) string {
	var s strings.Builder
	s.WriteString(`<button>Other</button><form id="f" action="/x"><button>Send</button>`)
	for i := 0; i < n; i += 4 {
		k := i / 4
		fmt.Fprintf(&s, `<label><input type="checkbox" name="ids" value="%d"> Row %[1]d</label>
<label for="note%[1]d">Note %[1]d</label><input id="note%[1]d" name="note%[1]d" form="f">
<label><input type="radio" name="kind%[1]d" value="a" required checked> A</label>
<label><input type="radio" name="kind%[1]d" value="b" required> B</label>`, k)
	}
	return s.String() + "</form>"
}
