// Command ui-gallery demonstrates the copy-in Weftwood components.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/weftwood/weftwood/examples/ui-gallery/app"
	"github.com/weftwood/weftwood/examples/ui-gallery/webassets"
	"github.com/weftwood/weftwood/route"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func newHandler() http.Handler {
	pages := app.Routes(route.Options{
		Assets: webassets.Build,
		Styles: []string{"style"}, Scripts: []string{"gallery"},
	})
	mux := http.NewServeMux()
	mux.Handle("/theme", route.ThemeHandler("/"))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		pages.ServeHTTP(w, r)
	}))
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		handler.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	server := &http.Server{Addr: *addr, Handler: newHandler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("UI gallery: http://%s", *addr)
	log.Fatal(server.ListenAndServe())
}
