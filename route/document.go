package route

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/render"
)

// StartEntry is the generated startup module, loaded after registrations.
const StartEntry = "weft-route-start"

// NavEntry is the generated enhanced navigation startup module.
const NavEntry = "weft-route-nav"

// LateEntry is the generated streaming late-section runtime module.
const LateEntry = "weft-route-late"

// LiveEntry is the generated module that keeps live blocks up to date.
const LiveEntry = "weft-route-live"

// RowsEntry is the generated module that adds and removes the rows of forms.
const RowsEntry = "weft-route-rows"

// CalcEntry is the generated module that computes the outputs with weft:calc.
const CalcEntry = "weft-route-calc"

// StyleEntry is the generated module for the CSS variables that pages set.
const StyleEntry = "weft-route-style"

// Metadata describes a page to browsers, search engines and the apps that show
// previews of links. The router merges it from the outermost layout to the
// selected page or boundary; each field says how.
//
// Where a field takes an address, one that starts with a slash is completed with
// Options.BaseURL.
type Metadata struct {
	// Title is the text of the title element. The last nonempty one wins.
	Title string

	// Meta holds meta tags by name, such as "description" or "robots". The
	// deepest value for each name wins.
	Meta map[string]string

	// Property holds meta tags by property, such as "og:type" or
	// "article:author". The deepest value for each property wins. Values are
	// written as they are, without completing addresses.
	//
	// When a page has a property or an Image, the router adds what link previews
	// need and Property does not set: og:title from Title, og:description from
	// the description in Meta, og:url from Canonical, and og:type "website".
	Property map[string]string

	// Image is the picture in previews of links to the page. The last one with
	// a URL wins.
	Image Image

	// Canonical is the address that search engines and the share button of a
	// browser use for the page, such as Path.Products(). Only the one of the page
	// itself counts, since a layout's would be wrong for the pages below it.
	Canonical string

	// Alternates lists other forms of the page: translations and feeds. Those of
	// layouts and of the page add up.
	Alternates []Alternate

	// JSONLD is structured data, as described at schema.org. It can be any value
	// that encoding/json can encode, usually with "@context" and "@type". Those of
	// layouts and of the page add up.
	JSONLD any
}

// Image is the picture in previews of links to a page. PNG and JPEG work
// everywhere; SVG does not. 1200 by 630 pixels suits most apps.
type Image struct {
	// URL can be the path of a file in public/. The router adds its content hash,
	// so that apps fetch a changed picture again.
	URL string
	// Alt describes the picture to people who cannot see it.
	Alt string
	// Width and Height are the size in pixels. They are optional, but some apps
	// leave out the picture the first time a link is shared without them.
	Width, Height int
}

// Alternate is another form of a page.
type Alternate struct {
	URL string
	// Lang is the language of a translation, such as "de" or "pt-BR", or
	// "x-default" for the page to show to everyone else. List the page itself, too.
	Lang string
	// Type is the media type of another format, such as "application/rss+xml".
	Type string
	// Title names it, for example in a feed reader.
	Title string
}

// Document carries the merged metadata and the selected modules for a render.
type Document struct {
	opts      *Options
	meta      Metadata
	jsonLD    []any
	entries   []string
	live      bool
	rows      bool
	calc      bool
	style     bool
	buf       *bytes.Buffer
	headStart int
	headEnd   int
}

func (d *Document) reset() {
	d.meta = Metadata{}
	d.jsonLD = nil
	d.entries = d.entries[:0]
	d.live = false
	d.rows = false
	d.calc = false
	d.style = false
	d.headStart = -1
	d.headEnd = -1
}

func (d *Document) add(meta Metadata, stage Stage) {
	if meta.Title != "" {
		d.meta.Title = meta.Title
	}
	d.meta.Meta = merge(d.meta.Meta, meta.Meta)
	d.meta.Property = merge(d.meta.Property, meta.Property)
	if meta.Image.URL != "" {
		d.meta.Image = meta.Image
	}
	d.meta.Canonical = meta.Canonical
	d.meta.Alternates = append(d.meta.Alternates, meta.Alternates...)
	if meta.JSONLD != nil {
		d.jsonLD = append(d.jsonLD, meta.JSONLD)
	}
	d.addStage(stage)
}

// addStage records the modules and features one stage selects for the render.
func (d *Document) addStage(stage Stage) {
	if stage.Entry != "" {
		d.entries = append(d.entries, stage.Entry)
	}
	d.live = d.live || stage.Live
	d.rows = d.rows || stage.Rows
	d.calc = d.calc || stage.Calc
	d.style = d.style || stage.Style
}

// merge copies src to dst, which belongs to the document.
func merge(dst, src map[string]string) map[string]string {
	if len(src) != 0 {
		if dst == nil {
			dst = make(map[string]string, len(src))
		}
		maps.Copy(dst, src)
	}
	return dst
}

// absolute completes a path with the public address of the app, if known.
func (d *Document) absolute(url string) string {
	if d.opts == nil || d.opts.BaseURL == "" || !strings.HasPrefix(url, "/") || strings.HasPrefix(url, "//") {
		return url
	}
	return strings.TrimRight(d.opts.BaseURL, "/") + url
}

// preview adds what link previews need to the properties and meta tags of the app.
func (d *Document) preview() {
	m := &d.meta
	if m.Image.URL == "" && len(m.Property) == 0 {
		return
	}
	add := func(to *map[string]string, name, value string) {
		if _, set := (*to)[name]; !set && value != "" {
			*to = merge(*to, map[string]string{name: value})
		}
	}
	add(&m.Property, "og:title", m.Title)
	add(&m.Property, "og:description", m.Meta["description"])
	add(&m.Property, "og:type", "website")
	if url := d.absolute(m.Canonical); !strings.HasPrefix(url, "/") { // of no use as a path
		add(&m.Property, "og:url", url)
	}
	if m.Image.URL == "" {
		return
	}
	url := m.Image.URL
	if d.opts != nil && d.opts.Assets != nil {
		url = d.opts.Assets.PublicURL(url)
	}
	if _, set := m.Property["og:image"]; !set {
		add(&m.Property, "og:image", d.absolute(url))
		add(&m.Property, "og:image:alt", m.Image.Alt)
		if m.Image.Width > 0 && m.Image.Height > 0 {
			add(&m.Property, "og:image:width", strconv.Itoa(m.Image.Width))
			add(&m.Property, "og:image:height", strconv.Itoa(m.Image.Height))
		}
	}
	add(&m.Meta, "twitter:card", "summary_large_image")
}

// Head writes the title, the other metadata and the asset tags. The root layout
// places this fragment in its head element.
func (d *Document) Head(w io.Writer) error {
	trackHead := d.buf != nil && w == d.buf
	if trackHead {
		d.headStart = d.buf.Len()
	}
	if d.meta.Title != "" {
		if err := tag(w, "<title>", d.meta.Title, "</title>"); err != nil {
			return err
		}
	}
	d.preview()
	if err := metaTags(w, `<meta name="`, d.meta.Meta); err != nil {
		return err
	}
	if err := metaTags(w, `<meta property="`, d.meta.Property); err != nil {
		return err
	}
	if d.meta.Canonical != "" {
		if err := tag(w, `<link rel="canonical" href="`, d.absolute(d.meta.Canonical), `">`); err != nil {
			return err
		}
	}
	for _, a := range d.meta.Alternates {
		if err := tag(w, `<link rel="alternate" href="`, d.absolute(a.URL), `"`); err != nil {
			return err
		}
		for _, attr := range [...][2]string{{` hreflang="`, a.Lang}, {` type="`, a.Type}, {` title="`, a.Title}} {
			if attr[1] == "" {
				continue
			}
			if err := tag(w, attr[0], attr[1], `"`); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(w, ">"); err != nil {
			return err
		}
	}
	for _, v := range d.jsonLD {
		// Marshal escapes <, > and &, so the data cannot end the script element.
		data, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("route: Metadata.JSONLD: %w", err)
		}
		if _, err := fmt.Fprintf(w, `<script type="application/ld+json">%s</script>`, data); err != nil {
			return err
		}
	}
	if d.opts != nil && d.opts.Assets != nil {
		if d.opts.Navigation {
			if id := d.opts.Assets.BuildID(); id != "" {
				if err := tag(w, `<meta name="weft-build" content="`, id, `">`); err != nil {
					return err
				}
			}
		}
		styles, preloads, scripts := d.resolveAssets()
		for _, url := range styles {
			if err := tag(w, `<link rel="stylesheet" href="`, url, `">`); err != nil {
				return err
			}
		}
		for _, url := range preloads {
			if err := tag(w, `<link rel="modulepreload" href="`, url, `">`); err != nil {
				return err
			}
		}
		for _, url := range scripts {
			if err := tag(w, `<script type="module" src="`, url, `"></script>`); err != nil {
				return err
			}
		}
	}
	if trackHead {
		d.headEnd = d.buf.Len()
	}
	return nil
}

// resolveAssets returns the stylesheet, preload, and script URLs the page
// selects, from the route's assets and the modules its stages added.
func (d *Document) resolveAssets() (styles, preloads, scripts []string) {
	if d.opts == nil || d.opts.Assets == nil {
		return nil, nil, nil
	}
	entries := d.opts.Scripts
	hasNav := d.opts.Navigation && d.opts.Assets.URL(NavEntry) != ""
	hasLive := d.live && d.opts.Assets.URL(LiveEntry) != ""
	hasRows := d.rows && d.opts.Assets.URL(RowsEntry) != ""
	hasCalc := d.calc && d.opts.Assets.URL(CalcEntry) != ""
	hasStyle := d.style && d.opts.Assets.URL(StyleEntry) != ""
	if len(d.entries) != 0 || hasNav || hasLive || hasRows || hasCalc || hasStyle {
		entries = slices.Clone(entries)
		if hasLive { // which looks at the page before the islands start
			entries = append(entries, LiveEntry)
		}
		if hasRows {
			entries = append(entries, RowsEntry)
		}
		if hasCalc {
			entries = append(entries, CalcEntry)
		}
		if hasStyle {
			entries = append(entries, StyleEntry)
		}
		entries = append(entries, d.entries...)
		if hasNav {
			entries = append(entries, NavEntry)
		} else if len(d.entries) != 0 {
			entries = append(entries, StartEntry)
		}
	}
	return d.opts.Assets.Resolve(d.opts.Styles, entries)
}

func metaTags(w io.Writer, before string, tags map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if err := tag(w, before, name, `" content="`); err != nil {
			return err
		}
		if err := tag(w, "", tags[name], `">`); err != nil {
			return err
		}
	}
	return nil
}

func tag(w io.Writer, before, value, after string) error {
	if _, err := io.WriteString(w, before); err != nil {
		return err
	}
	if err := render.Text(w, value); err != nil {
		return err
	}
	_, err := io.WriteString(w, after)
	return err
}

// PrepareDocument renders a default root layout for apps without layout.weft.
func PrepareDocument(_ *http.Request, document *Document) (View, error) {
	return View{Render: func(w io.Writer, children render.Children) error {
		lang := "en"
		if document != nil && document.opts != nil && document.opts.Lang != "" {
			lang = document.opts.Lang
		}
		if lang == "en" {
			if _, err := io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8">`); err != nil {
				return err
			}
		} else {
			if err := tag(w, `<!doctype html><html lang="`, lang, `"><head><meta charset="utf-8">`); err != nil {
				return err
			}
		}
		if err := document.Head(w); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "</head><body>"); err != nil {
			return err
		}
		if err := render.WriteChildren(w, children); err != nil {
			return err
		}
		_, err := io.WriteString(w, "</body></html>")
		return err
	}}, nil
}
