package route

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

func TestCacheControlDefaults(t *testing.T) {
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		switch r.PathValue("kind") {
		case "ok":
			return markup("<h1>ok</h1>").Prepare(r, d)
		case "notfound":
			return View{}, NotFound()
		case "forbidden":
			return View{}, Status(http.StatusForbidden)
		case "unavailable":
			return View{}, Status(http.StatusServiceUnavailable)
		case "fail":
			return View{}, errors.New("boom")
		case "redirect301":
			return View{}, Redirect("/moved", http.StatusMovedPermanently)
		case "redirect302":
			return View{}, Redirect("/found", http.StatusFound)
		case "redirect303":
			return View{}, Redirect("/other", http.StatusSeeOther)
		case "redirect307":
			return View{}, Redirect("/temp", http.StatusTemporaryRedirect)
		case "redirect308":
			return View{}, Redirect("/perm", http.StatusPermanentRedirect)
		default:
			return markup("<h1>form</h1>").Prepare(r, d)
		}
	}}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{
		{
			Pattern:  "/p/{kind}",
			Page:     page,
			NotFound: Boundary{Stage: markup("<h1>404</h1>")},
			Error:    Boundary{Stage: markup("<h1>err</h1>")},
			Actions: map[string]Action{
				"": func(r *http.Request, values url.Values) (any, error) {
					switch values.Get("mode") {
					case "invalid":
						return "bad", nil
					case "redirect":
						return nil, Redirect("/after", http.StatusSeeOther)
					case "fail":
						return nil, errors.New("action boom")
					default:
						return nil, nil
					}
				},
			},
		},
		{
			Pattern: "/readonly",
			Page:    markup("<h1>readonly</h1>"),
		},
	}, Endpoint{})

	for _, tc := range []struct {
		name        string
		method      string
		path        string
		body        string
		contentType string
		ifNoneMatch string
		wantStatus  int
		wantCC      string
		wantETag    bool
	}{
		{
			name:       "GET 200 page",
			method:     http.MethodGet,
			path:       "/p/ok",
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
			wantETag:   true,
		},
		{
			name:       "HEAD 200 page",
			method:     http.MethodHead,
			path:       "/p/ok",
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
			wantETag:   true,
		},
		{
			name:        "GET 404 matched boundary",
			method:      http.MethodGet,
			path:        "/p/notfound",
			ifNoneMatch: "*",
			wantStatus:  http.StatusNotFound,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "HEAD 404 matched boundary",
			method:      http.MethodHead,
			path:        "/p/notfound",
			ifNoneMatch: "*",
			wantStatus:  http.StatusNotFound,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET 404 unmatched fallback",
			method:      http.MethodGet,
			path:        "/does-not-exist",
			ifNoneMatch: "*",
			wantStatus:  http.StatusNotFound,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET 403 status boundary",
			method:      http.MethodGet,
			path:        "/p/forbidden",
			ifNoneMatch: "*",
			wantStatus:  http.StatusForbidden,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET 503 status boundary",
			method:      http.MethodGet,
			path:        "/p/unavailable",
			ifNoneMatch: "*",
			wantStatus:  http.StatusServiceUnavailable,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET 500 unexpected error",
			method:      http.MethodGet,
			path:        "/p/fail",
			ifNoneMatch: "*",
			wantStatus:  http.StatusInternalServerError,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET route.Redirect 301",
			method:      http.MethodGet,
			path:        "/p/redirect301",
			ifNoneMatch: "*",
			wantStatus:  http.StatusMovedPermanently,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET route.Redirect 302",
			method:      http.MethodGet,
			path:        "/p/redirect302",
			ifNoneMatch: "*",
			wantStatus:  http.StatusFound,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET route.Redirect 303",
			method:      http.MethodGet,
			path:        "/p/redirect303",
			ifNoneMatch: "*",
			wantStatus:  http.StatusSeeOther,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET route.Redirect 307",
			method:      http.MethodGet,
			path:        "/p/redirect307",
			ifNoneMatch: "*",
			wantStatus:  http.StatusTemporaryRedirect,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET route.Redirect 308",
			method:      http.MethodGet,
			path:        "/p/redirect308",
			ifNoneMatch: "*",
			wantStatus:  http.StatusPermanentRedirect,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "GET trailing slash 308",
			method:      http.MethodGet,
			path:        "/p/ok/",
			ifNoneMatch: "*",
			wantStatus:  http.StatusPermanentRedirect,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 405 method not allowed",
			method:      http.MethodPost,
			path:        "/readonly",
			ifNoneMatch: "*",
			wantStatus:  http.StatusMethodNotAllowed,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 303 action PRG",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "mode=ok",
			contentType: "application/x-www-form-urlencoded",
			ifNoneMatch: "*",
			wantStatus:  http.StatusSeeOther,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 303 action explicit redirect",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "mode=redirect",
			contentType: "application/x-www-form-urlencoded",
			ifNoneMatch: "*",
			wantStatus:  http.StatusSeeOther,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 422 validation re-render",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "mode=invalid",
			contentType: "application/x-www-form-urlencoded",
			ifNoneMatch: "*",
			wantStatus:  http.StatusUnprocessableEntity,
			wantCC:      PrivateNoCache,
			wantETag:    false,
		},
		{
			name:        "POST 500 action failure",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "mode=fail",
			contentType: "application/x-www-form-urlencoded",
			ifNoneMatch: "*",
			wantStatus:  http.StatusInternalServerError,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 415 unsupported media type",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "{}",
			contentType: "application/json",
			ifNoneMatch: "*",
			wantStatus:  http.StatusUnsupportedMediaType,
			wantCC:      NoStore,
			wantETag:    false,
		},
		{
			name:        "POST 400 malformed form body",
			method:      http.MethodPost,
			path:        "/p/form",
			body:        "%ZZ=1",
			contentType: "application/x-www-form-urlencoded",
			ifNoneMatch: "*",
			wantStatus:  http.StatusBadRequest,
			wantCC:      NoStore,
			wantETag:    false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			if tc.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tc.ifNoneMatch)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			res.Body.Close()

			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.wantStatus)
			}
			if got := res.Header.Get("Cache-Control"); got != tc.wantCC {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCC)
			}
			etag := res.Header.Get("ETag")
			if tc.wantETag && etag == "" {
				t.Errorf("expected non-empty ETag")
			}
			if !tc.wantETag && etag != "" {
				t.Errorf("unexpected ETag = %q", etag)
			}
			if got := res.Header.Values("Vary"); len(got) != 0 {
				t.Errorf("Vary = %v, want empty by default", got)
			}
		})
	}
}

func TestCacheControlHelpersAndOverrides(t *testing.T) {
	// Test Public duration formatting.
	for _, tc := range []struct {
		maxAge time.Duration
		swr    time.Duration
		want   string
	}{
		{5 * time.Minute, time.Hour, "public, max-age=300, stale-while-revalidate=3600"},
		{60 * time.Second, 0, "public, max-age=60"},
		{0, 0, "public, max-age=0"},
		{-10 * time.Second, -5 * time.Second, "public, max-age=0"},
		{90 * time.Second, 500 * time.Millisecond, "public, max-age=90"},
		{90 * time.Second, 1500 * time.Millisecond, "public, max-age=90, stale-while-revalidate=1"},
	} {
		if got := Public(tc.maxAge, tc.swr); got != tc.want {
			t.Errorf("Public(%v, %v) = %q, want %q", tc.maxAge, tc.swr, got, tc.want)
		}
	}

	// Nil and non-routed requests must be safe no-ops.
	CacheControl(nil, Public(time.Minute, 0))
	CacheControl(httptest.NewRequest("GET", "/", nil), NoStore)
	CacheControl(httptest.NewRequest("GET", "/", nil), "")

	layout := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		if r.URL.Query().Get("layout_cc") != "" {
			CacheControl(r, r.URL.Query().Get("layout_cc"))
		}
		return View{Render: func(w io.Writer, children render.Children) error {
			return children(w)
		}}, nil
	}}

	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		switch r.PathValue("case") {
		case "public":
			CacheControl(r, Public(5*time.Minute, time.Minute))
		case "header-direct":
			Header(r).Set("Cache-Control", "public, max-age=120, s-maxage=600")
		case "no-store":
			CacheControl(r, NoStore)
		case "private-no-store":
			Header(r).Set("Cache-Control", "private, no-store")
		case "clear-to-default":
			CacheControl(r, "")
		case "fail-after-override":
			CacheControl(r, Public(time.Hour, 0))
			return View{}, errors.New("page boom")
		case "redirect-with-override":
			CacheControl(r, "private, no-store")
			return View{}, Redirect("/login", http.StatusSeeOther)
		case "custom-etag":
			Header(r).Set("ETag", `"custom-v1"`)
		case "suppress-etag":
			Header(r)["ETag"] = nil
		}
		return markup("<p>hello</p>").Prepare(r, d)
	}}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
		Pattern: "/c/{case}",
		Layouts: []Stage{layout},
		Page:    page,
		Error:   Boundary{Stage: markup("<p>err</p>"), Layouts: 1},
	}}, Endpoint{})

	for _, tc := range []struct {
		name        string
		path        string
		ifNoneMatch string
		wantStatus  int
		wantCC      string
		wantETag    string
		noETag      bool
	}{
		{
			name:       "route.Public helper wins",
			path:       "/c/public",
			wantStatus: http.StatusOK,
			wantCC:     "public, max-age=300, stale-while-revalidate=60",
		},
		{
			name:       "route.Header direct set wins",
			path:       "/c/header-direct",
			wantStatus: http.StatusOK,
			wantCC:     "public, max-age=120, s-maxage=600",
		},
		{
			name:        "NoStore suppresses ETag and 304",
			path:        "/c/no-store",
			ifNoneMatch: "*",
			wantStatus:  http.StatusOK,
			wantCC:      NoStore,
			noETag:      true,
		},
		{
			name:        "private, no-store suppresses ETag and 304",
			path:        "/c/private-no-store",
			ifNoneMatch: "*",
			wantStatus:  http.StatusOK,
			wantCC:      "private, no-store",
			noETag:      true,
		},
		{
			name:       "empty CacheControl clears layout value back to default",
			path:       "/c/clear-to-default?layout_cc=public,+max-age=60",
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "failed page override rolls back before 500",
			path:       "/c/fail-after-override",
			wantStatus: http.StatusInternalServerError,
			wantCC:     NoStore,
			noETag:     true,
		},
		{
			name:       "explicit override on redirect wins",
			path:       "/c/redirect-with-override",
			wantStatus: http.StatusSeeOther,
			wantCC:     "private, no-store",
			noETag:     true,
		},
		{
			name:       "app-provided ETag is preserved",
			path:       "/c/custom-etag",
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
			wantETag:   `"custom-v1"`,
		},
		{
			name:        "app-provided ETag participates in 304",
			path:        "/c/custom-etag",
			ifNoneMatch: `"custom-v1"`,
			wantStatus:  http.StatusNotModified,
			wantCC:      PrivateNoCache,
			wantETag:    `"custom-v1"`,
		},
		{
			name:        "suppressed ETag skips generation and 304",
			path:        "/c/suppress-etag",
			ifNoneMatch: "*",
			wantStatus:  http.StatusOK,
			wantCC:      PrivateNoCache,
			noETag:      true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tc.ifNoneMatch)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			res.Body.Close()

			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.wantStatus)
			}
			if got := res.Header.Get("Cache-Control"); got != tc.wantCC {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCC)
			}
			etag := res.Header.Get("ETag")
			if tc.noETag && etag != "" {
				t.Errorf("ETag = %q, want empty", etag)
			}
			if tc.wantETag != "" && etag != tc.wantETag {
				t.Errorf("ETag = %q, want %q", etag, tc.wantETag)
			}
			if !tc.noETag && tc.wantETag == "" && etag == "" {
				t.Errorf("expected generated ETag")
			}
		})
	}
}

func TestCacheControlCookieForcesPrivate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setup     func(r *http.Request)
		wantCC    string
		wantNoTag bool
	}{
		{
			name: "Public + SetCookie forced to private",
			setup: func(r *http.Request) {
				CacheControl(r, Public(5*time.Minute, time.Minute))
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=300, stale-while-revalidate=60",
		},
		{
			name: "public + Header Set-Cookie forced to private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "public, max-age=60")
				Header(r).Add("Set-Cookie", "sid=abc; Path=/")
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "uppercase PUBLIC + SetCookie forced to private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "PUBLIC, max-age=60")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "bare public + SetCookie forced to private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "public")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private",
		},
		{
			name: "public + s-maxage + SetCookie drops s-maxage and forces private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "public, s-maxage=600, max-age=60")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "bare max-age without private + SetCookie prepends private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "max-age=60")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "public and private both set + SetCookie deduplicates private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "public, private, max-age=60")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "multiple Cache-Control header lines + SetCookie",
			setup: func(r *http.Request) {
				Header(r).Add("Cache-Control", "public")
				Header(r).Add("Cache-Control", "max-age=60")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "qualified private field + SetCookie upgraded to full private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", `private="Set-Cookie", max-age=60`)
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: "private, max-age=60",
		},
		{
			name: "quoted comma directive preserved when forcing private",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", `public, no-cache="Set-Cookie, X-Foo", max-age=60`)
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: `private, no-cache="Set-Cookie, X-Foo", max-age=60`,
		},
		{
			name: "public + no-store + SetCookie becomes private, no-store",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "public, no-store")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC:    "private, no-store",
			wantNoTag: true,
		},
		{
			name: "private, no-store + SetCookie unchanged",
			setup: func(r *http.Request) {
				Header(r).Set("Cache-Control", "private, no-store")
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC:    "private, no-store",
			wantNoTag: true,
		},
		{
			name: "no-store + SetCookie unchanged",
			setup: func(r *http.Request) {
				CacheControl(r, NoStore)
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC:    NoStore,
			wantNoTag: true,
		},
		{
			name: "default + SetCookie stays private, no-cache",
			setup: func(r *http.Request) {
				SetCookie(r, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			},
			wantCC: PrivateNoCache,
		},
		{
			name: "Public without cookie stays public",
			setup: func(r *http.Request) {
				CacheControl(r, Public(5*time.Minute, time.Minute))
			},
			wantCC: "public, max-age=300, stale-while-revalidate=60",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(Options{}, []Endpoint{{
				Pattern: "/{$}",
				Page: Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
					tc.setup(r)
					return markup("<h1>page</h1>").Prepare(r, d)
				}},
			}}, Endpoint{})

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			res := rec.Result()
			res.Body.Close()

			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", res.StatusCode)
			}
			if got := res.Header.Get("Cache-Control"); got != tc.wantCC {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCC)
			}
			if tc.wantNoTag && res.Header.Get("ETag") != "" {
				t.Errorf("ETag = %q, want empty", res.Header.Get("ETag"))
			}
			if !tc.wantNoTag && res.Header.Get("ETag") == "" {
				t.Errorf("expected non-empty ETag")
			}
		})
	}
	// Verify layout cookie + page Public also forces private, and redirect + public + cookie forces private.
	t.Run("layout cookie with page Public forced to private", func(t *testing.T) {
		h := New(Options{}, []Endpoint{{
			Pattern: "/{$}",
			Layouts: []Stage{{Prepare: func(r *http.Request, _ *Document) (View, error) {
				SetCookie(r, &http.Cookie{Name: "sid", Value: "from-layout", Path: "/"})
				return View{Render: func(w io.Writer, children render.Children) error {
					return children(w)
				}}, nil
			}}},
			Page: Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
				CacheControl(r, Public(10*time.Minute, time.Minute))
				return markup("<h1>marketing?</h1>").Prepare(r, d)
			}},
		}}, Endpoint{})

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		res := rec.Result()
		res.Body.Close()

		if got := res.Header.Get("Cache-Control"); got != "private, max-age=600, stale-while-revalidate=60" {
			t.Errorf("Cache-Control = %q, want private", got)
		}
	})

	t.Run("redirect with Public + SetCookie forced to private", func(t *testing.T) {
		h := New(Options{}, []Endpoint{{
			Pattern: "/{$}",
			Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				CacheControl(r, Public(time.Minute, 0))
				SetCookie(r, &http.Cookie{Name: "sid", Value: "1", Path: "/"})
				return View{}, Redirect("/next", http.StatusSeeOther)
			}},
		}}, Endpoint{})

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		res := rec.Result()
		res.Body.Close()

		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", res.StatusCode)
		}
		if got := res.Header.Get("Cache-Control"); got != "private, max-age=60" {
			t.Errorf("Cache-Control = %q, want private, max-age=60", got)
		}
		if res.Header.Get("ETag") != "" {
			t.Errorf("unexpected ETag on redirect: %q", res.Header.Get("ETag"))
		}
	})
}

func TestETagStabilityAndFormat(t *testing.T) {
	body := "<h1>Hello</h1>"
	h := New(Options{}, []Endpoint{{
		Pattern: "/{$}",
		Page: Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
			return markup(body).Prepare(r, d)
		}},
	}}, Endpoint{})

	fetch := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Header().Get("ETag")
	}

	etag1 := fetch()
	etag2 := fetch()
	if etag1 == "" || etag1 != etag2 {
		t.Fatalf("ETag not stable: %q vs %q", etag1, etag2)
	}
	if len(etag1) < 3 || etag1[0] != '"' || etag1[len(etag1)-1] != '"' || strings.HasPrefix(etag1, "W/") {
		t.Fatalf("ETag %q is not a quoted strong validator", etag1)
	}
	// Verify base64url characters inside quotes.
	inner := etag1[1 : len(etag1)-1]
	if _, err := base64.RawURLEncoding.DecodeString(inner); err != nil {
		t.Fatalf("ETag inner %q is not valid base64url: %v", inner, err)
	}

	body = "<h1>Changed</h1>"
	etag3 := fetch()
	if etag3 == "" || etag3 == etag1 {
		t.Fatalf("ETag did not change for different body: %q vs %q", etag1, etag3)
	}

	body = ""
	etagEmpty := fetch()
	if etagEmpty == "" || etagEmpty == etag3 {
		t.Fatalf("empty body ETag invalid: %q", etagEmpty)
	}
}

func TestETagAnd304(t *testing.T) {
	h := New(Options{}, []Endpoint{{
		Pattern: "/{$}",
		Page: Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
			Header(r).Set("X-App", "yes")
			if r.URL.Query().Get("vary") == "1" {
				Header(r).Add("Vary", "Accept-Language")
			}
			if r.URL.Query().Get("cookie") == "1" {
				SetCookie(r, &http.Cookie{Name: "session", Value: "tok", Path: "/", HttpOnly: true})
				Header(r).Add("Set-Cookie", "prefs=dark; Path=/")
			}
			if r.URL.Query().Get("public") == "1" {
				CacheControl(r, Public(5*time.Minute, 0))
			}
			return markup("<main>stable body</main>").Prepare(r, d)
		}},
	}}, Endpoint{})

	// First fetch to discover the exact ETag.
	seed := httptest.NewRecorder()
	h.ServeHTTP(seed, httptest.NewRequest(http.MethodGet, "/", nil))
	etag := seed.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing initial ETag")
	}

	for _, tc := range []struct {
		name        string
		method      string
		path        string
		inm         []string
		wantStatus  int
		wantCC      string
		wantVary    []string
		wantCookies []string
	}{
		{
			name:       "GET exact match returns 304",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "HEAD exact match returns 304",
			method:     http.MethodHead,
			path:       "/",
			inm:        []string{etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "wildcard matches",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{"*"},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "wildcard with OWS matches",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{"  *  "},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "weak validator matches strong ETag per RFC 9110",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{"W/" + etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "lowercase w/ is invalid weak prefix and does not match",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{"w/" + etag},
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "comma list matches middle strong tag",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"other", ` + etag + `, "third"`},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "comma list matches weak tag",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"other", W/` + etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "comma inside quoted tag does not break list",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"a,b", ` + etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "multiple If-None-Match header lines",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"first"`, `"second", ` + etag},
			wantStatus: http.StatusNotModified,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "mismatch returns 200",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"different"`, `W/"also-different"`},
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "malformed If-None-Match returns 200",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`unquoted`},
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
		},
		{
			name:       "unterminated quote returns 200",
			method:     http.MethodGet,
			path:       "/",
			inm:        []string{`"` + etag[1:len(etag)-1]},
			wantStatus: http.StatusOK,
			wantCC:     PrivateNoCache,
		},
		{
			name:        "304 keeps route cookies and Vary",
			method:      http.MethodGet,
			path:        "/?cookie=1&vary=1",
			inm:         []string{etag},
			wantStatus:  http.StatusNotModified,
			wantCC:      PrivateNoCache,
			wantVary:    []string{"Accept-Language"},
			wantCookies: []string{"prefs=dark", "session=tok"},
		},
		{
			name:        "304 with public + cookie forces private and keeps cookies",
			method:      http.MethodGet,
			path:        "/?public=1&cookie=1",
			inm:         []string{etag},
			wantStatus:  http.StatusNotModified,
			wantCC:      "private, max-age=300",
			wantCookies: []string{"prefs=dark", "session=tok"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			for _, v := range tc.inm {
				req.Header.Add("If-None-Match", v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}

			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.wantStatus)
			}
			if got := res.Header.Get("ETag"); got != etag {
				t.Errorf("ETag = %q, want %q", got, etag)
			}
			if got := res.Header.Get("Cache-Control"); got != tc.wantCC {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCC)
			}
			if got := res.Header.Get("X-App"); got != "yes" {
				t.Errorf("X-App = %q, want yes", got)
			}
			if !slices.Equal(res.Header.Values("Vary"), tc.wantVary) {
				t.Errorf("Vary = %v, want %v", res.Header.Values("Vary"), tc.wantVary)
			}
			var gotCookies []string
			for _, c := range res.Cookies() {
				gotCookies = append(gotCookies, c.Name+"="+c.Value)
			}
			if !slices.Equal(gotCookies, tc.wantCookies) {
				t.Errorf("cookies = %v, want %v", gotCookies, tc.wantCookies)
			}

			if tc.wantStatus == http.StatusNotModified {
				if len(body) != 0 {
					t.Errorf("304 body = %q, want empty", body)
				}
				if ct := res.Header.Get("Content-Type"); ct != "" {
					t.Errorf("304 Content-Type = %q, want empty", ct)
				}
				if cl := res.Header.Get("Content-Length"); cl != "" {
					t.Errorf("304 Content-Length = %q, want empty", cl)
				}
			} else if tc.method == http.MethodGet {
				if string(body) != "<main>stable body</main>" {
					t.Errorf("200 body = %q", body)
				}
				if ct := res.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
					t.Errorf("200 Content-Type = %q", ct)
				}
				if cl := res.Header.Get("Content-Length"); cl == "" {
					t.Errorf("200 Content-Length empty")
				}
			}
		})
	}
}

func Test304OverHTTPServer(t *testing.T) {
	h := SecureHeaders(New(Options{}, []Endpoint{{
		Pattern: "/{$}",
		Page: Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
			SetCookie(r, &http.Cookie{Name: "s", Value: "1", Path: "/"})
			return markup("<h1>real http</h1>").Prepare(r, d)
		}},
	}}, Endpoint{}), SecureHeadersOptions{
		ContentSecurityPolicy: "default-src 'self'",
	})

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res1, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(res1.Body)
	res1.Body.Close()
	if res1.StatusCode != http.StatusOK || string(body1) != "<h1>real http</h1>" {
		t.Fatalf("first GET = %d %q", res1.StatusCode, body1)
	}
	etag := res1.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}

	req2, _ := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	req2.Header.Set("If-None-Match", etag)
	res2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != http.StatusNotModified || len(body2) != 0 {
		t.Fatalf("second GET = %d %q, want 304 empty", res2.StatusCode, body2)
	}
	if res2.Header.Get("ETag") != etag ||
		res2.Header.Get("Cache-Control") != PrivateNoCache ||
		res2.Header.Get("Content-Type") != "" ||
		res2.Header.Get("Content-Length") != "" ||
		res2.Header.Get("Content-Security-Policy") != "default-src 'self'" ||
		len(res2.Cookies()) != 1 || res2.Cookies()[0].Name != "s" {
		t.Errorf("unexpected 304 headers: %v", res2.Header)
	}
}

func BenchmarkETag(b *testing.B) {
	for _, size := range []int{72, 1024, 8192, 32768} {
		payload := bytes.Repeat([]byte("<p>Hello Weftwood!</p>"), size/22+1)[:size]
		b.Run(strconv.Itoa(size)+"B", func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for b.Loop() {
				_ = pageETag(sha256.Sum256(payload))
			}
		})
	}
}

func BenchmarkCache304(b *testing.B) {
	routed := New(Options{}, []Endpoint{{
		Pattern: "/notes", Page: markup("<h1>Notes</h1>"),
		Layouts: []Stage{wrapper("<html><body>", "</body></html>"), wrapper("<main>", "</main>"), wrapper("<section>", "</section>")},
	}}, Endpoint{})
	seed := httptest.NewRecorder()
	routed.ServeHTTP(seed, httptest.NewRequest(http.MethodGet, "/notes", nil))
	etag := seed.Header().Get("ETag")

	req200 := httptest.NewRequest(http.MethodGet, "/notes", nil)
	req304 := httptest.NewRequest(http.MethodGet, "/notes", nil)
	req304.Header.Set("If-None-Match", etag)

	for _, tc := range []struct {
		name string
		req  *http.Request
	}{{"200", req200}, {"304", req304}} {
		b.Run(tc.name, func(b *testing.B) {
			w := &benchmarkWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				clear(w.header)
				routed.ServeHTTP(w, tc.req)
			}
		})
	}
}
