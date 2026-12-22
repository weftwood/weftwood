# Running in production

A Weftwood app is one Go binary with its assets embedded. The `serve` package
runs its handler with limits on slow clients, health probes, and a shutdown
that finishes requests in progress. It uses only the standard library.

```go
import "github.com/weftwood/weftwood/serve"

func main() {
    err := serve.Run(handler, serve.Options{
        LivePath:  "/livez",
        ReadyPath: "/readyz",
        Ready:     db.PingContext,
        OnShutdown: func(context.Context) error { return db.Close() },
    })
    if err != nil {
        log.Fatal(err)
    }
}
```

With no `Addr`, the server listens on all interfaces at `$PORT` if it is set,
as most hosting platforms do, and on `127.0.0.1:8080` otherwise.

## Shutdown

On `SIGTERM` or `SIGINT` the server:

1. fails `ReadyPath` with 503 and keeps serving for `DrainDelay` (default 0),
   so a load balancer can stop sending traffic;
2. stops accepting connections and waits for requests in progress;
3. calls `OnShutdown`, then returns from `Run`.

`ShutdownTimeout` (default 25s) bounds steps 2 and 3 together. With
`OnShutdown` set, its last fifth is reserved for the hook. Requests that are
still running when time is up are cut off and `Run` returns an error. Keep
`DrainDelay + ShutdownTimeout` below the time your platform waits before it
kills the process. That is 30s by default on Kubernetes, and 10s for
`docker stop`. A second signal ends the process immediately.

Requests keep their context during shutdown, so work in progress is not
canceled. A handler that stays open, such as server-sent events, must watch
for the shutdown itself:

```go
select {
case event := <-events:
    // write it
case <-serve.Draining(r.Context()):
    return // the browser reconnects to the new version
case <-r.Context().Done():
    return
}
```

## Limits

| Option | Default | Bounds |
| --- | --- | --- |
| (fixed) | 5s | Reading the request headers |
| `ReadTimeout` | 2m | Reading a whole request, including uploads |
| `WriteTimeout` | none | Writing a response; a limit also ends streams |
| `IdleTimeout` | 2m | Unused keep-alive connections |
| `MaxHeaderBytes` | 64 KiB | Request headers |

A client that sends 32 MiB, the default upload limit, within `ReadTimeout`
needs about 2.3 Mbit/s. Raise the timeout along with `MaxUploadBytes`.

## Compression

Pages of at least 1,400 bytes are gzipped when the browser accepts it. Smaller
pages fit in one packet either way. Assets are compressed ahead of time by
`weft build`.

- Set `route.Options.DisableCompression` when a proxy or CDN in front of the
  app compresses instead, for example with Brotli.
- Add `no-transform` to one page's `Cache-Control` to leave it uncompressed:
  `route.CacheControl(r, "private, no-cache, no-transform")`.
- Middleware that reads or rewrites page HTML sees compressed bytes. Remove
  `Accept-Encoding` from the request before it reaches the router, or set
  `DisableCompression`.

Compressing a page that contains both a secret and text chosen by an attacker
can leak the secret through the response size (the BREACH attack). Weftwood
pages carry no CSRF token, the usual target, because
`http.NewCrossOriginProtection` checks request headers. If a page prints an
API key next to a value from the URL, use `no-transform` for that page.

## Checklist

- Terminate TLS at a proxy and wrap the handler in `route.TrustProxyProto`.
  See [security.md](security.md) for the headers and the trust model.
- Set `WEFT_SESSION_KEYS`, or your equivalent, from a secret store. With
  several instances, all need the same keys. See [auth.md](auth.md).
- The rate limiter from `weft add auth` keeps its counts in one process.
- Build with the latest patch release of Go. Security fixes in the standard
  library reach your app only through a rebuild. `govulncheck` reports what
  applies to your binary.
- A deploy removes the previous build's asset files. A page opened before the
  deploy keeps working, but an island that loads its code on first use needs a
  page reload.
