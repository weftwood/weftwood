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
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/render"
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

const style = `body{font:16px/1.5 system-ui,sans-serif;max-width:36rem;margin:3rem auto;padding:0 1rem;color:#2b2118;background:#faf6ef}
h1{font-size:1.6rem;margin:0 0 .25rem}p.lede{color:#6b5a48;margin:0 0 2rem}
[data-island]{border:1px solid #e3d6c4;border-radius:12px;padding:1rem;margin:0 0 1rem;background:#fff}
button{font:inherit;border:1px solid #cdb89c;border-radius:8px;background:#f3eadc;padding:.25rem .75rem;cursor:pointer}
form{display:flex;gap:.5rem}form input{flex:1;font:inherit;padding:.35rem .6rem;border:1px solid #cdb89c;border-radius:8px}
ul{list-style:none;padding:0}li{display:flex;justify-content:space-between;padding:.35rem 0;border-bottom:1px solid #f0e6d8}
li.done span{text-decoration:line-through;color:#9b8a77}output{font-weight:600;min-width:2ch;display:inline-block}`

func page(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Weftwood · todos</title><style>` + style + `</style><script type="module" src="/app.js"></script></head><body>`)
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

	_, here, _, _ := runtime.Caller(0)
	js, err := bundle.Build(filepath.Join(filepath.Dir(here), "client", "entry.js"), bundle.Options{Minify: true})
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", page)
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(js)
	})
	log.Printf("weftwood todos example on http://%s (client bundle %d bytes)", *addr, len(js))
	log.Fatal(http.ListenAndServe(*addr, mux))
}
