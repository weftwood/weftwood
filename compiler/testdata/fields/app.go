package fields

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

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
	mux.HandleFunc("GET /fresh/shared", fresh(Shared))
	mux.HandleFunc("GET /fresh/lists", fresh(Lists))
	mux.HandleFunc("GET /unicode", func(w http.ResponseWriter, r *http.Request) {
		if r.Form = r.URL.Query(); r.Form.Has("known") {
			_, _ = io.WriteString(w, strings.Map(func(c rune) rune {
				if unicode.IsGraphic(c) {
					return c
				}
				return -1
			}, r.Form.Get("known")))
			return
		}
		// Every character that these functions change.
		lower, space := make(map[string]string), []string{}
		for c := rune(0); c <= unicode.MaxRune; c++ {
			s := string(c)
			if to := strings.ToLower(s); to != s {
				lower[s] = to
			}
			if strings.TrimSpace(s) == "" {
				space = append(space, s)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"lower": lower, "space": space})
	})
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
