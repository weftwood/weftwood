package webtest

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	userAgent = "Mozilla/5.0 (compatible; webtest)"
	acceptDoc = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
)

// patience is how long, in real time, a request or a script may take before the
// test goes on without it.
var patience = 10 * time.Second

// origin is where the app lives during a test. HTTPS, so that Secure cookies
// work.
var origin = &url.URL{Scheme: "https", Host: "example.com", Path: "/"}

func sameOrigin(u *url.URL) bool { return u.Scheme == origin.Scheme && u.Host == origin.Host }

// request is one request a browser would send.
type request struct {
	method   string
	url      *url.URL
	header   http.Header
	body     []byte
	redirect string // "follow" (or empty), "error" or "manual"
	cookies  bool
}

// answer receives a response as the handler writes it. Its methods are called
// on the handler's goroutine.
type answer interface {
	head(u *url.URL, redirected bool, status int, header http.Header)
	data([]byte)
	end(error)
}

type panicError struct {
	value any
	stack []byte
}

func (e *panicError) Error() string {
	return fmt.Sprintf("the app panicked: %v\n%s", e.value, e.stack)
}

var (
	errAborted = errors.New("the app cut the connection")
	errOutside = errors.New("webtest only reaches the app being tested")
)

// outsideError is a request for, or a redirect to, another site.
type outsideError struct{ url *url.URL }

func (e *outsideError) Error() string {
	return errOutside.Error() + "; it was asked for " + e.url.String()
}
func (e *outsideError) Unwrap() error { return errOutside }

// serve answers req with the app's handler, following redirects, and tells out.
func (b *browser) serve(ctx context.Context, req request, out answer) {
	redirected := false
	for hops := 0; ; hops++ {
		if !sameOrigin(req.url) {
			out.end(&outsideError{req.url})
			return
		}
		if hops > 20 {
			out.end(fmt.Errorf("more than 20 redirects, the last to %s", req.url.RequestURI()))
			return
		}
		w := &responseWriter{b: b, req: req, out: out, redirected: redirected, header: http.Header{}}
		err := b.handle(ctx, req, w)
		if w.next == nil {
			out.end(err)
			return
		}
		if err != nil {
			out.end(err)
			return
		}
		redirected = true
		if w.status == http.StatusSeeOther && req.method != http.MethodHead ||
			(w.status == http.StatusMovedPermanently || w.status == http.StatusFound) && req.method == http.MethodPost {
			req.method, req.body = http.MethodGet, nil
			req.header = req.header.Clone()
			req.header.Del("Content-Type")
			req.header.Del("Origin")
		}
		if w.next.Fragment == "" {
			w.next.Fragment = req.url.Fragment
		}
		req.url = w.next
	}
}

func (b *browser) handle(ctx context.Context, req request, w *responseWriter) (err error) {
	r := (&http.Request{
		Method: req.method, URL: &url.URL{Path: req.url.Path, RawPath: req.url.RawPath, RawQuery: req.url.RawQuery},
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: maps.Clone(req.header), Host: req.url.Host, RequestURI: req.url.RequestURI(),
		RemoteAddr: "192.0.2.1:1234", ContentLength: int64(len(req.body)), Body: http.NoBody,
		TLS: &tls.ConnectionState{Version: tls.VersionTLS13, HandshakeComplete: true, ServerName: req.url.Hostname()},
	}).WithContext(ctx)
	if len(req.body) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(req.body))
	}
	if req.cookies {
		for _, c := range b.jar.Cookies(req.url) {
			r.AddCookie(c)
		}
	}
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				err = errAborted
				return
			}
			err = &panicError{v, debug.Stack()}
			return
		}
		w.finish()
	}()
	b.app.ServeHTTP(w, r)
	return nil
}

// responseWriter hands a handler's response to an answer. It holds back
// redirects that the browser follows.
type responseWriter struct {
	b          *browser
	req        request
	out        answer
	redirected bool

	mu     sync.Mutex
	header http.Header
	status int
	buf    []byte
	told   bool
	next   *url.URL
	done   bool
}

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) WriteHeader(status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeHeader(status)
}

func (w *responseWriter) writeHeader(status int) {
	if w.status != 0 || status >= 100 && status < 200 {
		return
	}
	w.status = status
	// Changes to the header after this point are not sent.
	w.header = w.header.Clone()
	if w.req.cookies {
		if cookies := (&http.Response{Header: w.header}).Cookies(); len(cookies) > 0 {
			w.b.setCookies(w.req.url, cookies)
		}
	}
	if location := w.header.Get("Location"); location != "" && w.req.redirect != "manual" {
		switch status {
		case 301, 302, 303, 307, 308:
			if u, err := w.req.url.Parse(location); err == nil {
				w.next = u
			}
		}
	}
}

func (w *responseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeHeader(http.StatusOK)
	if w.done || w.next != nil || w.req.method == http.MethodHead {
		return len(p), nil
	}
	if w.status == http.StatusNoContent || w.status == http.StatusNotModified {
		return 0, http.ErrBodyNotAllowed
	}
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *responseWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *responseWriter) Flush() { _ = w.FlushError() }

func (w *responseWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeHeader(http.StatusOK)
	w.send()
	return nil
}

// Deadlines have no meaning here; http.ResponseController looks for these.
func (w *responseWriter) SetReadDeadline(time.Time) error  { return nil }
func (w *responseWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *responseWriter) EnableFullDuplex() error          { return nil }

func (w *responseWriter) send() {
	if w.done || w.next != nil {
		return
	}
	if !w.told {
		w.told = true
		if w.header.Get("Content-Type") == "" && len(w.buf) > 0 {
			w.header.Set("Content-Type", http.DetectContentType(w.buf))
		}
		w.out.head(w.req.url, w.redirected, w.status, w.header)
	}
	if len(w.buf) > 0 {
		w.out.data(w.buf)
		w.buf = nil
	}
}

func (w *responseWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeHeader(http.StatusOK)
	w.send()
	w.done = true
}

// response is a complete answer.
type response struct {
	url        *url.URL
	redirected bool
	status     int
	header     http.Header
	body       []byte
}

type collector struct {
	response
	err  error
	done chan struct{}
}

func (c *collector) head(u *url.URL, redirected bool, status int, header http.Header) {
	c.url, c.redirected, c.status, c.header = u, redirected, status, header
}
func (c *collector) data(p []byte) { c.body = append(c.body, p...) }
func (c *collector) end(err error) { c.err = err; close(c.done) }

// get sends req and waits for the whole response.
func (b *browser) get(req request) (*response, error) {
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	c := &collector{done: make(chan struct{})}
	b.running.Go(func() { b.serve(ctx, req, c) })
	timeout := time.NewTimer(patience)
	defer timeout.Stop()
	select {
	case <-c.done:
		if c.err != nil {
			return nil, fmt.Errorf("%s %s: %w", req.method, req.url.RequestURI(), c.err)
		}
		return &c.response, nil
	case <-timeout.C:
		return nil, fmt.Errorf("%s %s did not finish within %v", req.method, req.url.RequestURI(), patience)
	}
}

// subresource asks for a script or stylesheet the way a page does.
func (b *browser) subresource(rawURL, dest string) (*response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	res, err := b.get(request{method: http.MethodGet, url: u, cookies: true, header: b.headers(dest, "no-cors", "same-origin", "*/*")})
	if err == nil && res.status != http.StatusOK {
		err = fmt.Errorf("GET %s answered %d", u.RequestURI(), res.status)
	}
	return res, err
}

func (b *browser) headers(dest, mode, site, accept string) http.Header {
	h := http.Header{
		"User-Agent": {userAgent}, "Accept": {accept}, "Accept-Language": {"en-US,en;q=0.9"},
		"Sec-Fetch-Dest": {dest}, "Sec-Fetch-Mode": {mode}, "Sec-Fetch-Site": {site},
	}
	if b.page != nil && site != "none" && !strings.Contains(b.page.header.Get("Referrer-Policy"), "no-referrer") {
		u := *b.url
		u.Fragment, u.RawFragment = "", ""
		h.Set("Referer", u.String())
	}
	for name, values := range b.extra {
		h[name] = slices.Clone(values)
	}
	return h
}

func (b *browser) setCookies(u *url.URL, cookies []*http.Cookie) {
	b.jar.SetCookies(u, cookies)
	b.cookieMu.Lock()
	defer b.cookieMu.Unlock()
	for _, c := range cookies {
		b.httpOnly[c.Name] = c.HttpOnly
	}
}

// scriptCookies is document.cookie.
func (b *browser) scriptCookies() string {
	b.cookieMu.Lock()
	defer b.cookieMu.Unlock()
	var out []string
	for _, c := range b.jar.Cookies(b.url) {
		if !b.httpOnly[c.Name] {
			out = append(out, c.Name+"="+c.Value)
		}
	}
	return strings.Join(out, "; ")
}
