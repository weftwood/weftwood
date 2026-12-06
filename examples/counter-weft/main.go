package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/render"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
const maxPostBytes = 8 << 10

type CounterProps struct {
	Start int `json:"start"`
}

type TaskWire struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type TasksProps struct {
	Tasks   []TaskWire `json:"tasks"`
	Title   string     `json:"title"`
	Message string     `json:"message"`
}

type app struct {
	mu       sync.Mutex
	tasks    []TaskWire
	nextID   int
	manifest map[string]string
}

func buildAssets() (*bundle.App, error) {
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Dir(file)
	return bundle.BuildApp(map[string]string{
		"entry":   filepath.Join(dir, "entry.js"),
		"counter": filepath.Join(dir, "counter_weft.client.ts"),
	}, bundle.Options{Minify: true})
}

func newHandler() (http.Handler, error) {
	assets, err := buildAssets()
	if err != nil {
		return nil, fmt.Errorf("bundle counter-weft: %w", err)
	}
	app := &app{
		tasks:  []TaskWire{{"1", "Read the compiler guide"}, {"2", "Try a native form"}},
		nextID: 3, manifest: assets.Manifest,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		start := 9
		if n, err := strconv.Atoi(r.URL.Query().Get("start")); err == nil && n >= -9999 && n <= 9999 {
			start = n
		}
		app.page(w, http.StatusOK, start, r.URL.Query().Get("lazy") == "1", TasksProps{Tasks: app.snapshot()})
	})
	mux.Handle("GET "+bundle.AssetPrefix, assets)
	mux.HandleFunc("POST /tasks", app.create)
	mux.HandleFunc("POST /tasks/reverse", app.reverse)
	mux.HandleFunc("POST /tasks/{id}/remove", app.remove)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		protected.ServeHTTP(w, r)
	}), nil
}

func (a *app) page(w http.ResponseWriter, status, start int, lazy bool, props TasksProps) {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Counter and tasks</title><link rel="icon" href="data:,">`)
	module := func(name string) {
		b.WriteString(`<script type="module" src="`)
		render.Text(&b, a.manifest[name])
		b.WriteString(`"></script>`)
	}
	var counterConfig render.IslandOptions
	if lazy {
		counterConfig = render.IslandOptions{On: render.OnInteraction, Module: a.manifest["counter"]}
	} else {
		module("counter")
	}
	module("entry")
	b.WriteString(`</head><body><main><h1>Counter and tasks</h1>`)
	if err := Counter(&b, CounterProps{Start: start}, nil, counterConfig); err != nil {
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		log.Print(err)
		return
	}
	if err := Tasks(&b, props, nil); err != nil {
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		log.Print(err)
		return
	}
	b.WriteString(`</main></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(b.String()))
}

func (a *app) snapshot() []TaskWire {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.tasks)
}

func (a *app) create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPostBytes)
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/x-www-form-urlencoded" {
		http.Error(w, "Expected encoded form data.", http.StatusUnsupportedMediaType)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid request body.", http.StatusBadRequest)
		return
	}
	raw := strings.ToValidUTF8(r.PostForm.Get("title"), "\uFFFD")
	title := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(title); n < 3 || n > 80 {
		a.respond(w, r, http.StatusUnprocessableEntity, TasksProps{
			Tasks: a.snapshot(), Title: raw, Message: "Enter a title between 3 and 80 characters.",
		})
		return
	}
	a.mu.Lock()
	a.tasks = append(a.tasks, TaskWire{strconv.Itoa(a.nextID), title})
	a.nextID++
	tasks := slices.Clone(a.tasks)
	a.mu.Unlock()
	a.respond(w, r, http.StatusCreated, TasksProps{Tasks: tasks})
}

func (a *app) reverse(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	slices.Reverse(a.tasks)
	tasks := slices.Clone(a.tasks)
	a.mu.Unlock()
	a.respond(w, r, http.StatusOK, TasksProps{Tasks: tasks})
}

func (a *app) remove(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	index := slices.IndexFunc(a.tasks, func(task TaskWire) bool { return task.ID == r.PathValue("id") })
	if index < 0 {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	a.tasks = slices.Delete(a.tasks, index, index+1)
	tasks := slices.Clone(a.tasks)
	a.mu.Unlock()
	a.respond(w, r, http.StatusOK, TasksProps{Tasks: tasks})
}

func (a *app) respond(w http.ResponseWriter, r *http.Request, status int, props TasksProps) {
	w.Header().Add("Vary", "Accept")
	for _, entry := range strings.Split(r.Header.Get("Accept"), ",") {
		if media, params, _ := mime.ParseMediaType(strings.TrimSpace(entry)); media == "application/json" && params["q"] != "0" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(status)
			// Both the JSON action response and the initial wire projection
			// represent an empty list as an array.
			if props.Tasks == nil {
				props.Tasks = []TaskWire{}
			}
			_ = json.NewEncoder(w).Encode(props)
			return
		}
	}
	if status == http.StatusUnprocessableEntity {
		a.page(w, status, 9, false, props)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func main() {
	addr := flag.String("addr", "localhost:8080", "listen address")
	flag.Parse()
	handler, err := newHandler()
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("counter-weft on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, handler))
}
