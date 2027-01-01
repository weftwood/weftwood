# Building a Weftwood app

`weft new shop` creates an app with everything below set up. To add Weftwood to
an existing program, put a `weft.json` beside the app's Go package. Paths are relative to that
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
- Scripts can import npm packages, CSS, images, fonts and workers. See
  [npm packages](packages.md). `Build.Resolve` returns the imported CSS of the
  scripts a page uses, and routed pages link it by themselves.
- `css` names stylesheets. The build copies a plain CSS input as-is. Set
  `tailwind` to compile a stylesheet with the standalone CLI.
- `typescript` lets `weft check` and the editor find
  [type errors in islands](compiler.md#type-checking). It does not change the build.
- `budget` limits the JavaScript of each page. See
  [a budget for JavaScript](#a-budget-for-javascript).
- `output` names a direct child directory and Go package. Keep the directory
  dedicated to generated files. Use distinct logical names across JS and CSS,
  with ASCII letters, digits, hyphens, and underscores.

From the app directory, run `weft build`, then `go build`. From a repository
root, `weft build path/to/app` accepts one or more app directories. The command
runs `weft gen` on each app before bundling, then reports raw and precompressed
sizes. The generated package owns the complete output tree and removes obsolete
files and previously generated output directories for that app. It emits two Go
files for the same `Build` API. Production builds select `assets_gen.go`
(`!weftdev`), which embeds `manifest.json`, any generated assets under
`raw/` and `gzip/`, and the files of `public/`. The `weftdev` tag selects `assets_dev_gen.go`, which reads the live
manifest and files from a directory supplied by [weft dev](dev.md).

Use `weft build -check path/to/app` in CI. It checks the generated Go,
TypeScript, manifest, and assets for byte equality and reports missing or
orphaned output. The check leaves the source tree untouched. A first check
with Tailwind enabled can populate the Tailwind cache.

`weft retain` keeps the files of earlier builds in the same package for pages
that are open during a deploy. See [deploy.md](deploy.md#pages-that-are-open-during-a-deploy).

## A budget for JavaScript

`weft build` ends with the page that loads the most JavaScript, and
`weft build -pages` lists every page:

```
weft build: shop/webassets: 96120 B raw, 38404 B gzip variants; heaviest page /editor loads 24.1 kB of JS
    5.9 kB  /
   24.1 kB  /editor
    7.4 kB  /orders/[id]
```

To keep pages small as the app grows, set a limit in `weft.json`:

```json
{
  "output": "webassets",
  "budget": {"js": 15, "routes": {"/editor": 40}}
}
```

`js` is the limit for each page, in kB (1000 bytes) after gzip. `routes` replaces it
for single pages, named as `-pages` prints them. `0` allows no JavaScript, and `null`
lifts the limit. `weft build`, `weft build -check` and `weft test` then fail when a page
is over its budget, and show what takes the room:

```
/ loads 78.2 kB of JavaScript (gzip), over its budget of 15 kB
the largest parts, about:
   66.9 kB  chart.js
    9.8 kB  @weftwood/runtime
    1.5 kB  components/sales.weft
```

The size of a page is exactly what its HTML asks for: the islands of the page and its
layouts, the runtime, the npm packages that they import, and the navigation and
late-section scripts if it uses them.

- Eager entries under `js` in `weft.json` count for every page, since only your Go code
  knows where it uses them. Without file-based routes, the budget is for all of them
  together.
- Code that loads later does not count: islands with
  [`weft:load`](compiler.md#when-an-island-loads), `deferred` entries, `import()` and workers.
- `not-found.weft` and `error.weft` have no budget.
- `weft dev` does not check it.

## Public files

Put images, fonts, icons and files such as `robots.txt` in `public/`, beside
`weft.json`. The build copies them into the generated package, and
`webassets.Build.Mount` serves them at the root of the site: `public/logo.png`
is `/logo.png` and `public/fonts/inter.woff2` is `/fonts/inter.woff2`. There is
nothing to configure.

A plain URL such as `/logo.png` works everywhere. Browsers check it on each
visit, and get an empty 304 response while the file is unchanged. To skip the
check too, put the file's content hash in the URL:

```weft
<link rel="preload" href={webassets.Build.PublicURL("/fonts/inter.woff2")} as="font" type="font/woff2" crossorigin>
<img src={webassets.Build.PublicURL("/logo.png")} alt="Acme">
```

That gives `/logo.png?v=3f1c…`, which browsers keep for a year. The hash changes
with the file. In stylesheets the build does this for you: it rewrites
`url(/fonts/inter.woff2)` if `public/` has that file. So use `PublicURL` to
preload a font, as above, because a preload of the plain URL would download it
twice.

- The files become part of the app binary, and the generated package holds a
  second copy in the repository. Keep large videos and downloads on a file host
  or CDN.
- A public file comes before a page with the same URL. The build reports an
  error if that hides a page without parameters.
- Text formats, SVG, ICO, TTF and OTF are also stored compressed. Byte ranges
  work, so browsers can seek in audio and video.
- Everything in `public/` is visible to everyone. Names that start with a dot
  are left out, except `.well-known`, and `.go` and `.weft` files are an error.
- Names can use ASCII letters, digits and `-_.~@+`. `/assets/` is reserved.
- [`weft retain`](deploy.md#pages-that-are-open-during-a-deploy) does not keep
  old versions. A page from before a deploy gets the current file.

## Serving a build

Import the generated package and use `webassets.Build.Mount(mux)` as your
HTTP handler. This routes `/assets/` requests and [public files](#public-files) before the mux applies URL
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

### Classes that a caller can change

In `class="w-full w-40"`, the order of the two classes means nothing. The one that comes
later in the stylesheet wins, and that is not always the one you want. This happens when a
component has classes of its own and takes more from its caller. Mark its own ones with
`base:`, and a class from the caller wins:

```weft
component Bar(Class string) {
    <div class={"base:h-2 base:w-full " + Class}>{children}</div>
}
```

`<Bar />` is as wide as its parent, and `<Bar Class="w-40" />` is not. New apps have the
variant. For others, it is one line in the stylesheet, after the imports:

```css
@custom-variant base (:where(&));
```

It is plain CSS that takes [no part in the order](https://developer.mozilla.org/en-US/docs/Web/CSS/Reference/Selectors/:where),
so nothing runs in the browser or on the server. `base:` goes first, as in `base:sm:text-lg`
and `base:hover:underline`. A state such as `hover:` still counts, so
`base:hover:underline` wins over `no-underline`, but not over `hover:no-underline`. Only
Tailwind's classes are in question here: styles outside its layers, such as those of the UI
kit, win over all of them.

## Building the examples from a fresh clone

The repository commits the examples' generated Go, TypeScript and asset
packages. A fresh checkout can run `go vet ./...`, `go build ./...`,
`go test -short ./...`, and the example servers using Go alone. The built
binaries can launch from any working directory using their embedded files. The
browser tests can run from the checkout without an npm install or Tailwind
download.

After editing the asset inputs, regenerate them from the repository root.

```sh
go run ./cmd/weft build ./examples/todos ./examples/workbench ./examples/counter-weft ./examples/notes
```

CI runs the same build with `-check`. The server-only `hello-weft` example uses `weft gen` and has no
asset config. See the [design notes](design.md#production-build-measurements)
for build and transfer sizes.
