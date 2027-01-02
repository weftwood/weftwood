package serve

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type requestIDKey struct{}

// RequestID returns the ID of the request that ctx belongs to. It is "" unless
// AccessLog or TrustRequestID is set.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func validRequestID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '.', c == '_', c == ':', c == '-':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("serve: crypto/rand.Read: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// newRequestHandler gives requests an ID and logs them, if the options ask for it.
// Otherwise it returns next, so that other apps do not pay for it.
func newRequestHandler(next http.Handler, opts Options, logger *slog.Logger) http.Handler {
	if !opts.AccessLog && !opts.TrustRequestID {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := ""
		if opts.TrustRequestID {
			if h := r.Header.Get("X-Request-Id"); validRequestID(h) {
				id = h
			}
		}
		if id == "" {
			id = newRequestID()
		}
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
		if !opts.AccessLog {
			next.ServeHTTP(w, r)
			return
		}
		aw := &accessWriter{ResponseWriter: w, requestID: id}
		started := time.Now()
		completed := false
		defer func() {
			var reason any
			if !completed {
				reason = recover()
			}
			// A handler panics with this error to break the connection on purpose.
			aborted := reason == http.ErrAbortHandler
			status := aw.status
			if !aw.wroteHeader && !aborted {
				status = http.StatusInternalServerError
				if completed {
					aw.ensureRequestID()
					status = http.StatusOK
				}
			}
			level := slog.LevelInfo
			switch {
			case status >= 500, !completed && !aborted:
				level = slog.LevelError
			case status >= 400:
				level = slog.LevelWarn
			}
			attrs := []slog.Attr{
				slog.String("method", r.Method), slog.String("path", r.URL.Path),
				slog.Int("status", status), slog.Int64("bytes", aw.bytes),
				slog.Duration("duration", time.Since(started)),
				slog.String("request_id", id), slog.String("remote", remoteHost(r.RemoteAddr)),
			}
			if aborted {
				attrs = append(attrs, slog.Bool("aborted", true))
			} else if !completed {
				attrs = append(attrs, slog.Bool("panicked", true))
			}
			logger.LogAttrs(r.Context(), level, "http request", attrs...)
			if reason != nil {
				panic(reason) // net/http logs the stack and closes the connection
			}
		}()
		next.ServeHTTP(aw, r)
		completed = true
	})
}

func remoteHost(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

type accessWriter struct {
	http.ResponseWriter
	requestID   string
	wroteHeader bool
	status      int
	bytes       int64
}

func (w *accessWriter) ensureRequestID() {
	if w.requestID != "" && w.Header().Get("X-Request-Id") == "" {
		w.Header().Set("X-Request-Id", w.requestID)
	}
}

func (w *accessWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *accessWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	if code >= 100 && code <= 199 && code != http.StatusSwitchingProtocols {
		// Early Hints does not start the response; do not attach X-Request-Id here.
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wroteHeader = true
	w.status = code
	w.ensureRequestID()
	w.ResponseWriter.WriteHeader(code)
}

func (w *accessWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *accessWriter) ReadFrom(src io.Reader) (int64, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := io.Copy(w.ResponseWriter, src)
	w.bytes += n
	return n, err
}

func (w *accessWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *accessWriter) Flush() { _ = w.FlushError() }

func (w *accessWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.wroteHeader = true
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}
