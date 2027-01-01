package route

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestThemeHandlerHTTPSCookie(t *testing.T) {
	base := ThemeHandler("/")
	for _, tc := range []struct {
		name       string
		target     string
		trustProxy bool
		xfp        string
		wantSecure bool
	}{
		{"plain HTTP", "http://example.test/theme", false, "", false},
		{"untrusted X-Forwarded-Proto", "http://example.test/theme", false, "https", false},
		{"direct HTTPS", "https://example.test/theme", false, "", true},
		{"trusted proxy HTTPS", "http://example.test/theme", true, "https", true},
		{"trusted proxy HTTP", "http://example.test/theme", true, "http", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", tc.target, strings.NewReader("theme=dark"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.xfp != "" {
				req.Header.Set("X-Forwarded-Proto", tc.xfp)
			}
			h := base
			if tc.trustProxy {
				h = TrustProxyProto(h)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			res.Body.Close()
			cookies := res.Cookies()
			if res.StatusCode != 303 || len(cookies) != 1 {
				t.Fatalf("got %d, cookies %v", res.StatusCode, cookies)
			}
			if cookies[0].Secure != tc.wantSecure {
				t.Errorf("cookie.Secure = %v, want %v", cookies[0].Secure, tc.wantSecure)
			}
		})
	}
}

func TestThemeHandlerReturnValidation(t *testing.T) {
	const fallback = "/settings"
	handler := ThemeHandler(fallback)

	for _, tc := range []struct {
		name         string
		target       string
		body         string
		wantLocation string
	}{
		{"valid root", "/theme", "theme=dark&return=%2F", "/"},
		{"valid local path", "/theme", "theme=dark&return=" + url.QueryEscape("/notes/welcome"), "/notes/welcome"},
		{"valid path with query and fragment", "/theme", "theme=dark&return=" + url.QueryEscape("/notes?page=2&sort=asc#top"), "/notes?page=2&sort=asc#top"},
		{"valid path with at-sign", "/theme", "theme=dark&return=" + url.QueryEscape("/@alice"), "/@alice"},
		{"empty return falls back", "/theme", "theme=dark&return=", fallback},
		{"query param return ignored", "/theme?return=/other", "theme=dark", fallback},
		{"duplicate return falls back", "/theme", "theme=dark&return=%2Fa&return=%2Fb", fallback},
		{"protocol relative //", "/theme", "theme=dark&return=" + url.QueryEscape("//evil.example"), fallback},
		{"triple slash ///", "/theme", "theme=dark&return=" + url.QueryEscape("///evil.example"), fallback},
		{"interior double slash", "/theme", "theme=dark&return=" + url.QueryEscape("/foo//bar"), fallback},
		{"backslash after slash", "/theme", "theme=dark&return=" + url.QueryEscape(`/\evil.example`), fallback},
		{"leading backslash", "/theme", "theme=dark&return=" + url.QueryEscape(`\evil.example`), fallback},
		{"interior backslash", "/theme", "theme=dark&return=" + url.QueryEscape(`/foo\bar`), fallback},
		{"absolute https", "/theme", "theme=dark&return=" + url.QueryEscape("https://evil.example/"), fallback},
		{"absolute http", "/theme", "theme=dark&return=" + url.QueryEscape("http://evil.example/"), fallback},
		{"scheme without slashes", "/theme", "theme=dark&return=" + url.QueryEscape("https:evil.example"), fallback},
		{"javascript scheme", "/theme", "theme=dark&return=" + url.QueryEscape("javascript:alert(1)"), fallback},
		{"data scheme", "/theme", "theme=dark&return=" + url.QueryEscape("data:text/html,hi"), fallback},
		{"relative without leading slash", "/theme", "theme=dark&return=" + url.QueryEscape("notes/1"), fallback},
		{"leading space", "/theme", "theme=dark&return=" + url.QueryEscape(" /notes"), fallback},
		{"interior space", "/theme", "theme=dark&return=" + url.QueryEscape("/notes page"), fallback},
		{"CRLF injection", "/theme", "theme=dark&return=" + url.QueryEscape("/ok\r\nX-Injected: 1"), fallback},
		{"newline injection", "/theme", "theme=dark&return=" + url.QueryEscape("/ok\nfoo"), fallback},
		{"tab control char", "/theme", "theme=dark&return=" + url.QueryEscape("/\t/evil.example"), fallback},
		{"NUL control char", "/theme", "theme=dark&return=" + url.QueryEscape("/ok\x00"), fallback},
		{"DEL control char", "/theme", "theme=dark&return=" + url.QueryEscape("/ok\x7f"), fallback},
		{"C1 control char", "/theme", "theme=dark&return=" + url.QueryEscape("/ok\u0085"), fallback},
		{"invalid percent escape", "/theme", "theme=dark&return=" + url.QueryEscape("/bad/%ZZ"), fallback},
		{"slash before scheme with //", "/theme", "theme=dark&return=" + url.QueryEscape("/https://evil.example"), fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "https://example.test"+tc.target, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			res := rec.Result()
			res.Body.Close()
			if res.StatusCode != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", res.StatusCode)
			}
			if got := res.Header.Get("Location"); got != tc.wantLocation {
				t.Errorf("Location = %q, want %q", got, tc.wantLocation)
			}
			if len(res.Cookies()) != 1 || res.Cookies()[0].Value != "dark" {
				t.Errorf("expected dark theme cookie, got %v", res.Cookies())
			}
		})
	}
}

// Without a "return" field, the form leads back to its page, but never to another site.
func TestThemeHandlerReferer(t *testing.T) {
	for _, tc := range []struct{ name, referer, body, want string }{
		{"page", "https://example.test/notes", "", "/notes"},
		{"query", "https://example.test/notes?page=2&q=a+b", "", "/notes?page=2&q=a+b"},
		{"escapes", "https://example.test/a%20b%2Fc", "", "/a%20b%2Fc"},
		{"fragment", "https://example.test/notes#top", "", "/notes"},
		{"start page", "https://example.test/", "", "/"},
		{"none", "", "", "/settings"},
		{"no path", "https://example.test", "", "/settings"},
		{"only a query", "https://example.test?a=b", "", "/settings"},
		{"other host", "https://evil.example/notes", "", "/settings"},
		{"other port", "https://example.test:8443/notes", "", "/settings"},
		{"host as user", "https://example.test@evil.example/notes", "", "/settings"},
		{"path with a host", "https://example.test//evil.example", "", "/settings"},
		{"only a host", "//evil.example", "", "/settings"},
		{"backslash", `https://example.test/\evil.example`, "", "/%5Cevil.example"},
		{"no URL", "https://example.test/%zz", "", "/settings"},
		{"a script", "javascript:alert(1)", "", "/settings"},
		{"return wins", "https://example.test/notes", "&return=%2Fother", "/other"},
		{"bad return", "https://example.test/notes", "&return=%2F%2Fevil.example", "/notes"},
	} {
		req := httptest.NewRequest("POST", "https://example.test/theme", strings.NewReader("theme=dark"+tc.body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if tc.referer != "" {
			req.Header.Set("Referer", tc.referer)
		}
		rec := httptest.NewRecorder()
		ThemeHandler("/settings").ServeHTTP(rec, req)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || got != tc.want {
			t.Errorf("%s: %d to %q, want %q", tc.name, rec.Code, got, tc.want)
		}
	}
}

func TestLocalPath(t *testing.T) {
	valid := []string{
		"/",
		"/dashboard",
		"/notes/welcome",
		"/notes?page=2&sort=asc#top",
		"/@alice",
		"/items/a%20b?next=%2Fhome",
	}
	for _, in := range valid {
		got, ok := LocalPath(in)
		if !ok || got != in {
			t.Errorf("LocalPath(%q) = (%q, %v), want (%q, true)", in, got, ok, in)
		}
	}

	invalid := []string{
		"",
		"dashboard",
		"//evil.example",
		"//evil.example/path",
		"///evil.example",
		"/foo//bar",
		`/\evil.example`,
		`\evil.example`,
		`/foo\bar`,
		"https://evil.example/",
		"http://evil.example/dashboard",
		"https:evil.example",
		"javascript:alert(1)",
		"data:text/html,hi",
		" /dashboard",
		"/dashboard page",
		"/ok\r\nX-Injected: 1",
		"/ok\nfoo",
		"/\t/evil.example",
		"/ok\x00",
		"/ok\x7f",
		"/ok\u0085",
		"/bad/%ZZ",
		"/https://evil.example",
	}
	for _, in := range invalid {
		got, ok := LocalPath(in)
		if ok || got != "" {
			t.Errorf("LocalPath(%q) = (%q, %v), want (\"\", false)", in, got, ok)
		}
	}
}
