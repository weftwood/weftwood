package route

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// Theme is the preference rendered in the root element's data-theme attribute.
type Theme string

const (
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
	ThemeSystem Theme = "system"
	themeCookie       = "weft-theme"
)

func validTheme(theme Theme) bool {
	return theme == ThemeLight || theme == ThemeDark || theme == ThemeSystem
}

// LocalPath reports whether s is a safe same-origin path suitable for local
// redirects (such as ?next= or form return URLs). It requires a leading single
// slash with no "//", no backslashes, no spaces or control characters, and no
// scheme, host, or userinfo. It returns (s, true) when valid, or ("", false)
// otherwise.
func LocalPath(s string) (string, bool) {
	if !isSafeReturnPath(s) {
		return "", false
	}
	return s, true
}

func isSafeReturnPath(s string) bool {
	if s == "" || s[0] != '/' {
		return false
	}
	if strings.Contains(s, "//") || strings.ContainsRune(s, '\\') {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || unicode.IsControl(r) {
			return false
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Opaque != "" || u.Host != "" || u.User != nil {
		return false
	}
	return strings.HasPrefix(u.Path, "/")
}

// ThemeFromRequest reads the saved preference for a server-rendered layout.
// An absent or unrecognized cookie defaults to the system color scheme.
func ThemeFromRequest(r *http.Request) Theme {
	if cookie, err := r.Cookie(themeCookie); err == nil && validTheme(Theme(cookie.Value)) {
		return Theme(cookie.Value)
	}
	return ThemeSystem
}

// ThemeHandler accepts a native form POST containing one theme value and
// redirects to the "return" form field if it is a [LocalPath]. Without it, it
// leads back to the page that the form was on: the path and query of the
// Referer header, if that page is on the same host and its path is a
// LocalPath. Otherwise it redirects to returnTo. Mount it behind the same
// cross-origin protection as the application's other form handlers.
func ThemeHandler(returnTo string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
			return
		}
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/x-www-form-urlencoded" {
			http.Error(w, "Unsupported theme submission.", http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid theme submission.", http.StatusBadRequest)
			return
		}
		values := r.PostForm["theme"]
		if len(values) != 1 || !validTheme(Theme(values[0])) {
			http.Error(w, "Invalid theme preference.", http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: themeCookie, Value: values[0], Path: "/", MaxAge: 365 * 24 * 60 * 60,
			HttpOnly: true, Secure: IsHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		target := returnTo
		if from, err := url.Parse(r.Referer()); err == nil && from.Host == r.Host {
			path := from.EscapedPath()
			if from.RawQuery != "" {
				path += "?" + from.RawQuery
			}
			if safe, ok := LocalPath(path); ok {
				target = safe
			}
		}
		if ret := r.PostForm["return"]; len(ret) == 1 {
			if safe, ok := LocalPath(ret[0]); ok {
				target = safe
			}
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}
