// Command workbench is a server-rendered Team tasks page with optional islands.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/weftwood/weftwood/bundle"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
const maxPostBytes = 8 << 10

//go:embed app.css
var css []byte

type taskInput struct {
	Title    string `json:"title"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
	Done     bool   `json:"done"`
}

type fieldErrors map[string]string

type pageState struct {
	input  taskInput
	errors fieldErrors
	rowID  string
}

type app struct {
	tasks    *store
	manifest map[string]string
}

func buildAssets() (*bundle.App, error) {
	_, here, _, _ := runtime.Caller(0)
	dir := filepath.Dir(here)
	for _, pkg := range []string{"combobox", "vanilla"} {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", "@zag-js", pkg, "package.json")); err != nil {
			return nil, fmt.Errorf("workbench requires its npm dependencies: run (cd examples/workbench && npm ci): %w", err)
		}
	}
	return bundle.BuildApp(map[string]string{
		"workbench": filepath.Join(dir, "client", "entry.js"),
		"sort":      filepath.Join(dir, "client", "sort.js"),
		"combobox":  filepath.Join(dir, "client", "combobox.js"),
	}, bundle.Options{Minify: true})
}

func newHandler() (http.Handler, error) {
	assets, err := buildAssets()
	if err != nil {
		return nil, fmt.Errorf("bundle workbench: %w", err)
	}

	app := app{tasks: newStore(), manifest: assets.Manifest}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		app.page(w, http.StatusOK, pageState{input: taskInput{Priority: "low"}})
	})
	mux.Handle("GET "+bundle.AssetPrefix, assets)
	mux.HandleFunc("GET /app.css", asset("text/css; charset=utf-8", css))
	mux.HandleFunc("POST /tasks", app.create)
	mux.HandleFunc("POST /tasks/{id}/{action}", app.edit)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		protected.ServeHTTP(w, r)
	}), nil
}

func asset(contentType string, data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Write(data)
	}
}

func readInput(w http.ResponseWriter, r *http.Request) (taskInput, bool) {
	var in taskInput
	r.Body = http.MaxBytesReader(w, r.Body, maxPostBytes)
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var err error
	switch contentType {
	case "application/json":
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&in)
		if err == nil {
			if extra := decoder.Decode(new(json.RawMessage)); extra != io.EOF {
				err = extra
				if err == nil {
					err = errors.New("expected one JSON object")
				}
			}
		}
	case "application/x-www-form-urlencoded":
		err = r.ParseForm()
		in = taskInput{r.PostForm.Get("title"), r.PostForm.Get("priority"), r.PostForm.Get("assignee"), r.PostForm.Get("done") == "true"}
	default:
		http.Error(w, "Unsupported request format.", http.StatusUnsupportedMediaType)
		return in, false
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Request body too large.", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Invalid request body.", http.StatusBadRequest)
		}
	}
	return in, err == nil
}

func wantsJSON(r *http.Request) bool {
	for _, entry := range strings.Split(r.Header.Get("Accept"), ",") {
		if media, params, _ := mime.ParseMediaType(strings.TrimSpace(entry)); media == "application/json" && params["q"] != "0" {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// Match the HTML parser's line endings and represent NUL consistently in SSR
// text, attribute values, and browser-created rows.
var titleCharacters = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "\uFFFD")

func normalizeTitle(title string) string {
	return titleCharacters.Replace(strings.TrimSpace(title))
}

func checkTitle(title string, errs fieldErrors) {
	if n := utf8.RuneCountInString(title); n < 3 || n > 80 {
		errs["title"] = "Enter a title between 3 and 80 characters."
	}
}

func (a app) create(w http.ResponseWriter, r *http.Request) {
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	w.Header().Add("Vary", "Accept")
	clean := in
	clean.Title = normalizeTitle(in.Title)
	clean.Assignee = strings.TrimSpace(in.Assignee)
	errs := make(fieldErrors)
	checkTitle(clean.Title, errs)
	if !slices.Contains(priorities, clean.Priority) {
		errs["priority"] = "Choose low, medium, or high priority."
	}
	if clean.Assignee != "" && !slices.Contains(assignees, clean.Assignee) {
		errs["assignee"] = "Choose Ava, Mateo, Maya, or leave this blank."
	}
	if len(errs) > 0 {
		a.invalid(w, r, pageState{input: in, errors: errs})
		return
	}
	t := a.tasks.create(clean)
	if wantsJSON(r) {
		writeJSON(w, http.StatusCreated, t)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a app) edit(w http.ResponseWriter, r *http.Request) {
	idText := r.PathValue("id")
	id, err := strconv.ParseUint(idText, 10, 64)
	action := r.PathValue("action")
	if err != nil || strconv.FormatUint(id, 10) != idText || (action != "toggle" && action != "rename" && action != "delete") {
		http.NotFound(w, r)
		return
	}
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	w.Header().Add("Vary", "Accept")
	if action == "rename" {
		original := in.Title
		in.Title = normalizeTitle(in.Title)
		errs := make(fieldErrors)
		checkTitle(in.Title, errs)
		if len(errs) > 0 {
			a.invalid(w, r, pageState{input: taskInput{Title: original, Priority: "low"}, errors: errs, rowID: idText})
			return
		}
	}
	task, found := a.tasks.update(id, action, in)
	if !found {
		http.NotFound(w, r)
		return
	}
	if wantsJSON(r) {
		if action == "delete" {
			w.WriteHeader(http.StatusNoContent)
		} else {
			writeJSON(w, http.StatusOK, task)
		}
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a app) invalid(w http.ResponseWriter, r *http.Request, state pageState) {
	if wantsJSON(r) {
		writeJSON(w, http.StatusUnprocessableEntity, struct {
			Errors fieldErrors `json:"errors"`
		}{state.errors})
		return
	}
	a.page(w, http.StatusUnprocessableEntity, state)
}

func main() {
	addr := flag.String("addr", "localhost:8080", "listen address")
	flag.Parse()
	handler, err := newHandler()
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("weftwood workbench on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, handler))
}
