<p align="center"><img src="assets/logo.svg" width="112" alt="Weftwood logo"></p>

<h1 align="center">Weftwood</h1>

<p align="center"><b>Go on the server, signals in the browser, one fabric.</b></p>

Weftwood is an experimental web UI framework for Go developers. Components feel like React
(props, state, JSX-like markup), but they compile to **Go that renders HTML** on the server and
**a tiny bit of JavaScript** only where the page is interactive. It is built on web standards and
needs no Node.js to build or run.

> **Status: early and experimental.** The browser runtime, Go rendering helpers and bundler work
> today, along with the component compiler and embedded asset builds. APIs will change.

## Why

- **Go-speed rendering.** Server HTML comes from plain Go functions (~12 µs for a 200-item page in
  our tests), not a JavaScript engine.
- **Tiny client.** The standalone runtime is 2,385 bytes minified and gzipped. Static parts of a page ship zero JS.
- **One binary.** `weft build` generates embedded assets. `go build` packages the whole app with standard-library Go dependencies.
- **Safety by construction.** Only explicit public types reach the browser; output is escaped.
- **Real look and feel.** Tailwind v4 works as-is (standalone binary, no Node), and accessible
  widgets build on native HTML with small, dependency-free enhancements.

## Try it

```sh
go run ./examples/todos
# open http://localhost:8080
```

Go renders the whole page. The counter and todo list are *islands* the runtime activates in place.
The second counter stays inert until you click it, and that first click is not lost.

The workbench is a Team tasks page with a progressively enhanced create form, a compiled
`.weft` task board, and a native-first assignee combobox. It transfers **5,641 gzip bytes**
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
| `mail/` | Emails from `.weft` components, sent by SMTP. |
| `assets/` | Standard-library HTTP handler and embedded manifest. |
| `bundle/` | Build-time esbuild bundling with the embedded runtime. |
| `route/` | File-based routes, typed forms, uploads, caching and compression. |
| `serve/` | Production server: timeouts, health probes, graceful shutdown. |
| `session/`, `password/` | Encrypted cookie sessions and password hashing. |
| `mail/` | Emails as components, sent over SMTP. |
| `jobs/` | Background jobs and schedules, stored in the app's PostgreSQL or SQLite database. |
| `cmd/weft/` | The `weft` CLI. |
| `examples/todos/` | First end-to-end example. |
| `examples/workbench/` | Team tasks with native form fallback and Chrome coverage. |
| `examples/ui-gallery/` | Copy-in UI kit components in light and dark. |
| `docs/` | Design notes and the research behind them. |

## Where it's going

A component will look roughly like this (syntax not final):

```go
component Counter(start int) {
    count := signal(start)

    <button on:click={count++}>+</button> <output>{count}</output>
}
```

See [Spec v0](docs/spec.md) for the current runtime contract,
[design notes](docs/design.md) for the roadmap, and [research](docs/research) for the experiments.

## Contributing

Ideas, issues and PRs are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
