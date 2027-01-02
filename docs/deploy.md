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
        OnShutdown: func(ctx context.Context) error {
            return errors.Join(queue.Stop(ctx), db.Close()) // see jobs.md
        },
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

## Access logs and request IDs

With `AccessLog: true` in `serve.Options`, the `Logger` gets one `http request` record for
each request, with `method`, `path`, `status`, `bytes`, `duration`, `request_id` and
`remote`, the address of the client or proxy:

- Status 5xx and panics have the level `Error`, 4xx has `Warn`, and the rest `Info`.
- `LivePath` and `ReadyPath` are not logged.
- Query strings are not logged, since they can hold tokens. The path is, so a token in an
  address such as `/reset/{token}` ends up in the log. Put it in the query string instead.
- `aborted=true` marks a response that the handler broke off with `http.ErrAbortHandler`.
  Its status is 0 if nothing was sent.

To find the other messages of a request, add `serve.RequestID(ctx)` to your own records. The
response has the same ID in `X-Request-Id`. If a proxy in front of the app sets this header,
`TrustRequestID: true` takes over its ID.

## Compression

Pages of at least 1,400 bytes are gzipped when the browser accepts it. Smaller
pages fit in one packet either way. Assets are compressed ahead of time by
`weft build`.

Compressing a page takes longer than rendering it. When a page comes out exactly
the same as before, as it does for most visitors of a public page, the app sends the
compressed copy it already has. It keeps up to 4 MiB of these in memory, never a page
with `no-store`.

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

## Early Hints

With `EarlyHints: true` in `route.Options`, browsers can fetch the stylesheets and scripts of a
page while its loaders still wait for the database. The app sends their addresses first, in a
response with status 103, and the page after it. Turn it on if loaders are slow and the proxy in
front of the app passes 103 on to browsers, which use it over HTTP/2 and HTTP/3.

- A 103 has only `Link` headers. Cookies and all others come with the page.
- Requests that do not need it get none: enhanced navigation, a page that the browser has
  already (`If-None-Match`), forms, `HEAD`, HTTP/1.0, `route.weft` and addresses without a page.
- Middleware of your own that wraps the `http.ResponseWriter` has to pass the 103 on and wait for
  the real status. `http.TimeoutHandler` does not: behind it, error pages and redirects
  would have status 200.

## Pages that are open during a deploy

Asset file names contain a content hash, so a new build has new names. A page
opened before a deploy still asks for the old ones when an island loads its
code on first use. Without the old files that island stays inactive until the
page is reloaded.

`weft retain` copies the files of the live build into the generated asset
package, and later builds embed them next to their own:

```sh
weft build && go build -o app . && ./deploy.sh   # your deploy step
weft retain                                      # then keep what is now live
```

Commit the result with the rest of the generated package. The last 3 builds
are kept, which `-keep` changes, and files they share are stored once. `-keep
0` removes them all. Retaining does not change the build ID or the current
file names, and `weft build -check` covers the retained files too.

Run it while the generated package still matches what is live, before the next
`weft build` or `weft dev`. When a CI job builds each release, point `-from`
at the live version instead. Nothing needs to be committed back if the job
saves its generated package for next time:

```sh
weft build
weft retain -from path/to/live/webassets   # saved by the previous release
go build -o app .
```

With [enhanced navigation](navigation.md), an open page switches to the new
build by itself at the next link, because the build ID differs.

### Rolling deploys

While old and new servers run side by side, a new page can ask an old server
for a new file and get a 404. The page then has no styles, or its buttons do
nothing. `weft retain` cannot help, because the old server has never seen that
file. Use one of these:

- let the servers share their files through the app's database, as below,
- switch all traffic at once (blue-green), or
- keep each visitor on one server during the rollout (sticky sessions).

These 404s are sent with `no-store`, so a CDN does not keep them.

If all servers use one PostgreSQL 14+ or SQLite 3.35+ database, call
`rollout.Share` before the server listens:

```go
import "github.com/weftwood/weftwood/rollout"

func main() {
    db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
    if err != nil {
        log.Fatal(err)
    }
    ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
    err = rollout.Share(ctx, db, rollout.Postgres, webassets.Build)
    cancel()
    if err != nil {
        log.Print(err) // or stop here
    }
    if err := serve.Run(newHandler(db), serve.Options{Ready: db.PingContext}); err != nil {
        log.Fatal(err)
    }
}
```

Each server stores the files of its build in the database. A server that gets a
request for a file of another build reads it there. So old servers can answer
for new pages, and new servers for pages that were open before the deploy.

- **The first deploy with `Share` is not covered yet.** The servers that run
  before it do not look in the database. Use one of the other two ways once.
- **`weft retain` is not needed** once every server calls `Share`. The database
  keeps the files of the 5 builds that started last. A rollback counts as a
  start. A deploy that changes no file under `/assets/` is not another build.
  If two apps use one database, they share these 5.
- If `Share` returns an error, it has stored nothing. The app still works, but
  serves only its own files. You decide if it starts.
- A server never asks the database for its own files. It keeps up to 16 MiB of
  the files of other builds in memory.
- A request for an unknown file waits up to about a second for its 404, because
  the server first looks for new files. It does so at most once a second,
  however many requests there are.
- If the database does not answer within 3 seconds, the visitor gets a 503 that
  nobody caches. The next request tries again.
- A file can have up to 32 MiB. `Share` returns an error that names a larger one.
- `Share` creates the tables `weft_rollout_files` and `weft_rollout_builds`. If
  you use a migration tool, take the SQL from `rollout.Schema()`. `Share` then
  creates nothing.
- Open a SQLite database [as for background jobs](jobs.md#sqlite), or servers
  that start at the same moment can fail.
- Under `weft dev`, `Share` does nothing and does not use the database.
- Who can write to these tables can change the scripts of your pages. See
  [security.md](security.md#shared-files-in-the-database).

`Share` covers only the files under `/assets/`. Files in `public/` keep their
address, so each server answers with its own version. Server functions and forms
that only the new build has do not work on an old server.

With enhanced navigation, a page that comes from a server with another build is
loaded in full. During the rollout this can happen at each link, when the
answers come from old and new servers in turn. The links work, but islands in a
layout lose their state, and the server renders such a page twice.

## Checklist

- Terminate TLS at a proxy and wrap the handler in `route.TrustProxyProto`.
  See [security.md](security.md) for the headers and the trust model.
- Set `WEFT_BASE_URL` to the public address, such as `https://example.com`. Previews
  of shared links need it. See
  [link previews](routing.md#link-previews-and-search-engines).
- Set `WEFT_SESSION_KEYS`, or your equivalent, from a secret store. With
  several instances, all need the same keys. See [auth.md](auth.md).
- With `weft add auth`, set `BaseURL` to the public address and send its emails
  from [background jobs](jobs.md). Set
  `ClientIP` behind a proxy, and `Limits` with several instances, so that they
  [share their counts](ratelimit.md#several-servers).
- Build with the latest patch release of Go. Security fixes in the standard
  library reach your app only through a rebuild. `govulncheck` reports what
  applies to your binary.
- Call [`rollout.Share`](#rolling-deploys), or run `weft retain` after each
  deploy, so pages that are already open keep working through the next one.
