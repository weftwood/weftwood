package fixture

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestPage(t *testing.T) {
	const hostile = title(`<img src=x onerror="oops"> & 'x'`)
	const escaped = "&lt;img src=x onerror=&#34;oops&#34;&gt; &amp; &#39;x&#39;"
	const heading = "&lt;IMG SRC=X ONERROR=&#34;OOPS&#34;&gt; &amp; &#39;X&#39;"
	const suffix = `<p>Hello <em>world</em> © next line</p><p>{inside Go}</p></section>`
	for _, tt := range []struct {
		name, url, image, link, disabled, middle string
		count                                    int
	}{
		{"empty", "JaVaScRiPt:blocked", "#ZgotmplZ", "#ZgotmplZ", " disabled", "<p>Empty</p>", 0},
		{"one", "/q?a=1&b=\"hi\"", "/q?a=1&amp;b=&#34;hi&#34;", "/q?a=1&amp;b=&#34;hi&#34;", "", "<p>One (1)</p>", 1},
		{"attached", "cid:a@b.test", "cid:a@b.test", "#ZgotmplZ", "", "<p>One (1)</p>", 1},
		{"many", "data:image/png;base64,example", "#ZgotmplZ", "#ZgotmplZ", "", `<ul><li data-k="0">2 &amp; done</li><li data-k="1">3 &amp; done</li></ul>`, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			if err := Page(&b, PageProps{title: hostile, url: tt.url, count: tt.count}, nil); err != nil {
				t.Fatal(err)
			}
			want := `<!-- retained --><section title="` + heading + `"><h1>` + heading + `</h1>` +
				`<img src="` + tt.image + `" alt="a &#34;quote&#34; &amp; a ♥"><img src="cid:logo" alt="">` +
				`<a href="#ZgotmplZ" data-title="` + escaped + `">Go &amp; see</a>` +
				`<a href="` + tt.link + `" title="` + escaped + `">link</a>` +
				`<button` + tt.disabled + ` hidden>OK</button><input type="text" value="` + escaped + `">` +
				`<span data-label="self closing"></span><style>p { color: red; }</style><textarea>` + "\n" + escaped + `</textarea>` +
				tt.middle + suffix
			if b.String() != want {
				t.Fatalf("got  %s\nwant %s", b.String(), want)
			}
		})
	}
}

var writeFailure = errors.New("writer rejected output")

type failingWriter struct {
	remaining int
	failed    bool
	t         *testing.T
}

func (w *failingWriter) Write(p []byte) (int, error) {
	return w.WriteString(string(p))
}

func (w *failingWriter) WriteString(s string) (int, error) {
	if w.failed {
		w.t.Fatal("write after error")
	}
	if len(s) > w.remaining {
		w.failed = true
		return 0, writeFailure
	}
	w.remaining -= len(s)
	return len(s), nil
}

func TestWriteErrors(t *testing.T) {
	for _, remaining := range []int{0, 17, 40, 120, 480} {
		w := &failingWriter{remaining: remaining, t: t}
		props := PageProps{title: "title", url: "/path", count: 2}
		if err := Page(w, props, nil); !errors.Is(err, writeFailure) {
			t.Fatalf("remaining=%d: got %v, want %v", remaining, err, writeFailure)
		}
	}
	if err := Layout(io.Discard, LayoutProps{}, func(io.Writer) error {
		return writeFailure
	}); !errors.Is(err, writeFailure) {
		t.Fatalf("child callback error: %v", err)
	}
}

func TestSVG(t *testing.T) {
	var got strings.Builder
	if err := Icon(&got, IconProps{label: `a "<&'`, size: 24}, nil); err != nil {
		t.Fatal(err)
	}
	want := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 24 24" preserveAspectRatio="xMidYMid meet" width="24" aria-label="a &#34;&lt;&amp;&#39;"><title>A &amp; B</title><defs><linearGradient id="tone" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#444"/></linearGradient><path id="shape" d="M5 12h14"/></defs><use xlink:href="#shape" fill="url(#tone)" stroke-linecap="round"/></svg>`
	if got.String() != want {
		t.Fatalf("got %s\nwant %s", got.String(), want)
	}
}
