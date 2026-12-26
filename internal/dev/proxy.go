package dev

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"syscall"
	"time"
)

//go:embed browser.js
var browserModule string

const queueTimeout = 30 * time.Second

type requestState struct {
	revision string
	err      error
}

type stateKey struct{}

func newProxy(addr string) *httputil.ReverseProxy {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.DialContext = (&net.Dialer{Timeout: time.Second}).DialContext
	target := &url.URL{Scheme: "http", Host: addr}
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Host = p.In.Host
			p.SetXForwarded()
			p.Out.Header.Set("Accept-Encoding", "identity")
		},
		ModifyResponse: func(res *http.Response) error {
			state := res.Request.Context().Value(stateKey{}).(*requestState)
			return injectHTML(res, state.revision)
		},
		ErrorHandler: func(_ http.ResponseWriter, r *http.Request, err error) {
			r.Context().Value(stateKey{}).(*requestState).err = err
		},
	}
}

type devHandler struct {
	backends *backends
	events   *events
	inbox    *inbox
	port     string
	hosts    map[string]bool
}

func (h devHandler) allowedHost(authority string) bool {
	name, port, err := net.SplitHostPort(authority)
	if err != nil {
		if h.port != "80" {
			return false
		}
		name, port = authority, "80"
		if name == "[::1]" {
			name = "::1"
		} else if strings.ContainsAny(name, ":[]") {
			return false
		}
	} else if strings.HasPrefix(authority, "[") && name != "::1" {
		return false
	}
	if port != h.port {
		return false
	}
	name = strings.ToLower(name)
	switch name {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return h.hosts[name]
}

func (h devHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.IsAbs() || !h.allowedHost(r.Host) {
		http.Error(w, "Unrecognized development Host", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/__weft" || strings.HasPrefix(r.URL.Path, "/__weft/") {
		h.serveDev(w, r)
		return
	}
	h.serveApp(w, r)
}

func (h devHandler) serveDev(w http.ResponseWriter, r *http.Request) {
	if path := r.URL.Path; path == "/__weft/mail" || path == "/__weft/mail.css" || strings.HasPrefix(path, "/__weft/mail/") {
		h.inbox.ServeHTTP(w, r)
		return
	}
	switch r.URL.Path {
	case "/__weft/dev.js":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, browserModule)
	case "/__weft/events":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.events.serve(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h devHandler) serveApp(w http.ResponseWriter, r *http.Request) {
	wait, cancel := context.WithTimeout(r.Context(), queueTimeout)
	defer cancel()
	for {
		p, revision, changed, err := h.backends.acquire(wait)
		if err != nil {
			if r.Context().Err() == nil {
				h.unavailable(w, r)
			}
			return
		}
		state := &requestState{revision: revision}
		func() {
			defer h.backends.release(p)
			p.proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), stateKey{}, state)))
		}()
		if state.err == nil || r.Context().Err() != nil {
			return
		}
		// Replay only requests without a body whose methods are safe, and only
		// before an upstream response. Requests already streaming may be lost
		// if the child crashes.
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			(r.Body == nil || r.Body == http.NoBody) && retryable(p, state.err) {
			select {
			case <-changed:
				continue
			case <-wait.Done():
				if r.Context().Err() == nil {
					h.unavailable(w, r)
				}
				return
			}
		}
		http.Error(w, "Development app proxy failed", http.StatusBadGateway)
		return
	}
}

func retryable(p *child, err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (h devHandler) unavailable(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "Waiting for the development app", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Waiting for the development app</title><meta name="weft-dev-revision" content="%s">%s</head><body><h1>Waiting for the development app</h1></body></html>`, h.events.revision(), devScript)
}
