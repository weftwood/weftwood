package compiler

import (
	"strings"
	"testing"
)

func TestShaderValidAndClientGen(t *testing.T) {
	src := `package views

type WavesProps struct {
	Column int
	Dark   bool
	Count  uint32
}

island component Waves(props WavesProps) {
	state count = props.Count
	computed column = props.Column
	computed dark = props.Dark
	<script lang="ts">
		const bump = () => count.update(n => n + 1)
	</script>
	<script lang="glsl">
		// #version 300 es and gl_FragColor in a line comment are ignored.
		/* #version 100
		   gl_FragColor = vec4(1.0); */
		uniform highp float column, dark;
		uniform lowp int /* inline comment */ count;

		void main() {
			vec2 uv = gl_FragCoord.xy / u_resolution;
			color = vec4(uv, dark, 1.0);
		}
	</script>
	<canvas class="waves" aria-hidden="true" on:click={bump}></canvas>
}
`
	out, diags := compile("waves.weft", []byte(src), nil)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if out.Go == nil || out.Client == nil {
		t.Fatalf("expected Go and Client output")
	}
	clientSrc := string(out.Client)
	for _, want := range []string{
		`import * as __weftShader from "@weftwood/runtime/shader";`,
		`__weftShader.shader(__weftRoot,`,
		`["column", 0, () => column()]`,
		`["dark", 0, () => dark()]`,
		`["count", 1, () => count()]`,
		`"waves.weft", 17)`,
	} {
		if !strings.Contains(clientSrc, want) {
			t.Errorf("generated client missing %q:\n%s", want, clientSrc)
		}
	}
}

func TestShaderFloatUniform(t *testing.T) {
	src := `package views

type Props struct {
	Gain  float64
	Scale float64
}

island component Tone(props Props) {
	state gain = props.Gain
	computed scaled = gain * props.Scale + 0.5
	<script lang="glsl">
		uniform float gain, scaled;
		void main() { color = vec4(gain, scaled, 0.0, 1.0); }
	</script>
	<canvas></canvas>
}
`
	out, diags := compile("tone.weft", []byte(src), nil)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	clientSrc := string(out.Client)
	for _, want := range []string{
		`["gain", 0, () => gain()]`,
		`["scaled", 0, () => scaled()]`,
	} {
		if !strings.Contains(clientSrc, want) {
			t.Errorf("generated client missing %q:\n%s", want, clientSrc)
		}
	}
}

func TestShaderFenceOrderAndBoolUniform(t *testing.T) {
	// GLSL fence before TS fence, and several declarations on one line.
	src := `package views

type Props struct {
	A int
	B bool
}

island component Before(props Props) {
	state a = props.A
	computed b = props.B
	<script lang="glsl">
		uniform mediump int a; uniform bool b;
		void main() { color = vec4(b ? 1.0 : 0.0, float(a), 0.0, 1.0); }
	</script>
	<script lang="ts">
		const reset = () => a.set(0)
	</script>
	<canvas on:click={reset}></canvas>
}
`
	out, diags := compile("before.weft", []byte(src), nil)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	clientSrc := string(out.Client)
	for _, want := range []string{
		`["a", 1, () => a()]`,
		`["b", 1, () => b()]`,
		`"before.weft", 12)`,
	} {
		if !strings.Contains(clientSrc, want) {
			t.Errorf("generated client missing %q:\n%s", want, clientSrc)
		}
	}
}

// The canvas can sit beside other markup, with or without its own bindings.
func TestShaderCanvasInsideRoot(t *testing.T) {
	const page = `package views

type P struct{ On bool }

island component Card(props P) {
	state on = props.On
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<div>
		<button type="button" on:click={() => on.set(!on())}>Go</button>
		<p><canvas CLASS></canvas></p>
	</div>
}
`
	for class, want := range map[string]string{
		`class="a"`:           "__weftShader.shader(__weftSites.element<\"canvas\">(2),",
		`data-lit={props.On}`: "__weftShader.shader(__weftSites.element<\"canvas\">(2),",
	} {
		out, diags := compile("card.weft", []byte(strings.Replace(page, "CLASS", class, 1)), nil)
		if len(diags) != 0 {
			t.Fatal(diags)
		}
		if !strings.Contains(string(out.Client), want) || !strings.Contains(string(out.Go), `<canvas data-w-b=\"2\"`) {
			t.Errorf("%s: shader does not draw on the canvas\n%s\n%s", class, out.Client, out.Go)
		}
	}
}

func TestNoShaderDoesNotImportShaderModule(t *testing.T) {
	src := `package views

type CounterProps struct {
	Start int
}

island component Counter(props CounterProps) {
	state count = props.Start
	<button type="button" on:click={() => count.update(n => n + 1)}>{count}</button>
}
`
	out, diags := compile("counter.weft", []byte(src), nil)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if strings.Contains(string(out.Client), "@weftwood/runtime/shader") {
		t.Fatalf("non-shader island imported shader module:\n%s", out.Client)
	}
}

func TestShaderDiagnosticsAndPositions(t *testing.T) {
	type check struct {
		name string
		src  string
		code string
		want string
		line int
		col  int
	}
	cases := []check{
		{
			name: "ordinary component",
			src: `package p
component Ordinary() {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: clientSyntax,
			want: "only allowed in an island",
			line: 3,
			col:  2,
		},
		{
			name: "keyed row prelude",
			src: `package p
type P struct { Items []string }
island component List(p P) {
	<ul>
		for _, item := range p.Items key={item} {
			<script lang="glsl">
				void main() { color = vec4(1.0); }
			</script>
			<li>{item}</li>
		}
	</ul>
}
`,
			code: islandError,
			want: "not allowed in keyed rows",
			line: 6,
			col:  4,
		},
		{
			name: "duplicate glsl fence",
			src: `package p
type P struct{}
island component Dup(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<script lang="glsl">
		void main() { color = vec4(0.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "at most one",
			line: 7,
			col:  2,
		},
		{
			name: "unclosed glsl fence",
			src: `package p
type P struct{}
island component Unclosed(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
`,
			code: shaderError,
			want: "close the GLSL shader",
			line: 4,
			col:  22,
		},
		{
			name: "glsl inside island markup",
			src: `package p
type P struct{}
island component Misplaced(p P) {
	<div>
		<script lang="glsl">
			void main() { color = vec4(1.0); }
		</script>
	</div>
}
`,
			code: islandError,
			want: "island prelude",
			line: 5,
			col:  3,
		},
		{
			name: "no canvas",
			src: `package p
type P struct{ On bool }
island component Bad(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<div class="box"></div>
}
`,
			code: islandError,
			want: "needs a <canvas>",
			line: 3,
			col:  18,
		},
		{
			name: "two canvases",
			src: `package p
type P struct{ On bool }
island component Bad(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<div><canvas></canvas><canvas></canvas></div>
}
`,
			code: islandError,
			want: "only one <canvas>",
			line: 7,
			col:  25,
		},
		{
			name: "canvas in an if",
			src: `package p
type P struct{ On bool }
island component Bad(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<div>
		if p.On {
			<canvas></canvas>
		}
	</div>
}
`,
			code: islandError,
			want: "out of the if or for",
			line: 9,
			col:  5,
		},
		{
			name: "canvas in an else",
			src: `package p
type P struct{ On bool }
island component Bad(p P) {
	<script lang="glsl">
		void main() { color = vec4(1.0); }
	</script>
	<div>
		if p.On {
			<p>a</p>
		} else {
			<canvas></canvas>
		}
	</div>
}
`,
			code: islandError,
			want: "out of the if or for",
			line: 11,
			col:  5,
		},
		{
			name: "version directive",
			src: `package p
type P struct{}
island component Ver(p P) {
	<script lang="glsl">
		#version 300 es
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "#version",
			line: 5,
			col:  3,
		},
		{
			name: "gl_FragColor rejected",
			src: `package p
type P struct{}
island component Frag(p P) {
	<script lang="glsl">
		void main() {
			gl_FragColor = vec4(1.0);
		}
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "write to color",
			line: 6,
			col:  4,
		},
		{
			name: "gl_FragColor in define",
			src: `package p
type P struct{}
island component Macro(p P) {
	<script lang="glsl">
		#define OUT gl_FragColor
		void main() { OUT = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "write to color",
			line: 5,
			col:  15,
		},
		{
			name: "redeclared built-in u_resolution",
			src: `package p
type P struct{}
island component Builtin1(p P) {
	<script lang="glsl">
		uniform vec2 u_resolution;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "built-in",
			line: 5,
			col:  16,
		},
		{
			name: "redeclared built-in u_time",
			src: `package p
type P struct{}
island component Builtin2(p P) {
	<script lang="glsl">
		uniform float u_time;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "built-in",
			line: 5,
			col:  17,
		},
		{
			name: "redeclared built-in u_ratio",
			src: `package p
type P struct{}
island component Builtin3(p P) {
	<script lang="glsl">
		uniform float u_ratio;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "built-in",
			line: 5,
			col:  17,
		},
		{
			name: "redeclared built-in u_pointer",
			src: `package p
type P struct{}
island component Builtin4(p P) {
	<script lang="glsl">
		uniform vec2 u_pointer;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "built-in",
			line: 5,
			col:  16,
		},
		{
			name: "redeclared built-in u_motion",
			src: `package p
type P struct{}
island component Builtin5(p P) {
	<script lang="glsl">
		uniform float u_motion;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "built-in",
			line: 5,
			col:  17,
		},
		{
			name: "unknown uniform lists available",
			src: `package p
type P struct { Column int; Dark bool }
island component Unknown(p P) {
	state column = p.Column
	computed dark = p.Dark
	<script lang="glsl">
		uniform float speed;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "column, dark",
			line: 7,
			col:  17,
		},
		{
			name: "unknown second uniform in comma list",
			src: `package p
type P struct { A int }
island component Comma(p P) {
	state a = p.A
	<script lang="glsl">
		uniform float a, missing;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "unknown uniform missing",
			line: 6,
			col:  20,
		},
		{
			name: "int state cannot bind bool uniform",
			src: `package p
type P struct { Count int }
island component IntBool(p P) {
	state count = p.Count
	<script lang="glsl">
		uniform bool count;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "integer; use float or int",
			line: 6,
			col:  16,
		},
		{
			name: "float state cannot bind int uniform",
			src: `package p
type P struct { Gain float64 }
island component FloatInt(p P) {
	state gain = p.Gain
	<script lang="glsl">
		uniform int gain;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "float; use float",
			line: 6,
			col:  15,
		},
		{
			name: "float state cannot bind bool uniform",
			src: `package p
type P struct { Gain float64 }
island component FloatBool(p P) {
	state gain = p.Gain
	<script lang="glsl">
		uniform bool gain;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "float; use float",
			line: 6,
			col:  16,
		},
		{
			name: "bool state cannot bind int uniform",
			src: `package p
type P struct { Dark bool }
island component BoolInt(p P) {
	state dark = p.Dark
	<script lang="glsl">
		uniform int dark;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "boolean; use bool or float",
			line: 6,
			col:  15,
		},
		{
			name: "string state rejected",
			src: `package p
type P struct { Label string }
island component Str(p P) {
	state label = p.Label
	<script lang="glsl">
		uniform float label;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "string state",
			line: 6,
			col:  17,
		},
		{
			name: "slice state rejected",
			src: `package p
type P struct { Items []int }
island component Slc(p P) {
	state items = p.Items
	<script lang="glsl">
		uniform float items;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "slice state",
			line: 6,
			col:  17,
		},
		{
			name: "struct state rejected",
			src: `package p
type Inner struct { X int }
type P struct { Cfg Inner }
island component Strct(p P) {
	state cfg = p.Cfg
	<script lang="glsl">
		uniform float cfg;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "struct state",
			line: 7,
			col:  17,
		},
		{
			name: "vec2 uniform rejected",
			src: `package p
type P struct { Pos int }
island component Vec(p P) {
	state pos = p.Pos
	<script lang="glsl">
		uniform vec2 pos;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "unsupported GLSL type vec2",
			line: 6,
			col:  16,
		},
		{
			name: "mat4 uniform rejected",
			src: `package p
type P struct { M int }
island component Mat(p P) {
	state m = p.M
	<script lang="glsl">
		uniform mat4 m;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "unsupported GLSL type mat4",
			line: 6,
			col:  16,
		},
		{
			name: "sampler2D uniform rejected",
			src: `package p
type P struct { Tex int }
island component Samp(p P) {
	state tex = p.Tex
	<script lang="glsl">
		uniform sampler2D tex;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "unsupported GLSL type sampler2D",
			line: 6,
			col:  21,
		},
		{
			name: "array uniform suffix rejected",
			src: `package p
type P struct { Vals int }
island component Arr1(p P) {
	state vals = p.Vals
	<script lang="glsl">
		uniform float vals[4];
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "array uniforms are not supported",
			line: 6,
			col:  17,
		},
		{
			name: "array uniform on type rejected",
			src: `package p
type P struct { Vals int }
island component Arr2(p P) {
	state vals = p.Vals
	<script lang="glsl">
		uniform float[4] vals;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "array uniforms are not supported",
			line: 6,
			col:  20,
		},
		{
			name: "duplicate uniform rejected",
			src: `package p
type P struct { A int }
island component DupU(p P) {
	state a = p.A
	<script lang="glsl">
		uniform float a; uniform float a;
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "duplicate uniform a",
			line: 6,
			col:  34,
		},
		{
			name: "uniform block rejected",
			src: `package p
type P struct{}
island component Block(p P) {
	<script lang="glsl">
		uniform Params { float x; };
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "uniform block",
			line: 5,
			col:  11,
		},
		{
			name: "unclosed block comment rejected",
			src: `package p
type P struct{}
island component Comment(p P) {
	<script lang="glsl">
		/* unclosed
		void main() { color = vec4(1.0); }
	</script>
	<canvas></canvas>
}
`,
			code: shaderError,
			want: "unclosed block comment",
			line: 5,
			col:  3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, diags := compile("shader.weft", []byte(tc.src), nil)
			if out.Go != nil || out.Client != nil {
				t.Fatalf("expected compilation failure, got artifacts (diags: %v)", diags)
			}
			for _, d := range diags {
				if d.Code == tc.code && strings.Contains(d.Message, tc.want) {
					if d.Line != tc.line || d.Column != tc.col {
						t.Fatalf("diagnostic at %d:%d, want %d:%d (%v)", d.Line, d.Column, tc.line, tc.col, d)
					}
					return
				}
			}
			t.Fatalf("want %s containing %q at %d:%d, got %v", tc.code, tc.want, tc.line, tc.col, diags)
		})
	}
}
