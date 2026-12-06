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

## Edits and rebuilds

The source watcher scans the app directory every 35 ms and groups changes with
a 15 ms debounce. It checks size and modification time before hashing a file.
Hidden paths, `node_modules`, vendor directories, the configured output
directory, and generated `_weft.go` and `_weft.client.ts` files are excluded.

| Edit | Dev action |
| --- | --- |
| `.weft` | Regenerate the affected packages. Rebundle JavaScript if generated client modules changed. Build and swap Go, then reload. |
| Go source or module files | Refresh generated components in the affected packages, since they can refer to package Go types. Build and swap Go, then reload. |
| HTML | Build and swap Go to cover templates embedded into the app, then reload. |
| JavaScript or TypeScript | Rebuild the JS bundle incrementally and reload the page. |
| CSS | Swap matching stylesheet URLs in the open page. Tailwind has its own watcher and can publish before the source watcher polls. |
| `weft.json` | Reread configuration, regenerate components and assets, and build and swap Go. |

When a file is added, renamed, or removed in the
[file-based routes tree](routing.md), dev regenerates the complete route
table and its browser entries. The next Go child serves the updated routes.

The build uses `go build -tags weftdev -ldflags=-w -buildvcs=false`. A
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
reconnects with backoff. When the dev server restarts at the same address, the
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
process groups. On platforms without Unix process groups, cleanup terminates
each process directly. If `weft dev` is killed with SIGKILL, the app child
can keep running until stopped by hand. Tailwind also monitors its stdin
pipe for parent exit.
Windows uses unique executable names so a running file
can stay open. The watcher covers the app subtree and the listed source types.
States owned by the app reset when it restarts, and page state resets on
navigation. CSS hot swap covers manifest-backed stylesheet links.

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

### Go and template latency follow-up

On the same Mac, notes p90 fell from 693 to 637 ms for Go saves and from
733 to 687 ms for template saves with the shorter source polling interval
and debounce. The watcher now scans more often while dev is idle. The
Tailwind controls did not account for the earlier 100 ms increase, and the
largest Go spikes were in compilation or waiting for the new child to
accept connections. The faster polling reduces the time before these steps.

The follow-up used 30 measured saves per source type in Chrome, after three
warm-up saves of each type. The runs alternated quick saves with saves near
the one-second Tailwind check. The cost of launching each newly linked Go
child is part of every measurement. Startup, the first CLI launch, and
Tailwind cache installation are outside the samples. Every variant used
the same executable Tailwind cache file without changing its permissions.

Notes and workbench use Tailwind only in the temporary benchmark fixtures.
The paused-watcher variant stops the process after its first successful
build, leaving the last CSS available and the settle check enabled. The
settle-off variant leaves the watcher running. The pre-watch variant uses
the dev loop from `3e1be70` with the current compiler so that the notes
fixture's forms still build.

The controls use Go source overlays in a temporary directory. Run one
variant at a time from the repository root. The test logs each save and
browser observation. The trace records the Go build, child launch,
readiness, and Tailwind activity.

```sh
benchdir=$(mktemp -d)
python3 internal/dev/latency_controls.py "$benchdir"
export CHROME_PATH='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
for variant in main watch-paused settle-off pre-watch fixed; do
  WEFT_DEV_LATENCY_CLI="$benchdir/$variant" \
    WEFT_DEV_LATENCY_LOG="$benchdir/$variant.trace" \
    go test ./internal/dev -run '^TestDevEditLatency$' -v -count=1
done
```

Set `WEFT_DEV_LATENCY_APP=workbench` for workbench after installing its npm
dependencies. Set `WEFT_DEV_LATENCY_APP=counter-weft` and
`WEFT_DEV_LATENCY_HOT_PATHS=1` to also measure Tailwind CSS swaps and JS reloads.
