package webtest_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"

	"github.com/weftwood/weftwood/compiler/testdata/srcset"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

// Chrome takes the small file on a narrow screen and the large one on a wide
// one, from <img> and from <source>.
func TestE2ESrcset(t *testing.T) {
	sources := func(dir string) []render.ImageSource {
		return []render.ImageSource{
			{URL: "javascript:alert(1)", Width: 1},
			{URL: dir + "/width=400,quality=75/a b.svg", Width: 400},
			{URL: dir + "/width=1600,quality=75/a b.svg?sign=x,", Width: 1600},
		}
	}
	mux := http.NewServeMux()
	page := func(path string, photo srcset.Photo) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><title>a</title><link rel="icon" href="data:,"></head><body>`)
			if err := srcset.Photos(w, srcset.PhotosProps{Items: []srcset.Photo{photo}}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	page("/img", srcset.Photo{URL: "/plain.svg", Alt: "A", Sources: sources("/img")})
	page("/picture", srcset.Photo{URL: "/plain.svg", Alt: "A", Sources: sources("/img"), Avif: sources("/source")})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".svg") {
			t.Errorf("the browser asked for %s", r.URL)
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="9"/>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	b := navtest.New(t, time.Minute)
	for _, tc := range []struct {
		page  string
		width int64
		want  string
	}{
		{"/img", 380, "/img/width=400,quality=75/a%20b.svg"},
		{"/img", 1600, "/img/width=1600,quality=75/a%20b.svg?sign=x%2C"},
		{"/picture", 380, "/source/width=400,quality=75/a%20b.svg"},
		{"/picture", 1600, "/source/width=1600,quality=75/a%20b.svg?sign=x%2C"},
	} {
		b.Run(emulation.SetDeviceMetricsOverride(tc.width, 800, 1, false))
		b.Load(srv.URL + tc.page)
		var got string
		b.Eval(`document.querySelector("img").currentSrc`, &got)
		if got != srv.URL+tc.want {
			t.Errorf("%s at %d: %s, want %s", tc.page, tc.width, got, tc.want)
		}
	}
	if p := b.Problems(); len(p) != 0 {
		t.Errorf("problems: %q", p)
	}
}

// A live block sends the new addresses.
func TestSrcsetInLiveBlock(t *testing.T) {
	var version atomic.Int32
	photo := route.NewLive("srcset photo", func(context.Context, int) (srcset.Photo, error) {
		return srcset.Photo{URL: "/a.jpg", Sources: []render.ImageSource{{URL: fmt.Sprintf("/w=4,v=%d/a b.jpg", version.Load()), Width: 400}}}, nil
	})
	stage := route.Stage{Live: true, Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
		p, err := photo.Get(r, 1)
		return route.View{Render: func(w io.Writer, _ render.Children) error {
			return srcset.LivePhoto(w, srcset.LivePhotoProps{Value: p}, nil)
		}}, err
	}}
	srv := httptest.NewServer(route.New(route.Options{}, []route.Endpoint{{Pattern: "/{$}", Page: stage}}, route.Endpoint{}))
	t.Cleanup(srv.Close)

	markup := func(version int) string {
		return fmt.Sprintf(`<img srcset="/w=4,v=%d/a%%20b.jpg 400w" src="/a.jpg" alt="">`, version)
	}
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), markup(0)) {
		t.Errorf("page: %s", body)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	req.Header.Set("Weft-Live", "1")
	if res, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines, next := bufio.NewScanner(res.Body), 0
	for next < 2 && lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data: ")
		if !ok {
			continue
		}
		var patch [3]string
		if err := json.Unmarshal([]byte(data), &patch); err != nil || patch[2] != markup(next) {
			t.Fatalf("%v: patch %s, want %s", err, data, markup(next))
		}
		next++
		version.Store(1)
		photo.Changed(1)
	}
	if next != 2 {
		t.Errorf("%d patches, want 2: %v", next, lines.Err())
	}
}
