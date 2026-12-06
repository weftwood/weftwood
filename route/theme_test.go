package route

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestThemeHandler(t *testing.T) {
	handler := ThemeHandler("/settings")
	for _, theme := range []Theme{ThemeLight, ThemeDark, ThemeSystem} {
		req := httptest.NewRequest("POST", "https://example.test/theme", strings.NewReader("theme="+string(theme)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		res := rec.Result()
		res.Body.Close()
		cookies := res.Cookies()
		if res.StatusCode != 303 || res.Header.Get("Location") != "/settings" || len(cookies) != 1 {
			t.Fatalf("theme POST %s: %d, location %q, cookies %v", theme, res.StatusCode, res.Header.Get("Location"), cookies)
		}
		cookie := cookies[0]
		if !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 {
			t.Errorf("unexpected cookie attributes: %s", cookie)
		}
		doc := httptest.NewRequest("GET", "https://example.test/settings", nil)
		doc.AddCookie(cookie)
		if got := ThemeFromRequest(doc); got != theme {
			t.Errorf("theme with cookie %s = %s", theme, got)
		}
	}

	for _, tc := range []struct {
		method, location, body, contentType string
		want                                int
	}{
		{"GET", "/theme", "", "", 405},
		{"POST", "/theme", "theme=dark", "text/plain", 415},
		{"POST", "/theme?theme=dark", "", "application/x-www-form-urlencoded", 400},
		{"POST", "/theme", "theme=dark&theme=light", "application/x-www-form-urlencoded", 400},
		{"POST", "/theme", "theme=other", "application/x-www-form-urlencoded", 400},
		{"POST", "/theme", "theme=" + strings.Repeat("x", 1024), "application/x-www-form-urlencoded", 400},
	} {
		req := httptest.NewRequest(tc.method, tc.location, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.contentType)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s %s: code = %d, want %d, cookie = %q", tc.method, tc.location, rec.Code, tc.want, rec.Header().Get("Set-Cookie"))
		}
	}

	req := httptest.NewRequest("GET", "/", nil)
	if ThemeFromRequest(req) != ThemeSystem {
		t.Fatal("missing cookie did not default to system")
	}
	req.AddCookie(&http.Cookie{Name: themeCookie, Value: "other"})
	if ThemeFromRequest(req) != ThemeSystem {
		t.Fatal("invalid cookie did not default to system")
	}
}
