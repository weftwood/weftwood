<p align="center"><img src="assets/logo.svg" width="112" alt="Weftwood logo"></p>

<h1 align="center">Weftwood</h1>

<p align="center"><b>Go on the server, signals in the browser, one fabric.</b></p>

Weftwood is a web UI framework for Go developers. Components feel like React
(props, state, JSX-like markup), but they compile to **Go that renders HTML** on the server and
**a tiny bit of JavaScript** only where the page is interactive. It is built on web standards and
needs no Node.js to build or run.

> **Status: early.** It is tested end to end in Chrome, but no large app runs on it yet, and APIs
> will change before 1.0. The [changelog](CHANGELOG.md) lists what to update.

```go
package app

component Page() {
    <h1>Hello from Go</h1>
    <Counter Start={3} />
}

type CounterProps struct{ Start int }

island component Counter(props CounterProps) {
    state count = props.Start
    <button type="button" on:click={() => count.update(n => n + 1)}>Clicked {count} times</button>
}
```

Saved as `app/page.weft`, this is the home page. The heading is plain HTML, and only the button has
JavaScript.

## Start an app

You need Go 1.26 or newer.

```sh
go install github.com/weftwood/weftwood/cmd/weft@latest
weft new shop
cd shop
go tool weft dev
# open http://127.0.0.1:3000
```

The new app has a layout, a page with an interactive part, a form, error pages, tests, a Dockerfile
and a CI workflow. Its README explains the rest. From there:

- [Pages, forms and uploads](docs/routing.md), [streaming](docs/streaming.md),
  [live updates](docs/live.md), [components and islands](docs/compiler.md), [UI kit](docs/ui.md),
  [npm packages](docs/packages.md), [shaders](docs/shaders.md),
  [testing](docs/testing.md), [editor support](docs/editor.md)
- [Database](docs/database.md),
  [signup, login and password reset](docs/auth.md), [email](docs/mail.md),
  [background jobs](docs/jobs.md), [rate limits](docs/ratelimit.md)
- [Running in production](docs/deploy.md), [security](docs/security.md)

`weft check` reports all errors in an app, and `weft docs` prints these guides for the
installed version. New apps have an `AGENTS.md` for coding agents.

## Why

- **Go-speed rendering.** Server HTML comes from plain Go functions (~12 µs for a 200-item page in
  our tests), not a JavaScript engine.
- **Tiny client.** The standalone runtime is 2,385 bytes minified and gzipped. Static parts of a page ship zero JS.
- **One binary.** `weft build` generates embedded assets. `go build` packages the whole app with standard-library Go dependencies.
- **Safety by construction.** Only explicit public types reach the browser; output is escaped.
- **Tests in milliseconds.** `webtest` clicks, types and runs islands in Go, with no browser to
  install, and is checked against Chrome.
- **Real look and feel.** Tailwind v4 works as-is (standalone binary, no Node), and accessible
  widgets build on native HTML with small, dependency-free enhancements.

## Try the examples

```sh
go run ./examples/todos
# open http://localhost:8080
```

Go renders the whole page. The counter and todo list are *islands* the runtime activates in place.
The second counter stays inert until you click it, and that first click is not lost.

The workbench is a Team tasks page with a progressively enhanced create form, a compiled
`.weft` task board, and a native-first assignee combobox. It transfers **5,746 gzip bytes**
of eager JavaScript. The combobox loads on first interaction, using the native input
and datalist during the download. The [UI kit guide](docs/ui.md) covers installation,
themable components, and the component gallery.

```sh
go run ./examples/workbench
# open http://localhost:8080
```

The examples commit their generated assets. Run
`go test ./examples/workbench -run E2E -v` for the HTTP and Chrome tests.
Set `CHROME_PATH` if Chrome is installed outside its usual locations.

Emails are `.weft` components too. `weft dev` shows them in the browser instead of
sending them. See the [mail guide](docs/mail.md).

Use `weft build` to regenerate the embedded assets or build your own app.
The [build guide](docs/build.md) covers the configuration and Tailwind, and
[running in production](docs/deploy.md) covers the server.

Bundle your own browser code with the embedded runtime:

```sh
go run ./cmd/weft bundle -minify -o app.js path/to/entry.js
```

## Layout

| Path | What |
| --- | --- |
| `client/` | Browser runtime ("bark"): signals, islands, keyed lists. JS, tested with `node --test`. |
| `render/` | Go helpers compiled components use to write HTML and islands. |
| `assets/` | Standard-library HTTP handler and embedded manifest. |
| `bundle/` | Build-time esbuild bundling with the embedded runtime. |
| `route/` | File-based routes, typed forms, uploads, caching and compression. |
| `serve/` | Production server: timeouts, health probes, graceful shutdown. |
| `session/`, `password/`, `token/` | Encrypted cookie sessions, password hashing, and expiring links for emails. |
| `mail/` | Emails as components, sent over SMTP. |
| `jobs/` | Background jobs and schedules, stored in the app's PostgreSQL or SQLite database. |
| `query/` | Typed SQL queries, and one test that checks them all. |
| `migrate/` | Database migrations for PostgreSQL and SQLite. |
| `ratelimit/` | Limits on logins, emails and the like, in memory or shared through the database. |
| `rollout/` | Servers share their built files through the database during a rolling deploy. |
| `webtest/` | Tests of pages, forms and islands without a browser. |
| `ui/` | The UI kit and recipes that `weft add` copies. |
| `cmd/weft/` | The `weft` CLI. |
| `examples/reading-list/` | The app of the [tutorial](docs/tutorial.md), with SQLite. |
| `examples/languages/` | A small app in [English and German](docs/languages.md). |
| `examples/todos/` | First end-to-end example. |
| `examples/workbench/` | Team tasks with native form fallback and Chrome coverage. |
| `examples/ui-gallery/` | Copy-in UI kit components in light and dark. |
| `site/` | The website: the guides, search and a loom. Run it with `go run ./site`. |
| `benchmarks/` | The same page in Weftwood, Next.js, templ and `html/template`, and a program that measures them. |
| `docs/` | Design notes and the research behind them. |

## Design

See [Spec v0](docs/spec.md) for the current runtime contract,
[design notes](docs/design.md) for the reasoning, and [research](docs/research) for the experiments.

## Contributing

Ideas, issues and PRs are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md). Please report
vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes.

## License

[MIT](LICENSE)
