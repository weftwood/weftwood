package route

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func TestResponseHeadersAndCookiesPropagation(t *testing.T) {
	layout := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Layout", "ok")
		Header(r).Add("Vary", "Cookie")
		SetCookie(r, &http.Cookie{Name: "layout", Value: "1", Path: "/"})
		return View{Render: func(w io.Writer, children render.Children) error {
			if _, err := io.WriteString(w, "<main>"); err != nil {
				return err
			}
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</main>")
			return err
		}}, nil
	}}

	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Page", "yes")
		Header(r).Add("Vary", "Accept-Language")
		SetCookie(r, &http.Cookie{Name: "page", Value: "2", Path: "/"})
		switch r.PathValue("kind") {
		case "ok":
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := io.WriteString(w, "ok")
				return err
			}}, nil
		case "redirect":
			return View{}, Redirect("/dest", http.StatusSeeOther)
		case "notfound":
			return View{}, NotFound()
		case "status404":
			return View{}, Status(http.StatusNotFound)
		case "forbidden":
			return View{}, Status(http.StatusForbidden)
		case "ratelimit":
			Header(r).Set("Retry-After", "60")
			return View{}, Status(http.StatusTooManyRequests)
		case "unavailable":
			Header(r).Set("Retry-After", "120")
			return View{}, Status(http.StatusServiceUnavailable)
		case "fail":
			return View{}, errors.New("db boom")
		case "panic":
			panic("loader boom")
		case "render-panic":
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, _ = io.WriteString(w, "partial")
				panic("render boom")
			}}, nil
		case "invalid-status":
			return View{}, Status(http.StatusUnprocessableEntity)
		default:
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := io.WriteString(w, "form")
				return err
			}}, nil
		}
	}}

	notFoundBoundary := Boundary{
		Stage: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			Header(r).Set("X-Boundary", fmt.Sprintf("nf-%d", ErrorStatus(r)))
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := fmt.Fprintf(w, "nf:%d", ErrorStatus(r))
				return err
			}}, nil
		}},
		Layouts: 1,
	}
	errorBoundary := Boundary{
		Stage: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			Header(r).Set("X-Boundary", fmt.Sprintf("err-%d", ErrorStatus(r)))
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := fmt.Fprintf(w, "err:%d", ErrorStatus(r))
				return err
			}}, nil
		}},
		Layouts: 1,
	}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
		Pattern:  "/items/{kind}",
		Page:     page,
		Layouts:  []Stage{layout},
		NotFound: notFoundBoundary,
		Error:    errorBoundary,
		Actions: map[string]Action{
			"": func(r *http.Request, values url.Values) (any, error) {
				Header(r).Set("X-Action", "ran")
				SetCookie(r, &http.Cookie{Name: "action", Value: "3", Path: "/"})
				switch values.Get("mode") {
				case "prg":
					return nil, nil
				case "redirect":
					return nil, Redirect("/after", http.StatusSeeOther)
				case "invalid":
					return "bad-form", nil
				case "ratelimit":
					Header(r).Set("Retry-After", "45")
					return nil, Status(http.StatusTooManyRequests)
				case "fail":
					return nil, errors.New("action boom")
				case "panic":
					panic("action panic")
				default:
					return nil, nil
				}
			},
		},
	}}, Endpoint{
		Layouts:  []Stage{layout},
		NotFound: notFoundBoundary,
	})

	cookieNames := func(res *http.Response) []string {
		var names []string
		for _, c := range res.Cookies() {
			names = append(names, c.Name+"="+c.Value)
		}
		return names
	}

	for _, tc := range []struct {
		name        string
		method      string
		path        string
		body        string
		contentType string
		wantStatus  int
		wantBody    string
		wantLoc     string
		wantHeaders map[string]string
		absentHdrs  []string
		wantVary    []string
		wantCookies []string
	}{
		{
			name:        "GET 200",
			method:      "GET",
			path:        "/items/ok",
			wantStatus:  200,
			wantBody:    "<main>ok</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes"},
			wantVary:    []string{"Cookie", "Accept-Language"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "HEAD 200",
			method:      "HEAD",
			path:        "/items/ok",
			wantStatus:  200,
			wantBody:    "",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes", "Content-Length": "15"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET redirect keeps headers and cookies",
			method:      "GET",
			path:        "/items/redirect",
			wantStatus:  303,
			wantLoc:     "/dest",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "HEAD redirect keeps headers and cookies",
			method:      "HEAD",
			path:        "/items/redirect",
			wantStatus:  303,
			wantBody:    "",
			wantLoc:     "/dest",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET NotFound keeps control-error headers and boundary headers",
			method:      "GET",
			path:        "/items/notfound",
			wantStatus:  404,
			wantBody:    "<main>nf:404</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes", "X-Boundary": "nf-404"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET Status(404) uses NotFound boundary",
			method:      "GET",
			path:        "/items/status404",
			wantStatus:  404,
			wantBody:    "<main>nf:404</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes", "X-Boundary": "nf-404"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET unmatched 404 propagates layout and boundary headers",
			method:      "GET",
			path:        "/does-not-exist",
			wantStatus:  404,
			wantBody:    "<main>nf:404</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "nf-404"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "GET Status(403) renders Error boundary with ErrorStatus",
			method:      "GET",
			path:        "/items/forbidden",
			wantStatus:  403,
			wantBody:    "<main>err:403</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes", "X-Boundary": "err-403"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET Status(429) keeps Retry-After",
			method:      "GET",
			path:        "/items/ratelimit",
			wantStatus:  429,
			wantBody:    "<main>err:429</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Page": "yes", "Retry-After": "60", "X-Boundary": "err-429"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "HEAD Status(429) keeps Retry-After and Content-Length",
			method:      "HEAD",
			path:        "/items/ratelimit",
			wantStatus:  429,
			wantBody:    "",
			wantHeaders: map[string]string{"X-Layout": "ok", "Retry-After": "60", "Content-Length": "20"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET Status(503) keeps Retry-After",
			method:      "GET",
			path:        "/items/unavailable",
			wantStatus:  503,
			wantBody:    "<main>err:503</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "Retry-After": "120", "X-Boundary": "err-503"},
			wantCookies: []string{"layout=1", "page=2"},
		},
		{
			name:        "GET loader failure drops page headers/cookies but keeps layout",
			method:      "GET",
			path:        "/items/fail",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Page"},
			wantVary:    []string{"Cookie"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "GET loader panic drops page headers/cookies but keeps layout",
			method:      "GET",
			path:        "/items/panic",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Page"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "GET render panic drops page headers/cookies from Prepare",
			method:      "GET",
			path:        "/items/render-panic",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Page"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "GET invalid Status(422) rolls back and becomes 500",
			method:      "GET",
			path:        "/items/invalid-status",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Page"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "POST PRG 303 propagates layout and action headers/cookies",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=prg",
			wantStatus:  303,
			wantLoc:     "/items/form",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Action": "ran"},
			wantCookies: []string{"layout=1", "action=3"},
		},
		{
			name:        "POST explicit redirect propagates layout and action headers/cookies",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=redirect",
			wantStatus:  303,
			wantLoc:     "/after",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Action": "ran"},
			wantCookies: []string{"layout=1", "action=3"},
		},
		{
			name:        "POST 422 re-render propagates layout, action, and page headers/cookies",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=invalid",
			wantStatus:  422,
			wantBody:    "<main>form</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Action": "ran", "X-Page": "yes"},
			wantCookies: []string{"layout=1", "action=3", "page=2"},
		},
		{
			name:        "POST action Status(429) keeps Retry-After and renders Error boundary",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=ratelimit",
			wantStatus:  429,
			wantBody:    "<main>err:429</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Action": "ran", "Retry-After": "45", "X-Boundary": "err-429"},
			wantCookies: []string{"layout=1", "action=3"},
		},
		{
			name:        "POST action error drops action headers/cookies but keeps layout",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=fail",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Action"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "POST action panic drops action headers/cookies but keeps layout",
			method:      "POST",
			path:        "/items/form",
			body:        "mode=panic",
			wantStatus:  500,
			wantBody:    "<main>err:500</main>",
			wantHeaders: map[string]string{"X-Layout": "ok", "X-Boundary": "err-500"},
			absentHdrs:  []string{"X-Action"},
			wantCookies: []string{"layout=1"},
		},
		{
			name:        "POST protocol error 415 still keeps layout headers/cookies",
			method:      "POST",
			path:        "/items/form",
			body:        "{}",
			contentType: "application/json",
			wantStatus:  415,
			wantHeaders: map[string]string{"X-Layout": "ok"},
			wantCookies: []string{"layout=1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.method == "POST" {
				ct := tc.contentType
				if ct == "" {
					ct = "application/x-www-form-urlencoded"
				}
				req.Header.Set("Content-Type", ct)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			defer res.Body.Close()
			gotBody, _ := io.ReadAll(res.Body)

			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %q)", res.StatusCode, tc.wantStatus, gotBody)
			}
			if tc.wantLoc != "" {
				if got := res.Header.Get("Location"); got != tc.wantLoc {
					t.Errorf("Location = %q, want %q", got, tc.wantLoc)
				}
			} else if tc.contentType == "" && string(gotBody) != tc.wantBody {
				t.Errorf("body = %q, want %q", gotBody, tc.wantBody)
			}
			for k, want := range tc.wantHeaders {
				if got := res.Header.Get(k); got != want {
					t.Errorf("header %s = %q, want %q", k, got, want)
				}
			}
			for _, k := range tc.absentHdrs {
				if got := res.Header.Get(k); got != "" {
					t.Errorf("header %s = %q, want absent", k, got)
				}
			}
			if tc.wantVary != nil && !slices.Equal(res.Header.Values("Vary"), tc.wantVary) {
				t.Errorf("Vary = %v, want %v", res.Header.Values("Vary"), tc.wantVary)
			}
			if got := cookieNames(res); !slices.Equal(got, tc.wantCookies) {
				t.Errorf("cookies = %v, want %v", got, tc.wantCookies)
			}
		})
	}
}

func TestRouterHeadersWin(t *testing.T) {
	poison := func(r *http.Request) {
		h := Header(r)
		h.Set("Content-Type", "application/json")
		h.Set("Content-Length", "999999")
		h.Set("Location", "https://evil.example/")
		h["content-type"] = []string{"text/plain"}
		h["location"] = []string{"https://evil2.example/"}
		h.Set("X-Allowed", "kept")
	}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
		Pattern: "/{mode}",
		Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			poison(r)
			switch r.PathValue("mode") {
			case "ok":
				return View{Render: func(w io.Writer, _ render.Children) error {
					_, err := io.WriteString(w, "<p>hi</p>")
					return err
				}}, nil
			case "redirect":
				return View{}, Redirect("/safe", http.StatusSeeOther)
			case "notfound":
				return View{}, NotFound()
			default:
				return View{}, Status(http.StatusForbidden)
			}
		}},
		Actions: map[string]Action{
			"": func(r *http.Request, _ url.Values) (any, error) {
				poison(r)
				return nil, nil
			},
		},
	}}, Endpoint{})

	for _, tc := range []struct {
		method, path string
		wantStatus   int
		wantCT       string
		wantCL       string
		wantLoc      string
	}{
		{"GET", "/ok", 200, "text/html; charset=utf-8", "9", ""},
		{"GET", "/redirect", 303, "text/html; charset=utf-8", "", "/safe"},
		{"GET", "/notfound", 404, "text/html; charset=utf-8", strconv.Itoa(len("<!doctype html><title>Not Found</title><h1>Not Found</h1>")), ""},
		{"GET", "/forbidden", 403, "text/html; charset=utf-8", strconv.Itoa(len("<!doctype html><title>Forbidden</title><h1>Forbidden</h1>")), ""},
		{"POST", "/ok", 303, "", "", "/ok"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.method == "POST" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			res.Body.Close()

			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.wantStatus)
			}
			if tc.wantCT != "" && res.Header.Get("Content-Type") != tc.wantCT {
				t.Errorf("Content-Type = %q, want %q", res.Header.Get("Content-Type"), tc.wantCT)
			}
			if tc.wantCL != "" && res.Header.Get("Content-Length") != tc.wantCL {
				t.Errorf("Content-Length = %q, want %q", res.Header.Get("Content-Length"), tc.wantCL)
			}
			if res.Header.Get("Location") != tc.wantLoc {
				t.Errorf("Location = %q, want %q", res.Header.Get("Location"), tc.wantLoc)
			}
			if res.Header.Get("X-Allowed") != "kept" {
				t.Errorf("X-Allowed = %q, want kept", res.Header.Get("X-Allowed"))
			}
		})
	}
}

func TestStageRollbackOnLayoutRenderPanicAndBrokenBoundary(t *testing.T) {
	outer := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Outer", "kept")
		SetCookie(r, &http.Cookie{Name: "outer", Value: "1"})
		return View{Render: func(w io.Writer, children render.Children) error {
			if _, err := io.WriteString(w, "<outer>"); err != nil {
				return err
			}
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</outer>")
			return err
		}}, nil
	}}
	midRenderPanic := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Mid", "drop-me")
		Header(r).Set("X-Outer", "overwritten")
		SetCookie(r, &http.Cookie{Name: "mid", Value: "2"})
		return View{Render: func(w io.Writer, children render.Children) error {
			panic("mid render exploded")
		}}, nil
	}}
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		Header(r).Set("X-Page", "drop-me-too")
		SetCookie(r, &http.Cookie{Name: "page", Value: "3"})
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, "page")
			return err
		}}, nil
	}}
	brokenErrBoundary := Boundary{
		Stage: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			Header(r).Set("X-Broken-Boundary", "drop-me")
			SetCookie(r, &http.Cookie{Name: "boundary", Value: "4"})
			return View{}, errors.New("boundary broke")
		}},
		Layouts: 1,
	}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{
		{
			Pattern: "/mid-panic",
			Page:    page,
			Layouts: []Stage{outer, midRenderPanic},
			Error:   Boundary{Stage: markup("recovered"), Layouts: 2},
		},
		{
			Pattern: "/broken-boundary",
			Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				return View{}, errors.New("page broke")
			}},
			Layouts: []Stage{outer},
			Error:   brokenErrBoundary,
		},
	}, Endpoint{})

	t.Run("layout render panic drops mid and page headers", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/mid-panic", nil))
		res := rec.Result()
		res.Body.Close()
		if res.StatusCode != 500 || rec.Body.String() != "<outer>recovered</outer>" {
			t.Fatalf("got %d %q", res.StatusCode, rec.Body.String())
		}
		if res.Header.Get("X-Outer") != "kept" {
			t.Errorf("X-Outer = %q, want kept", res.Header.Get("X-Outer"))
		}
		if res.Header.Get("X-Mid") != "" || res.Header.Get("X-Page") != "" {
			t.Errorf("leaked headers: X-Mid=%q X-Page=%q", res.Header.Get("X-Mid"), res.Header.Get("X-Page"))
		}
		if len(res.Cookies()) != 1 || res.Cookies()[0].Name != "outer" {
			t.Errorf("cookies = %v, want only outer", res.Cookies())
		}
	})

	t.Run("broken boundary drops its own headers and cookies", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/broken-boundary", nil))
		res := rec.Result()
		res.Body.Close()
		if res.StatusCode != 500 || !strings.Contains(rec.Body.String(), "Internal Server Error") {
			t.Fatalf("got %d %q", res.StatusCode, rec.Body.String())
		}
		if res.Header.Get("X-Outer") != "kept" {
			t.Errorf("X-Outer = %q, want kept", res.Header.Get("X-Outer"))
		}
		if res.Header.Get("X-Broken-Boundary") != "" {
			t.Errorf("leaked X-Broken-Boundary = %q", res.Header.Get("X-Broken-Boundary"))
		}
		if len(res.Cookies()) != 1 || res.Cookies()[0].Name != "outer" {
			t.Errorf("cookies = %v, want only outer", res.Cookies())
		}
	})
}

func TestNonRouterRequestNoOps(t *testing.T) {
	key := NewKey[string]()
	for _, r := range []*http.Request{nil, httptest.NewRequest("GET", "/", nil)} {
		Header(r).Set("X-Test", "1")
		SetCookie(r, &http.Cookie{Name: "a", Value: "1"})
		SetCookie(r, nil)
		if got := ErrorStatus(r); got != 0 {
			t.Errorf("ErrorStatus(%v) = %d, want 0", r, got)
		}
		key.Set(r, "val")
		if v, ok := key.Get(r); ok || v != "" {
			t.Errorf("key.Get(%v) = (%q, %v), want (\"\", false)", r, v, ok)
		}
	}
}

func TestStatusValidation(t *testing.T) {
	for _, tc := range []struct {
		code  int
		valid bool
	}{
		{-1, false},
		{0, false},
		{200, false},
		{302, false},
		{399, false},
		{400, true},
		{401, true},
		{403, true},
		{404, true},
		{409, true},
		{410, true},
		{422, false},
		{429, true},
		{499, true},
		{500, true},
		{502, true},
		{503, true},
		{599, true},
		{600, false},
	} {
		err := Status(tc.code)
		if err == nil {
			t.Fatalf("Status(%d) returned nil", tc.code)
		}
		if got := isControlError(err); got != tc.valid {
			t.Errorf("Status(%d) isControlError = %v, want %v", tc.code, got, tc.valid)
		}
		if tc.code == 404 && !errors.Is(err, NotFound()) {
			t.Errorf("Status(404) does not match NotFound()")
		}
		if tc.valid && !isControlError(fmt.Errorf("wrapped: %w", err)) {
			t.Errorf("wrapped Status(%d) lost control error status", tc.code)
		}
	}

	// Custom 4xx status with no http.StatusText (e.g. 499) falls back cleanly.
	h := New(Options{}, []Endpoint{{
		Pattern: "/499",
		Page: Stage{Prepare: func(*http.Request, *Document) (View, error) {
			return View{}, Status(499)
		}},
	}}, Endpoint{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/499", nil))
	if rec.Code != 499 || !strings.Contains(rec.Body.String(), "<h1>499</h1>") {
		t.Fatalf("status 499 fallback: got %d %q", rec.Code, rec.Body.String())
	}
}

func TestKeyLifecycleAndConcurrency(t *testing.T) {
	type user struct{ Name string }
	userKey := NewKey[user]()
	labelA := NewKey[string]()
	labelB := NewKey[string]()
	var ifaceKey = NewKey[io.Reader]()

	layout := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		name := r.URL.Query().Get("user")
		userKey.Set(r, user{Name: name})
		labelA.Set(r, "A:"+name)
		labelB.Set(r, "B:"+name)
		ifaceKey.Set(r, nil)
		return View{Render: func(w io.Writer, children render.Children) error {
			return children(w)
		}}, nil
	}}

	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		u, ok := userKey.Get(r)
		if !ok {
			return View{}, errors.New("missing user")
		}
		a, _ := labelA.Get(r)
		b, _ := labelB.Get(r)
		if rdr, ok := ifaceKey.Get(r); !ok || rdr != nil {
			return View{}, fmt.Errorf("unexpected ifaceKey: %v, %v", rdr, ok)
		}
		switch r.PathValue("op") {
		case "forbidden":
			return View{}, Status(http.StatusForbidden)
		case "fail":
			// Corrupting userKey before failing must roll back.
			userKey.Set(r, user{Name: "CORRUPTED"})
			return View{}, errors.New("boom")
		}
		var submitted string
		if s, ok := SubmittedForm[string](r); ok {
			submitted = ":" + s
		}
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := fmt.Fprintf(w, "%s|%s|%s%s", u.Name, a, b, submitted)
			return err
		}}, nil
	}}

	errBoundary := Boundary{
		Stage: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			u, ok := userKey.Get(r)
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := fmt.Fprintf(w, "err(%d):%s:%v", ErrorStatus(r), u.Name, ok)
				return err
			}}, nil
		}},
		Layouts: 1,
	}

	h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
		Pattern: "/k/{op}",
		Page:    page,
		Layouts: []Stage{layout},
		Error:   errBoundary,
		Actions: map[string]Action{
			"": func(r *http.Request, values url.Values) (any, error) {
				u, ok := userKey.Get(r)
				if !ok {
					return nil, errors.New("missing user in action")
				}
				return "action-" + u.Name, nil
			},
		},
	}}, Endpoint{})

	t.Run("layout to page, boundary, rollback, and 422", func(t *testing.T) {
		for _, tc := range []struct {
			method, path string
			wantCode     int
			wantBody     string
		}{
			{"GET", "/k/ok?user=alice", 200, "alice|A:alice|B:alice"},
			{"GET", "/k/forbidden?user=bob", 403, "err(403):bob:true"},
			{"GET", "/k/fail?user=carol", 500, "err(500):carol:true"},
			{"POST", "/k/ok?user=dana", 422, "dana|A:dana|B:dana:action-dana"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.method == "POST" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode || rec.Body.String() != tc.wantBody {
				t.Errorf("%s %s: got %d %q, want %d %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		}
	})

	t.Run("concurrent isolation", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range 32 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				name := fmt.Sprintf("user-%d", id)
				want := fmt.Sprintf("%s|A:%s|B:%s", name, name, name)
				for range 20 {
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, httptest.NewRequest("GET", "/k/ok?user="+name, nil))
					if rec.Code != 200 || rec.Body.String() != want {
						t.Errorf("goroutine %d: got %d %q, want 200 %q", id, rec.Code, rec.Body.String(), want)
					}
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestPanicLoggingAndOnError(t *testing.T) {
	t.Run("default slog includes method, path, status, and panic stack without leaking to HTML", func(t *testing.T) {
		logs := new(logBuffer)
		h := New(Options{Logger: slog.New(slog.NewTextHandler(logs, nil))}, []Endpoint{{
			Pattern: "/{kind}",
			Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				switch r.PathValue("kind") {
				case "panic":
					panic("secret-panic-token")
				case "panic-notfound":
					panic(NotFound())
				case "err":
					return View{}, errors.New("secret-db-password")
				case "503":
					return View{}, Status(http.StatusServiceUnavailable)
				case "403":
					return View{}, Status(http.StatusForbidden)
				default:
					return View{}, NotFound()
				}
			}},
		}}, Endpoint{})

		for _, tc := range []struct {
			path       string
			wantCode   int
			wantNoLeak string
		}{
			{"/panic", 500, "secret-panic-token"},
			{"/panic-notfound", 500, "route not found"},
			{"/err", 500, "secret-db-password"},
			{"/503", 503, "route status 503"},
			{"/403", 403, ""},
			{"/404", 404, ""},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != tc.wantCode {
				t.Errorf("%s: code = %d, want %d", tc.path, rec.Code, tc.wantCode)
			}
			body := rec.Body.String()
			if tc.wantNoLeak != "" && strings.Contains(body, tc.wantNoLeak) {
				t.Errorf("%s: leaked %q into HTML body %q", tc.path, tc.wantNoLeak, body)
			}
			if strings.Contains(body, "goroutine ") || strings.Contains(body, "response_test.go") {
				t.Errorf("%s: leaked stack trace into HTML body %q", tc.path, body)
			}
		}

		logged := logs.String()
		for _, want := range []string{
			"method=GET",
			"path=/panic",
			"status=500",
			"secret-panic-token",
			"stack=",
			"TestPanicLoggingAndOnError",
			"path=/err",
			"secret-db-password",
			"path=/503",
			"status=503",
		} {
			if !strings.Contains(logged, want) {
				t.Errorf("log missing %q:\n%s", want, logged)
			}
		}
		if strings.Contains(logged, "path=/403") || strings.Contains(logged, "path=/404") {
			t.Errorf("4xx should not be logged as server errors:\n%s", logged)
		}
	})

	t.Run("OnError hook called for every 5xx and panic only", func(t *testing.T) {
		type event struct {
			method  string
			path    string
			status  int
			errText string
			isPanic bool
			hasStk  bool
		}
		var mu sync.Mutex
		var events []event
		logs := new(logBuffer)

		h := New(Options{
			Logger: slog.New(slog.NewTextHandler(logs, nil)),
			OnError: func(r *http.Request, status int, err error) {
				var pe *PanicError
				isPanic := errors.As(err, &pe)
				mu.Lock()
				events = append(events, event{
					method:  r.Method,
					path:    r.URL.EscapedPath(),
					status:  status,
					errText: err.Error(),
					isPanic: isPanic,
					hasStk:  isPanic && len(pe.Stack) > 0,
				})
				mu.Unlock()
			},
		}, []Endpoint{{
			Pattern: "/{kind}",
			Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				switch r.PathValue("kind") {
				case "ok":
					return markup("ok").Prepare(r, nil)
				case "403":
					return View{}, Status(http.StatusForbidden)
				case "429":
					return View{}, Status(http.StatusTooManyRequests)
				case "404":
					return View{}, NotFound()
				case "503":
					return View{}, Status(http.StatusServiceUnavailable)
				case "err":
					return View{}, errors.New("boom")
				case "panic":
					panic("kaboom")
				default:
					return View{}, Redirect("/ok", http.StatusSeeOther)
				}
			}},
			Actions: map[string]Action{
				"": func(r *http.Request, _ url.Values) (any, error) {
					switch r.PathValue("kind") {
					case "action-panic":
						panic("action kaboom")
					case "action-403":
						return nil, Status(http.StatusForbidden)
					default:
						return nil, nil
					}
				},
			},
		}}, Endpoint{})

		for _, tc := range []struct {
			method, path string
			wantCode     int
		}{
			{"GET", "/ok", 200},
			{"GET", "/redirect", 303},
			{"GET", "/404", 404},
			{"GET", "/403", 403},
			{"GET", "/429", 429},
			{"GET", "/unmatched/path", 404},
			{"POST", "/action-403", 403},
			{"GET", "/err", 500},
			{"GET", "/panic", 500},
			{"GET", "/503", 503},
			{"POST", "/action-panic", 500},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.method == "POST" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("%s %s: code = %d, want %d", tc.method, tc.path, rec.Code, tc.wantCode)
			}
		}

		if logs.String() != "" {
			t.Errorf("default logger should not run when OnError is set; got %q", logs.String())
		}
		if len(events) != 4 {
			t.Fatalf("got %d OnError events, want 4: %+v", len(events), events)
		}
		if events[0].path != "/err" || events[0].status != 500 || events[0].isPanic {
			t.Errorf("event 0 = %+v", events[0])
		}
		if events[1].path != "/panic" || events[1].status != 500 || !events[1].isPanic || !events[1].hasStk {
			t.Errorf("event 1 = %+v", events[1])
		}
		if events[2].path != "/503" || events[2].status != 503 || events[2].isPanic {
			t.Errorf("event 2 = %+v", events[2])
		}
		if events[3].method != "POST" || events[3].path != "/action-panic" || events[3].status != 500 || !events[3].isPanic || !events[3].hasStk {
			t.Errorf("event 3 = %+v", events[3])
		}
	})
}

func TestDocumentLang(t *testing.T) {
	for _, tc := range []struct {
		name string
		lang string
		want string
	}{
		{"default", "", `<html lang="en">`},
		{"custom", "ja", `<html lang="ja">`},
		{"escaped", `en" onload="alert(1)`, `<html lang="en&#34; onload=&#34;alert(1)">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(Options{Lang: tc.lang}, []Endpoint{{
				Pattern: "/{$}",
				Page:    markup("<h1>Hello</h1>"),
				Layouts: []Stage{{Prepare: PrepareDocument}},
			}}, Endpoint{})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("got %d %q, want substring %q", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	// Direct call with empty Document must not panic and defaults to "en".
	view, err := PrepareDocument(nil, &Document{})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := view.Render(&buf, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<html lang="en">`) {
		t.Fatalf("direct PrepareDocument: %q", buf.String())
	}
}

func BenchmarkLayoutKeyAndHeaders(b *testing.B) {
	userKey := NewKey[string]()
	layout := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		userKey.Set(r, "alice")
		Header(r).Set("Cache-Control", "private, no-store")
		return View{Render: func(w io.Writer, children render.Children) error {
			if _, err := io.WriteString(w, "<main>"); err != nil {
				return err
			}
			if err := children(w); err != nil {
				return err
			}
			_, err := io.WriteString(w, "</main>")
			return err
		}}, nil
	}}
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		u, _ := userKey.Get(r)
		return View{Render: func(w io.Writer, _ render.Children) error {
			_, err := io.WriteString(w, u)
			return err
		}}, nil
	}}
	h := SecureHeaders(New(Options{}, []Endpoint{{
		Pattern: "/notes",
		Page:    page,
		Layouts: []Stage{layout},
	}}, Endpoint{}), SecureHeadersOptions{
		ContentSecurityPolicy: "default-src 'self'",
	})
	req := httptest.NewRequest("GET", "/notes", nil)
	w := &benchmarkWriter{header: make(http.Header)}
	b.ReportAllocs()
	for b.Loop() {
		clear(w.header)
		h.ServeHTTP(w, req)
	}
}
