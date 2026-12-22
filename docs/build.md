# Building a Weftwood app

Put a `weft.json` beside the app's Go package. Paths are relative to that
directory. Each app has a dedicated output directory named for its generated
Go package.

```json
{
  "output": "webassets",
  "js": {
    "main": {"path": "client/main.js"},
    "picker": {"path": "picker_weft.client.ts", "deferred": true}
  },
  "css": {
    "style": {"path": "app.css", "tailwind": true}
  }
}
```

- `js` names JavaScript or TypeScript entry files. The build minifies and splits
  them together as ES2020 modules. Imports of `@weftwood/runtime` resolve to a
  single runtime instance. An entry is eager by default. Set `deferred` for an
  entry loaded by an island's `data-module` URL.
- `routes` names the [file-based routes directory](routing.md). It defaults
  to an existing `app/`. Build derives the registration entries for route
  islands and a startup module from the routes tree. Routed apps may omit
  both `js` and `css`. Generated entries reserve the `weft-route-` prefix.
- `navigation` (routed apps only) bundles the [enhanced navigation](navigation.md)
  module as the startup entry. Also set `route.Options.Navigation`.
- `css` names stylesheets. The build copies a plain CSS input as-is. Set
  `tailwind` to compile a stylesheet with the standalone CLI.
- `output` names a direct child directory and Go package. Keep the directory
  dedicated to generated files. Use distinct logical names across JS and CSS,
  with ASCII letters, digits, hyphens, and underscores.

From the app directory, run `weft build`, then `go build`. From a repository
root, `weft build path/to/app` accepts one or more app directories. The command
runs `weft gen` on each app before bundling, then reports raw and precompressed
sizes. The generated package owns the complete output tree and removes obsolete
files and previously generated output directories for that app. It emits two Go
files for the same `Build` API. Production builds select `assets_gen.go`
(`!weftdev`), which embeds `manifest.json` and any generated assets under
`raw/` and `gzip/`. The `weftdev` tag selects `assets_dev_gen.go`, which reads the live
manifest and files from a directory supplied by [weft dev](dev.md).

Use `weft build -check path/to/app` in CI. It checks the generated Go,
TypeScript, manifest, and assets for byte equality and reports missing or
orphaned output. The check leaves the source tree untouched. A first check
with Tailwind enabled can populate the Tailwind cache.

`weft retain` keeps the files of earlier builds in the same package for pages
that are open during a deploy. See [deploy.md](deploy.md#pages-that-are-open-during-a-deploy).

## Serving a build

Import the generated package and use `webassets.Build.Mount(mux)` as your
HTTP handler. This routes `/assets/` requests before the mux applies URL
canonicalization. `Build.URL(name)` returns the current URL, and
`Build.Manifest()` returns a copy of all entry URLs and preload lists.

Use `Build.URL("style")` for a stylesheet link and `Build.URL("main")` for a
module script. Emit one `<link rel="modulepreload" href="…">` for each URL
returned by `Build.Preloads("main")`. Pass the names of the eager scripts for
the current page to deduplicate shared imports. These lists come from esbuild's
transitive static import graph. Dynamic imports and deferred entries are
excluded. For a deferred island, pass `Build.URL("picker")` as
`render.IslandOptions.Module`.

Routed apps can pass the asset build and stylesheet entry names in
`route.Options`. The root layout's head fragment handles links, scripts, and
modulepreloads for the selected layout and page entries.
[Notes example](../examples/notes/main.go)

The generated package and asset handler use standard-library Go packages.
esbuild belongs to the build command. The content-hashed URLs use one-year
immutable caching. The same URL serves identity or gzip according to
`Accept-Encoding`, with `Vary: Accept-Encoding` and the encoded byte length.
Gzip is produced at build time with Go's best compression. Compressible
formats include JS, CSS, SVG, HTML, JSON, text and Wasm. Formats such as PNG,
JPEG and WOFF2 stay in their original representation. The handler prefers
gzip at equal quality, honors explicit identity preference and exclusions,
and uses identity as a fallback when no supported coding is acceptable.
Brotli and zstd are follow-ups for build tooling.

## Tailwind CSS v4

With `"tailwind": true`, the build runs the official Tailwind standalone
CLI v4.3.5 with `--minify`. Supported downloads cover macOS arm64/x64,
Linux arm64/x64 with glibc or musl, and Windows x64. On Linux, `ldd --version`
identifies musl. The first use downloads the appropriate executable to
`os.UserCacheDir()/weftwood/tailwind/v4.3.5/`. The Go source pins the SHA-256
digest of each executable from the [GitHub release metadata](https://api.github.com/repos/tailwindlabs/tailwindcss/releases/tags/v4.3.5).
The build checks the bytes before installing and verifies the cached copy
before reusing it.

Set `WEFT_TAILWIND_BIN=/absolute/path/to/tailwindcss` to use a trusted local
standalone binary for offline builds or an alternate platform. Use the same
v4.3.5 executable for byte-for-byte checks. No Node.js installation is
required for Tailwind. For reproducible scanning, use explicit sources with
`@import "tailwindcss" source(none);` and `@source` directives, as in the
[counter stylesheet](../examples/counter-weft/app.css). The workbench uses
plain CSS.

## Building the examples from a fresh clone

The repository commits the examples' generated Go, TypeScript and asset
packages. A fresh checkout can run `go vet ./...`, `go build ./...`,
`go test -short ./...`, and the example servers using Go alone. Committing
the asset snapshots adds the deferred Zag bundle and its gzip variant to
the workbench tree. The built binaries can launch from any working directory
using their embedded files. The browser tests can run from the checkout
without an npm install or Tailwind download.

After editing the asset inputs, regenerate them from the repository root.

```sh
npm ci --prefix examples/workbench && go run ./cmd/weft build ./examples/todos ./examples/workbench ./examples/counter-weft ./examples/notes
```

CI installs the pinned workbench packages and runs the same build with
`-check`. The server-only `hello-weft` example uses `weft gen` and has no
asset config. See the [design notes](design.md#production-build-measurements)
for build and transfer sizes.
