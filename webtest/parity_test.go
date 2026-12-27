package webtest_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"

	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/webtest"
)

var update = flag.Bool("update", false, "write Chrome's answers to testdata/parity.json")

// parityApp serves the page in testdata/parity.html and what it asks for.
func parityApp() http.Handler {
	mux := http.NewServeMux()
	file := func(path, name, media string) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", media)
			data, err := os.ReadFile("testdata/" + name)
			if err != nil {
				panic(err)
			}
			_, _ = w.Write(data)
		})
	}
	file("/{$}", "parity.html", "text/html; charset=utf-8")
	file("/parity.css", "parity.css", "text/css")
	file("/parity.js", "parity.js", "text/javascript")
	mux.HandleFunc("GET /extra.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, "var extra = 'ran'")
	})
	mux.HandleFunc("GET /favicon.ico", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method, "query": r.URL.RawQuery, "body": string(body), "type": r.Header.Get("Content-Type"), "test": r.Header.Get("X-Test"),
			"origin": r.Header.Get("Origin") != "", "site": r.Header.Get("Sec-Fetch-Site"), "mode": r.Header.Get("Sec-Fetch-Mode"), "dest": r.Header.Get("Sec-Fetch-Dest"), "accept": r.Header.Get("Accept"),
		})
	})
	mux.Handle("GET /moved", http.RedirectHandler("/echo?moved", http.StatusFound))
	mux.HandleFunc("GET /none", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	mux.HandleFunc("POST /form", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		out := map[string]any{"values": r.MultipartForm.Value}
		for name, files := range r.MultipartForm.File {
			f, _ := files[0].Open()
			data, _ := io.ReadAll(f)
			out[name] = []any{files[0].Filename, files[0].Header.Get("Content-Type"), string(data)}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": hello\n\nid: 7\ndata: one\ndata: two\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "event: named\r\ndata:last\r\n\r\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	return mux
}

func answers(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v in %.300s", err, text)
	}
	return out
}

func compare(t *testing.T, got, want map[string]any) {
	t.Helper()
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: no answer", name)
		}
	}
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range got {
			if !yield(name) {
				return
			}
		}
	})
	for _, name := range names {
		if reflect.DeepEqual(got[name], want[name]) {
			continue
		}
		g, _ := json.Marshal(got[name])
		w, _ := json.Marshal(want[name])
		a, aok := got[name].([]any)
		b, bok := want[name].([]any)
		if aok && bok && len(a) == len(b) {
			g, w = nil, nil
			for i := range a {
				if !reflect.DeepEqual(a[i], b[i]) {
					x, _ := json.Marshal(a[i])
					y, _ := json.Marshal(b[i])
					g, w = fmt.Appendf(g, "\n   [%d] %s", i, x), fmt.Appendf(w, "\n   [%d] %s", i, y)
				}
			}
		}
		t.Errorf("%s:\n  got    %s\n  Chrome %s", name, g, w)
	}
}

// TestParity asks this package's browser the questions in testdata/parity.js
// and compares the answers with Chrome's.
func TestParity(t *testing.T) {
	data, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	page := webtest.Open(t, parityApp(), "/")
	compare(t, answers(t, page.Within("#answers").Text()), answers(t, string(data)))
}

// TestE2EParity checks that testdata/parity.json is what Chrome answers.
func TestE2EParity(t *testing.T) {
	b := navtest.New(t, time.Minute)
	srv := httptest.NewServer(parityApp())
	t.Cleanup(srv.Close)
	b.Run(emulation.SetDeviceMetricsOverride(1280, 720, 1, false),
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "light"}, {Name: "prefers-reduced-motion", Value: "no-preference"}}))
	b.Load(srv.URL + "/")
	b.WaitJS(`!!document.querySelector("#answers")`)
	var text string
	b.Eval(`document.querySelector("#answers").textContent`, &text)
	got := answers(t, strings.ReplaceAll(text, srv.URL, "https://example.com"))
	if *update {
		data, _ := json.MarshalIndent(got, "", " ")
		if err := os.WriteFile("testdata/parity.json", append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	compare(t, got, answers(t, string(data)))
}
