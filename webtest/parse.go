package webtest

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A parsed tree goes to JavaScript as one flat list:
//
//	1, name, namespace, attribute count, name, value, ...  opens an element
//	0                                                      closes it
//	3, text   8, comment   10, doctype
//
// An island that skip names gets another attribute, so that nothing starts it.
func flatten(out []any, n *html.Node, skip func(island string) bool) []any {
	switch n.Type {
	case html.TextNode:
		return append(out, 3, n.Data)
	case html.CommentNode:
		return append(out, 8, n.Data)
	case html.DoctypeNode:
		return append(out, 10, n.Data)
	case html.ElementNode:
		out = append(out, 1, n.Data, namespaces[n.Namespace], len(n.Attr))
		for _, a := range n.Attr {
			name := a.Key
			if a.Namespace != "" {
				name = a.Namespace + ":" + name
			}
			if name == "data-island" && skip(a.Val) {
				name = "data-island-skipped"
			}
			out = append(out, name, a.Val)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = flatten(out, c, skip)
	}
	if n.Type == html.ElementNode {
		out = append(out, 0)
	}
	return out
}

var namespaces = map[string]string{
	"":     "http://www.w3.org/1999/xhtml",
	"svg":  "http://www.w3.org/2000/svg",
	"math": "http://www.w3.org/1998/Math/MathML",
}

func parseDocument(source []byte, skip func(string) bool) []any {
	doc, err := html.Parse(bytes.NewReader(bytes.ToValidUTF8(source, []byte("\uFFFD"))))
	if err != nil {
		return nil
	}
	return flatten(nil, doc, skip)
}

func parseFragment(source, tag, namespace string, skip func(string) bool) []any {
	context := &html.Node{Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag))}
	for short, long := range namespaces {
		if long == namespace {
			context.Namespace = short
		}
	}
	nodes, err := html.ParseFragment(strings.NewReader(source), context)
	if err != nil {
		return nil
	}
	var out []any
	for _, n := range nodes {
		out = flatten(out, n, skip)
	}
	return out
}

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21"}

// parseURL resolves input as a browser does. It returns href, protocol,
// username, password, hostname, port, pathname, search and hash, or nil.
func parseURL(input, base string) []any {
	input = strings.TrimFunc(input, func(r rune) bool { return r <= ' ' })
	input = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(input)
	scheme := ""
	if i := strings.IndexAny(input, ":/?#"); i > 0 && input[i] == ':' && validScheme(input[:i]) {
		scheme = strings.ToLower(input[:i])
	}
	var b *url.URL
	if base != "" {
		var err error
		if b, err = url.Parse(base); err != nil || b.Scheme == "" {
			return nil
		}
	}
	if scheme == "" && b == nil {
		return nil
	}
	special := scheme == "file" || defaultPorts[scheme] != "" || scheme == "" && b != nil
	if special {
		end := strings.IndexAny(input, "?#")
		if end < 0 {
			end = len(input)
		}
		input = strings.ReplaceAll(input[:end], `\`, "/") + input[end:]
	}
	u, err := url.Parse(escapeURL(input))
	if err != nil {
		return nil
	}
	if b != nil && u.Scheme == "" {
		u = resolve(b, u)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	port := u.Port()
	if u.Host == "" && defaultPorts[u.Scheme] != "" {
		return nil
	}
	if port == defaultPorts[u.Scheme] {
		port = ""
	}
	hostname := strings.ToLower(u.Hostname())
	if strings.Contains(hostname, ":") {
		hostname = "[" + hostname + "]"
	}
	if strings.ContainsAny(hostname, " <>^|%") {
		return nil
	}
	user, password := "", ""
	if u.User != nil {
		user = url.PathEscape(u.User.Username())
		password, _ = u.User.Password()
		password = url.PathEscape(password)
	}
	pathname := u.EscapedPath()
	if u.Opaque != "" {
		pathname = u.Opaque
	} else if u.Host != "" || special {
		pathname = cleanPath(pathname)
	}
	search, hash := "", ""
	if u.RawQuery != "" {
		search = "?" + u.RawQuery
	}
	if f := u.EscapedFragment(); f != "" {
		hash = "#" + f
	}
	href := u.Scheme + ":"
	if u.Host != "" || u.Scheme == "file" {
		href += "//"
		if user != "" || password != "" {
			href += user
			if password != "" {
				href += ":" + password
			}
			href += "@"
		}
		href += hostname
		if port != "" {
			href += ":" + port
		}
	}
	href += pathname + search + hash
	out := []any{href, u.Scheme + ":", user, password, hostname, port, pathname, search, hash}
	for i, part := range out {
		out[i] = strings.ReplaceAll(part.(string), strayPercent, "%")
	}
	return out
}

// resolve is like url.URL.ResolveReference, but leaves the path as it is for
// cleanPath.
func resolve(base, ref *url.URL) *url.URL {
	u := *ref
	u.Scheme = base.Scheme
	if ref.Host != "" || ref.User != nil {
		return &u
	}
	u.User, u.Host = base.User, base.Host
	raw := ref.EscapedPath()
	switch {
	case raw == "":
		raw = base.EscapedPath()
		if ref.RawQuery == "" && !ref.ForceQuery {
			u.RawQuery = base.RawQuery
		}
	case raw[0] != '/':
		at := base.EscapedPath()
		raw = at[:strings.LastIndex(at, "/")+1] + raw
	}
	u.Path, _ = url.PathUnescape(raw)
	u.RawPath = raw
	return &u
}

func validScheme(s string) bool {
	for i, c := range []byte(s) {
		letter := c|0x20 >= 'a' && c|0x20 <= 'z'
		if !letter && (i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return s != ""
}

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	// Like path.Clean, but empty segments stay.
	var out []string
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, part := range parts {
		last := i == len(parts)-1
		switch part {
		case ".":
		case "..":
			out = out[:max(0, len(out)-1)]
		default:
			out = append(out, part)
			continue
		}
		if last {
			out = append(out, "")
		}
	}
	return "/" + strings.Join(out, "/")
}

// strayPercent stands for a % that starts no escape, which net/url refuses.
const strayPercent = "%EE%80%80"

// escapeURL escapes what browsers accept in an address and net/url does not:
// spaces, quotes, other languages, and a % that starts no escape.
func escapeURL(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case c == '%' && !(i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2])):
			b.WriteString(strayPercent)
		case c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>`{}", c) >= 0:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'
}

// unescape decodes the valid escapes in s and leaves the others.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			decoded, _ := url.PathUnescape(s[i : i+3])
			b.WriteString(decoded)
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return strings.ToValidUTF8(b.String(), "\uFFFD")
}
