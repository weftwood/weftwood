> AI-assisted research notes kept for design history. Verify claims before relying on them; see codex-review.md for a fact-check.

# Go-Native Web UI Framework & Compiler (`.gx`): Deep Architecture Research Report

**Date:** 2026-12-06  
**Pipeline Stage:** Step 1 of 3 (Senior Research Agent → Codex Critical Review → Claude Follow-Up Research)  
**Builds On:** [gemini-findings.md](gemini-findings.md) (Round 1 covered Go meta-framework prior art like `Vorma`, `livebud/bud`, `Gonertia`, `templ`, `htmx 4.0`, `Datastar v1.0`, `Next.js 16.5 route.go`, embedded JS engines, `esbuild/pkg/api`, and `tygo`. This report assumes the strategic pivot away from embedding React SSR toward building a **Go-native `.gx` compiler** emitting native Go HTML renderers + minimal client-side fine-grained signals.)

> **Epistemic Discipline:** Every section is explicitly numbered (`§1.1`, `§2.3`, etc.) for downstream reviewer citation. Claims are tagged **`[FACT]`** (sourced to official docs/repos/specs as of December 2026), **`[UNVERIFIED]`** (reported by secondary sources or lacking an independent primary check), or **`[OPINION]`** (architectural judgment and trade-off recommendations).

---

## Executive Summary

- **`[OPINION]` The timing for a Go-native UI compiler has never been better.** Between 2024 and late 2026, three structural shifts converged: (1) frontend compilers converged on **fine-grained signals + static template cloning + automatic server/client splitting** (Svelte 5, Solid 2.0, Vue Vapor, Marko 6); (2) **Baseline web platform APIs** (`<dialog>`, Popover API, Invoker Commands, CSS Anchor Positioning, Same-Document View Transitions, Navigation API, CSS `@scope`/`@layer`, Declarative Shadow DOM) absorbed a huge share of traditional framework runtime code; and (3) **TypeScript 7 (`tsgo`)** proved Go is an elite language for building fast, concurrent AST compilers and language servers.
- **`[OPINION]` The winning architecture for `.gx` is "Marko 6's server/client split + Solid/Svelte 5's fine-grained signals + `templ`'s Go-speed `io.Writer` SSR & `gopls` LSP proxy + `esbuild` Go API + Tailwind v4 Oxide + Zag.js state machines."** This yields ~12 µs server renders (matching prior local M4 measurements), sub-5 KB client runtime overhead, 100% Go type safety on the server, and near-identical visual parity with modern Next.js + Tailwind + shadcn/ui apps without running Node.js or a Virtual DOM.
- **`[OPINION]` Do NOT try to auto-transpile arbitrary React TSX into `.gx` or build full Qwik-style closure resumability in v1.** Instead: reuse framework-agnostic JS cores (`@zag-js/*`, `@floating-ui/dom`, `motion` vanilla, `@tanstack/*-core`) directly via `esbuild`, port presentation layers into a `shadcn`-style `.gx` registry with LLM-assisted porting + SHA-tracked upstream diffing, and use **selective island hydration / lightweight state serialization** before considering full resumability.

---

## §1. How the Industry Made Web UI Faster via Compilers (2019–2026)

### §1.1 React Compiler (Auto-Memoization)
- **`[FACT]` Status:** React Compiler 1.0 reached stable release on **October 7, 2025** ([react.dev/blog/2025/10/07/react-compiler-1](https://react.dev/blog/2025/10/07/react-compiler-1)). It ships with first-class support in Next.js (15/16), Expo, and Vite, and bundles compiler-backed lint rules inside `eslint-plugin-react-hooks` ([react.dev](https://react.dev/blog/2025/10/07/react-compiler-1)).
- **`[FACT]` Mechanism:** A build-time Babel/SWC plugin builds a Control Flow Graph (CFG) and performs static data-flow analysis to automatically insert fine-grained memoization caches (replacing manual `useMemo`, `useCallback`, and `React.memo`). When static analysis cannot prove safety (e.g., unsafe external mutations), it conservatively bails out on that component ([react.dev](https://react.dev/blog/2025/10/07/react-compiler-1)).
- **`[FACT]` Published Gains:** Meta reported up to **12% faster initial loads** and **>2.5× faster interactions** on Meta Quest Store; Sanity Studio reported compiling **1,231 of 1,411 components** with a **20–30% reduction in render time/UI latency** (reported via [InfoQ](https://www.infoq.com/) / React Conf talks; exact benchmark methodology for Sanity Studio is `[UNVERIFIED]` against primary source).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** The *diagnostic mindset*—using compiler data-flow analysis to flag anti-patterns at build/LSP time.
  - **AVOID:** Compiling away Virtual DOM re-render waste via memoization caches. React Compiler only exists because React's VDOM re-executes component functions on state changes. A greenfield framework using fine-grained signals avoids component re-execution entirely, making auto-memoization largely unnecessary.

### §1.2 Svelte 5 Runes
- **`[FACT]` Status & Shift:** Svelte 5 replaced Svelte 4's component-level compiler reactivity (`let x`, `$:`) with explicit **Runes** (`$state`, `$derived`, `$effect`, `$props`) backed by a universal **fine-grained runtime signal graph** ([svelte.dev](https://svelte.dev/)).
- **`[FACT]` Mechanism:** The compiler parses `.svelte` and `.svelte.ts` modules, lowers runes into signal primitives (`$.source`, `$.derived`, `$.effect`), wraps deep `$state` objects/arrays in fine-grained `Proxy` trackers, and compiles static HTML fragments into `$.from_html()` templates cloned once at mount with direct DOM node bindings ([github.com/sveltejs/svelte](https://github.com/sveltejs/svelte)).
- **`[FACT]` Performance:** Eliminating component-level invalidation yields substantial DOM update speedups and lower heap churn on partial updates compared to Svelte 4 (commonly reported in JS Framework Benchmark runs as top-tier alongside Solid; exact "% faster" figures across arbitrary apps vary and are `[UNVERIFIED]` as a universal constant).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** **Explicit reactivity primitives** (signals/runes) that work identically inside components and plain `.ts`/helper modules, plus **template cloning** (`cloneNode(true)`).
  - **AVOID:** Svelte 4's implicit `let x = 0` compiler magic (which Svelte 5 itself abandoned because it broke down across module boundaries and nested state).

### §1.3 SolidJS, `dom-expressions`, and Solid 2.0
- **`[FACT]` Core Mechanism (`dom-expressions`):** Solid compiles JSX templates into (1) a single hoisted static HTML template string cloned via browser-native `node.cloneNode(true)` on mount, (2) direct DOM walker references (`firstChild`, `nextSibling`) to dynamic slots, and (3) fine-grained reactive effects that mutate only individual text nodes or attributes—with **zero Virtual DOM** and **single-execution component functions** ([github.com/ryansolid/dom-expressions](https://github.com/ryansolid/dom-expressions), [solidjs.com](https://www.solidjs.com/)).
- **`[FACT]` Solid 2.0 Status (Late 2026):** Solid 2.0 ("The Long Hold") reached stable release in **November 2026** ([github.com/solidjs/solid/releases](https://github.com/solidjs/solid/releases), [solidjs.com](https://www.solidjs.com/)). Major additions include:
  - A native **Rust compiler built on Oxc** replacing Babel for JSX-to-`dom-expressions` compilation (Solid team benchmarked dramatic module compilation speedups; exact "355x" claim on large modules cited in secondary coverage is `[UNVERIFIED]` independently).
  - **Async inside the reactive graph** (computations/memos natively handle Promises/async iterables, removing `createResource`, `batch`, and `startTransition`).
  - **Agent-ready structured diagnostics** (e.g., `STRICT_READ_UNTRACKED` with exact error codes and source locations).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** **`cloneNode(true)` template cloning + direct DOM node pointers** as the client-side rendering backend for `.gx`, plus **structured, machine-readable compiler diagnostics** (huge DX and AI-agent win).
  - **AVOID:** The React-like JSX "props destructuring breaks reactivity" footgun (`function Comp({ count })` silently losing reactivity in Solid 1.x). Because `.gx` owns its compiler, it should either make signal reads explicit/unambiguous or statically catch destructured reactive props at compile time.

### §1.4 Vue Vapor Mode (Vue 3.6)
- **`[FACT]` Status:** Vue Vapor Mode is feature-complete in the **Vue 3.6 Release Candidate** cycle as of late 2026, remaining opt-in per component (`<script setup vapor>`) or pure-Vapor via `createVaporApp` ([vuejs.org](https://vuejs.org/) / Vue 3.6 RC tracking). Vue 3.6 also adopts an `alien-signals`-inspired reactivity core.
- **`[FACT]` Mechanism & Gains:** Compiles Vue templates directly into imperative fine-grained DOM bindings without VNode allocation or VDOM diffing. Pure Vapor apps drop the VDOM runtime, shrinking base runtime size below ~10 KB and drastically improving high-frequency mount/update benchmarks (e.g., 100k component mount tests ~100 ms; secondary blog claims of 4.5× mount speedup / ~72% bundle reduction are `[UNVERIFIED]` against official Vue release benchmarks).
- **`[FACT]` Limitations:** Drops Options API, `getCurrentInstance()`, `v-memo`, and VDOM-dependent slot inspection.
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Confirms the industry consensus: **even VDOM incumbents (Vue) are compiling away the VDOM** in favor of direct signal-to-DOM bindings.
  - **AVOID:** Maintaining two parallel runtimes (VDOM + Vapor hybrid interop) — a greenfield framework should be fine-grained from Day 1.

### §1.5 Marko 6 (Compile-Time Server/Client Split & Resumability)
- **`[FACT]` Status:** Marko 6 (with the **Tags API**) moved to the `latest` npm tag as the default baseline for new installations ([markojs.com](https://markojs.com/)).
- **`[FACT]` Mechanism:** Unlike Astro or React (`"use client"`), which require **manual island/client boundaries**, Marko 6's compiler (`@marko/compiler` + `@marko/translator-tags`) runs static data-flow analysis over templates and state primitives (`<let>`, `<const>`, `<if>`, `<for>`) to perform **expression- and subtree-level automatic server/client splitting** ([markojs.com](https://markojs.com/), [github.com/marko-js/marko](https://github.com/marko-js/marko)). Purely static subtrees emit **0 bytes of client JS**. It pairs streaming out-of-order HTML SSR (`<await>`) with **fine-grained resumability** (serializing only state needed by interactive client slices).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** **Marko 6 is the single closest architectural blueprint for `.gx`.** Automatic reactivity-flow analysis separating server-only Go subtrees from client-interactive subtrees—emitting zero JS for static markup—is the killer feature a Go compiler can execute even more cleanly than Marko because Go's type system already separates server types from serializable client state.
  - **AVOID:** Marko's custom non-JSX `<let>`/`<for>` tag syntax if the stated goal is to *feel like React to newcomers*; keep JSX-like ergonomics while adopting Marko's compiler splitting model.

### §1.6 Qwik & Qwik 2.0 (Resumability & Optimizer)
- **`[FACT]` Status & Mechanism:** Qwik uses a Rust/SWC-based **Optimizer** to split closures marked with `$` (event handlers, effects, components) into lazy-loadable micro-chunks, shipping a ~1.6 KB `qwikloader` that attaches global event delegation and **resumes** execution on interaction rather than hydrating on page load ([qwik.dev](https://qwik.dev/)).
- **`[FACT]` Qwik 2.0 Architectural Lesson:** Qwik 2.0 (in RC as `@qwik.dev/core@2.0.0-rc.*`) **removed inline HTML comment markers** (`<!--qv-->`, `<!--t=8-->`) used in Qwik 1 because they forced single-pass ordered HTML writes and blocked out-of-order streaming. Qwik 2.0 instead emits compact `<script type="qwik/state">` and `<script type="qwik/vnode">` blocks at the end of the document, unlocking out-of-order streaming ([qwik.dev](https://qwik.dev/)).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Qwik 2.0's lesson on **end-of-document state serialization** (avoiding noisy HTML comment markers that bloat SSR HTML and complicate streaming) and **delegated event listeners** on root/island containers.
  - **AVOID:** Full closure-extraction resumability (`$` lexical capture serialization) in v1. It introduces massive compiler complexity, subtle non-serializable closure bugs, and interaction latency on slow networks (clicking a button triggers a network fetch unless aggressively prefetched by a service worker). Selective island hydration + lazy-on-visible/on-interaction loading captures ~90% of the benefit at ~15% of the complexity.

### §1.7 Million.js (Block Virtual DOM)
- **`[FACT]` Mechanism & Status:** Million.js compiles React components into **Block Virtual DOM** structures—static HTML templates paired with an edit map of dynamic "holes"—diffing data arrays instead of traversing full VDOM trees ([million.dev](https://million.dev/)). With React Compiler 1.0 shipping in late 2025, Million.js occupies a niche targeting heavy data-table rendering overhead inside React rather than unnecessary re-renders.
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** The core insight that static DOM shape should be compiled once and only dynamic slots patched.
  - **AVOID:** Block VDOM itself—if you aren't constrained by React's runtime, direct fine-grained signal bindings (Solid/Svelte 5) are strictly simpler and faster than diffing edit maps.

### §1.8 Lit & Web Components
- **`[FACT]` Status:** Lit compiles/renders encapsulated Web Components with minimal runtime overhead and supports SSR via `@lit-labs/ssr` emitting **Declarative Shadow DOM** (`<template shadowrootmode="open">`), which is now Baseline Widely Available ([lit.dev](https://lit.dev/), [web.dev](https://web.dev/)).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Using Custom Elements (`<gx-island>`) as lightweight, zero-framework-overhead **island mount/lifecycle hosts** (`connectedCallback` / `disconnectedCallback` give automatic mount/unmount when HTML is swapped via forms, SSE, or client navigation—with zero manual DOM scanning!).
  - **AVOID:** Mandatory Shadow DOM for all application components, because Shadow DOM breaks global Tailwind CSS utility classes, form participation (unless using ElementInternals), and cross-component ARIA ID references (`aria-labelledby` across shadow roots).

### §1.9 Astro (Islands & Server Islands)
- **`[FACT]` Mechanism:** Astro popularized explicit **Islands Architecture** (`client:load`, `client:idle`, `client:visible`, `client:media`) shipping zero JS by default, and added **Server Islands** (`server:defer`), allowing a CDN-cached static HTML shell to defer personalized dynamic fragments fetched asynchronously from the server ([astro.build](https://astro.build/)).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Both **hydration triggers** (`load`, `visible`, `idle`, `interaction`) and the **Server Islands** concept (trivial to implement natively in Go via CDN-cached shell + lightweight async HTML fragment endpoints or out-of-order streaming!).
  - **AVOID:** Requiring users to wrap every interactive widget in a separate framework file just to get an island—let the `.gx` compiler infer islands automatically while still supporting explicit scheduling directives (`client:visible`, etc.).

### §1.10 htmx (v4.0) & Datastar (v1.0) *(Building on Round 1)*
- **`[FACT]` Status (from Round 1):** `htmx 4.0` (released Aug 28, 2026) rewrote on `fetch()` with built-in DOM morphing ([htmx.org](https://htmx.org/)); `Datastar v1.0` (Apr/May 2026) unified hypermedia SSE DOM patching with fine-grained client signals (`data-*`) and first-class Go SDK support ([data-star.dev](https://data-star.dev/)).
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Datastar's breakthrough idea of **pushing signal updates and DOM patches from Go over SSE**—combining Go goroutines/channels with `.gx` client signals is a massive differentiator over Next.js (see `§7.5`).
  - **AVOID:** Relying solely on server round-trips for purely local UI state (dropdowns, drag-and-drop, optimistic filters, complex forms).

### §1.11 TC39 Signals Proposal
- **`[FACT]` Status:** As of late 2026, the TC39 Signals proposal ([github.com/tc39/proposal-signals](https://github.com/tc39/proposal-signals)), championed by Daniel Ehrenberg, Rob Eisenberg, and maintainers from Angular, Vue, Solid, Preact, and Svelte, remains at **Stage 1** (exploration/prototyping via `signal-polyfill`). It targets a low-level standard reactive graph (`Signal.State`, `Signal.Computed`) for cross-framework interoperability rather than a direct UI authoring API.
- **`[OPINION]` ADOPT vs. AVOID:**
  - **ADOPT:** Design `.gx`'s tiny client signal runtime (~1 KB, inspired by `alien-signals` / TC39 Signal semantics: pull-push glitch-free lazy computed graph) so it can swap onto native `Signal` if/when browsers ship it years from now.
  - **AVOID:** Depending on `signal-polyfill` or assuming native browser Signals will arrive in 2027–2028.

### §1.12 The Native Tooling Speed Wave & Why TypeScript Chose Go (`tsgo` / TypeScript 7)
- **`[FACT]` Native Tooling Status (Late 2026):**
  - **esbuild** ([esbuild.github.io](https://esbuild.github.io/)): Go-native JS/TS/CSS bundler; uniquely embeddable directly inside a Go binary via `github.com/evanw/esbuild/pkg/api` (covered in Round 1).
  - **OXC** ([oxc.rs](https://oxc.rs/)) & **Rolldown / Vite 8** ([rolldown.rs](https://rolldown.rs/), [vite.dev](https://vite.dev/)): Vite 8 launched in **March 2026**, unifying dev and prod on Rust-based **Rolldown + Oxc**, eliminating the esbuild/Rollup split and delivering **10–30× faster production builds** (case studies reported: Linear 46s → 6s; Ramp/Beehiiv 57–64% cuts; exact company figures `[UNVERIFIED]` against primary engineering blogs).
  - **SWC** ([swc.rs](https://swc.rs/)) & **Turbopack** ([nextjs.org](https://nextjs.org/)): Next.js 16 made Rust-based Turbopack the default for both `next dev` and `next build` with filesystem caching; SWC remains a core Rust transform layer.
  - **Biome** ([biomejs.dev](https://biomejs.dev/)): Production-ready Rust formatter + linter replacing Prettier/ESLint in sub-second runs.
  - **Bun** ([bun.sh](https://bun.sh/)): Zig/Rust JS runtime, bundler, test runner, and fast package manager (5–10× faster `install` than `npm`).
- **`[FACT]` TypeScript 7 (`tsgo` / Project Corsa) — Status & Why Microsoft Chose Go:**
  - Announced by Anders Hejlsberg & Daniel Rosenwasser in **March 2025** ([github.com/microsoft/typescript-go](https://github.com/microsoft/typescript-go), [devblogs.microsoft.com/typescript](https://devblogs.microsoft.com/typescript/)); TypeScript 6.0 served as the final JS bridge release in early 2026; **TypeScript 7.0 shipped stable in mid-2026** (reported **July 8, 2026**; exact day `[UNVERIFIED]` against the official blog permalink, though mid-2026 GA and late-2026 7.1 RC are confirmed on `devblogs.microsoft.com/typescript`).
  - **Measured Gains:** **~8–12× faster** full builds and type-checking (e.g., VS Code codebase dropping from >2 min to ~10–11s; editor project load from ~17s to ~1.3s) with substantially lower memory usage.
  - **Caveat (Late 2026):** TS 7.0 shipped without a stable JS-callable programmatic compiler API (deferring API/IPC integration to 7.1+), temporarily keeping JS-plugin tools like `typescript-eslint` and template checkers bridging via TS 6.x or IPC.
  - **Why Go (over Rust/C++/C#)?** Per Anders Hejlsberg and the TypeScript team's official FAQ:
    1. **Lowest-level native language with Garbage Collection:** Compiler ASTs, symbol tables, and type graphs are cyclic, long-lived, and heavily pointer-linked. Porting them to Rust's borrow checker would require a full architectural rewrite rather than a clean port.
    2. **Explicit memory layout control:** Inline structs and flat slices give cache-friendly AST node layout without manual memory management.
    3. **Batch & LSP GC friendliness:** In CLI `tsc`, the process exits quickly (GC can largely be bypassed/deferred); in LSP mode, long-lived ASTs have predictable lifecycles.
    4. **Effortless shared-memory concurrency:** Goroutines let the checker parallelize file parsing and type-checking cleanly across cores.
- **`[OPINION]` Strategic Validation for `.gx`:** TypeScript 7 (`tsgo`) + `esbuild` + `templ` decisively settle any doubt about whether **Go is fast enough for a production UI compiler and LSP**. You get sub-50ms incremental builds, single-binary distribution, native `go/types` access, in-process `esbuild/pkg/api`, and zero Rust/C++ cgo friction.

### §1.13 Summary: What `.gx` Should Adopt vs. Avoid

| Source | ADOPT for `.gx` | AVOID for `.gx` |
| :--- | :--- | :--- |
| **React Compiler** | Static data-flow diagnostics | VDOM + memoization caches |
| **Svelte 5** | Explicit signal primitives + `cloneNode(true)` templates + built-in a11y warnings | Implicit mutable-variable magic (`Svelte 4`) |
| **Solid 2.0** | `dom-expressions` template cloning + direct node pointers + structured agent-ready error codes | Silent reactivity loss on props destructuring |
| **Vue Vapor** | Fine-grained no-VDOM output by default | Maintaining dual VDOM + non-VDOM runtimes |
| **Marko 6** | **Automatic compiler-driven server/client split**; 0-JS static subtrees | Unfamiliar `<let>`/`<for>` non-JSX tag syntax |
| **Qwik 2.0** | End-of-doc JSON state script (no HTML comment bloat); event delegation | Full lexical closure extraction (`$`) in v1 |
| **Lit / Astro** | Custom Elements as island mount hosts; `client:visible`/`idle` + Server Islands | Mandatory Shadow DOM for app-level styling |
| **Datastar / htmx 4** | SSE server-pushed signal/DOM updates; progressive HTML forms | Server round-trips for purely local UI state |
| **TypeScript 7 / esbuild** | Pure-Go compiler, goroutine-parallel passes, embedded `esbuild/pkg/api` | Requiring Node.js at build or runtime |

---

## §2. Modern Web Platform Features That Replace Framework Code

A major reason React + Next.js bundles balloon to 200+ KB is that they re-implement routing, transitions, portals, popovers, positioning, and scoping in userland JS. Below is the late-2026 platform inventory (verified against [web.dev](https://web.dev/) and [developer.mozilla.org](https://developer.mozilla.org/)).

| § | Feature | Baseline Status (Dec 2026) | Browser Support Notes | Framework Code Replaced |
| :--- | :--- | :--- | :--- | :--- |
| **§2.1** | **Same-Document View Transitions** (`document.startViewTransition`) | **Baseline Newly Available** (Oct 2025) | Chrome, Edge, Safari, Firefox 144+ (`[FACT]`) | Heavy JS route/state morph animation wrappers |
| **§2.2** | **Cross-Document View Transitions** (`@view-transition { navigation: auto; }`) | **Not Baseline** (Interop 2026 focus) | Chromium, Safari 18.2+; Firefox partial/experimental (`[FACT]`) | SPA shell just for page-to-page fades/shared-element transitions (use as progressive enhancement!) |
| **§2.3** | **Navigation API** (`window.navigation`) | **Baseline Newly Available** (Early 2026) | Chrome, Edge, Safari, Firefox (early 2026) (`[FACT]`) | 70%+ of custom `history.pushState` / `popstate` / scroll-restoration client router glue |
| **§2.4** | **Speculation Rules API** (`<script type="speculationrules">`) | **Not Baseline** (Limited: Chromium-only) | Chrome/Edge only (`[FACT]`) | Custom `<Link>` hover-prefetch JS queues (emit declaratively as zero-JS progressive enhancement, fall back to tiny fetch prefetch on Safari/Firefox) |
| **§2.5** | **Popover API** (`popover`, `popovertarget`) | **Baseline Newly Available** (2024–2025) | All core engines (`[FACT]`) | React Portals (`createPortal`), `z-index` stacks (uses Top Layer), click-outside/Esc light-dismiss listeners |
| **§2.6** | **`<dialog>` Element** (+ `::backdrop`, `@starting-style`) | **Baseline Widely Available** | All core engines (`[FACT]`) | Modal backdrop management, `inert` background handling, Escape key handling, basic modal focus return |
| **§2.7** | **CSS Anchor Positioning** (`anchor-name`, `position-anchor`, `position-area`, `position-try-fallbacks`) | **Baseline Newly Available** (Early 2026) `[UNVERIFIED: exact FF version 147]` | Chrome, Edge, Safari, Firefox (early 2026) | Basic Floating UI / Popper.js positioning & viewport flip logic for tooltips, dropdowns, popovers |
| **§2.8** | **Customizable `<select>`** (`appearance: base-select`, `::picker(select)`) | **Not Baseline** (Limited / Emerging) | Chromium-led; cross-engine parity still rolling out (`[FACT]`) | Custom JS `<Select>` dropdowns (once Baseline; today requires fallback or Zag.js `select` machine) |
| **§2.9** | **Declarative Shadow DOM** (`<template shadowrootmode="open">`) | **Baseline Widely Available** (Cross-engine since 2024) | Chrome, Edge, Safari, Firefox 123+ (`[FACT]`) | Client-side shadow-root hydration scripts for encapsulated third-party/leaf widgets |
| **§2.10** | **Import Maps** (`<script type="importmap">`) | **Baseline Widely Available** (Mar 2023) | All core engines (`[FACT]`) | Runtime module loaders; lets dev mode or lightweight pages map bare ESM specifiers cleanly |
| **§2.11** | **CSS `@scope`** | **Baseline Newly Available** (Late 2025) | Chrome, Edge, Safari, Firefox 146+ (`[FACT]`) | Compiler-generated CSS scoping hashes / CSS Modules runtime indirection (enables donut scoping natively!) |
| **§2.12** | **CSS `@layer`** | **Baseline Widely Available** (Mar 2022) | All core engines (`[FACT]`) | Specificity hacks, `!important` wars, runtime CSS-in-JS cascade ordering |
| **§2.13** | **CSS Container Queries** (Size; Style queries) | **Baseline Widely Available** (Size: 2023/2024); Style queries `[UNVERIFIED]` | All core engines for size queries (`[FACT]`) | `ResizeObserver`-based JS responsive layout hooks inside reusable components |
| **§2.14** | **CSS Nesting** | **Baseline Widely Available** (Aug 2023) | All core engines (`[FACT]`) | Sass/Less/PostCSS nesting preprocessors |
| **§2.15** | **CSS `:has()`** | **Baseline Widely Available** (Dec 2023) | All core engines (`[FACT]`) | JS state classes toggling parent styles based on child `:checked`, `:focus-within`, `:invalid`, or empty state |
| **§2.16** | **CSS Scroll-Driven Animations** (`scroll()`, `view()`, `animation-timeline`) | **Baseline Newly Available** (Late 2026) `[UNVERIFIED: exact FF version 159]` | Chrome, Edge, Safari, Firefox (late 2026) | `IntersectionObserver` + `scroll` event + `rAF` parallax/progress/reveal JS libraries |
| **§2.17** | **Invoker Commands** (`command`, `commandfor`) | **Baseline Newly Available** (Dec 2025) | Chrome 135, Firefox 144, Safari 26.2 (`[FACT]`) | Zero-JS buttons opening/closing `<dialog>` (`show-modal`, `close`) and popovers (`toggle-popover`) without `onClick` handlers! |
| **§2.18** | **Interest Invokers** (`interestfor`, `:interest-target`) | **Not Baseline** (Limited / Experimental) | Chrome/Edge 149+ only; no Firefox/Safari (`[FACT]`) | Hover-triggered tooltip/preview-card JS timers (cannot rely on exclusively yet; progressive enhancement only) |

### §2.19 Strategic Takeaway for `.gx` (`[OPINION]`)
1. **Your client router can be <1.5 KB:** Built directly on the Baseline **Navigation API** + **Same-Document View Transitions** (with automatic fallback to standard MPA + **Cross-Document View Transitions** + **Speculation Rules** for non-SPA pages).
2. **Zero-JS UI controls are now real:** Combining `<dialog>` + **Popover API** + **Invoker Commands (`commandfor`)** + **CSS Anchor Positioning** + `:has()` means modals, disclosure menus, basic dropdowns, and styled tooltips need **zero client JavaScript** on Baseline 2026 browsers—and zero client island bundles emitted by `.gx`!
3. **Native CSS `@scope` + `@layer`** can replace heavyweight CSS-in-JS and simplify `<style>` blocks inside `.gx` files dramatically (with optional class-hash fallback if older browser support is requested).
4. **Progressive Enhancement Tiering:** Rely unconditionally on Baseline Widely/Newly Available features (`<dialog>`, Popover, `commandfor`, Navigation API, Same-Doc View Transitions, `@scope`, `@layer`, `:has()`, Container Queries, Anchor Positioning); emit non-Baseline features (`Speculation Rules`, Cross-Doc View Transitions, `base-select`, `interestfor`) strictly as progressive enhancements with graceful fallback.

---

## §3. Compiler Design for `.gx`

### §3.1 What a Unified Go + Template Compiler Can Do That React Compiler Cannot (`[OPINION]`)
React Compiler operates strictly inside JavaScript/TypeScript on a single side of the network boundary (and without full cross-file type guarantees). A `.gx` compiler written in Go that sees **both Go types (via `go/types`) and the full component template** unlocks capabilities structurally impossible for React Compiler:

1. **Full Static Template Type-Checking via `go/types`:** Every prop, loop variable, Go method call, route parameter, and form field is verified by Go's actual type checker—zero `any` escape hatches, zero runtime prop-type mismatches.
2. **Automatic Server/Client Split (Marko 6-style Reactivity Tainting):** The compiler runs a static taint pass:
   - Expressions referencing only Go props, constants, or pure Go functions → **Server-only**. Compiled straight to `io.Writer` string writes (`~12 µs/render` per local M4 benchmarks), emitting **0 bytes of client JS**.
   - Expressions referencing client signals (`signal()`, `derived()`), DOM refs, or browser event handlers (`onClick`, `onInput`) → **Client-reactive**. Compiler automatically extracts the minimal island boundary, emits a tiny client JS module (`cloneNode(true)` + signal bindings), and serializes **only the exact Go struct fields** crossing the boundary!
3. **Static Hoisting & Dual-Target Template Optimization:**
   - *Server target (`*_gx.go`):* Adjacent static HTML chunks are coalesced into single byte-slice literals (`w.Write(lit_0)`) with compile-time HTML/attribute context escaping (zero runtime template parsing like `html/template`'s 180 µs reflection overhead).
   - *Client target (`*_gx.client.ts`):* Static markup inside interactive islands is hoisted into `<template>` strings cloned once via `cloneNode(true)`, with compiled child-node traversal paths (`n.firstChild.nextSibling`) and direct reactive text/attribute mutators.
4. **Zero-JS Static Subtrees Inside Interactive Islands ("Donut Islands"):** If an interactive `<Tabs>` component wraps static server-rendered Go children (slots), the compiler renders the slot HTML purely in Go and passes a DOM slot anchor (`<gx-slot>`) without serializing the child HTML/data into client JSON or bundling child component code!
5. **Per-Route CSS & JS Code Splitting:** Because the compiler knows the exact component dependency graph per route, it builds explicit entry points for `esbuild/pkg/api` (`Splitting: true`, `Metafile: true`) and injects exact `<link rel="modulepreload">` and route-scoped CSS links in the Go-rendered `<head>`.
6. **Automatic Prefetch & Speculation Rules:** Seeing all `<Link to={...}>` targets statically lets the compiler emit route-specific `<script type="speculationrules">` (Chromium) and hover-prefetch hints automatically.
7. **Compile-Time Accessibility (a11y) & HTML Validity Lints:** Like Svelte's compiler, `.gx` can enforce valid HTML nesting (e.g., disallowing `<button>` inside `<a>` or `<div>` inside `<p>`, which causes hydration mismatches!) and a11y rules (`<img>` without `alt`, interactive `onClick` on `<div>` without role/keyboard handler, `<label>` without `for`/input) directly in the compiler & LSP.
8. **Lightweight Resumability vs. Selective Island Hydration:**
   - Full Qwik-style resumability requires serializing arbitrary JS lexical scopes into micro-chunks—very high compiler complexity.
   - **Recommended `.gx` hybrid ("Resumable Islands"):** Server renders complete HTML, attaches a single `<script type="application/gx-state">` JSON block at document end (Qwik 2.0 lesson), and wraps each interactive island in a lightweight custom element `<gx-i id="i1" mod="Counter" on="visible|load|click">`. When triggered (or via delegated click/input listener on `document`), the ~2–3 KB runtime binds signals directly to existing SSR DOM nodes via compiled node paths—**zero VDOM tree recreation, zero HTML comment bloat, and zero JS execution for untouched islands!**

### §3.2 Compiler Architecture Comparison & Recommended `.gx` Pipeline

**`[FACT]` How Leading Compilers Structure Their Pipelines:**
- **Svelte 5** ([github.com/sveltejs/svelte](https://github.com/sveltejs/svelte)): `1-parse` (custom state-machine HTML/CSS parser + `@sveltejs/acorn-typescript`) → `2-analyze` (lexical scope graph, rune/reactivity tracking, CSS selector scoping, a11y checks → `ComponentAnalysis`) → `3-transform` (dual client `$.from_html` + SSR string codegen + source maps).
- **SolidJS / `dom-expressions`** ([github.com/ryansolid/dom-expressions](https://github.com/ryansolid/dom-expressions), Solid 2.0): Oxc Rust parser/AST → JSX static/dynamic classification → template hoisting + DOM path synthesis → signal effect wrapping.
- **Marko 6** ([github.com/marko-js/marko](https://github.com/marko-js/marko)): `htmljs-parser` → Marko AST → `@marko/translator-tags` (Babel-based static data-flow analysis for expression-level server/client splitting) → dual streaming HTML + fine-grained DOM codegen.
- **`templ`** ([github.com/a-h/templ](https://github.com/a-h/templ)): `parser/v2` (hybrid HTML + Go expression parser → AST) → structural validation → `generator` (emits idiomatic `*_templ.go` streaming to `io.Writer` + exact line/col `SourceMap`).

**`[OPINION]` Recommended 6-Stage `.gx` Compiler Pipeline (100% Pure Go):**

```text
  file.gx
     │
     ▼  [1. Lex & Parse]        Hand-written recursive-descent Go parser (fast, great error recovery)
  gx.AST                        Splits: Go header/props, JSX-like template, client <script>/signals, <style>
     │
     ▼  [2. Type & Bind]        go/packages + go/types on Go declarations & server expressions;
  TypedAST                      lightweight TS/JS parser (or esbuild/tsgo) on client expressions
     │
     ▼  [3. Analyze]            • Reactivity tainting (Server-only vs. Client-reactive split)
  AnalysisIR                    • Minimal prop-field extraction (tracks exact Go fields read by client)
     │                          • HTML nesting + ARIA/a11y static lints
     │                          • CSS @scope / class-hash scoping & unused-selector warnings
     │
     ▼  [4. Lower to Dual IR]   • ServerIR: coalesced static byte slices + Go expressions + island shells
  ServerIR + ClientIR           • ClientIR: hoisted cloneNode templates + node-walk paths + signal graph
     │
     ▼  [5. Codegen + Maps]     • Emits *_gx.go (pure Go io.Writer renderer + typed prop/action glue)
  Go + TS + CSS + SourceMaps    • Emits .gx/client/*_gx.ts (only for components with client reactivity!)
     │                          • Emits .gx/css/*.css + bidirectional SourceMaps (.gx ↔ .go, .gx ↔ .ts)
     │
     ▼  [6. Bundle]             In-process esbuild/pkg/api (ESM code splitting, hashing, Metafile)
  Prod Embed / Dev Memory       + Tailwind v4 Oxide standalone CLI (if Tailwind enabled)
```

### §3.3 Incremental Compilation, Caching & Diagnostic Quality (`[OPINION]`)
- **Incremental Compilation:** Follow Go's build cache model + `templ`'s `-lazy` concept, but upgrade from `mtime` to **two-tier content hashing**:
  1. *File body hash:* Skip reparsing unchanged `.gx` files.
  2. *Exported interface hash (component prop signature + emitted client-island boundary signature):* Editing HTML or styling inside a component body does **not** invalidate downstream callers or force `esbuild` to rebuild unrelated routes.
- **Source Maps:** Emit exact bidirectional byte-offset & line/column maps (`gx.SourceMap`) during Stage 5—both `.gx` ↔ `*_gx.go` (for `gopls` and Go panic stack traces!) and `.gx` ↔ `.gx/client/*.ts` (for browser DevTools and `esbuild` chained source maps).
- **Error Message Quality:** Invest early in **Rust/Elm/Solid 2.0-class diagnostics**:
  - Stable error codes (`GX0104: Server-only value used in client handler without serialization`).
  - Multi-span source excerpts with underlines and concrete `help:` fix suggestions.
  - `--format=json` diagnostic output so editors, CI, and AI coding agents can parse and fix errors deterministically.

### §3.4 Editor / LSP Integration (The `templ` + `gopls` Blueprint & Dual-Language Challenge)
- **`[FACT]` How `templ` Does It:** `templ lsp` runs a JSON-RPC **LSP proxy** sitting between the editor and `gopls` ([templ.guide](https://templ.guide/), [github.com/a-h/templ](https://github.com/a-h/templ)). On every editor request (`completion`, `hover`, `definition`, `diagnostics`), `templ lsp` remaps `.templ` cursor coordinates through its in-memory `SourceMap` into `*_templ.go` coordinates, forwards to `gopls`, and maps `gopls`'s responses back to `.templ`. This delivers full Go semantic intelligence without reimplementing a Go type checker.
- **`[OPINION]` The Dual-Language LSP Challenge for `.gx`:** Unlike `templ` (which only embeds Go), `.gx` contains **Go** (server props, control flow, server expressions) AND **TypeScript/JS** (client signals, event handlers) AND **HTML/CSS**.
  - **Recommended LSP Strategy (`gx lsp` Multi-Proxy / Virtual Documents):**
    1. Keep the `templ`-proven **`gopls` proxy** for all Go regions (props, imports, server expressions, route types).
    2. For client TypeScript regions, project virtual `.ts` documents (with generated Go→TS prop declarations at the top!) and proxy to **`tsgo` (TypeScript 7's Go LSP)** or standard TS language server—because TypeScript 7 is a fast native Go binary, spawning and proxying it alongside `gopls` gives sub-50ms completions in *both* Go and TS inside the same `.gx` file!
    3. Handle HTML tags, component attribute completions, Tailwind class triggers, and a11y diagnostics natively inside `gx lsp` using the `.gx` AST.
  - **Crucial Simplicity Alternative to Consider:** Restrict client reactivity inside `.gx` to a clean, small typed expression subset (or place complex client logic in sibling `*.client.ts` files that `tsgo` already handles natively without proxying!). Putting heavy client logic in `*.client.ts` cuts LSP complexity by **~60%** while still letting `gx lsp` type-check all Go and template bindings via `gopls`!

---

## §4. End-to-End Type Safety

### §4.1 How Industry Leaders Achieve E2E Type Safety (`[FACT]`)
- **TanStack Router** ([tanstack.com/router](https://tanstack.com/router)): A build/watcher plugin scans route files and generates `routeTree.gen.ts`, using TypeScript **global module declaration merging** (`declare module '@tanstack/react-router'`) so `<Link to="/posts/$id" params={...} search={...} />` gets zero-import type inference across the app.
- **tRPC** ([trpc.io](https://trpc.io/)): Zero-codegen pure TypeScript type inference—exports `type AppRouter = typeof appRouter` from the backend so client hooks (`trpc.user.get.useQuery`) update instantly via the TS LSP without a build step (only works when server and client are both TypeScript).
- **React Router v7 (Framework Mode)** ([reactrouter.com](https://reactrouter.com/)): Generates per-route virtual `.d.ts` files inside `.react-router/types/.../+types/<route>.d.ts` and uses `tsconfig.json`'s `rootDirs` to let route files import `type { Route } from "./+types/product"` for typed `loaderData`, `actionData`, and `params`.
- **`templ`** ([templ.guide](https://templ.guide/)): Compiles templates directly to Go functions (`templ Card(u User)`), so Go's compiler and `gopls` enforce end-to-end server type safety with zero serialization chasm.

### §4.2 What `.gx` Achieves When One Compiler Owns Both Sides (`[OPINION]`)

| Boundary | Traditional Go + React (or Next.js) | `.gx` Unified Compiler |
| :--- | :--- | :--- |
| **Go Structs → Server Component Props** | JSON serialize + `tygo` codegen + runtime JSON parse | **Direct Go function arguments** (`func PostPage(p PostProps)`). Zero serialization, zero bridge, `go/types` checked. |
| **Routes & `<Link>`** | String paths (Next.js) or TS-only `routeTree.gen.ts` (TanStack) | Compiler scans `routes/`, emits a Go `routes` package (`routes.Post(routes.PostParams{ID: 42})`) AND matching TS route helpers. Typos or missing params fail `go build`! |
| **Forms & Server Actions** | Separate Zod schema on client + Go struct + manual `r.FormValue` parsing | **Single Go Action struct** (`type CreatePostInput struct { Title string \`form:"title" validate:"required,min=3"\` }`). Compiler verifies `<Form action={CreatePost}>` `<input name="title">` fields exist on the Go struct, auto-generates CSRF + Go decoder + typed client optimistic hook + HTML5 `required`/`minlength` attributes! |
| **Go Data → Client Signals** | Entire loader payload dumped into `__NEXT_DATA__` JSON (risking bloat & PII leaks) | **Compiler-driven projection:** `.gx` tracks which exact fields of a Go struct are read inside client signals/handlers, generates a minimal TS interface *only for those fields*, and emits a Go serializer writing only those fields into the island state JSON! |
| **Client Signals & Events** | Untyped strings or manual TS wrappers | Strongly typed `Signal[T]` / `signal<T>()` with generated `.d.ts` bridges from Go structs (replacing manual `tygo.yaml` setups). |

---

## §5. Styling & Design: Reproducing the Exact Modern React Aesthetic

**The Core Question:** *Can `.gx` reproduce the exact look, feel, typography, spacing, micro-interactions, and polish of a top-tier modern React site (Next.js + Tailwind + shadcn/ui + Radix/Base UI + Framer Motion)?*

**Short Answer (`[OPINION]`):** **Visuals = 100% identical out of the box.** **Micro-interactions & animations = ~90–95% identical with minimal JS.** **Accessible interactive primitives = ~85–95% achievable via native platform APIs + Zag.js state machines (with real work on complex composite widgets).**

### §5.1 Tailwind CSS v4 (Oxide Engine & Standalone CLI)
- **`[FACT]` Status & Architecture:** Tailwind CSS v4.0 shipped on **January 22, 2025** ([tailwindcss.com](https://tailwindcss.com/)). It replaced the JS/PostCSS pipeline with the Rust-based **Oxide engine** embedding **Lightning CSS**: full builds are up to **5× faster** and incremental builds run in microseconds.
- **`[FACT]` CSS-First Config & Native Variables:** `tailwind.config.js` is replaced by `@import "tailwindcss";` and `@theme { ... }` directly in CSS; every token automatically becomes a native CSS custom property (`--color-*`, `--spacing-*`), using modern CSS features (`@layer`, `@property`, `oklch()`, `color-mix()`).
- **`[FACT]` Standalone Zero-Node CLI:** Tailwind v4 ships a **standalone native executable** (`tailwindcss`) requiring **zero Node.js**, with fast Rust heuristic file scanning that respects `.gitignore` and extracts class candidates from **any text-based template format**—including `.gx` files!
- **`[OPINION]` Fit for `.gx`:** **10/10 drop-in fit.** A `.gx` component using Tailwind v4 classes produces byte-for-byte identical CSS to Next.js + Tailwind v4. Your Go CLI can auto-download/invoke the Tailwind v4 standalone binary in watch/build mode (just like Rails/Phoenix/Laravel do) with zero Node dependency.

### §5.2 Compile-Time CSS Approaches & Lightning CSS
- **`[FACT]` Ecosystem Comparison:**
  - **CSS Modules:** Supported natively inside `esbuild/pkg/api` (`*.module.css`) with zero runtime overhead.
  - **Svelte-Style Scoped `<style>`:** Zero-runtime scoping via unique compiler class hashes (`.btn.svelte-xxxx`). In late 2026, `.gx` can alternatively compile `<style scoped>` directly to **Baseline CSS `@scope`** (`§2.11`) with zero class-name mangling!
  - **vanilla-extract** ([vanilla-extract.style](https://vanilla-extract.style/)): Zero-runtime `.css.ts` evaluated at build time; requires executing TS at build time (poor fit for zero-Node Go builds).
  - **StyleX** ([stylexjs.com](https://stylexjs.com/)): Meta's atomic compile-time CSS with deterministic property merging (`stylex.props()`); relies on JS bundler plugins (`@stylexjs/unplugin`).
  - **Panda CSS** ([panda-css.com](https://panda-css.com/)): AST-extracted atomic CSS + token recipes (`cva`); JS/TS toolchain centric.
  - **Lightning CSS** ([lightningcss.dev](https://lightningcss.dev/)): Rust CSS parser/bundler/minifier/transpiler already embedded inside Tailwind v4.
- **`[OPINION]` Recommendation for `.gx`:** Support **Tailwind v4** (first-class default) + **native `<style scoped>` compiled via CSS `@scope` (or hash-scoping)** + **standard CSS / CSS Modules via `esbuild`**. Do *not* build a proprietary CSS-in-JS engine.

### §5.3 Design Tokens (W3C DTCG 1.0)
- **`[FACT]` Status:** The W3C Design Tokens Community Group (DTCG) published its **first stable 1.0 specification (`2025.10`)** ([designtokens.org](https://www.designtokens.org/)). It defines a standard JSON format (`.tokens.json` with `$value` and `$type` keys for primitives and composites like typography/shadows), now broadly supported by Figma, Penpot, Tokens Studio, and Style Dictionary v4+.
- **`[OPINION]` Fit for `.gx`:** Because Go parses JSON effortlessly, a 150-line optional `.gx` compiler pass can compile `.tokens.json` (W3C DTCG 1.0) directly into Tailwind v4 `@theme` CSS variables and typed Go token constants.

### §5.4 The Hard Part: Accessible Interactive Behavior (Radix / Base UI vs. Framework-Agnostic Libraries)
- **`[FACT]` Ecosystem Shift in shadcn/ui (2025–2026):** `shadcn/ui` officially added **Base UI** (`@base-ui/react`, built by the MUI + Floating UI + ex-Radix team) in Dec 2025/Jan 2026 and made **Base UI the default primitive library for new projects in July 2026** alongside Radix ([ui.shadcn.com](https://ui.shadcn.com/), [base-ui.com](https://base-ui.com/)). Both Base UI and Radix are **React-only**.
- **`[FACT]` Headless Behavior Libraries Evaluated for `.gx`:**

| Library | Architecture | Framework Support | Component Count | Usability in `.gx` |
| :--- | :--- | :--- | :--- | :--- |
| **Zag.js** ([zagjs.com](https://zagjs.com/)) | **Finite State Machines (FSM)** decoupled from rendering; ships **`@zag-js/vanilla`** (`VanillaMachine`, `normalizeProps`, `spreadProps`) | **Framework-agnostic** (Vanilla JS + official React/Vue/Solid/Svelte adapters) | **40+** (Dialog, Menu, Combobox, DatePicker, TreeView, Tabs, Slider, Toast, Popover, Select, etc.) | **BEST FIT.** Write one ~150-line `@gx/zag` adapter connecting `Zag` machines to `.gx` signals & DOM refs—unlocks 40+ WCAG-compliant widgets immediately! |
| **Ark UI** ([ark-ui.com](https://ark-ui.com/)) | Component wrappers around Zag.js | React, Vue, Solid, Svelte | 40+ | Reference implementation for how to structure `.gx` primitives over Zag.js |
| **Base UI** ([base-ui.com](https://base-ui.com/)) | React hooks/context + render props + `Positioner` | **React only** | ~35+ | Cannot run directly; great API design reference (prefer explicit composition over Radix's `asChild`/`Slot` magic) |
| **Melt UI / Bits UI** ([melt-ui.com](https://www.melt-ui.com/), [bits-ui.com](https://bits-ui.com/)) | Svelte actions/builders (Melt) vs. Svelte 5 Runes components (Bits UI, powering `shadcn-svelte`) | **Svelte only** | 30–40+ | Cannot run directly; Bits UI proves a non-React signal framework can match `shadcn/ui` ergonomics 1:1 |
| **Headless UI** ([headlessui.com](https://headlessui.com/)) | Minimal Tailwind-oriented primitives | React, Vue | ~10 | Too small & framework-coupled |
| **Floating UI** ([floating-ui.com](https://floating-ui.com/)) | Pure JS/DOM positioning & collision engine (`@floating-ui/dom`) | **Framework-agnostic** | Positioning only | **Directly usable** via `esbuild` for advanced positioning (context menus, virtual elements, arrow coordinates) where CSS Anchor Positioning isn't enough |

- **`[OPINION]` Native Platform vs. Zag.js Split:**
  - **Use Native Platform (0 KB JS!)** for: Modals (`<dialog>` + `commandfor="show-modal"`), simple popovers/disclosures (`popover` + `commandfor="toggle-popover"` + CSS Anchor Positioning), accordion (`<details name="...">`), simple tooltips/toggles, form validation states (`:user-invalid`, `:has()`).
  - **Use Zag.js (`@zag-js/*` via `.gx` signal adapter)** for: **Combobox/Autocomplete, Multi-Select, Date/Time Picker, Nested Dropdown/Context Menus with roving tabindex & typeahead, Command Palette (`cmdk`-style), TreeView, Range Slider, Toast Queue, Pin Input.** Native HTML still does NOT solve complex ARIA composite keyboard navigation, typeahead search, or virtualized listboxes.

### §5.5 Animation: View Transitions, WAAPI, and Motion (`motion.dev`)
- **`[FACT]` Motion (formerly Framer Motion):** Rebranded at [motion.dev](https://motion.dev/), Motion ships a first-class **vanilla JS `animate()` engine** with two bundle tiers:
  - **Mini engine (~3.2–3.3 KB min+gzip):** Pure **Web Animations API (WAAPI)** hardware-accelerated animations with automatic unit inference and `.finished` polyfill.
  - **Hybrid engine (~22–23 KB min+gzip):** WAAPI + JS fallback for independent transforms, motion values, timelines, and sequences.
  - **Physics Springs:** Pre-calculates spring physics curves and compiles them into native CSS **`linear()` easing functions** running off the main thread!
- **`[OPINION]` Fit for `.gx`:** Combining **CSS Transitions + `@starting-style`** (enter/exit of `<dialog>`/`popover`), **Scroll-Driven Animations** (Baseline late 2026), **View Transitions** (route/layout morphs), and **Motion vanilla JS (`motion` mini ~3.3 KB)** reproduces >90% of the Framer Motion look and feel with a fraction of the React runtime cost.

### §5.6 Concrete Parity Matrix: `.gx` vs. Next.js + Tailwind + shadcn/ui + Motion (`[OPINION]`)

| Category | Parity Status | Details |
| :--- | :--- | :--- |
| **Visual styling, dark mode, responsive design, typography, tokens** | **100% Identical** | Tailwind v4 Oxide standalone CLI + CSS variables + W3C DTCG tokens produce identical CSS output. |
| **Basic interactive UI (Buttons, Cards, Badges, Alerts, Modals, Accordions, Simple Popovers)** | **100% Identical (Often Faster / 0 KB JS)** | Native `<dialog>`, Popover API, Invoker Commands, `<details name>`, CSS Anchor Positioning + Tailwind classes. |
| **Complex Headless UI (Combobox, Command Menu, Select, DatePicker, Dropdown, Tabs, Toast)** | **Needs Thin Wrapping / Porting** | Port shadcn Tailwind markup into `.gx` components backed by `@zag-js/*` machines (zero need to rewrite ARIA/keyboard logic from scratch!). |
| **Micro-interactions, Springs, Scroll Reveals, Route Transitions** | **~90–95% Identical** | Motion (`motion.dev`) vanilla JS (~3.3 KB WAAPI + springs) + View Transitions + Scroll-Driven Animations + `@starting-style`. |
| **Genuinely Hard Gaps** | **Significant Effort / Escape Hatch Needed** | 1. Framer Motion's cross-tree `layoutId` / `<AnimatePresence>` shared-layout magic (partially replaced by `document.startViewTransition` with `view-transition-name`, though less composable for interruptible drag gestures).<br>2. Heavy React-only ecosystem widgets (React-only rich-text editors, React-only charting libs like Recharts/Tremor) — solve by using framework-agnostic cores (`@tanstack/table-core`, `tiptap/core`, `echarts`/`uplot`/`chart.js`, `dnd-kit`/Pragmatic Drag and Drop).<br>3. SSR + hydration of floating portals without flicker (avoid portals where native Top Layer `<dialog>`/`popover` works!). |

---

## §6. Ecosystem Porting Strategy ("Port Good Things Into Our Own Spec & Keep Them Updated")

### §6.1 Evaluation of Prior Art
1. **`shadcn/ui` Copy-Paste Registry Model (`[FACT]`):** Evolved into a standardized JSON distribution spec (`registry.json`, `registry-item.json` at [ui.shadcn.com/docs/registry](https://ui.shadcn.com/docs/registry)) supporting decentralized GitHub registries (`npx shadcn add @owner/repo/item`), private auth, Tailwind token injection, and AI agent skills (`shadcn/skills`). **Lesson (`[OPINION]`):** Distributing source code into the user's repo—rather than opaque `node_modules` black boxes—eliminates version-lock pain and lets components be idiomatic `.gx` files.
2. **Zag.js Framework Adapter Pattern (`[FACT]`):** Keeps 95% of complex UI behavior (ARIA, keyboard state machines, focus management, DOM event handling) in framework-agnostic TypeScript machines (`@zag-js/*`), while each framework maintains only a tiny adapter (`@zag-js/react`, `@zag-js/solid`, `@zag-js/svelte`, `@zag-js/vanilla`) ([zagjs.com](https://zagjs.com/)). **Lesson (`[OPINION]`):** Never manually port Radix's React internals when Zag.js already separates behavior from framework rendering!
3. **Builder.io Mitosis (`[FACT]`):** Compiles a restricted Solid-inspired JSX subset (`.lite.tsx`) via JSON AST to React, Vue, Svelte, Solid, Qwik, etc. ([mitosis.builder.io](https://mitosis.builder.io/)). **Limitations (`[FACT]`/`[OPINION]`):** Enforces a "lowest common denominator" reactivity subset, struggles with complex closures/hooks, produces hard-to-debug generated output with indirect stack traces, and accumulates per-framework `overrides/` files as upstream frameworks evolve. Also, Mitosis works when *you author the source* in `.lite.tsx`—it cannot ingest arbitrary third-party React components from npm.
4. **Lit / Web Components as Interop Layer (`[FACT]`/`[OPINION]`):** Works cleanly for **self-contained leaf widgets** (code editors, maps, video players, specialized charts) via Declarative Shadow DOM + Custom Elements. Breaks down for **design-system primitives** (buttons, dialogs, form inputs) because Shadow DOM blocks Tailwind utility classes, complicates form submission, and isolates ARIA references.
5. **Automated JSX/TSX → Own-Format Codemods/Transpilers (`[FACT]`/`[OPINION]`):** Deterministic AST converters hit a hard ceiling (~40–60% mechanical scaffolding) because of deep semantic mismatches:
   - React's snapshot re-render model vs. fine-grained signal accessors (tracking every read/closure safely is undecidable in arbitrary JS).
   - `useEffect` stale-closure hacks vs. auto-tracked reactive effects.
   - React `asChild`/`Slot` and dynamic render-props vs. static template slots.
   - Arbitrary `items.map()` / early-return control flow vs. keyed reactive list primitives.
   - **Notable 2026 Industry Signal (`[FACT]`):** Even `shadcn/ui` abandoned pure deterministic codemods for its own Radix → Base UI migration, shipping **AI Agent Migration Skills** (`shadcn-ui/ui/migrate-radix-to-base`) to migrate component-by-component with compiler/typecheck verification!

### §6.2 Recommended Concrete Porting & Sync Strategy (`[OPINION]`)

Adopt a **3-Tier Strategy** that minimizes maintenance burden while giving high-velocity access to the best of the JS/React ecosystem:

#### Tier 1: Direct Consumption of Framework-Agnostic JS Cores (Zero Porting!)
Because `.gx` bundles client code with `esbuild/pkg/api`, consume mature **headless/core JS libraries directly** without porting them:
- **UI State Machines:** `@zag-js/*` (40+ accessible components)
- **Positioning:** `@floating-ui/dom` (when CSS Anchor Positioning isn't enough)
- **Animations:** `motion` (vanilla JS WAAPI + springs)
- **Data/Complex Logic:** `@tanstack/table-core`, `@tanstack/virtual-core`, `@tanstack/form-core`, `@tiptap/core`, `@atlaskit/pragmatic-drag-and-drop`, `echarts` / `uplot`, `date-fns` / `Temporal`
- Write thin, idiomatic `.gx` bindings (`@gx/ui`, `@gx/table`, etc.) once—upstream bugfixes flow in automatically via package updates.

#### Tier 2: Own `.gx` Component Registry (shadcn-Style JSON Spec)
- Define a `gx-registry.json` schema modeled on shadcn's `registry-item.json` (declaring `.gx` source files, Go helper structs, npm core dependencies like `@zag-js/dialog`, Tailwind `@theme` CSS tokens, and SPDX license metadata).
- Ship `gx add button dialog combobox` to copy clean, idiomatic `.gx` files directly into the developer's project.

#### Tier 3: Semi-Automated Porting + Upstream Drift Tracking (For Curated React/UI Gems)
When porting a curated React component (e.g., a shadcn/ui block, a clever React UI pattern, or a Base UI visual recipe):
1. **Deterministic AST Pre-Processor (40–60% work):** A small Go/TS tool parses the upstream TSX, extracts Tailwind class strings, HTML structure, variant maps (`cva`), and TypeScript prop interfaces into a `.gx` skeleton.
2. **Compiler-Verified LLM Porting Skill (Remaining 40–60%):** Follow shadcn's 2026 playbook—pair an agent skill documenting `.gx`'s exact idioms (signals, Zag.js bindings, native `<dialog>`/Popover) with `gx check --json` + `go test` + Playwright visual/a11y verification in a tight loop.
3. **Upstream Provenance & Diff-Based Sync (`gx-ports.lock.json`):** Every ported component records:
   ```json
   {
     "component": "ui/combobox.gx",
     "upstream": {
       "repo": "shadcn-ui/ui",
       "path": "apps/v4/registry/new-york-v4/ui/combobox.tsx",
       "commit": "<sha>",
       "license": "MIT"
     },
     "lastSyncedAt": "2026-12-06",
     "syncStrategy": "markup-and-classes-only"
   }
   ```
   A built-in CLI command (`gx port check`) queries GitHub APIs/git diffs between `commit` and upstream `HEAD` **only for the tracked file paths**, automatically enforces an **SPDX license allowlist** (`MIT`, `Apache-2.0`, `BSD-2-Clause`, `BSD-3-Clause`, `ISC`—rejecting GPL/proprietary code), and prints focused diffs so you selectively cherry-pick upstream accessibility/styling improvements in minutes instead of re-porting from scratch.

---

## §7. Ambitious Vision: 10 Ways `.gx` Can Be Genuinely Better Than Next.js for a Go Developer (`[OPINION]`)

Rather than building "a smaller Next.js in Go," `.gx` should exploit what **owning a single Go compiler + HTTP server + fine-grained client runtime** makes uniquely possible:

| § | Differentiating Idea | Problem Solved | Technique | Prior Art | Difficulty |
| :--- | :--- | :--- | :--- | :--- | :---: |
| **§7.1** | **Compiler-Enforced Client Prop Projection (Anti-PII Leak & Zero Over-Fetching)** | Next.js/Remix routinely serialize huge DB structs into `__NEXT_DATA__`, bloating HTML and accidentally leaking sensitive fields (emails, internal flags, hashes) to the browser. | `.gx`'s Go AST analyzer tracks exact struct fields read inside client-reactive expressions and generates a minimal JSON encoder containing **only those fields** (plus a compile-time `gx:"secret"` tag that forbids client crossing!). | Marko 6 serialization pruning; GraphQL fragment masking | **M** |
| **§7.2** | **Automatic Expression-Level Server/Client Split at ~12 µs Go SSR** | React requires manual `"use client"` directives and still executes JS for SSR (~116 µs in Node, ~10.7 ms in goja). | Compiler taints reactive subtrees automatically: static/Go-only markup compiles to coalesced `io.Writer` byte-slice writes (zero JS shipped, ~12 µs/render); interactive subtrees emit tiny fine-grained signal islands. | Marko 6 Tags API + `templ` `io.Writer` codegen | **L** |
| **§7.3** | **Single-Source-of-Truth Go Forms & Progressive Server Actions** | Next.js requires duplicating form types/validation across Zod, React Hook Form, and server handlers; React Flight Server Actions suffered CVE-2025-55182 RCE. | Define one Go Action struct with `form`/`validate` tags. Compiler validates `<input name>` at build time, emits HTML5 constraint attributes + CSRF token + typed Go decoder + progressive-enhancement `<Form>` that works with JS disabled and upgrades to optimistic signal updates when JS loads. | Remix/RRv7 Actions + Go struct tags + `templ` | **M** |
| **§7.4** | **Single-Binary Zero-Node Deploy with Built-in `singleflight` ISR & SWR** | Next.js requires Node/Docker/Vercel infrastructure and complex external cache adapters; cold starts and memory footprints are heavy. | `esbuild/pkg/api` + Tailwind v4 CLI embed content-hashed assets via `//go:embed`. Route handlers declare `Cache: gx.SWR(60*time.Second, 5*time.Minute)` backed by Go `singleflight` stampede protection + pluggable memory/Redis store—one ~15 MB static binary runs anywhere. | Go `//go:embed`, `golang.org/x/sync/singleflight`, Next.js ISR | **S/M** |
| **§7.5** | **First-Class Go-Channel → Client Live Signals (`gx.LiveSignal[T]`)** | Realtime dashboards, AI streaming UIs, and progress bars in Next.js require bolting on WebSockets, Pusher, or manual SSE plumbing + state sync. | Bind a Go `<-chan T` in a server handler directly to a typed client signal over SSE. The `.gx` runtime auto-reconnects, updates only the bound DOM text/attribute nodes at 60fps, and cleans up via `r.Context().Done()`. | Datastar SSE signals + Phoenix LiveView (but with local client signals too!) | **M** |
| **§7.6** | **Compile-Time Route Graph → Zero-Config Speculation Rules & Preload Manifest** | Manual prefetch tuning is tedious; broken internal links silently 404 in production. | Compiler parses all routes + `<Link>` components, fails `go build` on invalid routes/params, emits optimal `<script type="speculationrules">` + `<link rel="modulepreload">` per route, and enables instant MPA/SPA transitions via Navigation API + View Transitions. | TanStack Router + Chrome Speculation Rules + Astro prefetch | **S** |
| **§7.7** | **Platform-First Native UI Lowering (`<gx:Dialog>`, `<gx:Popover>`, `<gx:Anchor>`)** | React apps ship 30–60 KB of portal, focus-trap, and positioning JS for simple modals and popovers. | First-class standard-library primitives lower directly to `<dialog>`, Popover API, `commandfor`, and CSS Anchor Positioning (0 KB JS for simple cases!), seamlessly upgrading to Zag.js/Floating UI only when complex props (like `searchable` or `virtualized`) are used. | Baseline 2025/2026 HTML/CSS primitives + Zag.js | **M** |
| **§7.8** | **Compile-Time HTML Nesting, Accessibility & Client-JS Budget Gates** | Invalid HTML nesting causes cryptic hydration crashes; bundle bloat sneaks in unnoticed via npm imports. | Compiler enforces valid HTML content models, WCAG a11y rules (like Svelte), and per-route client JS budgets (e.g., `//gx:budget js<=15kb` fails CI if an accidental import pulls a 200 KB library into a route island!). | Svelte a11y warnings + Lighthouse CI budgets (shifted into compiler) | **M** |
| **§7.9** | **Native Go Out-of-Order Streaming HTML (`<Suspense>`) Without Flight** | React's `renderToReadableStream` + Flight requires complex JS streams and bundler manifests. | Use Go `errgroup` to run fast shell + slow queries concurrently, flush the static HTML shell immediately via `http.Flusher` with a `<template id="gx-s1">` placeholder, and stream a tiny 10-line inline `<script>` swapper when each goroutine resolves. | Marko streaming reorder engine + Go `http.Flusher` | **M/L** |
| **§7.10** | **AI-Agent-Native Diagnostics & Self-Describing Component Registry** | New frameworks struggle with LLM/AI coding accuracy compared to React's massive training corpus. | Ship `gx check --json` with Solid 2.0-style structured error codes + exact auto-fix patches, a single-page `llms.txt` / formal grammar spec embedded in the CLI (`gx spec`), and a `shadcn`-style `.gx` registry with machine-readable examples so coding agents write idiomatic `.gx` on the first try. | Solid 2.0 agent diagnostics + `shadcn/skills` | **S/M** |

---

## §8. Technical Risks & Suggested Build Sequencing

### §8.1 Top 6 Technical Risks (`[OPINION]`)

1. **§8.1.1 Dual-Language Editor / LSP Complexity (Severity: High)**
   - *Risk:* Developers abandon frameworks with broken autocomplete, red squiggles, or dead go-to-definition. Supporting *both* Go (`gopls`) and TypeScript (`tsgo`) inside one `.gx` file requires accurate bidirectional source maps, error-tolerant parsing for half-typed code, and coordinating two language servers.
   - *Mitigation:* Build error-tolerant parsing and source maps in Milestone 1—not as an afterthought. Strongly consider keeping client logic in clean, constrained expressions inside `.gx` (or sibling `*.client.ts` files) so `gopls` owns `.gx` Go intelligence and `tsgo` owns `*.client.ts` natively with minimal proxy complexity.
2. **§8.1.2 Fine-Grained List Reconciliation & Keyed DOM Updates (Severity: High)**
   - *Risk:* Writing a bug-free, fast keyed list reconciler (insert, reorder, swap, move without losing input focus/caret/CSS transitions, nested conditionals inside loops, SSR hydration of dynamic lists) is notoriously subtle—this is where homemade UI runtimes silently corrupt the DOM.
   - *Mitigation:* Do not invent a novel diff algorithm; adopt the well-studied Longest Increasing Subsequence (LIS) keyed reconciler pattern (used by `udomdiff` / `dom-expressions` / `Solid` / `Vue 3`) and build an exhaustive Playwright + fuzzing test suite on Day 1 of the client runtime.
3. **§8.1.3 Hydration / Resumability Mismatches & Event-Replay Races (Severity: Medium-High)**
   - *Risk:* Users clicking an interactive button *before* a lazy island JS chunk finishes downloading, or SSR timezone/formatting/HTML-nesting mismatches causing client node-walk indices (`firstChild.nextSibling`) to point at the wrong DOM node.
   - *Mitigation:* (a) Compile-time HTML validity checks catch browser-auto-corrected markup (e.g., `<table>` missing `<tbody>`, `<p>` containing `<div>`) before runtime; (b) install a tiny ~300-byte inline `<script>` event-queueing bootstrapper in `<head>` that buffers clicks/inputs on unloaded `<gx-i>` islands and replays them once the chunk loads; (c) avoid full closure resumability in v1.
4. **§8.1.4 CSS & Tailwind Ecosystem Gaps (Severity: Medium)**
   - *Risk:* Tailwind v4's Oxide scanner uses fast heuristics—unusual `.gx` dynamic class expressions (like Go string concatenation `"bg-" + color`) will be missed by static scanning; also, shipping/versioning the Tailwind v4 standalone binary across macOS/Linux/Windows adds CLI distribution work.
   - *Mitigation:* Document static-class conventions (same rule as Tailwind in React), integrate Tailwind v4 CLI download/caching cleanly into `gx dev`/`gx build` with SHA256 verification, and support native `<style scoped>` (`@scope`) + standard CSS via `esbuild` so Tailwind is first-class but optional.
5. **§8.1.5 Maintenance Burden of Ecosystem Ports (Severity: Medium-High)**
   - *Risk:* Porting 40 components manually and maintaining them solo turns into a full-time job (and diverges from upstream accessibility fixes).
   - *Mitigation:* **Maximize Tier 1 reuse** (`@zag-js/*`, `@floating-ui/dom`, `motion` vanilla) so you never maintain complex ARIA state machines yourself. Only port thin visual `.gx` shells (20–60 LOC each) and track upstream SHAs via `gx port check`.
6. **§8.1.6 Scope Creep / The `livebud/bud` Trap (Severity: Critical)**
   - *Risk:* Trying to build a custom compiler, dual-LSP, resumable runtime, file router, ORM, DI container, and 40-component UI kit before shipping a single real app (the exact failure mode of `livebud/bud` noted in Round 1).
   - *Mitigation:* Strict vertical milestones below; build a real production app on `.gx` starting at Milestone 3.

### §8.2 Suggested Build Sequencing (`[OPINION]`)

| Milestone | Scope & Deliverables | Hard Validation Gate |
| :--- | :--- | :--- |
| **M0: Spec & Micro-Prototype (1–2 weeks)** | Freeze minimal `.gx` grammar (Go props/control flow + JSX markup + explicit client island boundary or signal block). Prototype the **client signal runtime** (~1.5 KB: `signal`, `computed`, `effect`, keyed LIS list reconciler, `cloneNode` + SSR bind) in standalone TS with 100% unit/Playwright test coverage. | Keyed list fuzz tests & hydration binding pass across Chrome/Firefox/Safari; client runtime <3 KB min+gzip. |
| **M1: Pure-Go Compiler Core + SSR (3–4 weeks)** | Hand-written error-tolerant `.gx` parser, `go/types` integration, coalesced `io.Writer` Go codegen (`*_gx.go`), bidirectional `SourceMap`, and `esbuild/pkg/api` client bundling. Explicit island boundaries first (defer automatic expression-level Marko splitting to M4). | Replicate the local M4 200-item list benchmark at **≤15 µs/render**; invalid Go prop or HTML nesting fails compilation with clear line/col diagnostics. |
| **M2: `gx lsp` + Dev Loop (2–3 weeks)** | Build `gx lsp` proxying `gopls` via `SourceMap` (following `templ`), plus VS Code syntax highlighting/extension. Add `gx dev` with `fsnotify`, incremental compilation, Tailwind v4 standalone CLI hook, CSS hot-swap, and SSE live reload. | Autocomplete, hover types, go-to-definition, and live error diagnostics work smoothly inside `.gx` files in VS Code/Neovim. |
| **M3: Full-Stack Router, Typed Forms & First Real App (3–4 weeks)** | File-based router with typed Go route helpers + `<Link>`, Navigation API + View Transitions client router, typed Go Action structs + `<Form>` progressive enhancement, `singleflight` ISR cache, and `//go:embed` single-binary build. **Start building your real product here.** | Deploy a real single-binary app with zero Node in build/prod; verify progressive enhancement with JS disabled. |
| **M4: Compiler Superpowers & UI Kit (4–6 weeks)** | Add **automatic server/client split** + **client prop field pruning** (`§7.1`), **native platform primitives** (`<dialog>`, Popover, `commandfor`, Anchor Positioning), **`@gx/zag` adapter** over `@zag-js/*`, Motion vanilla integration, and an initial 12–15 component `gx` shadcn-style registry. | Build a complex interactive page (Combobox + Modal + Data Table + Toast + dark mode) visually indistinguishable from Next.js + shadcn/ui with <15 KB client JS. |
| **M5: Advanced Differentiators (Ongoing, Demand-Driven)** | `gx.LiveSignal[T]` (Go channels over SSE), out-of-order HTML streaming (`<Suspense>`), W3C DTCG token pass, `gx port check` upstream sync CLI, and AI-agent `gx check --json` + `llms.txt` spec. | Driven strictly by real bottlenecks hit in your production apps. |

---

## §9. Open Questions for Reviewers (Codex & Claude)

Below are the 8 areas with the highest uncertainty or architectural risk where critical review (Codex) and targeted follow-up verification (Claude) will add the most value:

1. **Exact Baseline dates & Firefox version numbers for 2026 CSS/Platform features (`§2.7`, `§2.13`, `§2.16`):** Web search summaries reported CSS Anchor Positioning hitting Baseline in early 2026 (Firefox 147), Scroll-Driven Animations hitting Baseline in late 2026 (Firefox 159), and Style Container Queries as mature. Please verify these exact browser versions and `web-features` Baseline statuses against primary sources (`web-platform-dx/web-features` / `caniuse` / MDN BCD) so we don't accidentally rely on a feature that still needs a fallback on Safari or Firefox!
2. **TypeScript 7 (`tsgo`) programmatic API & LSP proxying ergonomics (`§1.12`, `§3.4`):** TypeScript 7.0 shipped in mid-2026 without a stable JS programmatic API (targeted for 7.1). Can a Go-native `gx lsp` cleanly import `microsoft/typescript-go` packages directly as Go modules—or speak stdio LSP to the `tsgo` binary—to type-check embedded client TS expressions? Or is keeping client logic in sibling `*.client.ts` files (avoiding embedded TS inside `.gx` altogether) architecturally superior?
3. **Syntax design: Go expressions vs. JS expressions inside ONE `.gx` file (`§3.1`, `§3.4`):** Putting Go syntax (`for _, item := range items`) and JS/TS syntax (`onClick={() => count.set(count() + 1)}`) in the *same* file risks cognitive dissonance and parser ambiguity (e.g., Go `:=` vs JS `const`, Go structs vs JS objects, Go slices vs JS arrays). Should `.gx` (a) use a unified mini-expression language that compiles to both Go and JS, (b) use explicit blocks (`---go` server fence + `<script client>` JS fence), or (c) restrict `.gx` to Go + declarative bindings with client signals authored in `.ts`? This is arguably the #1 design decision for the entire framework.
4. **Automatic Marko-style split vs. explicit island boundaries in Go (`§1.5`, `§3.1`, `§7.2`):** Marko 6 can split arbitrarily because server and client share one language (JS). In `.gx`, the server is Go and the client is JS. If a reactive client condition toggles a subtree containing Go-computed markup, how does the client re-render that subtree without duplicating the template in JS? Reviewers should stress-test where automatic splitting breaks down across a two-language (Go/JS) boundary.
5. **SSR + Hydration ergonomics of `@zag-js/vanilla` (`§5.4`, `§6.2`):** Does `@zag-js/vanilla`'s `VanillaMachine` + `spreadProps` hydrate cleanly over Go-rendered SSR HTML without layout shift or duplicating initial ARIA attributes on the server? Specifically: how should `.gx` render the *initial* SSR state of a Zag widget (e.g., an open accordion item or selected tab) in pure Go without running Zag's JS state machine on the server?
6. **Exact verification of reported 2025–2026 benchmark numbers (`§1.1`, `§1.3`, `§1.4`, `§1.12`):** Several performance figures surfaced from secondary coverage (Sanity Studio's 20–30% React Compiler reduction, Solid 2.0's Oxc compiler "355x" speedup, Vue Vapor's 4.5x mount / ~72% bundle reduction, Linear's 46s→6s Rolldown build). Reviewers should verify or flag any numbers that aren't backed by primary official benchmarks.
7. **Is `go-quickjs` / embedded JS SSR still needed as an optional escape hatch? (`§5.6`, Round 1):** If `.gx` compiles to pure Go HTML renderers, what happens when a developer truly needs SSR for a JS-only widget (like a complex chart or syntax highlighter) or a Zag initial-state computation? Should `.gx` stay 100% pure-Go SSR (client-only for JS widgets) or allow an opt-in server-side JS hook?
8. **Go compiler toolchain friction for fast dev reloads (`§8.2`):** While `esbuild` rebuilds client JS in <30 ms, editing a `.gx` file changes `*_gx.go`, which requires recompiling and restarting the Go server binary (`go build`). On large Go apps, `go build` can take 1–3 seconds—much slower than Vite HMR. How does `templ` (e.g., `templ generate --watch` + hot-reloading static text literals via `_templ.txt` without recompiling Go!) solve this, and can `.gx` adopt a dev-mode interpreted template / hot-text mode so CSS/HTML edits reflect in <50 ms without a Go recompile?

---

## References

- **React Compiler 1.0:** [react.dev/blog/2025/10/07/react-compiler-1](https://react.dev/blog/2025/10/07/react-compiler-1)
- **Svelte 5 & Compiler:** [svelte.dev](https://svelte.dev/), [github.com/sveltejs/svelte](https://github.com/sveltejs/svelte)
- **SolidJS, `dom-expressions`, & Solid 2.0:** [solidjs.com](https://www.solidjs.com/), [github.com/solidjs/solid/releases](https://github.com/solidjs/solid/releases), [github.com/ryansolid/dom-expressions](https://github.com/ryansolid/dom-expressions)
- **Vue & Vapor Mode:** [vuejs.org](https://vuejs.org/), [github.com/vuejs/core](https://github.com/vuejs/core)
- **Marko 6:** [markojs.com](https://markojs.com/), [github.com/marko-js/marko](https://github.com/marko-js/marko)
- **Qwik & Qwik 2.0:** [qwik.dev](https://qwik.dev/), [github.com/QwikDev/qwik](https://github.com/QwikDev/qwik)
- **Million.js:** [million.dev](https://million.dev/)
- **Lit & Astro:** [lit.dev](https://lit.dev/), [astro.build](https://astro.build/)
- **htmx 4.0 & Datastar 1.0:** [htmx.org](https://htmx.org/), [data-star.dev](https://data-star.dev/)
- **TC39 Signals Proposal:** [github.com/tc39/proposal-signals](https://github.com/tc39/proposal-signals)
- **Native Tooling Wave:** [esbuild.github.io](https://esbuild.github.io/), [swc.rs](https://swc.rs/), [oxc.rs](https://oxc.rs/), [rolldown.rs](https://rolldown.rs/), [vite.dev](https://vite.dev/), [biomejs.dev](https://biomejs.dev/), [nextjs.org](https://nextjs.org/), [bun.sh](https://bun.sh/)
- **TypeScript 7 (`tsgo` / Project Corsa):** [github.com/microsoft/typescript-go](https://github.com/microsoft/typescript-go), [devblogs.microsoft.com/typescript](https://devblogs.microsoft.com/typescript/)
- **Web Platform & Baseline:** [web.dev](https://web.dev/), [developer.mozilla.org](https://developer.mozilla.org/)
- **Go Templating & LSP Proxy (`templ`):** [templ.guide](https://templ.guide/), [github.com/a-h/templ](https://github.com/a-h/templ)
- **End-to-End Type Safety:** [tanstack.com/router](https://tanstack.com/router), [trpc.io](https://trpc.io/), [reactrouter.com](https://reactrouter.com/)
- **Styling, Tokens & Animations:** [tailwindcss.com](https://tailwindcss.com/), [lightningcss.dev](https://lightningcss.dev/), [vanilla-extract.style](https://vanilla-extract.style/), [stylexjs.com](https://stylexjs.com/), [panda-css.com](https://panda-css.com/), [designtokens.org](https://www.designtokens.org/), [motion.dev](https://motion.dev/)
- **Headless UI & Porting Ecosystem:** [zagjs.com](https://zagjs.com/), [github.com/chakra-ui/zag](https://github.com/chakra-ui/zag), [ark-ui.com](https://ark-ui.com/), [base-ui.com](https://base-ui.com/), [www.melt-ui.com](https://www.melt-ui.com/), [bits-ui.com](https://bits-ui.com/), [headlessui.com](https://headlessui.com/), [floating-ui.com](https://floating-ui.com/), [ui.shadcn.com/docs/registry](https://ui.shadcn.com/docs/registry), [mitosis.builder.io](https://mitosis.builder.io/)
