// Command weft serves the page with Weftwood.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/weftwood/weftwood/benchmarks/weft/app"
	"github.com/weftwood/weftwood/benchmarks/weft/webassets"
	"github.com/weftwood/weftwood/route"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(app.Routes(route.Options{Assets: webassets.Build}))))
}
