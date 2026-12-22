package main

import (
	"log"
	"net/http"
	"strings"

	"github.com/weftwood/weftwood/serve"
)

func home(w http.ResponseWriter, r *http.Request) {
	var page strings.Builder
	props := PageProps{messages: []Message{
		{Text: "Welcome to Weftwood.", New: true},
		{Text: "This page is rendered on the server."},
	}}
	if err := Page(&page, props, nil); err != nil {
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		log.Print(err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page.String()))
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", home)
	if err := serve.Run(mux, serve.Options{}); err != nil {
		log.Fatal(err)
	}
}
