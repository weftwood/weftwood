// Command languages is a small app in English and German. docs/languages.md explains it.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"

	"github.com/weftwood/weftwood/examples/languages/app"
	"github.com/weftwood/weftwood/examples/languages/webassets"
)

// Browsers load only what this policy allows. Add a source here before using
// images, fonts or scripts from another site.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func newHandler() http.Handler {
	pages := app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
		// The public address, such as https://example.com, for link previews.
		BaseURL:     os.Getenv("WEFT_BASE_URL"),
		FormMessage: app.FormMessage,
	})
	// Refuses forms posted from other sites.
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(pages))
	return route.SecureHeaders(handler, route.SecureHeadersOptions{
		ContentSecurityPolicy: contentSecurityPolicy,
	})
}

func main() {
	addr := flag.String("addr", "", "listen address (default: all interfaces at $PORT, or 127.0.0.1:8080)")
	flag.Parse()
	err := serve.Run(newHandler(), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz"})
	if err != nil {
		log.Fatal(err)
	}
}
