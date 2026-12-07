package route

import (
	"mime"
	"net/http"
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

// ThemeFromRequest reads the saved preference for a server-rendered layout.
// An absent or unrecognized cookie defaults to the system color scheme.
func ThemeFromRequest(r *http.Request) Theme {
	if cookie, err := r.Cookie(themeCookie); err == nil && validTheme(Theme(cookie.Value)) {
		return Theme(cookie.Value)
	}
	return ThemeSystem
}

// ThemeHandler accepts a native form POST containing one theme value and
// redirects to the application-supplied return URL. Mount it behind the
// same cross-origin protection as the application's other form handlers.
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
			HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, returnTo, http.StatusSeeOther)
	})
}
