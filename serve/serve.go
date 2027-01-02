// Package serve runs an HTTP handler as a production server: it bounds slow
// clients, answers health probes, and finishes requests in progress before
// the process exits.
package serve

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 2 * time.Minute
	defaultIdleTimeout       = 2 * time.Minute
	defaultShutdownTimeout   = 25 * time.Second
	defaultMaxHeaderBytes    = 64 << 10
	readyTimeout             = 5 * time.Second
)

// Options configures a server. The zero value is ready for production behind
// a proxy that terminates TLS.
type Options struct {
	// Addr is the listen address. When empty, Run listens on all interfaces
	// at $PORT if that is set, and on 127.0.0.1:8080 otherwise.
	Addr string

	// LivePath answers 200 while the process runs, for example "/livez".
	// ReadyPath answers 200 while the server accepts work and 503 once it
	// starts shutting down or when Ready fails, for example "/readyz".
	// Empty paths are not served. Both bypass the handler.
	LivePath, ReadyPath string

	// Ready checks dependencies such as the database for ReadyPath. Its error
	// is logged and never sent to the client. The context expires after 5s.
	Ready func(context.Context) error

	// DrainDelay keeps serving after a stop signal while ReadyPath already
	// fails, so load balancers can stop sending traffic first.
	DrainDelay time.Duration

	// ShutdownTimeout bounds the whole shutdown after DrainDelay. Zero uses
	// 25s. Keep DrainDelay plus this below the platform's kill timeout. When
	// OnShutdown is set, the last fifth is reserved for it.
	ShutdownTimeout time.Duration

	// OnShutdown runs once after requests have finished, or if serving fails.
	// Use it to stop background workers and close the database.
	OnShutdown func(context.Context) error

	// ReadTimeout bounds reading one whole request, including an upload.
	// Zero uses 2m and a negative value disables it.
	ReadTimeout time.Duration

	// WriteTimeout bounds writing one response. Zero means no limit, because
	// a limit would also end server-sent events and long downloads.
	WriteTimeout time.Duration

	// IdleTimeout closes unused keep-alive connections. Zero uses 2m.
	// Set it above the idle timeout of a proxy in front of the app.
	IdleTimeout time.Duration

	// MaxHeaderBytes limits request headers. Zero uses 64 KiB.
	MaxHeaderBytes int

	// Logger receives lifecycle messages and net/http errors. Nil uses
	// slog.Default. Under weft dev, lifecycle messages have the debug level.
	Logger *slog.Logger

	// AccessLog writes a record to Logger for each request, except those to
	// LivePath and ReadyPath. It has the path, but not the query string. The level
	// is Error for status 5xx and panics, Warn for 4xx, and otherwise Info.
	AccessLog bool

	// TrustRequestID takes the ID of a request from its X-Request-Id header, if
	// that has up to 128 ASCII letters, digits, '.', '_', ':' and '-'. Set it only
	// behind a proxy that sets the header. Other requests get a random ID.
	TrustRequestID bool
}

type drainingKey struct{}

// Draining returns a channel that closes when the server stops accepting
// work. Long-lived handlers such as server-sent events should return when it
// closes; otherwise they hold up the shutdown until it times out. The channel
// is nil, and so never ready, for requests not served by this package.
func Draining(ctx context.Context) <-chan struct{} {
	ch, _ := ctx.Value(drainingKey{}).(chan struct{})
	return ch
}

// Run serves handler until the process receives SIGINT or SIGTERM, then shuts
// down gracefully. It returns nil after a clean shutdown. A second signal
// ends the process immediately.
func Run(handler http.Handler, opts Options) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Restore the default signal behavior as soon as the first one arrives.
	context.AfterFunc(ctx, stop)

	ln, err := net.Listen("tcp", listenAddr(opts.Addr))
	if err != nil {
		if opts.OnShutdown != nil {
			err = errors.Join(err, runOnShutdown(opts, time.Now().Add(shutdownTimeout(opts))))
		}
		return err
	}
	return Serve(ctx, ln, handler, opts)
}

func listenAddr(addr string) string {
	if addr != "" {
		return addr
	}
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return "127.0.0.1:8080"
}

func shutdownTimeout(opts Options) time.Duration {
	if opts.ShutdownTimeout > 0 {
		return opts.ShutdownTimeout
	}
	return defaultShutdownTimeout
}

// Serve is Run with a caller-supplied listener and stop condition. It shuts
// down gracefully when ctx is done, and always closes ln. Canceling ctx does
// not cancel requests in progress.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	lifecycle := slog.LevelInfo
	if os.Getenv("WEFT_DEV") == "1" {
		// weft dev starts the app anew after each change, at an address that
		// is not for people.
		lifecycle = slog.LevelDebug
	}
	draining := make(chan struct{})
	probes := &probes{next: newRequestHandler(handler, opts, logger), opts: opts, logger: logger}
	server := &http.Server{
		Handler:           probes,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       orDefault(opts.ReadTimeout, defaultReadTimeout),
		WriteTimeout:      opts.WriteTimeout,
		IdleTimeout:       orDefault(opts.IdleTimeout, defaultIdleTimeout),
		MaxHeaderBytes:    orDefault(opts.MaxHeaderBytes, defaultMaxHeaderBytes),
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.WithoutCancel(ctx), drainingKey{}, draining)
		},
	}

	served := make(chan error, 1)
	go func() { served <- server.Serve(ln) }()
	logger.Log(ctx, lifecycle, "server listening", "url", "http://"+ln.Addr().String())

	var err error
	var deadline time.Time
	select {
	case err = <-served:
		close(draining)
		_ = server.Close()
		deadline = time.Now().Add(shutdownTimeout(opts))
	case <-ctx.Done():
		probes.stopping.Store(true)
		logger.Log(ctx, lifecycle, "server shutting down", "drain_delay", opts.DrainDelay)
		if opts.DrainDelay > 0 {
			select {
			case <-time.After(opts.DrainDelay):
			case err = <-served:
			}
		}
		close(draining)
		deadline = time.Now().Add(shutdownTimeout(opts))
		err = errors.Join(err, shutdown(server, opts))
	}
	if opts.OnShutdown != nil {
		err = errors.Join(err, runOnShutdown(opts, deadline))
	}
	if err == nil {
		logger.Log(ctx, lifecycle, "server stopped")
	}
	return err
}

func shutdown(server *http.Server, opts Options) error {
	timeout := shutdownTimeout(opts)
	if opts.OnShutdown != nil {
		timeout -= timeout / 5
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
		return fmt.Errorf("serve: requests still running after %v: %w", timeout, err)
	}
	return nil
}

func runOnShutdown(opts Options, deadline time.Time) error {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	if err := opts.OnShutdown(ctx); err != nil {
		return fmt.Errorf("serve: shutdown hook: %w", err)
	}
	return nil
}

func orDefault[T int | time.Duration](value, fallback T) T {
	if value == 0 {
		return fallback
	}
	return value
}

type probes struct {
	next     http.Handler
	opts     Options
	logger   *slog.Logger
	stopping atomic.Bool
}

func (p *probes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case path == "":
	case path == p.opts.LivePath:
		answer(w, r, true)
		return
	case path == p.opts.ReadyPath:
		answer(w, r, p.ready(r.Context()))
		return
	}
	p.next.ServeHTTP(w, r)
}

func (p *probes) ready(ctx context.Context) bool {
	if p.stopping.Load() {
		return false
	}
	if p.opts.Ready == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := p.opts.Ready(ctx); err != nil {
		p.logger.Warn("server not ready", "error", err)
		return false
	}
	return true
}

func answer(w http.ResponseWriter, r *http.Request, ok bool) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	status, body := http.StatusOK, "ok\n"
	if !ok {
		status, body = http.StatusServiceUnavailable, "unavailable\n"
	}
	w.WriteHeader(status)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(body))
	}
}
