<p align="center"><img src="assets/logo.svg" width="112" alt="Weftwood logo"></p>

<h1 align="center">Weftwood</h1>

<p align="center"><b>Go on the server, signals in the browser, one fabric.</b></p>

Weftwood is an experimental web UI framework for Go developers. Components feel like React
(props, state, JSX-like markup), but they compile to **Go that renders HTML** on the server and
**a tiny bit of JavaScript** only where the page is interactive. It is built on web standards and
needs no Node.js to build or run.

> **Status: early and experimental.** The browser runtime, Go rendering helpers and bundler work
> today. The component compiler (`.weft` files) is the next milestone. APIs will change.

## Why

- **Go-speed rendering.** Server HTML comes from plain Go functions (~12 µs for a 200-item page in
  our tests), not a JavaScript engine.
- **Tiny client.** The standalone runtime is 2,385 bytes minified and gzipped. Static parts of a page ship zero JS.
- **One binary.** esbuild runs in-process, so `go build` gives you the whole app.
- **Safety by construction.** Only explicit public types reach the browser; output is escaped.
- **Real look and feel.** Tailwind v4 works as-is (standalone binary, no Node), and accessible
  widgets build on native HTML and Zag.js.

## Try it

```sh
go run ./examples/todos
# open http://localhost:8080
```

Go renders the whole page. The counter and todo list are *islands* the runtime activates in place.
The second counter stays inert until you click it, and that first click is not lost.

The workbench is a Team tasks page with a progressively enhanced create form, a compiled
`.weft` task board, and a Zag.js assignee combobox. Once its pinned npm packages are installed,
Go bundles the browser code at startup. The initial page loads **5,548 gzip bytes**
of JavaScript. The assignee combobox loads **35,676 gzip bytes** on first
interaction, using the native input and datalist until it activates. [Size measurements](docs/design.md#what-the-first-real-screen-proved).

```sh
cd examples/workbench && npm ci && cd ../.. && go run ./examples/workbench
# open http://localhost:8080
```

Run the HTTP and Chrome end-to-end tests with
`go test ./examples/workbench/ -run E2E -v` after installing the packages. Set `CHROME_PATH`
if Chrome is installed outside its usual locations.

Bundle your own browser code with the embedded runtime:

```sh
go run ./cmd/weft bundle -minify -o app.js path/to/entry.js
```

## Layout

| Path | What |
| --- | --- |
| `client/` | Browser runtime ("bark"): signals, islands, keyed lists. JS, tested with `node --test`. |
| `render/` | Go helpers compiled components use to write HTML and islands. |
| `bundle/` | In-process esbuild bundling with the embedded runtime. |
| `cmd/weft/` | The `weft` CLI. |
| `examples/todos/` | First end-to-end example. |
| `examples/workbench/` | Team tasks with native form fallback and Chrome coverage. |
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
