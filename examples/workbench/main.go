// Command workbench is a server-rendered Team tasks page with optional islands.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/weftwood/weftwood/examples/workbench/webassets"
	"github.com/weftwood/weftwood/serve"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
const maxPostBytes = 8 << 10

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
	tasks *store
}

func newHandler() http.Handler {
	app := app{tasks: newStore()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		app.page(w, http.StatusOK, pageState{input: taskInput{Priority: "low"}})
	})
	mux.HandleFunc("POST /tasks", app.create)
	mux.HandleFunc("POST /tasks/{id}/{action}", app.edit)
	protected := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		protected.ServeHTTP(w, r)
	})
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
	if err := serve.Run(newHandler(), serve.Options{Addr: *addr}); err != nil {
		log.Fatal(err)
	}
}
