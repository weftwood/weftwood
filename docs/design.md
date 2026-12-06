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
receive field errors or a 303 redirect. The browser receives a public task wire type with string
IDs. The board's `.weft` source generates both SSR rows and browser row templates. Chrome
compares the two DOMs with identical task data, including a title containing HTML characters.

Each row owns its rename draft, validation message, and pending flag. A response updates that
row's server-owned task fields. A successful response clears that row's validation message and
preserves a focused or edited rename value. Sorting uses a computed list and moves retained rows
with `moveBefore`, preserving focus, drafts, and selections. The sort button becomes visible when
the board activates. A pointer click keeps focus in the editor, and the interaction island
replays the first click after activation.

The board renders the create form and assignee island through an opaque server call.
The assignee island keeps the same DOM and activation scope through board updates.
It imports Zag on first focus, pointer or keyboard interaction. The input and
datalist work natively during the import. The adapter preserves
the live value and focus, switches away from the datalist at setup, and opens
filtered suggestions when the user has typed while waiting. The popup sits
in normal document flow and announcements use server-rendered live regions.
The adapter uses Zag's machine effects and dismissal events to avoid inline
styles and needs re-verification when Zag is upgraded.

The eager workbench and sort registration entries share a runtime chunk with the
combobox. The compiled bindings and the DOM helpers they use ship in the workbench
entry.
Regular module scripts discover the eager entries directly. The page omits
`modulepreload` since the eager graph is small, and preloading the combobox
would incur its network cost on every visit. The asset handler lives in
`bundle` so the manifest, emitted files and cache policy share an API.
See [Spec v0](spec.md) for the marker, event, ownership and caching contracts.

| JavaScript | Minified bytes | Minified + gzip bytes |
| --- | ---: | ---: |
| Standalone runtime, before lazy islands | 3,799 | 1,846 |
| Standalone runtime, current | 5,136 | 2,385 |
| Workbench before splitting, `/app.js` | 117,092 | 38,544 |
| DOM helpers, minified separately | 3,646 | 1,752 |
| Workbench eager total before compilation | 9,319 | 4,320 |
| Workbench entry | 7,599 | 3,235 |
| Sort registration entry | 65 | 79 |
| Shared runtime chunk | 4,815 | 2,234 |
| **Initial eager total** | **12,479** | **5,548** |
| Combobox entry, deferred | 109,557 | 35,676 |

Measurements use esbuild 0.28.2. For the standalone runtime, run
`go run ./cmd/weft bundle -minify client/src/index.js` and count raw bytes with
`wc -c` or gzip bytes with `gzip -9c | wc -c`. To measure the DOM helpers
with runtime imports left external, use
`go run github.com/evanw/esbuild/cmd/esbuild --minify --format=esm --target=es2020 client/src/dom.js`.

For the split build, start `go run ./examples/workbench -addr 127.0.0.1:18080`
with the workbench's pinned npm dependencies installed. Run the following
from another terminal. It counts each eager file once and compresses each
response individually with `gzip -9c`.

```sh
python3 - <<'PYTHON'
import re
import subprocess
from urllib.parse import urljoin
from urllib.request import urlopen

base = "http://127.0.0.1:18080"
html = urlopen(base).read().decode()
eager_paths = re.findall(r'<script type="module" src="([^"]+)"', html)
lazy_paths = re.findall(r'data-module="([^"]+)"', html)
sizes = {}

def measure(path):
    if path in sizes:
        return
    js = urlopen(base + path).read()
    sizes[path] = len(js), len(subprocess.check_output(["gzip", "-9c"], input=js))
    for dep in re.findall(rb'"(\./chunks/[^"]+)"', js):
        measure(urljoin(path, dep.decode()))

for path in eager_paths:
    measure(path)
eager = tuple(map(sum, zip(*sizes.values())))
for path in lazy_paths:
    measure(path)
for path, size in sorted(sizes.items()):
    print(path, *size)
print("eager total", *eager)
PYTHON
```

Browser checks cover Chrome 158.0.8127.108 on macOS. Firefox, Safari, assistive technology,
and IME were outside this test. Browsers without `moveBefore` use `insertBefore`, which can
lose focus during a move. The demo store resets at restart. Each open page keeps its
own snapshot until reload.

## Roadmap (by risk)

1. **First real screen**: a Go-rendered page with a real form, an editable keyed list where the
   browser adds rows, and one hard widget (combobox), tested in real browsers.
2. **Small frozen spec**: boundary rules, wire format, marker format, signal and list semantics.
3. **Daily use**: the `.weft` compiler, fast save-to-refresh, gopls-backed editor support,
   the first ported components. Start building a real product here.
4. **Superpowers driven by real needs**: typed routes/forms, JS budgets, build-time widget
   snapshots, automatic splitting, streaming, live signals.

See `docs/research/` for the research behind these choices.
