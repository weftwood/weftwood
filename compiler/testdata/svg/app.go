// Package svg has the chart of docs/compiler.md, and components for the tests of
// inline SVG.
package svg

import (
	"io"
	"net/http"
	"path/filepath"

	"github.com/weftwood/weftwood/bundle"
)

// App serves a page with the island Gauge. dir is the directory of this package.
func App(dir string, props GaugeProps) (http.Handler, error) {
	script, err := bundle.Build(filepath.Join(dir, "start.js"), bundle.Options{})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src data:")
		_, _ = io.WriteString(w, `<!doctype html><html lang="en"><title>SVG</title><link rel="icon" href="data:,"><body>`)
		if err := Gauge(w, props, nil); err != nil {
			panic(err)
		}
		_, _ = io.WriteString(w, `<script type="module" src="/start.js"></script>`)
	})
	mux.HandleFunc("GET /start.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(script)
	})
	return mux, nil
}
