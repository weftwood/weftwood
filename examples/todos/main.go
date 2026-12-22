// Command todos is the first Weftwood example: Go renders every byte of HTML,
// and a ~2 KB runtime activates the interactive islands in place.
//
//	go run ./examples/todos
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/examples/todos/webassets"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/serve"
)

// Todo is the server-side model. It is never sent to the browser directly.
type Todo struct {
	ID      int
	Title   string
	Done    bool
	OwnerID string // private: not part of the wire type below
}

// todoWire is the explicit public shape the browser may see.
type todoWire struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

func toWire(ts []Todo) []todoWire {
	out := make([]todoWire, len(ts))
	for i, t := range ts {
		out[i] = todoWire{ID: t.ID, Title: t.Title, Done: t.Done}
	}
	return out
}

var todos = []Todo{
	{1, "Write the compiler", false, "u_1"},
	{2, "Polish the <runtime>", true, "u_1"},
	{3, "Ship a real product on Weftwood", false, "u_1"},
}

func counter(w *strings.Builder, start int, on render.Activation) {
	render.IslandOpen(w, "div", "Counter", on, map[string]int{"start": start})
	w.WriteString(`<button type="button">+</button> <output>` + strconv.Itoa(start) + `</output>`)
	render.IslandClose(w, "div")
}

func todoList(w *strings.Builder, ts []Todo) {
	render.IslandOpen(w, "section", "Todos", render.OnLoad, map[string]any{"items": toWire(ts)})
	w.WriteString(`<form><input name="title" placeholder="What needs doing?" autocomplete="off"><button>Add</button></form><ul>`)
	for _, t := range ts {
		cls, checked := "", ""
		if t.Done {
			cls, checked = ` class="done"`, " checked"
		}
		fmt.Fprintf(w, `<li data-k="%d"%s><label><input type="checkbox"%s> <span>`, t.ID, cls, checked)
		render.Text(w, t.Title)
		w.WriteString(`</span></label><button type="button" aria-label="Delete">×</button></li>`)
	}
	remaining := 0
	for _, t := range ts {
		if !t.Done {
			remaining++
		}
	}
	fmt.Fprintf(w, `</ul><p><span data-remaining>%d</span> left</p>`, remaining)
	render.IslandClose(w, "section")
}

func page(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Weftwood · todos</title><link rel="stylesheet" href="`)
	render.Text(&b, webassets.Build.URL("style"))
	b.WriteString(`"><script type="module" src="`)
	render.Text(&b, webassets.Build.URL("todos"))
	b.WriteString(`"></script></head><body>`)
	b.WriteString(`<h1>Weftwood</h1><p class="lede">Static parts are plain HTML from Go. Boxes are islands.</p>`)
	counter(&b, 3, render.OnLoad)
	counter(&b, 10, render.OnInteraction)
	todoList(&b, todos)
	b.WriteString(`</body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(b.String()))
}

func main() {
	addr := flag.String("addr", "localhost:8080", "listen address")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", page)
	if err := serve.Run(webassets.Build.Mount(mux), serve.Options{Addr: *addr}); err != nil {
		log.Fatal(err)
	}
}
