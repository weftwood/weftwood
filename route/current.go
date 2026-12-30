package route

import (
	"bytes"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The compiler writes a link with weft:current as data-weft-current="" href="…",
// or with "section". Values from data cannot look like that, because all of them
// are written with escaped quotes.
var (
	currentMark = []byte(` data-weft-current="`)
	currentHref = []byte(`" href="`)
	sectionHref = []byte(`section" href="`)
)

// markCurrent adds aria-current to the links in buf that lead to the page. It runs
// on finished HTML, after layouts and live blocks have been hashed, so that those
// stay the same from page to page.
func (req *request) markCurrent(buf *bytes.Buffer) {
	page := currentPage{r: req.r, path: strings.TrimSuffix(req.r.URL.EscapedPath(), "/")}
	page.plain = page.path == "" || plainPath(page.path)
	for at := 0; ; {
		b := buf.Bytes()
		i := bytes.Index(b[at:], currentMark)
		if i < 0 {
			return
		}
		at += i + len(currentMark)
		href, ok := bytes.CutPrefix(b[at:], currentHref)
		section := false
		if !ok {
			if href, section = bytes.CutPrefix(b[at:], sectionHref); !section {
				continue
			}
		}
		end := bytes.IndexByte(href, '"')
		if end < 0 {
			return
		}
		at = len(b) - len(href) + end + 1
		attr := page.mark(href[:end], section)
		if attr == "" {
			continue
		}
		// Few links lead to the page, so moving the rest of it for each is cheap.
		_, _ = buf.WriteString(attr)
		b = buf.Bytes()
		copy(b[at+len(attr):], b[at:])
		copy(b[at:], attr)
		if doc := &req.document; buf == req.buf && doc.headStart >= 0 {
			if at <= doc.headStart {
				doc.headStart += len(attr)
			}
			if at <= doc.headEnd {
				doc.headEnd += len(attr)
			}
		}
		at += len(attr)
	}
}

// currentPage compares links with the address of a request.
type currentPage struct {
	r     *http.Request
	path  string   // without a slash at the end
	plain bool     // path needs no parsing
	base  *url.URL // for links that do, once there is one
	parts []string
}

// mark returns the attribute for a link with this escaped href.
func (p *currentPage) mark(href []byte, section bool) string {
	same, below := false, false
	if link := bytes.TrimSuffix(href, []byte("/")); p.plain && (string(href) == "/" || plainPath(link)) {
		rest, ok := strings.CutPrefix(p.path, string(link))
		same, below = ok && rest == "", ok && len(link) > 0 && strings.HasPrefix(rest, "/")
	} else {
		same, below = p.parse(html.UnescapeString(string(href)))
	}
	switch {
	case same:
		return ` aria-current="page"`
	case below && section:
		return ` aria-current="true"`
	}
	return ""
}

// parse reports whether a link leads to the page, or to one that the page is below.
func (p *currentPage) parse(href string) (same, below bool) {
	if p.base == nil {
		scheme := "http"
		if IsHTTPS(p.r) {
			scheme = "https"
		}
		p.base = &url.URL{Scheme: scheme, Host: p.r.Host, Path: p.r.URL.Path, RawPath: p.r.URL.RawPath}
		p.parts = pathSegments(p.base)
	}
	// Browsers read more than two slashes as two.
	if href == "" || href[0] == '#' || strings.HasPrefix(href, "///") {
		return false, false
	}
	link, err := p.base.Parse(href)
	if err != nil || link.Scheme != p.base.Scheme || !strings.EqualFold(hostWithPort(link), hostWithPort(p.base)) {
		return false, false
	}
	parts := pathSegments(link)
	if len(parts) > len(p.parts) || !slices.Equal(parts, p.parts[:len(parts)]) {
		return false, false
	}
	return len(parts) == len(p.parts), len(parts) > 0 && len(parts) < len(p.parts)
}

// hostWithPort returns the host without the port that its scheme has anyway.
func hostWithPort(u *url.URL) string {
	if port := u.Port(); port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		return strings.TrimSuffix(u.Host, ":"+port)
	}
	return u.Host
}

// pathSegments decodes the parts of a path, so that an escaped slash is no border.
// It ignores one slash at the end.
func pathSegments(u *url.URL) []string {
	path := strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if path == "" {
		return nil
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if decoded, err := url.PathUnescape(part); err == nil {
			parts[i] = decoded
		}
	}
	return parts
}

// plainPath reports whether a path can be compared as it is: /docs/routing.
func plainPath[T string | []byte](path T) bool {
	if len(path) < 2 || path[0] != '/' {
		return false
	}
	for i, c := range []byte(path) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_':
		case c == '/' && (i == 0 || path[i-1] != '/'):
		default:
			return false
		}
	}
	return true
}
