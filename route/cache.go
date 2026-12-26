package route

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// PrivateNoCache is the default Cache-Control policy for 200 GET and HEAD
	// page renders. Browsers may store the page privately but must revalidate
	// before reuse, and shared caches and CDNs must not store it.
	PrivateNoCache = "private, no-cache"

	// NoStore is the default Cache-Control policy for non-200 responses,
	// redirects, and form re-renders. No cache may store the response.
	NoStore = "no-store"
)

const etagHeader = "Etag"

var (
	privateNoCacheHeader = []string{PrivateNoCache}[:1:1]
	noStoreHeader        = []string{NoStore}[:1:1]
)

// Public formats a Cache-Control header for publicly cacheable pages such as
// unauthenticated marketing or documentation pages. Negative maxAge values are
// clamped to zero; nonpositive staleWhileRevalidate omits that directive.
//
// If the same response also sets a Set-Cookie header, the router forces the
// policy to private so per-user cookies are never cached by a CDN or proxy.
func Public(maxAge, staleWhileRevalidate time.Duration) string {
	age := max(int64(maxAge/time.Second), 0)
	swr := int64(staleWhileRevalidate / time.Second)
	if swr <= 0 {
		return "public, max-age=" + strconv.FormatInt(age, 10)
	}
	return "public, max-age=" + strconv.FormatInt(age, 10) + ", stale-while-revalidate=" + strconv.FormatInt(swr, 10)
}

// CacheControl sets the Cache-Control response header for the current routed
// request. Passing an empty value clears any previously set value so the
// router's default policy applies. Calling CacheControl on a nil or non-routed
// request is a safe no-op.
func CacheControl(r *http.Request, value string) {
	if value == "" {
		Header(r).Del("Cache-Control")
		return
	}
	Header(r).Set("Cache-Control", value)
}

// applyCacheControl enforces the default Cache-Control policy when none has
// been set, and forces responses carrying Set-Cookie to be private so shared
// caches cannot store responses that set cookies. It reports whether the
// resulting Cache-Control contains the no-store directive.
func applyCacheControl(header http.Header, defaultPolicy []string) (noStore bool) {
	vals := header["Cache-Control"]
	hasCookie := len(header["Set-Cookie"]) > 0

	if !hasNonEmptyDirective(vals) {
		header["Cache-Control"] = defaultPolicy
		return len(defaultPolicy) > 0 && defaultPolicy[0] == NoStore
	}

	// Fast path for the two framework defaults when unchanged.
	if len(vals) == 1 {
		switch vals[0] {
		case PrivateNoCache:
			return false
		case NoStore:
			return true
		}
	}

	var hasPublic, hasPrivate, hasSMaxAge, hasNoStore, hasQualifiedPrivate bool
	scanCacheDirectives(vals, func(raw, name string, hasVal bool) {
		switch {
		case strings.EqualFold(name, "public"):
			hasPublic = true
		case strings.EqualFold(name, "private"):
			if hasVal {
				hasQualifiedPrivate = true
			} else {
				hasPrivate = true
			}
		case strings.EqualFold(name, "s-maxage"):
			hasSMaxAge = true
		case strings.EqualFold(name, "no-store"):
			hasNoStore = true
		}
	})

	if hasCookie && (hasPublic || hasSMaxAge || (!hasPrivate && !hasNoStore)) {
		header["Cache-Control"] = []string{forcePrivateCacheControl(vals, hasPrivate, hasNoStore, hasQualifiedPrivate)}
	}
	return hasNoStore
}

// isSharedCacheControl reports whether vals specifies a public or shared-cache
// Cache-Control policy (such as public, s-maxage, or bare max-age). Responses
// with Set-Cookie are forced private by applyCacheControl, except we still
// honor an explicit public/s-maxage intent only when not forced private.
func isSharedCacheControl(vals []string, hasCookie bool) bool {
	if !hasNonEmptyDirective(vals) {
		return false
	}
	var hasPublic, hasPrivate, hasSMaxAge, hasNoStore, hasMaxAge bool
	scanCacheDirectives(vals, func(_, name string, hasVal bool) {
		switch {
		case strings.EqualFold(name, "public"):
			hasPublic = true
		case strings.EqualFold(name, "private"):
			if !hasVal {
				hasPrivate = true
			}
		case strings.EqualFold(name, "s-maxage"):
			hasSMaxAge = true
		case strings.EqualFold(name, "no-store"):
			hasNoStore = true
		case strings.EqualFold(name, "max-age"):
			hasMaxAge = true
		}
	})
	if hasNoStore {
		return false
	}
	if hasCookie {
		return false
	}
	return hasPublic || hasSMaxAge || (hasMaxAge && !hasPrivate)
}

func hasNonEmptyDirective(vals []string) bool {
	for _, v := range vals {
		for i := range len(v) {
			switch v[i] {
			case ' ', '\t', ',':
			default:
				return true
			}
		}
	}
	return false
}

func forcePrivateCacheControl(vals []string, hadPrivate, hadNoStore, hadQualifiedPrivate bool) string {
	var parts []string
	emittedPrivate := false
	scanCacheDirectives(vals, func(raw, name string, hasVal bool) {
		switch {
		case strings.EqualFold(name, "s-maxage"):
			// Shared-cache max-age must not accompany a response setting cookies.
			return
		case strings.EqualFold(name, "public"):
			if !hadPrivate && !emittedPrivate {
				parts = append(parts, "private")
				emittedPrivate = true
			}
			return
		case strings.EqualFold(name, "private"):
			if hasVal && hadQualifiedPrivate && !hadPrivate {
				// Replace qualified private="..." with unqualified private so the
				// entire response is private to the user's browser.
				if !emittedPrivate {
					parts = append(parts, "private")
					emittedPrivate = true
				}
				return
			}
			emittedPrivate = true
			parts = append(parts, raw)
		default:
			parts = append(parts, raw)
		}
	})
	if !emittedPrivate && !hadNoStore {
		parts = append([]string{"private"}, parts...)
	}
	return strings.Join(parts, ", ")
}

// scanCacheDirectives calls fn for each non-empty directive in a Cache-Control
// header value slice, handling quoted-string parameters that may contain commas.
func scanCacheDirectives(vals []string, fn func(raw, name string, hasVal bool)) {
	for _, v := range vals {
		i := 0
		for i < len(v) {
			for i < len(v) && (v[i] == ' ' || v[i] == '\t' || v[i] == ',') {
				i++
			}
			if i >= len(v) {
				break
			}
			start := i
			inQuotes := false
			for i < len(v) {
				c := v[i]
				if inQuotes {
					if c == '\\' && i+1 < len(v) {
						i += 2
						continue
					}
					if c == '"' {
						inQuotes = false
					}
					i++
					continue
				}
				if c == '"' {
					inQuotes = true
					i++
					continue
				}
				if c == ',' {
					break
				}
				i++
			}
			raw := trimOWS(v[start:i])
			if raw == "" {
				continue
			}
			name, _, hasVal := strings.Cut(raw, "=")
			name = trimOWS(name)
			if name == "" {
				continue
			}
			fn(raw, name, hasVal)
		}
	}
}

func trimOWS(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

// computeETag returns a strong quoted ETag computed from the 128-bit truncated
// SHA-256 digest of body encoded with unpadded base64url.
func computeETag(body []byte) string {
	sum := sha256.Sum256(body)
	var out [2 + 22]byte
	out[0] = '"'
	base64.RawURLEncoding.Encode(out[1:], sum[:16])
	out[len(out)-1] = '"'
	return string(out[:])
}

// ifNoneMatch reports whether any entity-tag in the request's If-None-Match
// header values matches etag under RFC 9110 weak comparison (Section 13.1.2).
func ifNoneMatch(headers []string, etag string) bool {
	if len(headers) == 0 || etag == "" {
		return false
	}
	targetOpaque, ok := parseOpaqueTag(etag)
	if !ok {
		return false
	}
	for _, h := range headers {
		trimmed := trimOWS(h)
		if trimmed == "*" {
			return true
		}
		i := 0
		for i < len(h) {
			for i < len(h) && (h[i] == ' ' || h[i] == '\t' || h[i] == ',') {
				i++
			}
			if i >= len(h) {
				break
			}
			if h[i] == '*' {
				rest := trimOWS(h[i+1:])
				if rest == "" || rest[0] == ',' {
					return true
				}
				break
			}
			// Optional case-sensitive weak indicator "W/" per RFC 9110 Section 8.8.3.
			if strings.HasPrefix(h[i:], "W/") {
				i += 2
			}
			if i >= len(h) || h[i] != '"' {
				// Malformed entity-tag; stop scanning this header line.
				break
			}
			tagStart := i
			i++ // skip opening quote
			for i < len(h) && h[i] != '"' {
				i++
			}
			if i >= len(h) {
				// Unterminated quoted entity-tag.
				break
			}
			i++ // include closing quote
			candidate := h[tagStart:i]
			for i < len(h) && (h[i] == ' ' || h[i] == '\t') {
				i++
			}
			if i < len(h) && h[i] != ',' {
				// Trailing garbage after closing quote.
				break
			}
			if candidate == targetOpaque {
				return true
			}
			if i < len(h) && h[i] == ',' {
				i++
			}
		}
	}
	return false
}

// parseOpaqueTag strips an optional "W/" weak indicator and returns the quoted
// opaque-tag if tag is a syntactically valid RFC 9110 entity-tag.
func parseOpaqueTag(tag string) (string, bool) {
	tag = trimOWS(tag)
	tag = strings.TrimPrefix(tag, "W/")
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return "", false
	}
	if strings.IndexByte(tag[1:len(tag)-1], '"') >= 0 {
		return "", false
	}
	return tag, true
}
