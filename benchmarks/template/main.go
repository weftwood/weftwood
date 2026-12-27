// Command template serves the page with html/template.
package main

import (
	"bytes"
	_ "embed"
	"flag"
	"html/template"
	"log"
	"net/http"

	"github.com/weftwood/weftwood/benchmarks/products"
)

//go:embed page.html
var source string

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	page := template.Must(template.New("page").Parse(source))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer // so that an error can still become a 500
		if err := page.Execute(&b, products.List()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b.Bytes())
	})
	mux.HandleFunc("GET /add.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(products.Script)
	})
	log.Fatal(http.ListenAndServe(*addr, mux))
}
