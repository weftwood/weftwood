package route

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/render"
)

// head serves a page below a layout and returns the content of its head element.
func head(t *testing.T, opts Options, layout, page Metadata) string {
	t.Helper()
	h := New(opts, []Endpoint{{Pattern: "/{$}", Layouts: []Stage{
		{Prepare: func(_ *http.Request, d *Document) (View, error) {
			return View{Metadata: layout, Render: func(w io.Writer, children render.Children) error {
				_, _ = io.WriteString(w, "<html><head>")
				if err := d.Head(w); err != nil {
					return err
				}
				_, _ = io.WriteString(w, "</head><body>")
				return render.WriteChildren(w, children)
			}}, nil
		}},
	}, Page: Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Metadata: page, Render: func(io.Writer, render.Children) error { return nil }}, nil
	}}}}, Endpoint{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	_, rest, _ := strings.Cut(w.Body.String(), "<head>")
	got, _, ok := strings.Cut(rest, "</head>")
	if !ok || w.Code != 200 {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	return got
}

func TestMetadata(t *testing.T) {
	site := Options{BaseURL: "https://example.com/"}
	picture := Image{URL: "/a.png", Alt: `A "red" boat`, Width: 1200, Height: 630}
	for _, tc := range []struct {
		name         string
		opts         Options
		layout, page Metadata
		want         []string
	}{
		{"nothing to add without a picture or a property", site,
			Metadata{Title: "Shop", Meta: map[string]string{"description": "Boats"}}, Metadata{Title: "Red"},
			[]string{`<title>Red</title>`, `<meta name="description" content="Boats">`}},
		{"a preview from the title, the description and the picture", site,
			Metadata{Title: "Shop", Meta: map[string]string{"description": "Boats"}, Image: picture},
			Metadata{Title: "Red <1>", Canonical: "/red"},
			[]string{
				`<title>Red &lt;1&gt;</title>`,
				`<meta name="description" content="Boats">`,
				`<meta name="twitter:card" content="summary_large_image">`,
				`<meta property="og:description" content="Boats">`,
				`<meta property="og:image" content="https://example.com/a.png">`,
				`<meta property="og:image:alt" content="A &#34;red&#34; boat">`,
				`<meta property="og:image:height" content="630">`,
				`<meta property="og:image:width" content="1200">`,
				`<meta property="og:title" content="Red &lt;1&gt;">`,
				`<meta property="og:type" content="website">`,
				`<meta property="og:url" content="https://example.com/red">`,
				`<link rel="canonical" href="https://example.com/red">`,
			}},
		{"what the app sets wins", site,
			Metadata{Title: "Shop", Image: picture, Property: map[string]string{"og:type": "shop", "og:site_name": "Shop"}},
			Metadata{
				Image:    Image{URL: "https://cdn.example.net/b.png"},
				Meta:     map[string]string{"twitter:card": "summary"},
				Property: map[string]string{"og:type": "product", "og:title": "A boat"},
			},
			[]string{
				`<title>Shop</title>`,
				`<meta name="twitter:card" content="summary">`,
				`<meta property="og:image" content="https://cdn.example.net/b.png">`,
				`<meta property="og:site_name" content="Shop">`,
				`<meta property="og:title" content="A boat">`,
				`<meta property="og:type" content="product">`,
			}},
		{"a page does not get the canonical address of its layout", site,
			Metadata{Canonical: "/"}, Metadata{}, nil},
		{"addresses stay as they are without a base", Options{},
			Metadata{}, Metadata{Canonical: "/red?a=1&b=2", Property: map[string]string{"og:type": "article"}},
			[]string{`<meta property="og:type" content="article">`, `<link rel="canonical" href="/red?a=1&amp;b=2">`}},
		{"alternates and data of layouts and the page add up", site,
			Metadata{Alternates: []Alternate{{URL: "/feed", Type: "application/rss+xml", Title: "News"}}, JSONLD: map[string]any{"@type": "Organization"}},
			Metadata{
				Alternates: []Alternate{{URL: "/de", Lang: "de"}, {URL: "//example.org/", Lang: "x-default"}},
				JSONLD:     []any{map[string]string{"name": "</script><!--&"}},
			},
			[]string{
				`<link rel="alternate" href="https://example.com/feed" type="application/rss+xml" title="News">`,
				`<link rel="alternate" href="https://example.com/de" hreflang="de">`,
				`<link rel="alternate" href="//example.org/" hreflang="x-default">`,
				`<script type="application/ld+json">{"@type":"Organization"}</script>`,
				`<script type="application/ld+json">[{"name":"\u003c/script\u003e\u003c!--\u0026"}]</script>`,
			}},
		{"data that is encoded already is escaped, too", site,
			Metadata{}, Metadata{JSONLD: json.RawMessage(`{"name": "</script>"}`)},
			[]string{`<script type="application/ld+json">{"name":"\u003c/script\u003e"}</script>`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, want := head(t, tc.opts, tc.layout, tc.page), strings.Join(tc.want, "")
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
	if picture.URL != "/a.png" {
		t.Error("the picture of the app changed")
	}
}

// Requests share the maps and slices that the app's functions return.
func TestMetadataIsNotChanged(t *testing.T) {
	layout := Metadata{
		Title: "Shop", Image: Image{URL: "/a.png"},
		Meta: map[string]string{"description": "Boats"}, Property: map[string]string{"og:locale": "en"},
		Alternates: make([]Alternate, 1, 8),
	}
	head(t, Options{BaseURL: "https://example.com"}, layout, Metadata{
		Meta: map[string]string{"robots": "noindex"}, Alternates: []Alternate{{URL: "/x"}},
	})
	if len(layout.Meta) != 1 || len(layout.Property) != 1 || layout.Alternates[:2][1].URL != "" {
		t.Errorf("%+v", layout)
	}
}

func TestMetadataImageHash(t *testing.T) {
	files := fstest.MapFS{"manifest.json": {Data: []byte(`{"public":{"/a.png":"123"}}`)}}
	opts := Options{BaseURL: "https://example.com", Assets: assets.FromFS(files)}
	if got := head(t, opts, Metadata{}, Metadata{Image: Image{URL: "/a.png"}}); !strings.Contains(got, `content="https://example.com/a.png?v=123"`) {
		t.Error(got)
	}
}

func TestMetadataWarnsOnceWithoutBaseURL(t *testing.T) {
	var log bytes.Buffer
	opts := Options{Logger: slog.New(slog.NewTextHandler(&log, nil))}
	h := New(opts, []Endpoint{{Pattern: "/{$}", Page: Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Metadata: Metadata{Image: Image{URL: "/a.png"}}, Render: func(io.Writer, render.Children) error { return nil }}, nil
	}}}}, Endpoint{})
	for range 2 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}
	if n := strings.Count(log.String(), "Options.BaseURL"); n != 1 {
		t.Errorf("%d warnings: %s", n, &log)
	}
}

func TestBaseURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"": true, "https://example.com": true, "http://localhost:8080/": true,
		"example.com": false, "https://": false, "https://example.com/app": false,
		"ftp://example.com": false, "https://example.com?a": false, "https://me@example.com": false,
	} {
		func() {
			defer func() {
				if got := recover() == nil; got != ok {
					t.Errorf("%q: accepted %v, want %v", url, got, ok)
				}
			}()
			New(Options{BaseURL: url}, nil, Endpoint{})
		}()
	}
}
