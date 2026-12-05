# Experiments (December 2026)

Measurements from the spikes that shaped Weftwood. Apple M4, single core, Go 1.26, Node 24.
Treat them as fixture observations, not production benchmarks (see 03-codex-review.md §2.6).

## Rendering a 200-item list page

| Renderer | Time per render |
| --- | --- |
| Go functions writing HTML (what Weftwood compiles to) | ~12 µs |
| Node 24 + React 19 `renderToString` (warmed) | ~116 µs |
| Go `html/template` | ~180 µs |
| Preact SSR inside goja (pure-Go JS engine) | ~6.4 ms |
| React 19 SSR inside goja | ~10.7 ms |
| React 19 SSR inside QuickJS on wazero (`fastschema/qjs`) | ~11.4 ms |

Conclusion: running a JS framework inside Go at request time costs ~90× Node and ~900× plain Go.
Weftwood renders in Go and keeps JS engines out of the request path.

## Browser runtime

- Signals + island activation + keyed list (LIS) runtime: ~1.4 KB min+gzip.
- Whole todos example (runtime + two islands): ~1.9 KB min+gzip.
- Hydration reuses Go-rendered nodes; 500 random insert/delete/reorder rounds match a model.
- Events on not-yet-active "interaction" islands are captured and replayed after activation.

## Styling

- Tailwind CSS v4.3.5 standalone binary (no Node on PATH) scanned `.gx` files and emitted every
  class in ~22 ms, including classes inside Go `if/else` and `data-[state=open]:` / `dark:` variants.
  Interpolated class names (`bg-{tone}`) are not detected, as in any Tailwind project.

## Accessible widgets (Zag.js Tabs over Go-rendered HTML)

- Naive Go markup: activation made 71 attribute changes (15 state-visible), i.e. a visible flash.
- Go markup with Zag's exact initial attributes: activation made **zero** net DOM changes;
  click and ArrowRight keyboard navigation worked.
- Those initial attributes can be extracted **at build time** by running Zag inside goja with no
  DOM (~6 ms), so Go SSR markup can be regenerated whenever the Zag version is bumped.
- Cost: Zag Tabs island ~12 KB min+gzip. Use Zag for hard widgets, native HTML for simple ones.

## Writing client logic in Go

- GoScript (Go → TypeScript) compiled correct code, but three small functions bundled to ~56 KB
  min+gzip because it emulates Go's standard library. A Go-syntax client subset would need its own
  direct lowering to plain JS instead.

All tests ran in happy-dom, not real browsers; real Chrome/Firefox/Safari coverage is still to do.
