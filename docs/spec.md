# Weftwood Spec v0

## Markers and wire data

- Put `data-island` on the existing HTML root element. Its case-sensitive
  name selects the setup registered with `island(name, setup)`. Setup receives
  that element and the parsed `data-state` JSON. An absent or empty attribute
  supplies `{}`. Go's `nil` state serializes as JSON `null`.
  [Render tests](../render/render_test.go#L17), [activation test](../client/test/runtime.test.mjs#L32).
- Go emits `data-weft="0"` per island, matching the runtime's `ABI_VERSION`.
  Unversioned markup is accepted as v0. A different version prevents activation
  and event interception for that element and emits one bubbling
  `weftwood:island-error` with an `Error` in `detail`.
  [Render test](../render/render_test.go#L17), [ABI test](../client/test/runtime.test.mjs#L410).
- `data-on` selects scheduling. `data-module` is optional and contains a trusted,
  same-origin HTTP(S) module URL from the manifest, resolved against the document
  URL. The module registers the island as a side effect. `data-k` is a keyed
  row's string identity among its parent's children.
  [Marker test](../render/render_test.go#L41), [module test](../client/test/runtime.test.mjs#L211),
  [origin test](../client/test/runtime.test.mjs#L428), [list test](../client/test/runtime.test.mjs#L59).
- Use dedicated public wire types for state and JSON responses. IDs cross the
  boundary as strings. Database models and private fields are forbidden. Server
  text and quoted attributes use HTML escaping, and JSON in an attribute also
  uses HTML-safe JSON encoding. Insert client text with `textContent` and set
  known attributes or DOM properties for their intended contexts. Raw dynamic
  HTML, dynamic attribute names, and passing data into executable attributes,
  script or style are forbidden. `tpl` takes trusted static HTML. Callers
  enforce the wire projection and safe sinks in v0.
  [Escaping tests](../render/render_test.go#L8), [HTTP wire and fallback test](../examples/workbench/e2e_test.go#L41),
  [Chrome DOM parity and CSP test](../examples/workbench/e2e_test.go#L167).

## Compiled island bindings

The compiler adds an opt-in layout to marker ABI `0`. The core runtime's
registration, scheduling, list, and version-mismatch contracts apply
unchanged. The module registered for a compiled island owns these markers
through `@weftwood/runtime/dom`.

| Markup | Meaning |
| --- | --- |
| `data-w-b="N"` | Element binding, listener, or keyed-list container. |
| `<!--w:tN-->` and `<!--/w:tN-->` | A text range with zero or one text node. |
| `<!--w:bN:0-->` or `<!--w:bN:1-->`, paired with `<!--/w:bN-->` | The active branch, with `0` for false and `1` for true. In a client template the initial marker has no suffix until the first branch is selected. |
| `<!--w:oN-->` and `<!--/w:oN-->` | Go-only markup, opaque to the client. |
| `data-k="key"` | An adopted keyed row as in the core list API. The row also owns the nodes after this element, up to the next `data-k` element. |

Numbers are positive and unique within the compiled component before template
cloning. A binding scan covers the current root or range. Nested branch
and row scopes scan their own markers. Opaque ranges are skipped entirely,
including markers owned by any nested island. These attributes and comment
prefixes are reserved in island source. Comment
boundaries survive adjacent text merging and supply insertion points without
adding elements to tables, lists, or selects. The compiler rejects direct
dynamic text in containers whose HTML parser would move it elsewhere. A
required marker missing or duplicated within its scope is an activation error.

Initial setup attaches listeners and observes bindings in place. Matching
server content incurs no attribute, text, or child writes. For input
`value` and `checked` the first binding pass compares the HTML attribute
so a live edit made before activation is preserved. Later changes to the
bound value update both the attribute and the corresponding live property.
A retained row keeps its form values and focus when its bound values stay
equal. A property write is skipped when the live input value already
matches the new model, preserving selection when input handlers reflect
native edits back into state. A number field also keeps an equal number that is
written differently, such as `1.50`. A textarea follows the same rules with its text,
whose line breaks are LF on both sides. For `<select value={...}>` the server writes
`selected` on the options whose value is the model. The browser marks options the same
way, and again when options or their values change; a different option that the person
picked stays while it exists and the model is unchanged. Replacing a branch disposes its listeners and effects, then creates
the newly selected branch. Deactivation leaves the DOM in place. A
subsequent activation initializes signals again from `data-state` and
reconciles the current DOM with those initial values.

A compiled island can render a fixed opaque server component, including a
nested island. The parent retains the range and leaves its contents and
activation lifecycle to the child. The nested island's own interaction
triggers and optional module URL apply independently. Calls that require
client creation or reactive props are compile errors.
[Chrome nested-island test](../examples/workbench/e2e_test.go#L506).

Go emits `data-state` with the fields of the public DTO that the browser code
reads, or all of them if a script uses the props as a whole. Without any such
field there is no `data-state`. A value that no state can change is written by the
server only, without markers and bindings. DTO and
expression rules are defined in the [compiler reference](compiler.md).
Dynamic strings use UTF-8 on the server and Unicode scalar values in the
browser. Both sinks replace NUL with U+FFFD. Go emits carriage returns as
character references to preserve the original characters through HTML
parsing. Single-line input values remove CR and LF. Finite `float64` values
format identically to JavaScript's `String(n)`, including `0` for `-0`, and
non-finite wire values or arithmetic results fail on both sides. URL values go
through the same SafeURL policy before HTML escaping or setting the DOM
attribute. Key identities use the same NUL substitution and decimal integer
spelling; floats are not valid list keys. Duplicate keys fail during SSR and
before browser reconciliation of the new input.

DOM parity compares node types, sibling order, text, comments, attributes,
and the bound live input properties. Attribute order is immaterial. The
initial `data-state` attribute and opaque Go-only ranges remain static
after setup and are excluded when comparing an updated island with a new
SSR snapshot. Native live edits and focus can differ by user interaction.
SSR and client-created branches and rows keep the same compiler markers.

## Activation

- `start(root)` installs capture listeners and schedules marked descendants.
  `load` (the default) activates immediately, `idle` uses
  `requestIdleCallback` or a timer, `visible` waits until the island is within
  half a screen of the viewport or
  activates immediately without `IntersectionObserver`, and `interaction`
  waits for a captured trigger. A trigger can bring forward any scheduled mode.
  [Activation test](../client/test/runtime.test.mjs#L32), [scheduler test](../client/test/runtime.test.mjs#L441).
- From listener installation onward, `click`, `submit`, `focusin`,
  `keydown`, `input` and `change` trigger activation of the nearest inactive island
  in a microtask. `pointerdown` also triggers islands with `data-module`
  and islands whose code `lazy(load, ...names)` imports; the rules for a module
  marker below apply to both until the code is there.
  For a registered island without a module marker, capture stops and cancels
  `click` and `submit`. For an island with a module marker, capture stops
  and cancels only clicks on explicit `button[type="button"]` within that
  island. After successful setup, dispatch one synthetic copy of each captured
  event in arrival order to its original target if still inside the island.
  [Eager replay test](../client/test/runtime.test.mjs#L32),
  [lazy replay test](../client/test/runtime.test.mjs#L211), [Chrome sort test](../examples/workbench/e2e_test.go#L167).
- While a module is loading, the runtime also notes the fields of its island that had a
  trusted `input` or `change` event. After setup and before the clicks, each field that is
  still in the island gets a copy of its last `input` event and of its last `change` event,
  in the order in which the fields were first changed. Left out are an event that is still
  being dispatched, the `change` of a focused field with a later `input`, and radio buttons
  that are no longer chosen. A failed import keeps the list for the next try.
  [Edited fields test](../client/test/runtime.test.mjs#L307),
  [Chrome test](../examples/notes/edits_e2e_test.go).
- Focus, pointer and editing events pass through. Keyboard input, IME events
  and native editing retain browser handling throughout loading. A loading
  island's field clicks and form submission also keep their native defaults.
  A field adapter reads the live value and focus at setup. The workbench
  switches from its datalist only when the adapter mounts.
  [Pass-through test](../client/test/runtime.test.mjs#L270),
  [gated Chrome test](../examples/workbench/e2e_test.go#L167),
  [HTTP 500 fallback test](../examples/workbench/e2e_test.go#L527).
- Concurrent imports of the same resolved URL share a request. A failed import
  leaves SSR in place, drops queued replays and emits `weftwood:island-error`
  on each affected element. The next trigger can retry with a fresh query
  parameter because browsers can remember the failed entry URL. Successful
  setup is idempotent until `deactivate(el)` disposes its scope and leaves
  the DOM in place.
  [Dedupe test](../client/test/runtime.test.mjs#L211), [retry test](../client/test/runtime.test.mjs#L245),
  [Chrome fallback and retry](../examples/workbench/e2e_test.go#L527),
  [deactivation test](../client/test/runtime.test.mjs#L165).

## Signals and lists

- A signal updates immediately and uses `Object.is` to suppress equal writes.
  Reads track the current observer, and `peek()` reads untracked. A computed
  caches until a dependency invalidates it, then recomputes on read and tracks
  the dependencies read during that run. An equal result does not rerun its
  consumers. An effect runs synchronously on
  creation. Changes queue effects once per flush, normally in a microtask.
  `flush()` runs the current queue synchronously. Work queued while flushing
  runs in a subsequent flush.
  [Signals test](../client/test/runtime.test.mjs#L15), [batching test](../client/test/runtime.test.mjs#L477).
- Island setup and `root` run untracked in an owner scope. Effects and
  computeds own nested scopes. On rerun or disposal, clear dependencies and
  dispose children before running the owner's `onCleanup` callbacks in
  registration order. `onCleanup` requires a current owner. Disposal is
  idempotent and skips queued effects. A thrown setup error disposes its scope
  and propagates to the caller for synchronous setup. A module-backed activation
  reports an asynchronous setup error with `weftwood:island-error`.
  [Ownership test](../client/test/runtime.test.mjs#L102),
  [synchronous setup error](../client/test/runtime.test.mjs#L569),
  [lazy setup error](../client/test/runtime.test.mjs#L596).
- Convert list keys to strings. Duplicate input keys after conversion and
  duplicate server `data-k` values throw. The row factory receives an item signal
  and the matching server element or `null`. Return the server element when
  adopting it. Retained keys update their item signal and reuse their node.
  Reordering preserves a longest increasing subsequence and uses `moveBefore`
  for connected nodes where supported, otherwise `insertBefore`. A removed row
  is disposed before its node is removed.
  [List model test](../client/test/runtime.test.mjs#L59),
  [duplicate key test](../client/test/runtime.test.mjs#L585),
  [removal test](../client/test/runtime.test.mjs#L131),
  [Chrome focus and selection test](../examples/workbench/e2e_test.go#L167).
- In compiled markup, keyed rows can declare writable `state` and derived
  `computed` values. The writable initializer runs once per row scope.
  Updating its item signal refreshes bindings that read the item and
  invalidates dependent computeds. The update retains writable row state.
  Removing the key disposes its bindings and cleanup callbacks. A later
  insertion creates new state.
  [Compiled row-scope test](../client/test/dom.test.mjs#L108).
- The workbench row owns its rename draft, validation message, and pending
  flag. A successful response updates the item's server-owned fields and
  clears the responding row's validation message. A focused field or one
  whose live value differs from the previous server title keeps its draft.
  Keyed reordering retains the DOM node and uses `moveBefore` where
  available to preserve focus and selection.
  [Chrome row update test](../examples/workbench/e2e_test.go#L467).

## Assets

- `weft build` emits content-hashed ESM entries, shared chunks and CSS under
  `/assets/`. Entry names resolve through a generated manifest embedded in the
  production Go binary. The `weftdev` build tag selects a generated package that
  reads the live asset tree for [the development proxy](dev.md).
  Entries importing the runtime share one module instance. Use
  manifest URLs for eager scripts, stylesheet links and deferred `data-module`
  markers. [Build guide](build.md).
- The manifest lists the transitive static module imports of each eager
  entry. A page can use these lists for `modulepreload` links to shared
  dependencies. Dynamic imports and deferred entries are outside these lists.
- `assets.Build` serves exact, canonical paths, from the current build first and
  then from builds kept by `weft retain`. Unknown paths return 404 with
  `Cache-Control: no-store`.
  Known paths accept GET and HEAD and respond with 405 and `Allow: GET, HEAD`
  to other methods. Successful responses include the asset's content type,
  its representation's byte length and
  `Cache-Control: public, max-age=31536000, immutable`. HEAD sends the headers
  without a body. `Vary: Accept-Encoding` applies to both identity and
  precompressed responses.
- Serve HTML with `no-cache` or `no-store` so navigation picks up current
  assets. The workbench and counter examples use same-origin scripts and
  stylesheets under their Content Security Policy.
  [Workbench HTTP test](../examples/workbench/e2e_test.go).

## File-based routes

- Routed apps use the Go ServeMux path syntax and accept GET and HEAD on
  pages. The compiler checks conflicts and generates typed URL builders.
- Layouts and pages prepare typed props before the router renders the
  selected document into a buffer. Missing responses and failures use their
  nearest status component and send 404 or 500.
- A document's eager browser entries are selected from its layouts and its
  page or status component. See the
  [route conventions and API](routing.md).

## Open

- An island contains the markup of the components it uses. Child slots of islands,
  state and loops in those components, and TypeScript completion in editors
  remain open.
- The compiler validates common parser repairs and context-sensitive parents.
  Full HTML content-model validation and cross-component parent validation
  remain open.
- Entry retry changes the entry URL, while failed static dependencies can keep
  their original failed URL in the browser's module map.
- Cleanup callback exceptions currently propagate. Options include documenting
  callbacks as non-throwing or completing disposal and reporting accumulated errors.
