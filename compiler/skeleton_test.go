package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustCompile(t *testing.T, name, src string) Output {
	t.Helper()
	out, diags := compile(name, []byte(src), nil)
	for _, d := range diags {
		if d.Severity == "error" {
			t.Fatalf("compile %s: %v", name, diags)
		}
	}
	if out.Go == nil {
		t.Fatalf("compile %s produced nil Go", name)
	}
	return out
}

func TestSkeletonHashInvarianceAndInvalidation(t *testing.T) {
	base := `package views

component Card(Title string, Show bool) {
	<section class="card">
		<h2 class="heading">Hello</h2>
		<p>{Title}</p>
		<a href="/docs">Read more</a>
		<input type="text" placeholder="Search">
		if Show {
			<Button Kind="primary">Save</Button>
		}
	</section>
}

component Button(Kind string) {
	<button type="button" class={Kind}>{children}</button>
}
`
	baseOut := mustCompile(t, "card.weft", base)

	sameCases := []struct {
		name string
		src  string
	}{
		{
			name: "text edit",
			src:  strings.Replace(base, ">Hello</h2>", ">Welcome back</h2>", 1),
		},
		{
			name: "multiline text edit shifting line numbers",
			src:  strings.Replace(base, ">Hello</h2>", ">\n\t\t\tLine one\n\t\t\tLine two\n\t\t\tLine three\n\t\t</h2>", 1),
		},
		{
			name: "class value edit",
			src:  strings.Replace(base, `class="heading"`, `class="heading text-2xl font-bold text-indigo-700"`, 1),
		},
		{
			name: "whitespace text edit",
			src:  strings.Replace(base, ">Read more</a>", ">   Read   more   </a>", 1),
		},
		{
			name: "static href and placeholder edit",
			src:  strings.Replace(strings.Replace(base, `href="/docs"`, `href="https://example.com/guide"`, 1), `placeholder="Search"`, `placeholder="Filter items"`, 1),
		},
		{
			name: "tag rename",
			src:  strings.Replace(strings.Replace(base, `<h2 class="heading">`, `<h3 class="heading">`, 1), "</h2>", "</h3>", 1),
		},
		{
			name: "new attribute",
			src:  strings.Replace(base, `<h2 class="heading">`, `<h2 class="heading" id="title">`, 1),
		},
		{
			name: "attribute name change",
			src:  strings.Replace(base, `class="heading"`, `id="heading"`, 1),
		},
		{
			name: "input type change",
			src:  strings.Replace(base, `type="text"`, `type="checkbox"`, 1),
		},
		{
			name: "wrapper",
			src:  strings.Replace(base, "<p>{Title}</p>", `<div class="row"><p>{Title}</p><hr></div>`, 1),
		},
		{
			name: "removed element",
			src:  strings.Replace(base, `<h2 class="heading">Hello</h2>`, "", 1),
		},
	}
	for _, tc := range sameCases {
		t.Run("same/"+tc.name, func(t *testing.T) {
			got := mustCompile(t, "card.weft", tc.src)
			if got.SkeletonHash != baseOut.SkeletonHash {
				t.Fatalf("%s changed skeleton hash: %x != %x", tc.name, got.SkeletonHash, baseOut.SkeletonHash)
			}
			if len(got.Literals) != len(baseOut.Literals) {
				t.Fatalf("%s changed literal slot count: %d != %d", tc.name, len(got.Literals), len(baseOut.Literals))
			}
		})
	}

	diffCases := []struct {
		name string
		src  string
	}{
		{
			name: "expression edit",
			src:  strings.Replace(base, "{Title}", `{Title + "!"}`, 1),
		},
		{
			name: "component name change",
			src:  strings.Replace(base, "component Card(", "component Panel(", 1),
		},
		{
			name: "component prop value change",
			src:  strings.Replace(base, `Kind="primary"`, `Kind="secondary"`, 1),
		},
		{
			name: "control flow condition change",
			src:  strings.Replace(base, "if Show {", "if !Show {", 1),
		},
		{
			name: "import change",
			src:  strings.Replace(base, "package views\n", "package views\n\nimport _ \"fmt\"\n", 1),
		},
		{
			name: "new slot between expressions",
			src:  strings.Replace(base, `<p>{Title}</p>`, `<p>{Title} {Title}</p>`, 1),
		},
	}
	for _, tc := range diffCases {
		t.Run("diff/"+tc.name, func(t *testing.T) {
			got := mustCompile(t, "card.weft", tc.src)
			if got.SkeletonHash == baseOut.SkeletonHash {
				t.Fatalf("%s kept identical skeleton hash %x", tc.name, got.SkeletonHash)
			}
		})
	}
}

func TestSkeletonHashIslandMarkersAndBindingPlan(t *testing.T) {
	base := `package views

type CounterProps struct {
	Start int ` + "`json:\"start\"`" + `
}

island component Counter(props CounterProps) {
	state count = props.Start
	<script lang="ts">
		const inc = () => count.update(n => n + 1)
	</script>
	<section class="counter">
		<h2 class="title">Counter</h2>
		<button type="button" on:click={inc}>+</button>
		<output>{count}</output>
		<input type="text" value={count}>
		if count > 5 {
			<p class="hi">High</p>
		}
	</section>
}
`
	baseOut := mustCompile(t, "counter.weft", base)

	// Edits of fixed and reactive markup keep the same skeleton. Client code is separate.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"fixed text", strings.Replace(base, ">Counter</h2>", ">Updated Counter</h2>", 1)},
		{"fixed class", strings.Replace(base, `class="title"`, `class="title text-xl"`, 1)},
		{"reactive branch text", strings.Replace(base, ">High</p>", ">Above five</p>", 1)},
		{"reactive branch class", strings.Replace(base, `class="hi"`, `class="hi font-bold"`, 1)},
		{"island marker moved to another element", strings.Replace(strings.Replace(base, `<button type="button" on:click={inc}>+</button>`, `<button type="button">+</button>`, 1), `<h2 class="title">`, `<h2 class="title" on:click={inc}>`, 1)},
		{"new attribute on island element", strings.Replace(base, `<h2 class="title">`, `<h2 class="title" id="h">`, 1)},
	} {
		t.Run("same/"+tc.name, func(t *testing.T) {
			got := mustCompile(t, "counter.weft", tc.src)
			if got.SkeletonHash != baseOut.SkeletonHash {
				t.Fatalf("%s changed island skeleton hash", tc.name)
			}
		})
	}

	// Changes to values, how they are written, and state must invalidate the skeleton.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "added dynamic text marker",
			src:  strings.Replace(base, ">Counter</h2>", ">Counter {count}</h2>", 1),
		},
		{
			name: "input type changes binding mode",
			src:  strings.Replace(base, `<input type="text" value={count}>`, `<input type="hidden" value={count}>`, 1),
		},
		{
			name: "state initializer changed",
			src:  strings.Replace(base, "state count = props.Start", "state count = props.Start + 1", 1),
		},
	} {
		t.Run("diff/"+tc.name, func(t *testing.T) {
			got := mustCompile(t, "counter.weft", tc.src)
			if got.SkeletonHash == baseOut.SkeletonHash {
				t.Fatalf("%s kept identical island skeleton hash", tc.name)
			}
		})
	}
}

func TestSkeletonHashRouteAndEscapedLiterals(t *testing.T) {
	dir := tempModule(t)
	pagePath := filepath.Join(dir, "app", "page.weft")
	if err := os.MkdirAll(filepath.Dir(pagePath), 0o755); err != nil {
		t.Fatal(err)
	}
	base := `package app

component Page() {
	<h1 class="heading">Notebook</h1>
	<a href="javascript:alert(1)">Link &amp; &lt;tag&gt;</a>
}
`
	write(t, pagePath, []byte(base))
	tree, diags, err := readRouteTree(filepath.Join(dir, "app"))
	if err != nil || len(diags) != 0 || len(tree.sources) != 1 {
		t.Fatalf("readRouteTree: %v, %v", err, diags)
	}
	out1, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(base), nil)
	if len(diags) != 0 || out1.Go == nil {
		t.Fatalf("compileRoute base: %v", diags)
	}
	if out1.FileID != "app/page.weft" {
		t.Fatalf("FileID = %q, want app/page.weft", out1.FileID)
	}
	// Literals must be captured after SafeURL and HTML escaping.
	joined := strings.Join(out1.Literals, "")
	if !strings.Contains(joined, `href="#ZgotmplZ"`) || !strings.Contains(joined, `Link &amp; &lt;tag&gt;`) {
		t.Fatalf("expected post-escaped SafeURL literal, got %q", joined)
	}

	edited := strings.Replace(base, ">Notebook</h1>", ">Notebook 2</h1>", 1)
	out2, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(edited), nil)
	if len(diags) != 0 || out2.Go == nil {
		t.Fatalf("compileRoute edited: %v", diags)
	}
	if out1.SkeletonHash != out2.SkeletonHash {
		t.Fatalf("route text edit changed skeleton hash")
	}

	renamedTag := strings.Replace(strings.Replace(base, `<h1 class="heading">`, `<h2 class="heading">`, 1), "</h1>", "</h2>", 1)
	out3, diags := compileRoute(tree.sources[0], filepath.Join(dir, "app"), "app", []byte(renamedTag), nil)
	if len(diags) != 0 || out3.Go == nil {
		t.Fatalf("compileRoute renamed: %v", diags)
	}
	if out1.SkeletonHash != out3.SkeletonHash {
		t.Fatalf("route tag rename changed skeleton hash")
	}
}

func TestSkeletonHashGLSLEdit(t *testing.T) {
	base := `package views

type WavesProps struct {
	Mode int
	Dark bool
}

island component Waves(props WavesProps) {
	state mode = props.Mode
	computed dark = props.Dark
	<script lang="glsl">
		uniform float mode;
		void main() {
			color = vec4(mode, 0.0, 0.0, 1.0);
		}
	</script>
	<canvas class="waves" aria-hidden="true"></canvas>
}
`
	baseOut := mustCompile(t, "waves.weft", base)

	// Editing GLSL math, adding lines, or binding an existing state as a uniform
	// must keep the skeleton hash identical so weft dev takes the browser-only path.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "glsl math edit",
			src:  strings.Replace(base, "vec4(mode, 0.0, 0.0, 1.0)", "vec4(0.0, mode, 1.0, 1.0)", 1),
		},
		{
			name: "glsl multiline edit shifting canvas line",
			src:  strings.Replace(base, "color = vec4(mode, 0.0, 0.0, 1.0);", "vec2 uv = gl_FragCoord.xy / u_resolution;\n\t\t\tfloat v = sin(u_time + uv.x);\n\t\t\tcolor = vec4(uv, v, 1.0);", 1),
		},
		{
			name: "glsl uniform added for existing state",
			src:  strings.Replace(base, "uniform float mode;", "uniform float mode;\n\t\tuniform bool dark;", 1),
		},
	} {
		t.Run("same/"+tc.name, func(t *testing.T) {
			got := mustCompile(t, "waves.weft", tc.src)
			if got.SkeletonHash != baseOut.SkeletonHash {
				t.Fatalf("%s changed skeleton hash: %x != %x", tc.name, got.SkeletonHash, baseOut.SkeletonHash)
			}
			if string(got.Client) == string(baseOut.Client) {
				t.Fatalf("%s did not update generated client output", tc.name)
			}
		})
	}

	// Adding a new state must invalidate the skeleton hash and trigger a Go rebuild.
	withState := strings.Replace(base, "state mode = props.Mode", "state mode = props.Mode\n\tstate extra = 1", 1)
	if got := mustCompile(t, "waves.weft", withState); got.SkeletonHash == baseOut.SkeletonHash {
		t.Fatalf("adding state kept identical skeleton hash")
	}
}
