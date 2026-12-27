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
