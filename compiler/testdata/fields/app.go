package fields

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/render"
)

// App serves a page that runs checks.js, in dir, and writes the result to #answers.
func App(dir string) (http.Handler, error) {
	script, err := bundle.Build(filepath.Join(dir, "checks.js"), bundle.Options{})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>Fields</title><link rel="icon" href="data:,"><body><script type="module" src="/checks.js"></script>`)
	})
	mux.HandleFunc("GET /checks.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(script)
	})
	mux.HandleFunc("GET /fresh/fields", fresh(Fields))
	mux.HandleFunc("GET /fresh/groups", fresh(Groups))
	mux.HandleFunc("GET /fresh/parts", fresh(Parts))
	return mux, nil
}

func fresh[P any](island func(io.Writer, P, render.Children, ...render.IslandOptions) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var props P
		if err := json.Unmarshal([]byte(r.FormValue("props")), &props); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := island(w, props, nil); err != nil {
			panic(err)
		}
	}
}
