# Shaders

Put a `<script lang="glsl">` block in an island component to draw a WebGL2
fragment shader on its `<canvas>`. Weftwood does the setup, resizing, pausing and
cleanup, in about 2 KB of JavaScript that only pages with shaders load.

```go
type WavesProps struct {
	Column int
	Dark   bool
}

island component Waves(props WavesProps) {
	computed column = props.Column
	computed dark = props.Dark
	<script lang="glsl">
		uniform float column;
		uniform bool dark;

		void main() {
			vec2 uv = gl_FragCoord.xy / u_resolution;
			color = vec4(uv, dark ? 0.2 : 0.8, 1.0);
		}
	</script>
	<canvas class="waves" aria-hidden="true"></canvas>
}
```

## What to write

Write GLSL ES 3.00 fragment code inside `<script lang="glsl">`. Place the fence
in the island prelude, after `state` and `computed` declarations and either
before or after an optional `<script lang="ts">`. An island can have one GLSL
fence and one `<canvas>`, which cannot be inside an `if`, a `for` or a component. The rest of the
island is ordinary markup, so a button beside the canvas can change the state that
the shader reads. GLSL fences are not supported in ordinary components or keyed
rows.

Weftwood prepends `#version 300 es`, `precision highp float;`, the built-in
uniform declarations, `out vec4 color;`, and `#line 1` before your code. Write
the fragment output to `color`. Do not include `#version` or `gl_FragColor`;
both are compile errors outside comments.

Under `weft dev`, editing only the GLSL block rebuilds the browser bundle
without recompiling Go.

## Built-in uniforms

These uniforms are declared automatically. Redeclaring any of them is a compile
error.

| Uniform | Type | Meaning |
| --- | --- | --- |
| `u_resolution` | `vec2` | Canvas drawing size in device pixels. |
| `u_ratio` | `float` | Device pixels per CSS pixel actually used, capped at `1.5`. |
| `u_time` | `float` | Seconds elapsed while the canvas is on screen in a visible tab. |
| `u_pointer` | `vec2` | Smoothed pointer position over the canvas, `0` to `1` from the bottom left. Starts at `(0.5, 0.5)`. |
| `u_motion` | `float` | `0` to `1`, rising with pointer movement over the canvas and decaying back to `0`. |

Pointer listeners are attached passively on `window` only when the shader uses
`u_pointer` or `u_motion`.

## State and computed uniforms

Every other `uniform` declaration must match the name of a `state` or
`computed` declaration in the same island. The compiler checks the types at
build time:

- Wire integers (`int`, `int64`, `uint`, and named integer types) map to GLSL
  `float` or `int`.
- Wire floats (`float64` and named `float64` types) map to GLSL `float`.
- Wire booleans map to GLSL `bool` or `float` (`0.0` or `1.0`).

Precision qualifiers (`highp`, `mediump`, `lowp`), comma-separated lists
(`uniform float a, b;`), and multiple declarations per line are supported.
Uniforms are read reactively: changing a signal updates the shader on its next
frame, or redraws the still frame when reduced motion is active.

## CSS fade-in and fallback

Without JavaScript the canvas stays empty, so put a background behind it. The
runtime sets `data-shader="ready"` on the `<canvas>` after its first frame,
and `data-shader="failed"` when WebGL2 is unavailable or compilation fails.
Style these states in your stylesheet to fade the canvas in and show a static
fallback underneath:

```css
.hero-bg {
  background: linear-gradient(135deg, #102a43, #243b53);
}

.hero-bg canvas {
  opacity: 0;
  transition: opacity 0.2s ease-out;
}

.hero-bg canvas[data-shader="ready"] {
  opacity: 1;
}

.hero-bg canvas[data-shader="failed"] {
  display: none;
}
```

When compilation fails in the browser, the runtime also dispatches a
`weftwood:island-error` event on the canvas with the driver message mapped to
your `.weft` file name and line numbers.

GLSL is checked by the browser, not by `weft build`, apart from the rules above. Under
`weft dev`, a shader that does not compile shows its error and `.weft` line on the
page. Open the page once after changing a shader.

## Runtime behavior and limits

- **Lazy creation and pausing.** A WebGL2 context is created only when the
  canvas is on screen and has a nonzero size (`display: none` gets none).
  Rendering pauses off screen and in hidden tabs, and time steps are clamped so
  returning to a tab does not jump.
- **Reduced motion.** With `prefers-reduced-motion: reduce`, the runtime draws
  one still frame with `u_time = 10` and `u_motion = 0`, and redraws only when
  the canvas resizes or a uniform changes. It reacts if the setting changes.
- **Context pool.** At most 8 WebGL2 contexts are kept live at once. Above that,
  the off-screen canvas that was visible longest ago is released with
  `WEBGL_lose_context` and restored when it returns on screen. On-screen
  canvases are never evicted, so a page that shows more than 8 at once uses more.
  Browsers allow about 16.
- **Context recovery and cleanup.** Unexpected `webglcontextlost` and
  `webglcontextrestored` events rebuild the program automatically. Leaving a
  page with enhanced navigation disposes observers, listeners, and GL contexts.
- **Unsupported uniform types.** Strings, slices, structs, vectors, matrices,
  samplers, and arrays are not supported as island uniforms yet.
- **Strict CSP.** The runtime uses no `eval` and no inline styles.

See [examples/shader](../examples/shader) for a complete routed app with a
reactive shader, a 12-canvas grid, and Chrome end-to-end tests.
