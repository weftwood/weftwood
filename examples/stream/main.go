package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/weftwood/weftwood/examples/stream/app"
	"github.com/weftwood/weftwood/examples/stream/webassets"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func newHandler(onError func(*http.Request, int, error)) http.Handler {
	pages := app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
		OnError:    onError,
	})
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(pages))
	return route.SecureHeaders(handler, route.SecureHeadersOptions{
		ContentSecurityPolicy: contentSecurityPolicy,
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	if err := serve.Run(newHandler(nil), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz"}); err != nil {
		log.Fatal(err)
	}
}
