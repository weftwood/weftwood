package route

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"slices"

	"github.com/weftwood/weftwood/render"
)

// StartEntry is the generated startup module, loaded after registrations.
const StartEntry = "weft-route-start"

// NavEntry is the generated enhanced navigation startup module.
const NavEntry = "weft-route-nav"

// LateEntry is the generated streaming late-section runtime module.
const LateEntry = "weft-route-late"

// Metadata is merged from the outermost layout to the selected page or
// boundary. A nonempty title and each named meta value override earlier ones.
type Metadata struct {
	Title string
	Meta  map[string]string
}

// Document carries the merged metadata and the selected modules for a render.
type Document struct {
	opts      *Options
	meta      Metadata
	entries   []string
	buf       *bytes.Buffer
	headStart int
	headEnd   int
}

func (d *Document) reset() {
	d.meta = Metadata{}
	d.entries = d.entries[:0]
	d.headStart = -1
	d.headEnd = -1
}

func (d *Document) add(meta Metadata, entry string) {
	if meta.Title != "" {
		d.meta.Title = meta.Title
	}
	if len(meta.Meta) != 0 {
		if d.meta.Meta == nil {
			d.meta.Meta = make(map[string]string, len(meta.Meta))
		}
		maps.Copy(d.meta.Meta, meta.Meta)
	}
	if entry != "" {
		d.entries = append(d.entries, entry)
	}
}

// Head writes the document title, named meta tags, and asset tags. The root
// layout places this fragment in its head element.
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
	for _, name := range slices.Sorted(maps.Keys(d.meta.Meta)) {
		if err := tag(w, `<meta name="`, name, ""); err != nil {
			return err
		}
		if err := tag(w, `" content="`, d.meta.Meta[name], `">`); err != nil {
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
		entries := d.opts.Scripts
		hasNav := d.opts.Navigation && d.opts.Assets.URL(NavEntry) != ""
		if len(d.entries) != 0 || hasNav {
			entries = slices.Clone(entries)
			entries = append(entries, d.entries...)
			if hasNav {
				entries = append(entries, NavEntry)
			} else if len(d.entries) != 0 {
				entries = append(entries, StartEntry)
			}
		}
		styles, preloads, scripts := d.opts.Assets.Resolve(d.opts.Styles, entries)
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
