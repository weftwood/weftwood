package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/examples/notes/webassets"
	"github.com/weftwood/weftwood/route"
)

func newHandler() http.Handler {
	pages := app.Routes(route.Options{Assets: webassets.Build, Styles: []string{"style"}})
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(app.WithNotebook(pages)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		handler.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	server := &http.Server{Addr: *addr, Handler: newHandler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("notes: http://%s", *addr)
	log.Fatal(server.ListenAndServe())
}
