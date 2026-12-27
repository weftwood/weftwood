package main

import (
	"bytes"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/weftwood/weftwood/site/app"
)

// answer keeps a response in memory.
type answer struct {
	header http.Header
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) WriteHeader(int)             {}
func (a *answer) Write(p []byte) (int, error) { return a.body.Write(p) }

var (
	scripts = regexp.MustCompile(`(?:<script type="module" src|<link rel="modulepreload" href)="([^"]+)"`)
	fonts   = regexp.MustCompile(`<link rel="preload" href="([^"]+)" as="font"`)
	styles  = regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)"`)
)

// weigh loads the home page the way a browser does and adds up what it gets.
func weigh(h http.Handler) app.Weight {
	get := func(path, encoding string) []byte {
		r, err := http.NewRequest(http.MethodGet, path, nil)
		if err != nil {
			panic(err)
		}
		r.Header.Set("Accept-Encoding", encoding)
		a := &answer{header: http.Header{}}
		h.ServeHTTP(a, r)
		return a.body.Bytes()
	}
	page := get("/", "identity")
	sum := func(links *regexp.Regexp) string {
		n := 0
		for _, m := range links.FindAllSubmatch(page, -1) {
			n += len(get(string(m[1]), "gzip"))
		}
		return kilobytes(n)
	}
	var times []time.Duration
	for range 101 {
		start := time.Now()
		get("/", "gzip")
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return app.Weight{
		HTML: kilobytes(len(get("/", "gzip"))), Scripts: sum(scripts), Styles: sum(styles), Fonts: sum(fonts),
		Render: strconv.FormatInt(times[len(times)/2].Microseconds(), 10) + " µs",
	}
}

func kilobytes(n int) string { return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + " KB" }
