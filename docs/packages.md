# npm packages

An [island](compiler.md#state-expressions-and-events) can use a package from npm,
such as a chart, an editor or a map. Install it beside `weft.json`:

```sh
npm install uplot
```

A simple line or bar chart needs no package: [draw it in SVG](compiler.md#charts) from Go.

Import the package at the top of the island's script:

```weft
type ChartProps struct {
	Days    []int
	Revenue []float64
}

island component Chart(props ChartProps) {
	<script lang="ts">
		import uPlot from "uplot"
		import "uplot/dist/uPlot.min.css"

		const series = [{}, { label: "Revenue", stroke: "#2563eb" }]
		const chart = new uPlot({ width: 640, height: 280, series }, [[...props.Days], [...props.Revenue]], $root)
		$onCleanup(() => chart.destroy())
	</script>
	<figure aria-label="Revenue per day"></figure>
}
```

`weft build` puts the package in the page's JavaScript, and links its CSS in the
page's head. Other pages load neither. Only the build needs `node_modules` and
npm: the app's binary still contains everything.

Render an element for the package to draw in, and leave it empty in the markup.
Weftwood does not touch what the package adds. Undo the setup in `$onCleanup`,
which runs when the reader goes to another page.

The [libraries example](../examples/libraries) has a uPlot chart, a CodeMirror
editor, a Leaflet map and a MapLibre globe.

## Imports

| Import | Gives |
| --- | --- |
| `import uPlot from "uplot"` | The package. The code loads with the page. |
| `import("maplibre-gl")` | A promise of the package. The code loads when this runs. |
| `import "uplot/dist/uPlot.min.css"` | Nothing. The page links the CSS before the app's own stylesheets, so yours can override it. |
| `import icon from "./pin.png"` | The URL of the file. Works for images, fonts, audio, video, `.glb` and `.wasm`. |
| `import data from "./cities.json?url"` | The URL of any file, copied as it is. |
| `import Search from "./search.ts?worker"` | A class. `new Search()` starts the file and what it imports as a web worker. |
| `import url from "./search.ts?worker&url"` | The URL of the same worker, for packages that start it themselves. |

- The imports come first in the script, before other code. They are visible to
  every island in the file, so two islands cannot import different things under one name.
- CSS from `import()` is linked in the page's head too, and does not wait for the code.
- A `new Worker(new URL("./worker.js", import.meta.url))` inside a package is not
  bundled. Use the package's option for the worker's URL, as for MapLibre below.
- An entry in `weft.json` with `deferred` cannot import CSS, because no page would link it.

## Large packages

If an island is nothing without its package, such as a chart, load the whole island
[when it is scrolled to](compiler.md#when-an-island-loads):

```weft
<Chart Points={sales()} weft:load="visible" />
```

If only a part of the island needs the package, load that with `import()`. The reader can
leave before it arrives:

```ts
let map
let left = false
$onCleanup(() => {
	left = true
	map?.remove()
})
import("maplibre-gl").then((maplibre) => {
	if (left) return
	map = new maplibre.Map({ container: $root, style: props.Style })
})
```

## State

Import `effect` to update a package when the island's state changes. It runs once at
the start, and again after a change to any state it reads:

```ts
import { effect } from "@weftwood/runtime"

effect(() => chart.setData(week() ? lastWeek : all))
```

## Content Security Policy

The policy of a new app blocks inline styles and scripts, and packages work with it if
they follow the rules for the browser. Setting `element.style` from a script is
allowed. These are tested with the policy of the libraries example:

| Package | What it needs |
| --- | --- |
| uPlot, Chart.js | Nothing. |
| Leaflet | `img-src` with `data:`, which a new app has, and the address of the tile server. Import its three marker images, as in the example. |
| MapLibre | `img-src` with `data:`. Pass `maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url` to `setWorkerUrl`. Add the tile server to `connect-src`. |
| CodeMirror | An editor in a shadow root, as in the example. Outside one, it adds a `<style>` tag, which the policy blocks. |
| TipTap | `injectCSS: false`, and `import "prosemirror-view/style/prosemirror.css"`. |
| ECharts | `tooltip: { renderMode: "richText" }`. Its HTML tooltips use inline styles. |

A package that needs `unsafe-eval` does not work without weakening the policy. Pick
another one if you can. Open the browser console
after adding a package: it names everything the policy blocked.
