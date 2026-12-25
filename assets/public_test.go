package assets

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPublic(t *testing.T) {
	build := FromFS(fstest.MapFS{
		"manifest.json": {Data: []byte(`{"entries":{},"preloads":{},"public":{
			"/logo.svg":"aaaa", "/fonts/a.woff2":"bbbb", "/clip.mp4":"cccc", "/.well-known/security.txt":"dddd", "/gone.txt":"eeee"}}`)},
		"public/raw/logo.svg":                 {Data: []byte("<svg/>")},
		"public/gzip/logo.svg":                {Data: []byte("zipped")},
		"public/raw/fonts/a.woff2":            {Data: []byte("font")},
		"public/raw/clip.mp4":                 {Data: []byte("0123456789")},
		"public/raw/.well-known/security.txt": {Data: []byte("Contact: x")},
		"public/raw/unlisted.txt":             {Data: []byte("unlisted")},
		"raw/main-A.js":                       {Data: []byte("js")},
	})
	handler := build.Mount(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	for _, tt := range []struct {
		name, method, url string
		header            [2]string
		status            int
		body, etag        string
		cache, typ        string
	}{
		{"plain", "GET", "/logo.svg", [2]string{}, 200, "<svg/>", `"aaaa"`, revalidate, "image/svg+xml"},
		{"gzip", "GET", "/logo.svg", [2]string{"Accept-Encoding", "gzip"}, 200, "zipped", `"aaaa-gzip"`, revalidate, "image/svg+xml"},
		{"versioned", "GET", "/fonts/a.woff2?v=bbbb", [2]string{}, 200, "font", `"bbbb"`, immutable, "font/woff2"},
		{"other version", "GET", "/fonts/a.woff2?v=old", [2]string{}, 200, "font", `"bbbb"`, revalidate, "font/woff2"},
		{"unchanged", "GET", "/fonts/a.woff2", [2]string{"If-None-Match", `"bbbb"`}, 304, "", `"bbbb"`, revalidate, ""},
		{"changed", "GET", "/fonts/a.woff2", [2]string{"If-None-Match", `"old"`}, 200, "font", `"bbbb"`, revalidate, "font/woff2"},
		{"range", "GET", "/clip.mp4", [2]string{"Range", "bytes=2-4"}, 206, "234", `"cccc"`, revalidate, "video/mp4"},
		{"range of compressible", "GET", "/logo.svg", [2]string{"Range", "bytes=0-3"}, 206, "<svg", `"aaaa"`, revalidate, "image/svg+xml"},
		{"head", "HEAD", "/clip.mp4", [2]string{}, 200, "", `"cccc"`, revalidate, "video/mp4"},
		{"well-known", "GET", "/.well-known/security.txt", [2]string{}, 200, "Contact: x", `"dddd"`, revalidate, "text/plain; charset=utf-8"},
		{"post goes to the app", "POST", "/logo.svg", [2]string{}, 418, "", "", "", ""},
		{"unknown goes to the app", "GET", "/missing.svg", [2]string{}, 418, "", "", "", ""},
		{"unlisted goes to the app", "GET", "/unlisted.txt", [2]string{}, 418, "", "", "", ""},
		{"lost goes to the app", "GET", "/gone.txt", [2]string{}, 418, "", "", "", ""},
		{"directory goes to the app", "GET", "/fonts/", [2]string{}, 418, "", "", "", ""},
		{"not an asset", "GET", "/assets/public/raw/logo.svg", [2]string{}, 404, "404 page not found\n", "", "no-store", "text/plain; charset=utf-8"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.url, nil)
			if tt.header[0] != "" {
				req.Header.Set(tt.header[0], tt.header[1])
			}
			if tt.header[0] == "Range" {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			res := rec.Result()
			body, _ := io.ReadAll(res.Body)
			h := res.Header
			if res.StatusCode != tt.status || string(body) != tt.body || h.Get("ETag") != tt.etag ||
				h.Get("Cache-Control") != tt.cache || h.Get("Content-Type") != tt.typ {
				t.Errorf("got %d %q %v", res.StatusCode, body, h)
			}
			if vary := h.Get("Vary") != ""; vary != (strings.HasPrefix(tt.url, "/logo.svg") && tt.status < 400) {
				t.Errorf("Vary = %q", h.Get("Vary"))
			}
			if gz := h.Get("Content-Encoding") == "gzip"; gz != (tt.name == "gzip") || gz && h.Get("Content-Length") != "6" {
				t.Errorf("encoding headers: %v", h)
			}
		})
	}
	if got := build.PublicURL("/logo.svg"); got != "/logo.svg?v=aaaa" {
		t.Errorf("PublicURL = %q", got)
	}
	if got := build.PublicURL("/missing.svg"); got != "/missing.svg" {
		t.Errorf("PublicURL of an unknown file = %q", got)
	}
	build.Manifest().Public["/logo.svg"] = "changed"
	if got := build.PublicURL("/logo.svg"); got != "/logo.svg?v=aaaa" {
		t.Errorf("Manifest is not a copy: %q", got)
	}
}
