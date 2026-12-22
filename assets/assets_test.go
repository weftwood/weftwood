package assets

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"
)

func TestHTTP(t *testing.T) {
	raw := []byte("export const greeting = 'hello';\n")
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	build := FromFS(fstest.MapFS{
		"manifest.json":             {Data: []byte(`{"entries":{"main":"/assets/main-ABC.js"},"preloads":{}}`)},
		"raw/main-ABC.js":           {Data: raw},
		"gzip/main-ABC.js":          {Data: compressed.Bytes()},
		"raw/chunks/shared-ABC.js":  {Data: raw},
		"raw/style-ABC.css":         {Data: []byte("body{}")},
		"raw/photo-ABC.png":         {Data: []byte("png bytes")},
		"retained/builds.json":      {Data: []byte("{}")},
		"retained/raw/main-OLD.js":  {Data: []byte("old bytes")},
		"retained/gzip/main-OLD.js": {Data: compressed.Bytes()},
		"retained/raw/main-ABC.js":  {Data: []byte("never served")},
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(build.Mount(mux))
	t.Cleanup(server.Close)
	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	t.Cleanup(client.CloseIdleConnections)

	request := func(t *testing.T, method, path string, encodings ...string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, encoding := range encodings {
			req.Header.Add("Accept-Encoding", encoding)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, data
	}
	for _, p := range []string{
		"/assets/missing.js", "/assets/", "/assets/.", "/assets/chunks",
		"/assets/../", "/assets/chunks/../main-ABC.js", "/assets/./main-ABC.js",
		"/assets//main-ABC.js", "/assets/chunks%2fshared-ABC.js", "/assets/%6dain-ABC.js",
		"/assets/%2e%2e/", "/assets/%252e%252e/main-ABC.js", "/%61ssets/main-ABC.js",
		"/assets/%5Cmain-ABC.js", "/assets/manifest.json", "/assets/gzip/main-ABC.js",
		"/assets/retained/builds.json", "/assets/builds.json", "/assets/retained/raw/main-OLD.js",
	} {
		t.Run(p, func(t *testing.T) {
			r, _ := request(t, http.MethodGet, p)
			if r.StatusCode != http.StatusNotFound || r.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("GET %s: %d %v", p, r.StatusCode, r.Header)
			}
		})
	}

	for _, method := range []string{http.MethodPost, http.MethodOptions, http.MethodPut} {
		r, _ := request(t, method, "/assets/main-ABC.js")
		if r.StatusCode != http.StatusMethodNotAllowed || r.Header.Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s: %d %v", method, r.StatusCode, r.Header)
		}
	}
	for _, tt := range []struct {
		header string
		gzip   bool
	}{
		{"", false}, {"br", false}, {"gzip", true}, {"GZIP;q=1.000", true},
		{"gzip;q=0", false}, {"*", true}, {"*;q=0", false}, {"gzip;q=0, *", false},
		{"gzip;q=0.2, identity;q=0.8", false}, {"gzip;q=0.2, identity;q=0.1", true},
		{"gzip;q=0.2, identity;q=0", true}, {"gzip;q=0, identity;q=0", false},
		{"identity;q=0", false}, {"identity", false}, {"*;q=0.8, identity;q=1", false},
		{"*;q=0, gzip", true}, {"gzip;q=0.0000", false}, {"gzip;q=1.1", false},
		{"gzip;q=NaN", false}, {"gzip;q=1;x=ignored", false},
	} {
		t.Run(tt.header, func(t *testing.T) {
			var encodings []string
			if tt.header != "" {
				encodings = []string{tt.header}
			}
			want, coding := raw, ""
			if tt.gzip {
				want, coding = compressed.Bytes(), "gzip"
			}
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				r, data := request(t, method, "/assets/main-ABC.js?v=1", encodings...)
				if r.StatusCode != 200 || r.Header.Get("Content-Type") != "text/javascript; charset=utf-8" ||
					r.Header.Get("Cache-Control") != immutable || r.Header.Get("Content-Encoding") != coding ||
					r.Header.Get("Content-Length") != strconv.Itoa(len(want)) ||
					r.Header.Get("Vary") != "Accept-Encoding" {
					t.Fatalf("%s: %d %v", method, r.StatusCode, r.Header)
				}
				if method == http.MethodGet && !bytes.Equal(data, want) || method == http.MethodHead && len(data) != 0 {
					t.Fatalf("%s: received %d bytes", method, len(data))
				}
			}
		})
	}
	r, _ := request(t, http.MethodGet, "/assets/main-ABC.js", "gzip", "gzip;q=0")
	if r.Header.Get("Content-Encoding") != "" {
		t.Fatalf("gzip q=0 was ignored across multiple header fields: %v", r.Header)
	}
	for p, media := range map[string]string{"style-ABC.css": "text/css; charset=utf-8", "photo-ABC.png": "image/png"} {
		r, _ := request(t, http.MethodGet, "/assets/"+p, "gzip, identity;q=0")
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != media || r.Header.Get("Content-Encoding") != "" {
			t.Fatalf("%s: %d %v", p, r.StatusCode, r.Header)
		}
	}
	for encoding, want := range map[string][]byte{"identity": []byte("old bytes"), "gzip": compressed.Bytes()} {
		r, data := request(t, http.MethodGet, "/assets/main-OLD.js", encoding)
		if r.StatusCode != 200 || !bytes.Equal(data, want) || r.Header.Get("Cache-Control") != immutable ||
			(r.Header.Get("Content-Encoding") == "gzip") != (encoding == "gzip") {
			t.Fatalf("retained %s: %d %q %v", encoding, r.StatusCode, data, r.Header)
		}
	}
}
