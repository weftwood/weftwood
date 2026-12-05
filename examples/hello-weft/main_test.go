package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPage(t *testing.T) {
	var page strings.Builder
	if err := Page(&page, PageProps{}, nil); err != nil {
		t.Fatal(err)
	}
	want := `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Hello, Weftwood</title></head><body><main><h1>Hello, Weftwood</h1><p>No messages yet.</p></main></body></html>`
	if page.String() != want {
		t.Fatalf("got %q, want %q", page.String(), want)
	}
}

func TestHome(t *testing.T) {
	w := httptest.NewRecorder()
	home(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("unexpected response %d %v", w.Code, w.Header())
	}
	want := `<ul><li>Welcome to Weftwood. <strong class="new">New</strong></li><li>This page is rendered on the server.</li></ul>`
	if !strings.Contains(w.Body.String(), want) {
		t.Fatalf("unexpected body %s", w.Body.String())
	}
}
