package route

import (
	"context"
	"io"
	"net/http"
	"strings"
)

type trustProxyProtoKey struct{}

// TrustProxyProto opts into trusting the X-Forwarded-Proto request header for
// HTTPS detection via IsHTTPS. Only wrap handlers that sit behind a trusted
// TLS-terminating reverse proxy that overwrites or strips client-supplied
// X-Forwarded-Proto headers. Mount TrustProxyProto outside SecureHeaders and
// ThemeHandler so they observe the proxied scheme.
func TrustProxyProto(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), trustProxyProtoKey{}, true)))
	})
}

// IsHTTPS reports whether r arrived over HTTPS. It returns true when r.TLS is
// non-nil, or when TrustProxyProto has opted into trusting X-Forwarded-Proto
// and the proxy-supplied value is "https". Without TrustProxyProto,
// X-Forwarded-Proto is never trusted.
func IsHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	trusted, _ := r.Context().Value(trustProxyProtoKey{}).(bool)
	if !trusted {
		return false
	}
	vals := r.Header.Values("X-Forwarded-Proto")
	if len(vals) == 0 {
		return false
	}
	last := vals[len(vals)-1]
	if i := strings.LastIndexByte(last, ','); i >= 0 {
		last = last[i+1:]
	}
	return strings.EqualFold(strings.TrimSpace(last), "https")
}

// SecureHeadersOptions configures the SecureHeaders middleware. Empty fields
// use the framework defaults, except ContentSecurityPolicy and
// StrictTransportSecurity, which are omitted when empty:
//   - ContentTypeOptions:      "nosniff"
//   - ReferrerPolicy:          "strict-origin-when-cross-origin"
//   - CrossOriginOpenerPolicy: "same-origin"
//   - FrameOptions:            "DENY"
type SecureHeadersOptions struct {
	ContentSecurityPolicy   string
	StrictTransportSecurity string
	ReferrerPolicy          string
	CrossOriginOpenerPolicy string
	FrameOptions            string
	ContentTypeOptions      string
}

type staticHeader struct {
	key    string
	values []string
}

// SecureHeaders wraps next and applies standard security response headers
// without overwriting any header already set (or explicitly suppressed) by
// next or an outer middleware. Strict-Transport-Security is sent only when
// configured and IsHTTPS(r) is true.
func SecureHeaders(next http.Handler, opts SecureHeadersOptions) http.Handler {
	contentTypeOptions := opts.ContentTypeOptions
	if contentTypeOptions == "" {
		contentTypeOptions = "nosniff"
	}
	referrerPolicy := opts.ReferrerPolicy
	if referrerPolicy == "" {
		referrerPolicy = "strict-origin-when-cross-origin"
	}
	coop := opts.CrossOriginOpenerPolicy
	if coop == "" {
		coop = "same-origin"
	}
	frameOptions := opts.FrameOptions
	if frameOptions == "" {
		frameOptions = "DENY"
	}

	headers := make([]staticHeader, 0, 5)
	headers = append(headers,
		staticHeader{key: "X-Content-Type-Options", values: []string{contentTypeOptions}[:1:1]},
		staticHeader{key: "Referrer-Policy", values: []string{referrerPolicy}[:1:1]},
		staticHeader{key: "Cross-Origin-Opener-Policy", values: []string{coop}[:1:1]},
		staticHeader{key: "X-Frame-Options", values: []string{frameOptions}[:1:1]},
	)
	if opts.ContentSecurityPolicy != "" {
		headers = append(headers, staticHeader{
			key:    "Content-Security-Policy",
			values: []string{opts.ContentSecurityPolicy}[:1:1],
		})
	}
	var hsts []string
	if opts.StrictTransportSecurity != "" {
		hsts = []string{opts.StrictTransportSecurity}[:1:1]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &secureResponseWriter{
			ResponseWriter: w,
			headers:        headers,
			hsts:           hsts,
			isHTTPS:        len(hsts) > 0 && IsHTTPS(r),
		}
		next.ServeHTTP(sw, r)
		if !sw.wroteHeader {
			sw.apply()
		}
	})
}

type secureResponseWriter struct {
	http.ResponseWriter
	headers     []staticHeader
	hsts        []string
	isHTTPS     bool
	wroteHeader bool
}

func (w *secureResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *secureResponseWriter) apply() {
	h := w.Header()
	for _, pair := range w.headers {
		if _, exists := h[pair.key]; !exists {
			h[pair.key] = pair.values
		}
	}
	if w.isHTTPS {
		if _, exists := h["Strict-Transport-Security"]; !exists {
			h["Strict-Transport-Security"] = w.hsts
		}
	}
}

func (w *secureResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	if code < 100 || code >= 200 {
		w.wroteHeader = true
		w.apply()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *secureResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// ReadFrom lets the operating system send files.
func (w *secureResponseWriter) ReadFrom(src io.Reader) (int64, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return io.Copy(w.ResponseWriter, src)
}

// FlushError applies the security headers before the first flush, so a
// streaming response that flushes before writing still carries them.
func (w *secureResponseWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Flush implements http.Flusher for handlers that type-assert it.
func (w *secureResponseWriter) Flush() { _ = w.FlushError() }
