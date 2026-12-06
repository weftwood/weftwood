package route

import (
	"net/http"
	"net/url"
	"strings"
)

// EscapeSegment escapes one typed-link argument. Dot-only segments are
// escaped so ServeMux treats them as data.
func EscapeSegment(value string) string {
	switch value {
	case ".":
		return "%2E"
	case "..":
		return "%2E%2E"
	default:
		return url.PathEscape(value)
	}
}

// EscapeCatchAll escapes each segment separately. Empty segments cannot
// identify a route.
func EscapeCatchAll(parts []string) string {
	var path strings.Builder
	for i, part := range parts {
		if part == "" {
			return ""
		}
		if i > 0 {
			path.WriteByte('/')
		}
		path.WriteString(EscapeSegment(part))
	}
	return path.String()
}

// CatchAll decodes the path starting at a zero-based segment index. Splitting
// before unescaping preserves the distinction between a slash and %2F.
func CatchAll(r *http.Request, index int) []string {
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/")
	for range index {
		_, path, _ = strings.Cut(path, "/")
	}
	if path == "" {
		return nil
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i], _ = url.PathUnescape(part)
	}
	return parts
}
