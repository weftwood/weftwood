package route

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsHTTPS(t *testing.T) {
	if IsHTTPS(nil) {
		t.Fatal("IsHTTPS(nil) = true, want false")
	}

	for _, tc := range []struct {
		name       string
		tls        bool
		trustProxy bool
		xfp        []string
		want       bool
	}{
		{name: "plain HTTP", want: false},
		{name: "direct TLS", tls: true, want: true},
		{name: "direct TLS with http xfp", tls: true, trustProxy: true, xfp: []string{"http"}, want: true},
		{name: "spoofed xfp without trust", xfp: []string{"https"}, want: false},
		{name: "trusted proxy https", trustProxy: true, xfp: []string{"https"}, want: true},
		{name: "trusted proxy HTTPS uppercase", trustProxy: true, xfp: []string{"HTTPS"}, want: true},
		{name: "trusted proxy http", trustProxy: true, xfp: []string{"http"}, want: false},
		{name: "trusted proxy missing header", trustProxy: true, want: false},
		{name: "trusted proxy spoofed leftmost comma list", trustProxy: true, xfp: []string{"https, http"}, want: false},
		{name: "trusted proxy rightmost https comma list", trustProxy: true, xfp: []string{"http, https"}, want: true},
		{name: "trusted proxy multiple headers ending in http", trustProxy: true, xfp: []string{"https", "http"}, want: false},
		{name: "trusted proxy multiple headers ending in https", trustProxy: true, xfp: []string{"http", "https"}, want: true},
		{name: "trusted proxy trailing comma", trustProxy: true, xfp: []string{"https,"}, want: false},
		{name: "trusted proxy invalid scheme", trustProxy: true, xfp: []string{"https://evil.example"}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://example.test/", nil)
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			for _, v := range tc.xfp {
				req.Header.Add("X-Forwarded-Proto", v)
			}
			var got bool
			var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = IsHTTPS(r)
				w.WriteHeader(http.StatusOK)
			})
			if tc.trustProxy {
				h = TrustProxyProto(h)
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Errorf("IsHTTPS() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSecureHeaders(t *testing.T) {
	t.Run("defaults on HTTP and HTTPS", func(t *testing.T) {
		const csp = "default-src 'self'"
		const hsts = "max-age=63072000; includeSubDomains"

		base := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok"))
		})
		h := SecureHeaders(base, SecureHeadersOptions{
			ContentSecurityPolicy:   csp,
			StrictTransportSecurity: hsts,
		})

		for _, tc := range []struct {
			name       string
			tls        bool
			trustProxy bool
			xfp        string
			wantHSTS   string
		}{
			{"plain HTTP omits HSTS", false, false, "", ""},
			{"untrusted X-Forwarded-Proto omits HSTS", false, false, "https", ""},
			{"direct TLS sends HSTS", true, false, "", hsts},
			{"trusted proxy HTTPS sends HSTS", false, true, "https", hsts},
			{"trusted proxy HTTP omits HSTS", false, true, "http", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest("GET", "http://example.test/", nil)
				if tc.tls {
					req.TLS = &tls.ConnectionState{}
				}
				if tc.xfp != "" {
					req.Header.Set("X-Forwarded-Proto", tc.xfp)
				}
				handler := h
				if tc.trustProxy {
					handler = TrustProxyProto(handler)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				hdr := rec.Header()
				for k, want := range map[string]string{
					"X-Content-Type-Options":     "nosniff",
					"Referrer-Policy":            "strict-origin-when-cross-origin",
					"Cross-Origin-Opener-Policy": "same-origin",
					"X-Frame-Options":            "DENY",
					"Content-Security-Policy":    csp,
					"Strict-Transport-Security":  tc.wantHSTS,
				} {
					if got := hdr.Get(k); got != want {
						t.Errorf("%s = %q, want %q", k, got, want)
					}
				}
			})
		}
	})

	t.Run("empty CSP and HSTS omitted", func(t *testing.T) {
		h := SecureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}), SecureHeadersOptions{})
		req := httptest.NewRequest("GET", "https://example.test/", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Security-Policy") != "" {
			t.Errorf("unexpected CSP: %q", rec.Header().Get("Content-Security-Policy"))
		}
		if rec.Header().Get("Strict-Transport-Security") != "" {
			t.Errorf("unexpected HSTS: %q", rec.Header().Get("Strict-Transport-Security"))
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("X-Frame-Options = %q, want DENY", rec.Header().Get("X-Frame-Options"))
		}
	})

	t.Run("does not overwrite inner handler or suppressed headers", func(t *testing.T) {
		inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Security-Policy", "default-src 'none'")
			w.Header()["X-Frame-Options"] = nil
			w.WriteHeader(http.StatusOK)
		})
		h := SecureHeaders(inner, SecureHeadersOptions{
			ContentSecurityPolicy: "default-src 'self'",
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))

		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("Referrer-Policy = %q, want no-referrer", got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'" {
			t.Errorf("CSP = %q, want inner value", got)
		}
		if vals, exists := rec.Header()["X-Frame-Options"]; !exists || vals != nil {
			t.Errorf("X-Frame-Options = %v (exists=%v), want suppressed nil", vals, exists)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
		}
	})

	t.Run("applies on empty handler without explicit WriteHeader and supports ResponseController", func(t *testing.T) {
		var flushed bool
		inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			if err := rc.Flush(); err == nil {
				flushed = true
			}
		})
		h := SecureHeaders(inner, SecureHeadersOptions{})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if !flushed {
			t.Error("ResponseController.Flush did not unwrap underlying ResponseWriter")
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("missing X-Content-Type-Options: %v", rec.Header())
		}
	})

	t.Run("custom option overrides", func(t *testing.T) {
		h := SecureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), SecureHeadersOptions{
			ReferrerPolicy:          "same-origin",
			CrossOriginOpenerPolicy: "same-origin-allow-popups",
			FrameOptions:            "SAMEORIGIN",
			ContentTypeOptions:      "nosniff",
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if rec.Header().Get("Referrer-Policy") != "same-origin" ||
			rec.Header().Get("Cross-Origin-Opener-Policy") != "same-origin-allow-popups" ||
			rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("unexpected headers: %v", rec.Header())
		}
	})
}

func TestSecureHeadersFlushFirst(t *testing.T) {
	for name, flush := range map[string]func(http.ResponseWriter){
		"Flusher":            func(w http.ResponseWriter) { w.(http.Flusher).Flush() },
		"ResponseController": func(w http.ResponseWriter) { _ = http.NewResponseController(w).Flush() },
	} {
		t.Run(name, func(t *testing.T) {
			h := SecureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				flush(w)
				_, _ = w.Write([]byte("data: x\n\n"))
			}), SecureHeadersOptions{ContentSecurityPolicy: "default-src 'self'"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if !rec.Flushed || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
				rec.Header().Get("Content-Security-Policy") != "default-src 'self'" {
				t.Fatalf("flushed=%v header=%v", rec.Flushed, rec.Header())
			}
		})
	}
}
