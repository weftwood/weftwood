package route

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCompression(t *testing.T) {
	large := "<ul>" + strings.Repeat("<li>row</li>", 500) + "</ul>"
	with := func(body string, set func(*http.Request)) Stage {
		inner := markup(body)
		return Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
			if set != nil {
				set(r)
			}
			return inner.Prepare(r, d)
		}}
	}
	for _, tc := range []struct {
		name, method, accept string
		page                 Stage
		opts                 Options
		wantGzip             bool
		wantVary             []string
	}{
		{name: "browser", accept: "gzip, deflate, br, zstd", page: with(large, nil), wantGzip: true, wantVary: []string{"Accept-Encoding"}},
		{name: "HEAD", method: http.MethodHead, accept: "gzip", page: with(large, nil), wantGzip: true, wantVary: []string{"Accept-Encoding"}},
		{name: "no header", page: with(large, nil), wantVary: []string{"Accept-Encoding"}},
		{name: "refused", accept: "gzip;q=0, *", page: with(large, nil), wantVary: []string{"Accept-Encoding"}},
		{name: "small", accept: "gzip", page: with("<p>hi</p>", nil)},
		{name: "disabled", accept: "gzip", page: with(large, nil), opts: Options{DisableCompression: true}},
		{name: "no-transform", accept: "gzip", page: with(large, func(r *http.Request) { CacheControl(r, "private, No-Transform") })},
		{name: "already encoded", accept: "gzip", page: with(large, func(r *http.Request) { Header(r).Set("Content-Encoding", "x-test") })},
		{name: "keeps Vary", accept: "gzip", page: with(large, func(r *http.Request) { Header(r).Set("Vary", "Accept-Language") }), wantGzip: true, wantVary: []string{"Accept-Language", "Accept-Encoding"}},
		{name: "Vary present", accept: "gzip", page: with(large, func(r *http.Request) { Header(r).Set("Vary", "Cookie, accept-encoding") }), wantGzip: true, wantVary: []string{"Cookie, accept-encoding"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(tc.opts, []Endpoint{{Pattern: "/{$}", Page: tc.page}}, Endpoint{})
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			r := httptest.NewRequest(method, "/", nil)
			if tc.accept != "" {
				r.Header.Set("Accept-Encoding", tc.accept)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if got := w.Header().Get("Content-Encoding") == "gzip"; got != tc.wantGzip {
				t.Fatalf("gzip = %v, want %v (%v)", got, tc.wantGzip, w.Header())
			}
			if got := w.Header()["Vary"]; !slices.Equal(got, tc.wantVary) {
				t.Errorf("Vary = %q, want %q", got, tc.wantVary)
			}
			if weak := strings.HasPrefix(w.Header().Get("ETag"), `W/"`); weak != tc.wantGzip {
				t.Errorf("ETag = %q, want weak only when compressed", w.Header().Get("ETag"))
			}
			length := w.Header().Get("Content-Length")
			if method == http.MethodHead {
				if w.Body.Len() != 0 || length != "" {
					t.Errorf("HEAD sent %d bytes, Content-Length %q", w.Body.Len(), length)
				}
				return
			}
			if length != strconv.Itoa(w.Body.Len()) {
				t.Errorf("Content-Length = %q, body = %d", length, w.Body.Len())
			}
			if tc.wantGzip {
				if w.Body.Len() >= len(large)/4 {
					t.Errorf("compressed to %d of %d bytes", w.Body.Len(), len(large))
				}
				if got := gunzip(t, w.Body); got != large {
					t.Error("body changed by compression")
				}
			}
		})
	}
}

func TestCompressionRevalidates(t *testing.T) {
	page := markup(strings.Repeat("<p>same</p>", 500))
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{})
	get := func(accept, match string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept-Encoding", accept)
		if match != "" {
			r.Header.Set("If-None-Match", match)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	etag := get("gzip", "").Header().Get("ETag")
	for _, accept := range []string{"gzip", "identity"} {
		w := get(accept, etag)
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: %d, %d bytes, %v", accept, w.Code, w.Body.Len(), w.Header())
		}
		if w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s: 304 lost Vary", accept)
		}
	}
}

// Pooled writers must never mix two responses.
func TestCompressionConcurrent(t *testing.T) {
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		return markup(strings.Repeat("<p>"+r.PathValue("id")+"</p>", 1000)).Prepare(r, d)
	}}
	h := New(Options{}, []Endpoint{{Pattern: "/{id}", Page: page}}, Endpoint{})
	for i := range 16 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			for j := range 50 {
				id := strconv.Itoa(i*1000 + j)
				r := httptest.NewRequest(http.MethodGet, "/"+id, nil)
				r.Header.Set("Accept-Encoding", "gzip")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if got := gunzip(t, w.Body); got != strings.Repeat("<p>"+id+"</p>", 1000) {
					t.Fatalf("response for %s has the wrong body", id)
				}
			}
		})
	}
}

func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func BenchmarkPage(b *testing.B) {
	for _, size := range []int{8 << 10, 200 << 10} {
		var body bytes.Buffer
		for i := 0; body.Len() < size; i++ {
			body.WriteString(`<tr class="border-b"><td class="p-2">Customer ` + strconv.Itoa(i*7919) + `</td></tr>`)
		}
		row := body.String()
		page := Stage{Prepare: func(*http.Request, *Document) (View, error) { return markup(row).Prepare(nil, nil) }}
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page}}, Endpoint{})
		for _, accept := range []string{"identity", "gzip"} {
			b.Run(strconv.Itoa(size>>10)+"KB/"+accept, func(b *testing.B) {
				b.ReportAllocs()
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				r.Header.Set("Accept-Encoding", accept)
				for b.Loop() {
					h.ServeHTTP(discardWriter{http.Header{}}, r)
				}
			})
		}
	}
}

type discardWriter struct{ h http.Header }

func (d discardWriter) Header() http.Header         { return d.h }
func (d discardWriter) Write(p []byte) (int, error) { return len(p), nil }
func (d discardWriter) WriteHeader(int)             {}
