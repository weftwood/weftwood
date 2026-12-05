# Weftwood design notes

Status: early. These are the decisions so far and why. They will change as real apps push on them.

## The idea

One component language. The compiler turns each component into:

1. **Go code** that writes HTML on the server (fast, type-checked by the Go compiler), and
2. **a small JS module**, only for components that have browser state or event handlers.

The browser runtime ("bark") activates those components in place over the server's HTML.
No virtual DOM, no JS engine on the server, no Node.js required to build or run.

In weaving, the *warp* is the fixed structure and the *weft* runs through it. Go is the warp;
the browser's reactive threads are the weft.

## Decisions

| Topic | Decision | Why |
| --- | --- | --- |
| Server rendering | Generated Go writing to `io.Writer` | ~12 µs vs ~10.7 ms for React in an embedded JS engine |
| Browser updates | Fine-grained signals + template cloning | Where Solid, Svelte 5, Vue Vapor and Marko converged |
| Server/browser boundary | **Explicit islands** in v1; automatic splitting later | Inference across Go and JS is hard to make safe |
| Data sent to the browser | **Explicit public wire types**; the compiler refuses anything else | Prevents leaking private fields; inference is only an optimization |
| Client code in components | Fenced TypeScript block, plus sibling `*.client.ts` files | Real TS tooling; TypeScript 7.1 content mappers can type-check it in place |
| Island markers | `data-island` on a real element, never a wrapper element | Wrappers break HTML content models (tables, lists) |
| Activation | `load` by default; `idle`/`visible`/`interaction` opt-in | Replaying early events is risky for forms and links |
| Lists | Keyed, adopt server rows, minimal moves (LIS), `moveBefore` when available | Keeps focus, inputs and iframes intact |
| Styling | Tailwind v4 standalone first-class, plain CSS always works | Identical CSS to React/Next.js projects, no Node |
| Accessible widgets | Native HTML first (dialog, popover, invoker commands); Zag.js for hard ones | Zag is framework-agnostic and attaches cleanly over SSR |
| Ecosystem ports | Hand-port first; record upstream commit, license and behavior tests | Ports are maintained code, not one-off copies |
| Editor support | gopls proxy for Go regions (templ's approach) + TS content mappers | Avoid writing language servers from scratch |

## What the compiler should guarantee (the "real problems")

1. Private data cannot reach the browser unless it is in a public wire type.
2. Props, routes/links and form fields are type-checked at build time.
3. Invalid HTML nesting and other hydration-mismatch causes are compile errors.
4. Static parts ship zero JS; per-route JS budgets can fail CI.
5. Every dynamic value is escaped for its context, on the server and in the browser.
6. Reactive mistakes (writing derived values, missing loading/error states) are refused,
   with stable error codes and suggested fixes.

## What the first real screen proved

The workbench uses the same Go actions for native forms and JSON enhancement. HTML requests
receive field errors or a 303 redirect. The browser receives an explicit task wire type with
string IDs. Chrome compares Go-rendered and client-created rows for the same task, including
a title containing HTML characters. Sorting adopted rows with `moveBefore` preserves a focused
rename input, its draft, and its selection. Pointer sorting keeps focus in the editor, and the
first click is replayed if it reaches the sort island before activation. Replay starts when the
runtime installs its listeners.

The assignee field uses a native text input and datalist with JS disabled. The pinned Zag
adapter adopts the same field and removes the datalist association on first focus, or during
activation if the field already has focus. Chrome measured zero net widget attribute changes
on activation of the unfocused page. The popup sits in normal document flow and the
announcements use server-rendered live regions styled by the external stylesheet. The adapter
uses Zag's machine effects and dismissal events to avoid inline styles and needs re-verification
when Zag is upgraded.

| JavaScript entry | Minified bytes | Minified + gzip bytes |
| --- | ---: | ---: |
| Runtime before ownership | 3,122 | 1,569 |
| Runtime with ownership | 3,799 | 1,846 |
| Workbench page, `/app.js` | 117,092 | 38,544 |
| Assignee island adapter and dependencies, bundled alone | 109,564 | 35,687 |

Measured with esbuild 0.28.2 through `go run ./cmd/weft bundle -minify -o /dev/stdout ENTRY`,
piped to `gzip -9 | wc -c` for compressed bytes. The assignee measurement is a standalone
bundle. The served page includes it in `/app.js`. An interaction island defers setup in this
example. All modules are fetched together.

Browser checks cover Chrome 158.0.8127.108 on macOS. Firefox, Safari, assistive technology,
and IME were outside this test. Browsers without `moveBefore` use `insertBefore`, which can
lose focus during a move. The Go and JS row constructors are hand-written until a compiler
can generate both from one source. The demo store resets at restart. Each open page keeps its own snapshot
until reload.

## Roadmap (by risk)

1. **First real screen**: a Go-rendered page with a real form, an editable keyed list where the
   browser adds rows, and one hard widget (combobox), tested in real browsers.
2. **Small frozen spec**: boundary rules, wire format, marker format, signal and list semantics.
3. **Daily use**: the `.weft` compiler, fast save-to-refresh, gopls-backed editor support,
   the first ported components. Start building a real product here.
4. **Superpowers driven by real needs**: typed routes/forms, JS budgets, build-time widget
   snapshots, automatic splitting, streaming, live signals.

See `docs/research/` for the research behind these choices.
