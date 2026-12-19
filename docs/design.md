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
| Routes | File-based Go ServeMux routing, typed links and layout loaders | Go checks route callers, and each document loads its own browser entries. Buffered rendering preserves status handling on failure. Optional [enhanced navigation](navigation.md) swaps only below the deepest unchanged layout. [Routing guide](routing.md) |
| Development | Stable local proxy, ready-child swaps, live disk assets | Go builds leave the active app serving. Browser-only edits reuse the production asset generator without relinking Go. [Dev guide](dev.md) |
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

The workbench and sort registration entries share a runtime chunk with the
deferred combobox. The compiled bindings and DOM helpers ship in the
workbench entry. The page uses a module preload for the shared chunk, and
fetches the combobox on activation. The asset handler reads an embedded build
and serves the gzip representations generated by `weft build`.
See the [asset contract](spec.md#assets) and [build guide](build.md).

| Asset | Raw bytes | Gzip bytes |
| --- | ---: | ---: |
| Standalone runtime, before lazy islands | 3,799 | 1,846 |
| Standalone runtime, current | 5,136 | 2,383 |
| Workbench entry | 7,599 | 3,240 |
| Sort registration entry | 65 | 85 |
| Workbench shared runtime chunk | 4,815 | 2,234 |
| **Workbench eager JavaScript** | **12,479** | **5,559** |
| Workbench combobox, deferred | 109,557 | 35,805 |
| Workbench plain CSS | 2,344 | 997 |
| Counter startup entry | 1,566 | 893 |
| Counter registration | 837 | 485 |
| Counter shared chunk | 7,318 | 3,292 |
| Counter Tailwind CSS | 10,648 | 2,913 |
| Todos entry | 5,799 | 2,624 |
| Todos CSS | 786 | 435 |

The first row uses the historical `gzip -9` measurement. The current build
uses esbuild 0.28.2 and Go's `gzip.BestCompression`. Running the standalone
runtime through `gzip -9` gives 2,385 bytes. The workbench gzip column is
the response body size with `Accept-Encoding: gzip`. Its 5,559-byte eager
total counts the scripts and the preloaded chunk once each. The combobox
size is incremental when that shared chunk is already cached. The
counter page skips the 485-byte registration script until interaction on
`/?lazy=1`.

```sh
go run ./cmd/weft bundle -minify client/src/index.js | gzip -9c | wc -c
go run ./cmd/weft build -check ./examples/workbench ./examples/counter-weft ./examples/todos
go test ./examples/workbench -run '^TestE2EAssetCache$' -v
```

Count individual generated files with
`find examples -path '*/webassets/raw/*' -type f -exec wc -c {} +` and
the same command for `webassets/gzip`. The HTTP test checks that gzip
transfer matches the eager build budget.

Browser checks cover Chrome 158.0.8127.108 on macOS. Firefox, Safari, assistive technology,
and IME were outside this test. Browsers without `moveBefore` use `insertBefore`, which can
lose focus during a move. The demo store resets at restart. Each open page keeps its
own snapshot until reload.

## Production build measurements

Apple M4, Go 1.26.0, darwin/arm64. The baseline is `473c214` and the embedded
build is `0bc214c`. Each time is the median of seven incremental builds after
appending a comment to `main.go`. The builds run in temporary source archives,
so they have no VCS stamp. The second mode uses `-ldflags=-w -buildvcs=false`.

| App | Flags | Before (ms) | After (ms) | Before (bytes) | After (bytes) |
| --- | --- | ---: | ---: | ---: | ---: |
| Workbench | Default | 268.5 | 207.6 | 14,521,842 | 8,870,642 |
| Workbench | `-ldflags=-w -buildvcs=false` | 203.6 | 168.0 | 10,922,226 | 6,608,498 |
| Counter | Default | 252.2 | 197.0 | 14,399,314 | 8,616,210 |
| Counter | `-ldflags=-w -buildvcs=false` | 187.8 | 155.5 | 10,832,722 | 6,387,090 |

To reproduce, run from the repository root.

```sh
BASE=473c214 AFTER=0bc214c python3 - <<'PYTHON'
import io
import os
from pathlib import Path
import statistics
import subprocess
import tarfile
import tempfile
import time

with tempfile.TemporaryDirectory(prefix="weft-rebuild-") as work:
    for label in ("BASE", "AFTER"):
        revision = os.environ[label]
        checkout = Path(work) / label
        checkout.mkdir()
        archive = subprocess.check_output(["git", "archive", revision])
        with tarfile.open(fileobj=io.BytesIO(archive)) as source:
            source.extractall(checkout, filter="data")
        for app in ("workbench", "counter-weft"):
            main = checkout / "examples" / app / "main.go"
            binary = Path(work) / app
            for mode, flags in (
                ("default", []),
                ("lean", ["-ldflags=-w", "-buildvcs=false"]),
            ):
                cmd = ["go", "build", *flags, "-o", str(binary), "./examples/" + app]
                subprocess.run(cmd, cwd=checkout, check=True)
                samples = []
                for i in range(7):
                    with main.open("a") as source:
                        source.write(f"\n// incremental {mode} {i}\n")
                    start = time.perf_counter()
                    subprocess.run(cmd, cwd=checkout, check=True)
                    samples.append((time.perf_counter() - start) * 1000)
                median = statistics.median(samples)
                print(revision, app, mode, f"{median:.1f} ms", f"{binary.stat().st_size} B")
PYTHON
```

## Roadmap (by risk)

1. **First real screen**: a Go-rendered page with a real form, an editable keyed list where the
   browser adds rows, and one hard widget (combobox), tested in real browsers.
2. **Small frozen spec**: boundary rules, wire format, marker format, signal and list semantics.
3. **Daily use**: the `.weft` compiler, fast save-to-refresh, gopls-backed editor support,
   the first ported components. Start building a real product here.
4. **Superpowers driven by real needs**: typed routes/forms, JS budgets, build-time widget
   snapshots, automatic splitting, streaming, live signals.

See `docs/research/` for the research behind these choices.
