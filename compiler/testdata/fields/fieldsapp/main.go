// Command fieldsapp serves the form field checks for examples/safari.mjs. Run it
// at the root of the repository.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/weftwood/weftwood/compiler/testdata/fields"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	flag.Parse()
	app, err := fields.App("compiler/testdata/fields")
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServe(*addr, app))
}
