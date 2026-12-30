// Command site is Weftwood's website. It is an ordinary Weftwood app, and shows
// the guides in docs.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"
	"github.com/weftwood/weftwood/site/app"
	"github.com/weftwood/weftwood/site/guides"
	"github.com/weftwood/weftwood/site/webassets"
)

const contentSecurityPolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
		BaseURL:    os.Getenv("WEFT_BASE_URL"), // https://example.com
	}))
	mux.HandleFunc("GET /sitemap.xml", sitemap)
	secure := route.SecureHeadersOptions{ContentSecurityPolicy: contentSecurityPolicy}
	host, online := strings.CutPrefix(strings.TrimRight(os.Getenv("WEFT_BASE_URL"), "/"), "https://")
	if online {
		secure.StrictTransportSecurity = "max-age=31536000"
		mux.HandleFunc("www."+host+"/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
		})
	}
	handler := route.SecureHeaders(webassets.Build.Mount(mux), secure)
	if online { // behind the proxy of the hosting platform, which has the certificate
		handler = route.TrustProxyProto(handler)
	}
	app.SetWeight(weigh(handler))
	return handler
}

func sitemap(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(os.Getenv("WEFT_BASE_URL"), "/")
	if origin == "" {
		origin = "http://" + r.Host
		if route.IsHTTPS(r) {
			origin = "https://" + r.Host
		}
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	paths := []string{"/", "/docs", "/benchmarks"}
	for _, g := range guides.All {
		paths = append(paths, "/docs/"+g.Name)
	}
	for _, path := range paths {
		fmt.Fprint(w, "<url><loc>")
		_ = render.Text(w, origin+path)
		fmt.Fprint(w, "</loc></url>")
	}
	fmt.Fprint(w, "</urlset>\n")
}

func main() {
	addr := flag.String("addr", "", "listen address (default: all interfaces at $PORT, or 127.0.0.1:8080)")
	flag.Parse()
	if err := serve.Run(newHandler(), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz"}); err != nil {
		log.Fatal(err)
	}
}
