# Development with weft dev

Run from the repository root and open `http://127.0.0.1:3000`.

```sh
go run ./cmd/weft dev ./examples/counter-weft
```

With `weft` installed, use `weft dev [-addr 127.0.0.1:3000] [app dir]`.
The app directory defaults to the working directory. It must contain a
`weft.json` and a buildable Go main package. The usual build inputs, including
any installed JavaScript dependencies and the Tailwind standalone CLI, apply.

The optional `dev` block describes how to pass the child its loopback address.
Every occurrence of `{addr}` is replaced in the corresponding argument. The
arguments are passed directly to the executable.

```json
{
  "output": "webassets",
  "js": { "main": { "path": "entry.js" } },
  "css": { "style": { "path": "app.css", "tailwind": true } },
  "dev": { "args": ["-addr", "{addr}"] }
}
```

The example `dev.args` is also the default. Use a single argument such as
`"-listen={addr}"` if the app uses a different flag. Keep serving assets
through the generated `webassets.Build.Mount(mux)` handler. Resolve entry URLs
with `Build.URL` and `Build.Preloads` during page rendering.

Emails the app sends with the `mail` package appear at `/__weft/mail` and are
not delivered. See the [mail guide](mail.md#development-inbox).

The terminal shows what the app prints, and a line for each request that takes
longer than 200 ms, with the parts that took longest. The browser's developer
tools show the parts of every request. See
[why a page is slow](routing.md#why-a-page-is-slow).

`WEFT_DEV=1` tells the app that it runs under `weft dev`. Allow settings that are
not safe in production only then.

The app gets the address it is reached at in `WEFT_BASE_URL`, for links in
emails, unless the variable is already set.

It also gets a key for [sessions](auth.md#key-management-and-rotation) in
`WEFT_SESSION_KEYS`, unless that is set. The key stays the same while `weft dev` runs, so
an app that reads it keeps you signed in when a Go edit starts it again. The next
`weft dev` makes another key. To stay signed in then too, set your own. Users that the app
keeps only in memory, as [examples/auth](../examples/auth) does, are gone at each start.

## Edits and rebuilds

The source watcher scans the app directory every 35 ms and groups changes with
a 15 ms debounce. Large trees back off: after a scan that took `d`, the next
waits at least `8×d`, so idle scanning stays near a ninth of one core (a
synthetic 10,000-file tree scans in ~24 ms on an M-series Mac and is polled
every ~190 ms). It checks size and modification time before hashing a file.
Hidden paths, `node_modules`, vendor directories, the configured output
directory, and generated `_weft.go` and `_weft.client.ts` files are excluded.

| Edit | Dev action |
| --- | --- |
| `.weft` | Regenerate the affected packages. If only markup around the same Go code changed, publish a new literal snapshot, update assets if needed, and reload without rebuilding Go. Otherwise rebundle JS if needed, build and swap Go, then reload. |
| Go source or module files | Refresh generated components in the affected packages, since they can refer to package Go types. Build and swap Go, then reload. |
| HTML and SQL | Build and swap Go to cover templates and [migrations](database.md) embedded into the app, then reload. |
| JavaScript or TypeScript, files that scripts import, and npm lock files | Rebuild the JS bundle incrementally and reload the page. |
| CSS | Swap matching stylesheet URLs in the open page. Tailwind has its own watcher and can publish before the source watcher polls. |
| Anything in `public/` | Publish the new file and reload the page. |
| `weft.json` | Reread configuration, regenerate components and assets, and build and swap Go. |

When a file is added, renamed, or removed in the
[file-based routes tree](routing.md), dev regenerates the complete route
table and its browser entries. The next Go child serves the updated routes.

### Island state

An edit that reloads the page keeps the state of its islands: the count, the open
tab or the half-filled wizard you were testing is still there after you change the
island's markup, its script, or Go code. Just before the reload, dev saves every
`state` that differs from its initial value in the tab's `sessionStorage`. Each
island gets it back when it activates.

- Reload the page yourself to start from the initial state.
- If the initial value changed, because you edited it or the server sent other
  data, the new value wins. A renamed `state` starts from its initial value.
- Copies of an island are told apart by their `id`, or else by their position on
  the page.
- Only `state` is kept. Variables in the script, values that JSON cannot hold, and
  text in fields that no `state` follows start again.

This is part of the scripts that dev serves. The output package has the same bytes
as after `weft build`.

### Literal fast path

Generated `*_weft.go` files emit static HTML chunks through `render.WriteStatic`
with a stable module-relative file ID and slot index. Production builds
(`!weftdev`) inline `render.WriteStatic` directly to `io.WriteString` and never
read environment variables or snapshot files. Under `-tags weftdev`, the child
reads live literal overrides from a per-build snapshot file (`WEFT_DEV_LITERALS`
and `WEFT_DEV_LITERALS_BUILD`) stored in an `atomic.Pointer` and falls back to
the compiled literal.

After each successful Go build, `weft dev` records a skeleton hash for every
compiled `.weft` file: its generated Go tokens, without the strings of the
`WriteStatic` calls and the line numbers. If the hash stays the same, the running
program renders the new version once it gets the new strings, however much of the
markup changed. On a batch containing only in-place edits to existing `.weft` files,
`weft dev` still writes the updated `*_weft.go` files (keeping `weft gen -check`
clean) and checks every skeleton hash:

- **Fast path (no Go build or child restart):** text, attributes, and structure
  around the same Go code: new elements, wrappers, other tags, elements without
  `{expr}` that move or go away. Literal URLs are captured after `render.SafeURL`
  and HTML escaping. In islands, handlers can change too. The JS bundle is rebuilt
  only if the browser code changes. Tailwind watch continues scanning `.weft` files
  and publishes CSS updates when classes change.
- **Full Go rebuild fallback:** any Go code, import, prop, or type change; a new,
  removed, or moved `{expr}`, `if`, `for`, or component call; markup where there was
  none between two of them; island state; adding, removing, or renaming `.weft` or
  route files; or any error publishing the literal snapshot.

Until the next Go build, line numbers in Go errors are those of the last one.

Before sending the SSE `reload` event, the proxy briefly pauses new requests and
lets in-flight requests on the active child drain while atomically replacing the
per-build snapshot file, so the reloaded page always sees the new literals and
no single request observes a torn read across files.

The build uses `go build -tags weftdev -ldflags="-s -w" -buildvcs=false` with
`GOGC=off` set only on the `go build` subprocess. A
`weftdev` binary reads assets from disk, so the Go build runs in parallel with
any asset rebuild once the generated asset package exists. Publication waits
for Go to finish reading the package. On Unix, two alternating paths in a temporary directory hold the binaries. The proxy
keeps forwarding to the current child during compilation and switches after
the new child accepts a TCP connection. The ready check times out after 8 s.
Existing requests have up to 5 s to drain on the retiring child, including
requests with bodies. The parent then sends SIGTERM, waits up to 750 ms, and
sends SIGKILL if needed. On Unix it signals the process group, including
descendants. Ctrl-C and SIGTERM close the server and reap the children.

Requests arriving while a build is running and no child is ready, as during
startup or a rebuild after a crash, wait up to 30 s for a ready child. When
the app has failed and no build is running, requests get an HTTP 503
immediately instead of waiting for the next edit. Browser navigations receive
a page that displays the diagnostics and reloads when the app is ready.
A failed build leaves the previous child serving and reports its diagnostics
in the browser. The next edit retries pending changes. If the active child
exits, its stderr tail appears in the overlay. A crash can interrupt
requests already in flight. The proxy handles retryable connection failures
for bodyless GET and HEAD requests before a response starts.

## Assets and browser updates

Dev and production share esbuild options, content hashes, compression and
manifest generation. Dev keeps an esbuild context for the current JS entry
set and replaces it when an entry is added, removed or changes path. Both
CLI commands currently minify JS. With the same settings, incremental and
cold esbuild builds produce identical files, URLs and preloads, including
when minification is disabled through the bundle API.

Dev runs one pinned Tailwind `--watch` process per distinct Tailwind input.
Tailwind scans eligible content, including classes added to `.weft`, Go and
TypeScript files covered by its source configuration. Changes to its output
publish a stylesheet swap. Dev displays build diagnostics in the overlay and
keeps the previous stylesheet while a CSS build fails. If the process exits
unexpectedly, dev displays the error and uses one-shot builds for that input
until the CSS configuration changes or dev restarts.

Tailwind's incremental watcher keeps utilities after their source classes
are removed. When edits have been quiet for one second, dev runs a one-shot
Tailwind build in the background and compares it with the watch output. If
they differ, dev restarts the watcher and publishes the fresh CSS, so the
output package stays current for `weft build -check`. The extra build is off
the edit path, and a removed utility lingers for about a second.

The dev server publishes the generated bytes to a private
temporary directory. Each Go child has its own atomically replaced manifest,
while hashed asset files are shared across children and kept for the session.
This keeps assets reachable for in-flight responses and pages still using
older URLs, including lazy island imports. The generated `weftdev` file reads
this tree through `os.DirFS` using `WEFT_DEV_ASSETS` and `WEFT_DEV_MANIFEST`.
Production builds select the embedded file at compile time.

The proxy requests identity encoding and inserts the same-origin dev module
into HTML responses before the closing head tag. If short HTML has no closing
head tag, the module is appended. Scanning is bounded to 64 KiB. Once the
head is found, the rest of the response streams. HEAD, 304, partial content,
and non-HTML responses pass through. HTML with a head beyond the scan limit
or an upstream encoding other than identity also passes through.

The module listens on `/__weft/events` for page reloads, stylesheet swaps,
errors, and recovery. An HTML revision and a short event history allow it to
catch changes that occurred before the stream connected. On disconnect it
reconnects with backoff. The overlay also shows errors from islands, such as a
[shader](shaders.md) that does not compile. When the dev server restarts at the same address, the
first ready app triggers a reload. CSS updates target existing stylesheet
links by their manifest URL and preserve the current document.

## Security and scope

The proxy listens on loopback by default and checks the request authority
before forwarding or exposing dev endpoints. It accepts `localhost`,
`127.0.0.1`, and `[::1]` with the listening port. To use a custom development
hostname, add it with `-host preview.local`. The flag accepts repeated or
comma-separated names, with the port checked against the listener. Dev
endpoints are served by the proxy. An ordinary app build uses embedded assets
and has no dev endpoints.

The browser module is an external same-origin script. Its overlay lives in a
Shadow DOM, uses a constructable stylesheet, and writes build logs and source
diagnostics via `textContent`. It works with the examples' `script-src 'self'`
and `style-src 'self'` policies.

The parent chooses and releases a loopback port before launching a child,
because the app accepts an address argument. Another process could claim that
port in the gap. Requests that continue beyond the drain deadline can be
interrupted. On Unix, Ctrl-C and SIGTERM also cancel and reap the Tailwind
process groups. If `weft dev` is killed with SIGKILL there, the app child
can keep running until stopped by hand. Tailwind also monitors its stdin
pipe for parent exit.
On Windows, Ctrl-C goes to `weft dev`, which then ends the app and Tailwind
directly, without a signal that they can handle. All programs that `weft dev`
starts, and those that they start, belong to a job object, so Windows ends them
when `weft dev` ends for any reason, also when it is killed. Executables have
unique names there so a running file can stay open. The watcher covers the app subtree and the listed source types.
States owned by the app reset when it restarts. [Island state](#island-state)
survives reloads after edits and resets on navigation. CSS hot swap covers manifest-backed stylesheet links.

## Measured edit latency

Apple M4, macOS 27.2.1 (darwin/arm64), Go 1.26.0, and Chrome 158.0.8127.108.
The Chrome suite runs the CLI against a temporary copy of counter-weft with
Tailwind enabled. Each sample starts immediately before writing the source
file and ends when Chrome observes the updated DOM, JavaScript value, or
computed style. The test polls Chrome every 10 ms. Each edit type has five
samples per run and fifteen across three runs. Startup is outside the samples.
The baseline is commit `3e1be70`. The p90 values use nearest rank.

| Source edit | Samples per version | Before median (ms) | After median (ms) | Before p90 (ms) | After p90 (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Tailwind CSS | 15 | 130.7 | 90.4 | 141.5 | 91.4 |
| JavaScript | 15 | 129.0 | 64.2 | 138.8 | 87.3 |
| `.weft` | 15 | 690.0 | 609.0 | 732.6 | 663.3 |
| Go | 15 | 665.5 | 607.7 | 786.6 | 917.8 |

Go edits had a lower median and a higher p90. The slowest Go sample rose
from 840.1 ms to 1,572.8 ms. These were wall-clock measurements on a shared
machine, and the cause of the slow samples was unverified. A second run on
an otherwise idle machine, also 15 samples each, measured CSS 130.5 → 71.8 ms
and JavaScript 134.3 → 64.2 ms. Go medians were unchanged at 654.5 → 659.5 ms,
and `.weft` medians were 671.4 → 667.4 ms. The Go p90 rose from 694.4 to 803.4 ms
and the `.weft` p90 from 807.0 to 860.4 ms, so a small tail regression for
Go and `.weft` edits is likely real.

Earlier pipeline timers measured about 70 ms for source polling and
debouncing, 200 ms for `go build`, and 370 ms for the first launch of a
newly written Go binary. macOS checks a newly written executable before
launch. A second launch of the same binary took about 8 ms.

The cached 84 MB Tailwind binary is only chmodded if it needs executable
permissions. Changing its mode can add about 450 ms of macOS first-launch
checks. The cached binary's verified hash is memoized for the process while
its file identity, size and modification time stay the same. Watch mode
also avoids another Tailwind process launch for each edit.

Reproduce from the repository root.

```sh
CHROME_PATH='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
  go test ./internal/dev -run '^TestE2EChromeDev$' -v -count=3
```

### Go and template latency

Measured on an M-series Mac with Chrome on `examples/notes`, 30 timed saves
per source type after three warm-up saves, alternating builds (p50 / p90,
ms). Each sample includes the first launch of the newly linked binary.

| Watcher | Go | `.weft` |
| --- | ---: | ---: |
| 65 ms poll, 30 ms debounce (run 1) | 620 / 670 | 672 / 1075 |
| 35 ms poll, 15 ms debounce (run 1) | 597 / 690 | 644 / 821 |
| 65 ms poll, 30 ms debounce (run 2) | 618 / 731 | 681 / 846 |
| 35 ms poll, 15 ms debounce (run 2) | 604 / 838 | 701 / 872 |

The shorter poll and debounce reliably take ~15–25 ms off the median Go
save, about what the shorter detection window predicts. The p90 is
dominated by `go build` and the new child's first accept on macOS and
varies by more than 100 ms between runs of the same binary, so it does not
show a difference. Pausing the Tailwind watcher or disabling its settle
check did not change the p90 beyond that noise either.

### Literal fast-path latency

Measured on the same `examples/notes` harness (`TestDevEditLatency`, 30 timed
saves after 3 warm-ups, Tailwind enabled, darwin/arm64, Go 1.26.0) comparing a
text-only `.weft` edit (`app/page.weft`) before and after the literal fast path
(p50 / p90 / max, ms):

| Build | Go edit | `.weft` text edit |
| --- | ---: | ---: |
| Before literal fast path | 595.8 / 624.0 / 661.1 | 650.5 / 819.3 / 1026.6 |
| After literal fast path | 623.1 / 848.9 / 1860.9 | 63.2 / 82.3 / 84.4 |

Text-only `.weft` edits skip both `go build` and the child restart, dropping
median latency from 650.5 ms to 63.2 ms (p90 from 819.3 ms to 82.3 ms). On
`examples/counter-weft` (`TestE2EChromeDev`, 5 samples), text-only `.weft`
edits measured a 36.1 ms median.

To rerun, build a `weft` binary and point the opt-in harness at it:

```sh
go build -o /tmp/weft-bench ./cmd/weft
CHROME_PATH='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
  WEFT_DEV_LATENCY_CLI=/tmp/weft-bench \
  go test ./internal/dev -run '^TestDevEditLatency$' -v -count=1
```

`WEFT_DEV_LATENCY_APP` selects `notes` (default), `workbench` or
`counter-weft`. With `counter-weft`, `WEFT_DEV_LATENCY_HOT_PATHS=1` also
measures CSS swaps and JS reloads. `WEFT_DEV_LATENCY_LOG` writes a trace.
