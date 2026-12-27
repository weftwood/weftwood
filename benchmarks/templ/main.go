// Command templ serves the page with templ.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/a-h/templ"
	"github.com/weftwood/weftwood/benchmarks/products"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		templ.Handler(page(products.List())).ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /add.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(products.Script)
	})
	log.Fatal(http.ListenAndServe(*addr, mux))
}
