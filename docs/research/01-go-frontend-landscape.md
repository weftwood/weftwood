> AI-assisted research notes kept for design history. Verify claims before relying on them; see codex-review.md for a fact-check.

# Building a Go-First Full-Stack Web Framework (React + Next.js Capabilities, Zero-Node Runtime): Research Report

**Date:** 2026-12-06  
**Scope:** Feasibility, prior art, embedded JS runtimes, bundling, RSC/Flight, Go-native alternatives, type-safety bridges, scaling architecture, and a phased build plan for a single-binary, Go-first web framework with React/Next.js-class capabilities.

> **Epistemic Hygiene Note:** Throughout this report, **Verified Facts** (backed by cited sources as of December 2026) are explicitly separated from **Analysis & Recommendations** (engineering judgment). Where exact release numbers, internal architectures, or production SSR benchmarks could not be independently verified, they are explicitly marked **unverified**.

---

## Executive Summary

Building a **single-binary, Go-first, zero-Node-at-runtime** full-stack web framework with most of Next.js's ergonomics (file-based routing, nested layouts, server loaders, SSR, form actions, head/metadata management, static asset hashing, ISR-style caching, middleware, and fast dev reload) is **very feasible in late 2026**—provided you make three disciplined scoping decisions:

1. **Skip React Server Components (RSC / Flight) and streaming `renderToReadableStream` in v1.** Implementing React's Flight wire protocol natively in Go is high-risk, tracks an undocumented/fast-moving internal protocol, and carries severe security surface (highlighted by December 2025's CVSS 10.0 RCE **CVE-2025-55182 / "React2Shell"** in Flight deserialization). Instead, adopt a **Remix / River / Inertia-style architecture**: Go route loaders + Go form/RPC actions + synchronous SSR (`renderToString`) + client hydration.
2. **Avoid `v8go` (cgo) and vanilla `goja` for React 19 SSR.** `livebud/bud` stalled in large part due to `v8go`/cgo maintenance drag and cross-compilation breakage, while vanilla `dop251/goja` lacks native `async/await` and JIT compilation. The **2025–2026 pure-Go QuickJS wave**—specifically **`fastschema/qjs`** (QuickJS-NG on `wazero` WASM, cgo-free) and **`go-quickjs/go-quickjs`** (pure-Go QuickJS-NG reimplementation with register interpreter + optional native JIT)—radically changes the cgo-free embedded JS equation. Pairing that with **Preact** (with `preact/compat`) instead of full React cuts SSR CPU cost and client bundle size dramatically, though full React `renderToString` is also viable with light polyfills (`TextEncoder`, `MessageChannel`, `process.env`).
3. **Separate runtime purity from build/dev purity.** You can achieve a **zero-Node production binary** easily by embedding `esbuild`'s Go API (`github.com/evanw/esbuild/pkg/api`) and `//go:embed`. However, `esbuild` intentionally does **not** ship stateful HMR / React Fast Refresh—only fast rebuild + browser live reload. For a solo developer building a real product on this framework, **esbuild Go API + live reload** is a great zero-Node default (with optional Vite sidecar in dev only if React Fast Refresh becomes non-negotiable).

---

## 1. Prior Art & Lessons Learned

### Verified Facts (with Sources & Activity Status)

| Project | Repository / Site | Status / Recent Activity | Core Approach | What It Got Right | What It Got Wrong / Limitations |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **River → Vorma** (formerly Hwy, by Samuel Cook / `sjc5`) | [river-now/river](https://github.com/river-now/river) · [vormadev/vorma](https://github.com/vormadev/vorma) · [vorma.dev](https://vorma.dev/) | Active (evolved from Hwy → River → Vorma; `river-now/river` hosts modular Go `/kit` middleware/utilities). Exact latest tag date: *unverified*. | Go backend + Vite frontend supporting **React, Preact, or Solid**; nested routing, parallel route loaders, typed `Link` components, end-to-end TS type safety. | Proved the **Go loaders + JS view layer** model feels like Remix/Next.js without surrendering backend ownership to Node. Multi-UI-library design (React/Preact/Solid). | Requires Node/Vite in the toolchain (`npm create vorma@latest`). Exact Vorma production SSR engine (Node vs embedded JS vs CSR fallback) is *unverified*. |
| **Bud** (`livebud/bud`) | [livebud/bud](https://github.com/livebud/bud) | **Stalled / largely inactive.** Core releases clustered 2022–Jan 2023 (`v0.2.8`); only minor bumps to ancillary repos like `livebud/npm` up to mid-2025. | "Laravel/Next.js for Go": file-based routing, DI codegen, live reload, embedded V8 (`v8go` / `livebud/js`) for Svelte/React SSR. | Showed strong developer demand for a batteries-included Go meta-framework with file-based conventions. | **Cautionary tale:** Massive scope + `v8go`/cgo maintenance burden (V8 churn, C++ toolchains, Windows/macOS cross-compile breaks) + heavy codegen/DI surface area overwhelmed a small/solo maintainer. |
| **Gonertia** (`romsar/gonertia`) | [romsar/gonertia](https://github.com/romsar/gonertia) | **Active** (`github.com/romsar/gonertia/v3` active in 2025–2026). | Zero-dependency Go server adapter for **Inertia.js** (React/Vue/Svelte). Go owns routing, auth, controllers; returns JSON page objects on XHR or HTML shell on initial load. | Dead-simple mental model; zero REST/GraphQL boilerplate; works with `net/http`, Chi, Echo, Gin; battle-tested protocol. | **Requires a separate Node.js SSR server** (`inertia.WithSSR()`, default `http://127.0.0.1:13714`) if you want SSR—breaks single-binary runtime purity. No nested layout data loaders out of the box (whole-page props unless using Inertia partial reloads). |
| **Go-SSR** (`go-react-ssr`) & fork `gotossr` | [natewong1313/go-react-ssr](https://github.com/natewong1313/go-react-ssr) · [yejune/gotossr](https://github.com/yejune/gotossr) | Original repo uses rolling `master`/CLI workflow rather than regular releases; community fork `gotossr` extends it. Exact last commit date: *unverified*. | Drop-in React SSR plugin for existing Go routers (Echo/Gin/etc.) using `esbuild` + embedded JS (`v8go` originally; QuickJS branch; `gotossr` offers build-tag selectable QuickJS or V8 `-tags=use_v8`). | Clean drop-in ergonomics, Go struct → TS prop generation, embedded `esbuild` bundling. | Not a full meta-framework (no file-based routing, nested layouts, streaming SSR, or actions); still carries cgo tradeoffs when using V8/C-QuickJS. |
| **templ** | [a-h/templ](https://github.com/a-h/templ) · [templ.guide](https://templ.guide/) | **Very active** (`v0.3.x`, e.g., `v0.3.1118` in late 2026; supports Go 1.24 `go tool`). | Compiles JSX-like `.templ` files into pure Go functions that stream HTML directly to `io.Writer`. | Compile-time type safety, zero JS runtime, extreme throughput, great IDE/LSP support, eliminates the "props chasm." | Server-only HTML generation; zero client-side component state/reactivity on its own (must pair with htmx, Datastar, Alpine, or JS islands). |
| **htmx** | [htmx.org](https://htmx.org/) | **Active:** v2.0 (June 2024); **v4.0 released Aug 28, 2026** (rewritten on `fetch()`, built-in morphing swaps, explicit attribute inheritance). | HTML attributes trigger server requests and swap returned HTML fragments into the DOM. | Tiny footprint, zero build step, pairs seamlessly with Go + `templ`. | Server round-trip latency for UI state; poor fit for rich client-side state (drag-and-drop canvases, complex multi-select tables, offline UX) and cannot use the React component ecosystem. |
| **Datastar** | [starfederation/datastar](https://github.com/starfederation/datastar) · [data-star.dev](https://data-star.dev/) · [datastar-go](https://github.com/starfederation/datastar-go) | **Active:** **v1.0.0 released April/May 2026**. | Hypermedia + fine-grained client signals (`data-*`) driven primarily over **Server-Sent Events (SSE)** pushing DOM patches and signal updates from Go. | Combines HTMX-style server DOM patching with Alpine-style reactive signals in one cohesive model; Go SSE streaming is a natural fit. | Still server-driven hypermedia; smaller ecosystem than React; complex client-only widgets still need escape hatches. |
| **go-app** | [maxence-charriere/go-app](https://github.com/maxence-charriere/go-app) | **Active** (maintained for modern Go/WASM releases). | Build PWAs entirely in Go compiled to WebAssembly, with server-side pre-rendering. | 100% Go (no JS/TS at all), built-in PWA/service-worker support. | Multi-MB Go WASM initial payload hurts cold load / mobile FCP; no React ecosystem; verbose Go struct-builder UI syntax; JS DOM interop overhead. |
| **Vecty** | [hexops/vecty](https://github.com/hexops/vecty) | **Archived / Read-only (March 2026).** | React-inspired VDOM in Go (GopherJS / WASM). | Early proof of React-like component model in Go. | Deprecated; Go WASM client-VDOM paradigm lost traction to server-first HTML (`templ`) and JS view layers. |
| **Vugu** | [vugu/vugu](https://github.com/vugu/vugu) | **Slow maintenance** (bugfixes/PRs, cleaning up `syscall/js`, race fixes). | Vue-like `.vugu` single-file components compiled to Go WASM. | Familiar SFC ergonomics for Go developers. | Experimental velocity; same Go WASM binary size and ecosystem isolation issues. |
| **gomponents** | [maragudk/gomponents](https://github.com/maragudk/gomponents) | **Stable / mature** (practically feature-complete; minor patches & `x/slices` helpers through late 2026). | Pure Go functions (`Div(Class("..."), Text("..."))`) returning `Node` rendered to `io.Writer`. | Zero codegen, zero build step, 100% standard Go refactoring/tooling. | Verbose for large marketing/UI pages; server-only (needs htmx/JS for interactivity). |
| **Next.js 16.5 (`route.go`)** | [nextjs.org](https://nextjs.org/blog) ("Native Languages in Next.js") | **Released Dec 2, 2026** (experimental). | Drop `route.go` (`net/http`, Go 1.24+) alongside `route.ts` in App Router (`experimental.goRoutes: true`, Turbopack only, compiled `CGO_ENABLED=0`), plus opt-in Go-based `next start` (`--experimental-new-server`). | Validates Go as the high-performance HTTP/API runtime alongside React; zero Go toolchain needed in production. | Still a Node.js + Turbopack + Next.js monolith; `route.go` is dynamic-only (no ISR/`generateStaticParams`); does not give you a Go-owned framework or single binary. |
| **2025–2026 Newcomers: GXR, Grit, rari** | [salihdev0/gxr](https://github.com/salihdev0/gxr) · [gritframework.dev](https://gritframework.dev/) · [rari-build/rari](https://github.com/rari-build/rari) | Active 2025–2026 projects. Exact release cadence for GXR/Grit: *unverified*. | **GXR:** Go React SSR + automatic island hydration (`"use client"`). **Grit:** Full-stack Go + Next.js/React code generator. **rari (Rust):** Rust HTTP/router + embedded V8 + native Rust RSC Flight serializer + Rolldown/Vite. | **GXR** shows islands + `"use client"` works well from Go; **rari** proves non-Node native servers can run full RSC at high throughput (self-reported 50–65× over baseline Node in microbenchmarks). | **GXR** is early/experimental; **Grit** still deploys Node/Next.js; **rari** embeds V8 in Rust (heavy binary, Rust ecosystem). |

### Analysis & Key Takeaways
- **The #1 killer of Go meta-frameworks is scope + cgo.** `livebud/bud` died on the cross of maintaining V8 via cgo *and* building a magical compiler/DI/plugin ecosystem at the same time.
- **Two clear winners emerged in Go web dev by 2026:** (1) Pure-Go server HTML (`templ` + `htmx 4.0` / `Datastar v1.0`), and (2) Go-as-backend-orchestrator with a thin JS view layer (`Vorma`, `Gonertia`, `GXR`).
- **Even Vercel validated Go's HTTP layer in Dec 2026** by shipping `route.go` and a Go-based `next start` in Next.js 16.5—confirming that letting Go own the HTTP server, routing, middleware, and APIs is structurally sound.

---

## 2. Running JS Inside Go Without Node and Without cgo

### Verified Facts

#### A. Pure-Go Interpreters: `dop251/goja` & `grafana/sobek`
- **`dop251/goja`** ([github.com/dop251/goja](https://github.com/dop251/goja)): Pure-Go ECMAScript 5.1+ interpreter with substantial ES6+ features (`class`, `BigInt`, Promises, optional chaining), **zero cgo**, effortless cross-compilation.
  - **Missing syntax:** Native `async/await` syntax parsing/execution is **not supported** (tracking issue `dop251/goja#460` remains open). Code using `async/await` must be transpiled (e.g., via `esbuild` targeting ES2015/ES2016) or rewritten to Promise chains.
  - **Event loop:** None built-in (`setTimeout`, microtask draining must be supplied by the host or `goja_nodejs/eventloop`).
  - **React SSR (`react-dom/server`):**
    - `renderToString` **can run in goja** if the React bundle is pre-bundled/transpiled (e.g., via `esbuild` to a compatible target) and minimal globals are polyfilled before evaluation:
      1. `process = { env: { NODE_ENV: 'production' } }`
      2. `TextEncoder` / `TextDecoder`
      3. `MessageChannel` (required by React 18/19's scheduler; can be shimmed with a minimal port/queue wrapper)
      4. `console`, `globalThis` / `self`, and basic timer stubs (`setTimeout` / `clearTimeout`)
    - `renderToReadableStream` / `renderToPipeableStream`: **Not practically viable in goja.** `renderToReadableStream` depends on Web Streams (`ReadableStream`, `TransformStream`, `AbortController`, async iterators) and `renderToPipeableStream` depends on Node.js `stream.Writable`; polyfilling spec-compliant Web Streams + async event loops inside goja is brittle and slow.
  - **Performance:** AST/bytecode interpreter with no JIT. Not thread-safe per VM (requires a `sync.Pool` of pre-warmed `goja.Runtime` instances). Under concurrent React SSR trees, latency can degrade significantly (general ecosystem estimates place heavy React trees at 100–200ms+ per render, though standardized 2026 React 19 SSR benchmarks for goja are *unverified*).
- **`grafana/sobek`** ([github.com/grafana/sobek](https://github.com/grafana/sobek)): Grafana's actively maintained fork of goja built for `k6`. Adds experimental ESM and internal async/yield mechanics (`resultAwait`, `AsyncContextTracker`), but explicitly ships **no built-in event loop**—embedders must still build their own async runtime glue.

#### B. cgo-Free QuickJS Options (The 2025–2026 Breakthrough)
Three distinct cgo-free QuickJS approaches now exist in Go, all supporting **ES2023+** (native `async/await`, ES modules, `Proxy`, `BigInt`, classes):

1. **`fastschema/qjs`** ([github.com/fastschema/qjs](https://github.com/fastschema/qjs)):
   - Runs **QuickJS-NG** compiled to WebAssembly inside **`wazero`** (a pure-Go, zero-cgo WebAssembly runtime with an optimizing compiler on amd64/arm64).
   - Launched around October 2025 (`v0.0.3` in Oct 2025).
   - Offers strict per-context memory ceilings and execution timeouts natively via `wazero`.
   - **Reported micro-benchmark** (`factorial(10)` × 1,000,000 iterations, from `fastschema/qjs` repo benchmarks):
     - `fastschema/qjs` (wazero/WASM): **~746 ms**
     - `goja` (pure Go): **~1,120 ms**
     - `modernc.org/quickjs` (transpiled Go): **~1,910 ms**
2. **`modernc.org/quickjs`** ([pkg.go.dev/modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs)):
   - Mechanically transpiles upstream C QuickJS to pure Go via `ccgo` (`modernc.org/libquickjs`). Actively synced with upstream QuickJS (e.g., upgraded to the June 2026 QuickJS release). Pure Go, zero cgo, though slower in raw loops than `fastschema/qjs` and `go-quickjs`.
3. **`go-quickjs/go-quickjs`** ([github.com/go-quickjs/go-quickjs](https://github.com/go-quickjs/go-quickjs)):
   - Clean-room pure-Go reimplementation of QuickJS-NG (`CGO_ENABLED=0`) using a **custom register-based interpreter** plus an **optional experimental native JIT compiler** (`linux/amd64`, `windows/amd64`, `darwin/arm64`, `linux/arm64`, falling back to interpreter on other targets).
   - Full ES2023+ support (classes, private members, async/await, Promises, generators, proxies, ESM with top-level await, BigInt).
   - **Self-reported benchmarks** (in the `go-quickjs` repo): register interpreter alone runs V8-v7 in ~0.32×–0.35× the time of C QuickJS; with experimental JIT enabled, reports up to ~36× higher V8-v7 composite scores than pure-Go interpreters like `goja`, and explicitly includes React 18 page rendering in its benchmark suite (exact req/s numbers for React 18/19 SSR should be verified locally before committing to production).

#### C. `v8go` (cgo) Tradeoffs
- **`rogchap/v8go`** ([github.com/rogchap/v8go](https://github.com/rogchap/v8go)): Wraps Google's C++ V8 engine via cgo.
- **Pros:** Real V8 optimizing JIT, full modern ECMAScript, fast synchronous SSR when V8 Isolates are pooled.
- **Cons (verified pain points):**
  - Breaks `CGO_ENABLED=0` cross-compilation (`GOOS=linux GOARCH=arm64` from macOS requires C++ cross-toolchains and sysroots).
  - High per-isolate RSS memory footprint (multi-MB per isolate); isolates are single-threaded and must be pooled.
  - Go M:N scheduler friction: blocking cgo calls pin OS threads; repeated fine-grained Go↔V8 boundary crossings add ~20–40 ns per call plus JSON marshaling overhead.
  - Heavy maintenance/upgrade fragility as V8 and Go versions advance (a primary drag on `livebud/bud`).

#### D. SSR Throughput Benchmarks Summary
> **Verification note:** Standardized, apples-to-apples 2026 React 19 SSR RPS benchmarks comparing `goja`, `fastschema/qjs`, `go-quickjs`, `v8go`, and Node.js on identical hardware are **unverified** in public literature. Micro-benchmarks (`factorial`, V8-v7) exist for `fastschema/qjs` vs `goja` vs `modernc.org/quickjs` vs `go-quickjs`, while full React SSR throughput depends heavily on component tree size, prop JSON size, and VM pooling.

| Engine | cgo? | ES Standard | JIT? | Relative SSR Fit | Key Caveat |
| :--- | :---: | :--- | :---: | :--- | :--- |
| **`go-quickjs/go-quickjs`** | **No** | ES2023+ | Optional (experimental) | **High (best pure-Go candidate to benchmark)** | Younger project; verify stability & memory behavior under long-lived pool load. |
| **`fastschema/qjs` (wazero)** | **No** | ES2023+ | wazero AOT/compiler for WASM (not JS JIT) | **Medium-High** | Great sandboxing & timeouts; WASM↔Go string copy overhead on large HTML/prop payloads. |
| **`dop251/goja`** | **No** | ES5.1 + partial ES6 | No | **Low-Medium** (OK for **Preact**, weak for heavy React) | No native `async/await`; slow on large React trees. |
| **`v8go`** | **Yes** | Latest V8 | Yes (TurboFan) | **High throughput, high ops cost** | Breaks single-toolchain cross-compile; heavy RAM; cgo maintenance risk. |
| **External Node/Bun sidecar** | No (IPC) | Full Node/Web | Yes | **Highest compatibility (supports streaming SSR)** | Violates zero-Node runtime goal; adds IPC latency + process management. |

### Analysis & Recommendation
- **Design an abstract `JSRenderer` interface in Go** (`Render(ctx, routeID, propsJSON) (HTML, Head, error)`) backed by a `sync.Pool` of pre-loaded VM instances.
- **Target `go-quickjs/go-quickjs` (interpreter first, JIT opt-in) or `fastschema/qjs` (wazero)** as the primary cgo-free runtime, and benchmark both against `goja` + Preact on a realistic 500-node component tree early in Phase 1.
- **Stick to synchronous `renderToString`** inside the embedded JS engine. Do all data fetching in Go (using goroutines in parallel) *before* invoking the JS engine so the JS VM only performs pure, synchronous template rendering—eliminating the need for `fetch`, `ReadableStream`, or an async event loop inside JS.

---

## 3. Embedding `esbuild`'s Go API vs. Vite

### Verified Facts
- **Native Go API:** Because `esbuild` is written in Go, your framework binary can import `github.com/evanw/esbuild/pkg/api` directly ([pkg.go.dev/github.com/evanw/esbuild/pkg/api](https://pkg.go.dev/github.com/evanw/esbuild/pkg/api)) with **zero Node.js dependency** at build time or dev time.
- **What `esbuild` Go API CAN do natively:**
  - Transpile `.tsx` / `.ts` / `.jsx` / `.js` (including automatic JSX runtime for React/Preact).
  - Bundle client and SSR entry points with **ESM code splitting** (`Splitting: true`, `Format: api.FormatESModule`, chunk hashing via `EntryNames: "[name]-[hash]"`).
  - Bundle CSS, CSS Modules, and static assets (fonts/images via file/dataurl loaders), plus emit a `Metafile` JSON mapping entrypoints → hashed JS/CSS chunks (critical for injecting `<script>` and `<link rel="stylesheet">` tags during SSR).
  - Run an incremental watch context (`api.Context()` + `ctx.Watch()` or `ctx.Rebuild()`) in milliseconds, with optional `Write: false` to keep compiled outputs in memory and serve them directly from your Go `net/http` dev server.
- **What `esbuild` CANNOT do (Limits vs. Vite):**
  - **No built-in HMR or React Fast Refresh:** Creator Evan Wallace intentionally excluded HMR from `esbuild` (it is a bundler/compiler, not a stateful module graph dev server). With `esbuild` alone, you get **full-page live reload** (e.g., via an SSE `/__dev/reload` endpoint injected into dev HTML), which resets React component state (open modals, unsaved form inputs) on edit. Implementing React Fast Refresh on top of raw `esbuild` requires custom AST/plugin transforms (`react-refresh/babel` or custom SWC/Oxc transform + runtime injection), negating its simplicity.
  - **No native `io/fs.FS` input:** `esbuild` reads from the OS filesystem by default (though custom `OnResolve`/`OnLoad` plugins can feed virtual files from memory or `//go:embed`).
  - **Tailwind CSS / PostCSS:** `esbuild` does not run PostCSS/Tailwind natively. *(Note: Tailwind CSS v4 ships a standalone native binary/Oxide CLI with zero Node required, which your Go dev server can shell out to if you want Tailwind without Node.)*
  - **npm package resolution without Node:** `esbuild` resolves `node_modules` directly from disk using Node resolution rules without running Node—meaning you only need a package manager (`bun`, `pnpm`, or a tiny lockfile fetcher) if you install npm packages like `react` / `preact` / `radix-ui`.

### Analysis & Recommendation
- **For a zero-Node framework, embedding `esbuild/pkg/api` is a superpower.** Its `Metafile` output gives you production asset manifest generation, route-level code splitting, CSS bundling, and sub-50ms rebuilds inside a single Go binary.
- **Accept Live Reload (SSE) for MVP + v1.** With Go recompiling SSR + `esbuild` rebuilding client chunks in <50ms, a full browser reload (plus CSS-only hot-swap via `<link>` replacement, which takes ~15 lines of JS!) feels remarkably snappy—often faster than heavyweight Next.js HMR.
- **Keep the asset manifest format Vite-compatible** so if you ever want Vite + React Fast Refresh in dev mode later, your Go server only needs to read a dev proxy URL instead of the in-memory `esbuild` output.

---

## 4. React Server Components (RSC) & Server Actions with a Go Backend

### Verified Facts
- **The RSC Flight Wire Protocol:** A streaming, newline-delimited format (`<chunk_id>:<payload>\n`) where rendered React trees are serialized as compact JSON arrays (`["$", type, key, props]`), cross-chunk pointers (`$0`, `$1`), and lazy client module references (`$L...` pointing to `I` import manifest chunks).
- **Non-Node Implementations Exist, but Reveal the Cost:**
  - **`rari` (`rari-build/rari`)** ([github.com/rari-build/rari](https://github.com/rari-build/rari)): A Rust framework that replaces Node.js with a Rust HTTP server + **embedded V8** + native Rust Flight serializer (`serializer.rs`) + Rolldown/Vite. Notably, it still **embeds V8** to execute JS Server Components and relies on a JS bundler (Rolldown/Vite) to build the client reference manifest.
  - **`strike` (`JLarky/strike`)** ([github.com/JLarky/strike](https://github.com/JLarky/strike)): An experimental Go proof-of-concept exploring emitting RSC Flight-like payloads from a Go server without Node.
- **Security & Protocol Maintenance Risk (CVE-2025-55182):**
  - In **December 2025**, **CVE-2025-55182 ("React2Shell", CVSS 10.0)** hit React 19.0.0–19.2.0 (`react-server-dom-webpack`, `turbopack`, `parcel`), enabling pre-authentication Remote Code Execution via unsafe Flight payload deserialization / prototype traversal on Server Function endpoints—even in apps that didn't explicitly define Server Actions ([react.dev](https://react.dev/) / [cve.org](https://www.cve.org/)).
  - The Flight protocol is **not a public versioned standard**; React's internal `react-server-dom-*` packages evolve closely with bundlers (Webpack, Turbopack, Parcel, `@vitejs/plugin-rsc`).

### Analysis: Should You Implement RSC / Flight in Go?
**Strongly No.** Even if you reverse-engineered the Flight wire format in Go:
1. **Why do RSCs exist in Next.js?** Because Next.js runs in JS/Node and needed a way to run server-only DB queries inside components without shipping DB drivers to the browser. **In a Go framework, you already have Go on the server!** Your server logic belongs in idiomatic Go (`database/sql`, `sqlc`, Go structs), not in server-side JavaScript components.
2. **Bundler coupling:** Flight requires tight bundler integration to split `"use client"` graphs, emit client reference manifests, and reconcile chunks on client navigations.
3. **Ongoing churn & security liability:** Tracking undocumented React Flight changes solo while maintaining a secure Flight deserializer for Server Actions is a massive distraction from shipping your real product.

### Better Alternatives That Give 90% of the DX in Go
1. **Go Route Loaders + Client Components (Remix / Vorma pattern) — *Recommended Primary Pattern*:**
   - Every route defines a Go `Loader(ctx, req) (PageProps, error)` and `Action(ctx, req) (ActionResult, error)` alongside a TSX page/layout component.
   - On initial document load (`GET /posts/42`), Go runs matched nested layout + page loaders **in parallel via goroutines**, serializes typed JSON props, renders HTML via the embedded JS engine (`renderToString`), and embeds `<script id="__DATA__" type="application/json">` for hydration.
   - On client-side navigation, the client router fetches `GET /posts/42?_data=1` (or `Accept: application/vnd.myfw+json`), receives only the JSON loader data for changed layout segments, and swaps components with zero full-page reload.
   - **Server Actions / Forms:** `<Form method="post">` or `useAction()` posts to Go `Action` handlers (progressive enhancement works even before hydration!), returns typed errors or redirects, and automatically revalidates active route loaders—matching Next.js Server Actions DX with 100% Go safety and zero Flight deserialization risk.
2. **Inertia-style Protocol (`Gonertia` pattern):** Similar to above, simpler (single page component per route, no parallel nested loaders), great if you don't need nested layout data fetching.
3. **Islands Architecture (`GXR` / `templ` + Preact pattern):** Go renders 100% of static layout HTML natively in Go, and hydrates only explicitly marked interactive islands (`<Island name="DatePicker" props={...} />`). Zero JS SSR engine needed if you accept non-SSR'd islands, or ultra-fast JS SSR if you only SSR the islands.

---

## 5. Alternative Path: Go-Native Component Model + Tiny Client Runtime vs. Preact

### Verified Facts
- **Pure-Go Component Model (`templ` + Islands / Datastar / htmx 4.0):**
  - `a-h/templ` compiles `.templ` components to Go code that writes directly to `io.Writer`—orders of magnitude faster than any JS SSR engine (Go HTTP + `templ` can sustain tens of thousands of RPS on modest hardware with minimal GC pressure).
  - Paired with **htmx 4.0** (Aug 2026) or **Datastar v1.0** (Apr/May 2026), server mutations stream HTML patches or SSE signal updates without a JS build pipeline.
  - Where rich client interactivity is needed, developers embed **Preact islands** or **Web Components** into `templ` output.
- **Preact vs. React for Embedding in Go:**
  - **Bundle size:** Preact core is **~3 KB gzipped** (`preact-render-to-string` is **~2 KB**), compared to React (`react` + `react-dom` ~40–45 KB gzipped + `react-dom/server` ~15–20 KB).
  - **SSR simplicity in embedded JS engines:** `preact-render-to-string` is a tiny, pure synchronous JS tree walker with **far fewer host runtime expectations** than React 18/19's Fizz/Flight server renderer (does *not* require `MessageChannel` scheduler shims or `TextEncoder` streams for basic `render()`).
  - **Ecosystem compatibility:** `preact/compat` aliases `react` and `react-dom` (easily configured in `esbuild` via `Alias` option) so most standard React libraries (hooks, context, React Hook Form, TanStack Query, etc.) work, and `@preact/signals` adds fine-grained reactivity without VDOM overhead.
  - **Caveats of Preact vs. React:** Cutting-edge React 19 features (`useActionState`, `useOptimistic`, React Compiler optimizations, certain Radix/shadcn edge cases relying on React 19 internals) may lag or require small workarounds in `preact/compat`.

### Analysis: Comparing the Two Best-of-Both Designs

| Dimension | Option A: **Go Server + Preact (or React) Full-Page SSR** (via `esbuild` + `go-quickjs`/`qjs`) | Option B: **Go-Native (`templ`) Outer Shell + Preact Islands** |
| :--- | :--- | :--- |
| **React ecosystem compatibility** | **High** (100% with React; ~90–95% with Preact + `preact/compat`) | **Moderate** (only inside islands; hard to share context/modals/toasts across sibling islands) |
| **Next.js mental model** | **Very close** (single TSX component tree for layouts + pages + interactive UI) | **Split mental model** (write layouts in Go/templ, interactive widgets in TSX) |
| **SSR throughput & CPU cost** | **Moderate** (bottlenecked by embedded JS VM; mitigated by caching + Preact) | **Extreme** (95% of HTML rendered in native Go; JS only runs on client or tiny islands) |
| **Zero-Node single binary** | **Yes** (`esbuild` Go API + cgo-free QuickJS) | **Yes** (`templ` + `esbuild` Go API) |
| **Best fit for this developer** | **Best fit** given explicit goal of "Capabilities of React + Most of Next.js" | Best if React ecosystem is optional and raw HTML throughput is #1 priority |

**Verdict on Preact vs. React:** **Start by supporting Preact (`preact` + `preact/compat` + `preact-render-to-string`) AND React (`react` + `react-dom/server`) behind a 50-line adapter**—or default to **Preact** for MVP because `preact-render-to-string` is drastically faster and easier to run inside `go-quickjs` / `fastschema/qjs` / `goja`, while `esbuild`'s `Alias` option lets you swap to full React 19 later with almost zero framework changes if you hit a `preact/compat` edge case.

---

## 6. Type-Safety Bridge (Go Structs → TypeScript)

### Verified Facts
- **`gzuidhof/tygo`** ([github.com/gzuidhof/tygo](https://github.com/gzuidhof/tygo)): The de facto Go-to-TypeScript generator. Parses Go AST directly, supports **Go generics**, struct embedding, `json` struct tags (`omitempty`, `-`), and custom type mappings (`time.Time` → `string`, `uuid.UUID` → `string`) via `tygo.yaml` or Go library API.
- **`tkrajina/typescriptify-golang-structs`** ([github.com/tkrajina/typescriptify-golang-structs](https://github.com/tkrajina/typescriptify-golang-structs)): Reflection-based programmatic Go-to-TS converter; simpler API, less powerful for Go generics/AST-level comments.
- **`cryptodeal/tsgo`** ([pkg.go.dev/github.com/cryptodeal/tsgo](https://pkg.go.dev/github.com/cryptodeal/tsgo)): Opinionated fork of `tygo` adding TS enum value generation.
- **Alternative contract-first options:** OpenAPI 3.1 (e.g., Go `huma` → `openapi-typescript`) or ConnectRPC/Protobuf—better for polyglot/public APIs, heavier than direct struct reflection for an integrated full-stack framework.

### Analysis & Recommended Design for Your Framework
Don't make users manually maintain `tygo.yaml`! Because **you own the framework router**, you can generate **full end-to-end route types automatically** on dev startup and build:
1. Define a convention where each Go route registers typed structs: `Loader[Params, Props]` and `Action[Input, Output]`.
2. Use **`tygo` as a Go library** (or `go/packages` + `go/types` AST walking, ~300–500 LOC) inside your framework's dev watcher to emit a single generated `.myfw/types.d.ts` file containing:
   - TypeScript interfaces for every route's `Props`, `ActionInput`, `ActionOutput`, and shared layout data.
   - A `RouteMap` union type for a type-safe `<Link to="/posts/$id" params={{ id }} />` component (just like Vorma / TanStack Router).
   - Typed hooks: `useLoaderData<"/posts/$id">()` and `useAction<"/posts/$id">()`.
3. Watch `.go` files via `fsnotify` in dev mode so saving a Go struct updates `.myfw/types.d.ts` in <100ms—giving instant red squiggles in the TSX editor.

---

## 7. Scaling: Serving UI (SSR) and API from the Same Go Server

### Analysis (Grounded in Go & Embedded-JS Performance Characteristics)

**Short answer:** **Yes—serving UI (SSR) and API from the same Go binary is the *right* default architecture** for a personal framework and for almost any product up to significant scale (tens of thousands of daily active users and well beyond).

#### Why Co-Locating UI + API in One Go Server Works Great
1. **Zero network hop for SSR data loading:** In Next.js + separate Go API setups, every SSR request makes internal HTTP/gRPC round trips from Node → Go → DB, serializing JSON twice. When UI and API share the same Go process, route loaders call your Go service/DB layer **directly in-process**—slashing p50/p99 latency and eliminating duplicate auth/session verification.
2. **Stateless horizontal scaling:** As long as sessions/auth live in signed cookies/JWTs or Redis/Postgres, and ISR/SSR caches are either per-instance LRU (for cheap recompute) or backed by Redis/shared storage, your single Go binary scales horizontally behind any load balancer (Cloudflare, Fly.io, AWS ALB, Caddy/Nginx) just like any stateless Go API.
3. **CDN offloading for static assets:** Because `esbuild` outputs content-hashed JS/CSS/image assets (`/assets/app-a1b2c3d4.js`), set `Cache-Control: public, max-age=31536000, immutable` and put Cloudflare / Fastly / CloudFront in front. Static asset traffic drops to near zero on your Go origin; your Go binary only handles dynamic HTML, `_data` JSON, and `/api/*`.
4. **In-process ISR / Stale-While-Revalidate (SWR) caching:** Go's `singleflight` (`golang.org/x/sync/singleflight`) + an in-memory/Redis HTML cache lets you implement Next.js-style ISR (`Cache-Control: s-maxage=60, stale-while-revalidate=300` + origin cache with `singleflight` stampede protection) in ~100 lines of Go—making public/marketing/blog pages render at pure-Go memory speeds (50,000+ RPS) regardless of JS engine speed!

#### The Real Bottleneck: Embedded JS SSR CPU Cost
- Pure Go API handlers take **microseconds** and handle thousands of concurrent goroutines easily.
- Embedded JS `renderToString` is **CPU-bound and synchronous per VM instance** (likely 1–10 ms for Preact in `go-quickjs`, or 5–50+ ms for heavier React trees depending on engine and tree size—*must benchmark on your real UI*).
- **Danger of noisy neighbors:** If a burst of uncached SSR traffic saturates all CPU cores running JS VMs, it can starve latency-sensitive API endpoints (`/api/webhooks`, `/api/checkout`) running in the same process.

#### Concrete Operational Guardrails & When to Split
1. **From Day 1 (in the single binary):**
   - **Bound the JS VM pool strictly** (e.g., `runtime.GOMAXPROCS(0)` or `max(2, GOMAXPROCS/2)` VM workers via a buffered channel semaphore), with a strict `context.WithTimeout` per render and **graceful CSR fallback** (return the HTML shell + serialized `__DATA__` JSON so the browser still renders if the SSR pool is saturated!).
   - Put a **CDN** in front of `/assets/*` and cacheable SSR routes (`s-maxage` + `stale-while-revalidate`).
   - Add **origin `singleflight` + ISR cache** for public/semi-static routes.
2. **When to split (and how to do it with zero rewrite):**
   - Split only when monitoring shows **sustained >60–70% CPU spent in SSR** causing API p99 latency degradation *after* CDN + ISR caching, OR when API and UI have wildly different scaling profiles (e.g., heavy background/API webhooks vs. global edge SSR).
   - **Zero-rewrite split trick:** Deploy the **exact same Go binary** into two deployment pools (`APP_ROLE=web` and `APP_ROLE=api`) behind your ingress router (`/api/*` → API pool, everything else → Web pool). Because it's one codebase and one binary, you keep monolith DX while getting independent autoscaling and blast-radius isolation.

---

## 8. Recommended Architecture & Phased Build Plan (MVP → v1)

### Target Architecture Diagram

```text
                       ┌────────────────────────────────────────────────────┐
                       │                  CDN (Cloudflare/etc.)             │
                       │   Caches /assets/* (immutable) + ISR HTML routes   │
                       └─────────────────────────┬──────────────────────────┘
                                                 │
                       ┌─────────────────────────▼──────────────────────────┐
                       │         Single Go Binary (net/http, Go 1.24+)      │
                       │                                                    │
                       │  Middleware Pipeline (auth, logging, CSRF, gzip)   │
                       │  ├── /assets/*     → //go:embed (prod) / esbuild   │
                       │  │                    in-memory (dev)              │
                       │  ├── /api/*        → Standard Go net/http handlers │
                       │  └── /* (Pages)    → File-Based Route Trie         │
                       │        │                                           │
                       │        ├── 1. Parallel Go Loaders (errgroup)       │
                       │        ├── 2. If ?_data=1 → JSON (client nav)      │
                       │        ├── 3. If POST     → Go Action + revalidate │
                       │        └── 4. Document GET:                        │
                       │              ├── Check ISR / singleflight cache    │
                       │              ├── Render HTML via Bounded JS Pool   │
                       │              │   (go-quickjs / fastschema/qjs)     │
                       │              └── Stream HTML shell + <head> +      │
                       │                  SSR markup + __DATA__ + scripts   │
                       └────────────────────────────────────────────────────┘
```

### Explicit "Build vs. Reuse" Matrix

| Layer | Decision | Choice | Rationale |
| :--- | :--- | :--- | :--- |
| **HTTP Server & Routing Primitives** | **Reuse** | Go 1.22+ stdlib `net/http` (`ServeMux` / custom trie for nested layouts) | Zero dependencies, battle-tested HTTP/1.1 & HTTP/2, `r.PathValue`, standard middleware interface. |
| **JS/TS/CSS Bundler & Code Splitting** | **Reuse** | `github.com/evanw/esbuild/pkg/api` | Pure Go, sub-50ms builds, emits `Metafile` for hashed chunks & CSS, zero Node required. |
| **Embedded JS Engine (SSR)** | **Reuse (behind your interface)** | `go-quickjs/go-quickjs` (or `fastschema/qjs` via `wazero`) | Pure Go (`CGO_ENABLED=0`), ES2023+, avoids `v8go` cgo hell and `goja` ES5 limits. Abstract behind a 3-method interface so engines are swappable. |
| **UI View Library** | **Reuse** | **Preact** (`preact` + `preact/compat` + `preact-render-to-string`) — optionally swappable to **React 19** | 3 KB client runtime, trivial/fast SSR in QuickJS, React hooks/ecosystem via `preact/compat`. |
| **Go → TS Type Generation** | **Reuse** | `gzuidhof/tygo` (invoked as Go library/tool) | Handles Go generics, embedded structs, JSON tags; wrap it with thin route-manifest glue. |
| **File Watcher (Dev Mode)** | **Reuse** | `fsnotify/fsnotify` | Standard, lightweight, cross-platform Go file watcher. |
| **File-Based Router & Nested Layouts** | **Build** (~400–600 LOC) | Convention-based scanner (`routes/` → generated Go registry + client route manifest) | Core identity of your framework; simple codegen avoids reflection magic. |
| **Client Router + Hydration + `<Form>`** | **Build** (~300–500 LOC TS) | Tiny History API router (`?_data=1` JSON nav, `<Link>`, `<Outlet>`, `<Form>`, scroll restoration) | Full control over nested layout transitions, head updates, and Go Action semantics. |
| **ISR / Caching + `singleflight`** | **Build** (~150 LOC Go) | `golang.org/x/sync/singleflight` + pluggable `CacheStore` (memory LRU / Redis) | Trivial in Go, huge leverage for SSR throughput. |
| **RSC / Flight Protocol** | **Explicitly Do NOT Build** | Replaced by Go Loaders + Go Actions | Avoids undocumented protocol churn and Flight security/deserialization complexity. |
| **Custom HMR / Fast Refresh** | **Explicitly Defer** | Use SSE live reload + CSS hot-swap | Saves months of fragile AST/module-graph work; optional Vite dev-only adapter later if needed. |

### Phased Build Plan (MVP → v1)

#### Phase 0: De-Risking Spike (3–5 Days) — *Prove the Hardest Constraint First*
- Benchmark **`go-quickjs/go-quickjs`** vs. **`fastschema/qjs`** vs. **`dop251/goja`** running `preact-render-to-string` and `react-dom/server` (`renderToString`) on a realistic 500-node TSX page bundled by `esbuild/pkg/api`.
- Measure: cold VM init time, pooled p50/p99 render latency, RSS memory under 50 concurrent goroutines, and exact polyfills needed.
- **Exit gate:** Pick the winning cgo-free engine + confirm whether Preact or React 19 is the default runtime.

#### Phase 1: Walking Skeleton MVP (2–3 Weeks)
- **Go HTTP core:** `net/http` server serving `/api/*`, static assets, and page routes.
- **Bundler integration:** `esbuild/pkg/api` producing (1) browser ESM code-split bundles + `metafile.json` and (2) an SSR bundle (`PlatformNeutral` / `FormatIIFE` or `CommonJS` targeting ES2022) loaded into the bounded JS VM pool.
- **Simple route registration:** Start with explicit Go route registration (defer file-based codegen to Phase 2) supporting `Loader`, `Component`, and basic `<head>` metadata (`Title`, `Meta`).
- **Hydration & CSR fallback:** Render HTML + `<script id="__DATA__">`, hydrate in browser, fall back cleanly to CSR if JS VM times out.
- **Dev mode:** `fsnotify` watcher + `esbuild` incremental rebuild + SSE live reload + Go server restart (via `air` or a tiny built-in supervisor).
- **Prod mode:** `go build` embedding built assets + SSR bundle via `//go:embed` into a **single zero-Node binary**.

#### Phase 2: Next.js Ergonomics (3–4 Weeks)
- **File-based routing + nested layouts:** Code generator (`go generate` / built-in dev watcher) scanning `app/` (`layout.go`/`layout.tsx`, `page.go`/`page.tsx`, `[id]` dynamic segments, `404`/`error` boundaries) → generates strongly typed Go router registration + client route table.
- **Parallel nested loaders + client-side SPA navigation:** `errgroup` executes matched layout + page loaders concurrently; client `<Link>` fetches `?_data=1` JSON and updates only changed `<Outlet>` segments + `<head>` metadata.
- **Server Actions / Forms:** Go `Action` handlers + CSRF middleware + `<Form>` / `useAction` hook with progressive enhancement, validation errors, redirects, and automatic loader revalidation.
- **Type-safety bridge:** Integrate `tygo` into the watcher to auto-generate `.myfw/routes.d.ts` (typed `useLoaderData`, `useAction`, `<Link>`).

#### Phase 3: Production Hardening → v1 (2–3 Weeks) — *Build Your Real Product Alongside This*
- **ISR & caching:** Per-route `CachePolicy` (`Static`, `SWR(ttl, staleTTL)`, `Dynamic`) backed by `singleflight` + pluggable cache store + `ETag` / `Cache-Control` headers.
- **Asset pipeline polish:** Content-hashed immutable assets, CSS Modules + optional Tailwind v4 standalone binary hook, preload `<link rel="modulepreload">` hints from `esbuild` `Metafile`.
- **Observability & resilience:** Per-route SSR render latency histograms, VM pool saturation metrics, panic recovery / error overlay in dev, graceful shutdown draining active requests and VM pools.
- **Deferred (v1.x+ only if actually needed):** Optional Vite dev-mode proxy for React Fast Refresh; out-of-order streaming chunks (Go-level HTML streaming via `http.Flusher` + inline `<script>` swaps—much simpler than React `renderToReadableStream`!).

### Hardest Risks & Mitigations

1. **Risk: Embedded JS Engine Edge Cases / Memory Leaks**
   - *Details:* Long-lived pooled QuickJS VMs (`go-quickjs` / `fastschema/qjs`) can accumulate heap fragmentation or hit subtle JS spec edge cases when third-party npm packages assume full Node/browser APIs (`Intl`, `URL`, `crypto`, `structuredClone`).
   - *Mitigation:* Recycle pooled VMs after $N$ renders (e.g., every 1,000 requests or RSS threshold), keep third-party SSR-executed code lean, and enforce render timeouts with automatic CSR fallback.
2. **Risk: Building a Framework Forever Instead of Shipping Your Product**
   - *Details:* The `livebud/bud` trap—spending 12 months polishing generic plugin APIs, HMR, and edge-case routing before writing a line of product code.
   - *Mitigation:* Start building your real product at the **end of Phase 1**. Only add framework features (ISR, nested layouts, typegen polish) when your actual product hits a concrete need.
3. **Risk: Dependency Management Without Node (`node_modules`)**
   - *Details:* Even with `esbuild` Go API + pure-Go QuickJS, you still need a way to fetch `react`/`preact` and UI libraries (e.g., `lucide-react`, `@tanstack/react-table`) from npm.
   - *Mitigation:* Accept a lightweight package installer at **dev/install time only** (`bun install` or `pnpm install`—note Bun is a single native binary with zero Node runtime) to populate `node_modules` for `esbuild` to bundle, while keeping **runtime and build completely Node-free**.
4. **Risk: Hydration Mismatches & Dev DX Friction**
   - *Details:* Date/timezone formatting differences between QuickJS (which may lack full ICU/locale `Intl` data) and the browser cause React/Preact hydration warnings.
   - *Mitigation:* Format locale-sensitive strings consistently in Go (passing formatted strings in `Props`) or render client-only widgets after mount (`useEffect`).

---

## References

- **River / Vorma:** [github.com/river-now/river](https://github.com/river-now/river), [github.com/vormadev/vorma](https://github.com/vormadev/vorma), [vorma.dev](https://vorma.dev/)
- **Bud:** [github.com/livebud/bud](https://github.com/livebud/bud)
- **Gonertia:** [github.com/romsar/gonertia](https://github.com/romsar/gonertia)
- **Go-SSR & forks:** [github.com/natewong1313/go-react-ssr](https://github.com/natewong1313/go-react-ssr), [github.com/yejune/gotossr](https://github.com/yejune/gotossr)
- **GXR & Grit:** [github.com/salihdev0/gxr](https://github.com/salihdev0/gxr), [github.com/salihdev0/gxr-go](https://github.com/salihdev0/gxr-go), [gritframework.dev](https://gritframework.dev/)
- **Go HTML & Hypermedia:** [github.com/a-h/templ](https://github.com/a-h/templ), [templ.guide](https://templ.guide/), [htmx.org](https://htmx.org/) (v4.0 released Aug 28, 2026), [github.com/starfederation/datastar](https://github.com/starfederation/datastar) (v1.0.0 released Apr/May 2026), [github.com/starfederation/datastar-go](https://github.com/starfederation/datastar-go), [github.com/maragudk/gomponents](https://github.com/maragudk/gomponents)
- **Go WASM UI:** [github.com/maxence-charriere/go-app](https://github.com/maxence-charriere/go-app), [github.com/hexops/vecty](https://github.com/hexops/vecty) (archived March 2026), [github.com/vugu/vugu](https://github.com/vugu/vugu)
- **Next.js 16.5 (`route.go`):** [nextjs.org/blog](https://nextjs.org/blog) (*"Native Languages in Next.js"*, Dec 2, 2026)
- **Embedded JS in Go:** [github.com/dop251/goja](https://github.com/dop251/goja), [github.com/grafana/sobek](https://github.com/grafana/sobek), [github.com/fastschema/qjs](https://github.com/fastschema/qjs), [pkg.go.dev/modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs), [github.com/go-quickjs/go-quickjs](https://github.com/go-quickjs/go-quickjs), [github.com/rogchap/v8go](https://github.com/rogchap/v8go)
- **esbuild Go API:** [pkg.go.dev/github.com/evanw/esbuild/pkg/api](https://pkg.go.dev/github.com/evanw/esbuild/pkg/api)
- **Non-Node RSC & Flight Security:** [github.com/rari-build/rari](https://github.com/rari-build/rari), [github.com/JLarky/strike](https://github.com/JLarky/strike), CVE-2025-55182 ("React2Shell", Dec 2025, [react.dev](https://react.dev/) / [cve.org](https://www.cve.org/))
- **Preact:** [preactjs.com](https://preactjs.com/)
- **Go → TypeScript Codegen:** [github.com/gzuidhof/tygo](https://github.com/gzuidhof/tygo), [github.com/tkrajina/typescriptify-golang-structs](https://github.com/tkrajina/typescriptify-golang-structs), [pkg.go.dev/github.com/cryptodeal/tsgo](https://pkg.go.dev/github.com/cryptodeal/tsgo)
