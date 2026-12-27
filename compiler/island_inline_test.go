package compiler

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// checks.js in testdata/fields compares islands with components in browsers.
func TestIslandComponentErrors(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "ui/ui.weft", `package ui

import "time"

component Good(Text string, N int, F float64) { <b title={Text}>{N}</b> }
component GoOnly(Text string) { <b>{upper(Text)}</b> }
component GoAttr(Text string) { <b title={upper(Text)}></b> }
component GoIf(Text string) {
	if upper(Text) == "" {
		<b></b>
	}
}
component Loop(Items []string) { <ul>
	for _, item := range Items {
		<li>{item}</li>
	}
</ul> }
component When(At time.Time) { <b>{At.String()}</b> }
component Option(Items []string) { <option>{len(Items)}</option> }

func upper(s string) string { return s }
`)
	routeFile(t, dir, "broken/broken.weft", "package broken\n\ncomponent Broken() { <b> }\n")
	routeFile(t, dir, "views/other.weft", `package views

import "fixture/ui"

component Loops() { <i><Again/></i> }
component Again() { <u><Loops/></u> }
component Deep(Text string) { <ui.GoOnly Text={Text}/> }
component Slot() { <p>{children}</p> }
type point struct { X int }
component Point(At point) { <b>{At.X}</b> }
`)
	for _, tc := range []struct{ name, markup, want string }{
		{"unknown", "<Missing/>", "9:7: WEFT0014: <Missing> cannot be used in this island: it is not declared in a .weft file of its package; if it never changes, use <server:Missing .../>"},
		{"unknown package", "<nope.Badge/>", "nope is not a package of this Go module"},
		{"island", "<Other/>", "<Other> cannot be used in this island: it is an island itself"},
		{"itself", "<Loops/>", "other.weft:6:25: WEFT0014: <Loops> cannot be used in this island: it contains itself"},
		{"Go code", `<ui.GoOnly Text="a"/>`, "ui/ui.weft:6:37: WEFT0013: only len, sortBy"},
		{"Go code below", `<Deep Text="a"/>`, "ui/ui.weft:6:37: WEFT0013"},
		{"Go code in an attribute", `<ui.GoAttr Text="a"/>`, "ui/ui.weft:7:43: WEFT0013"},
		{"Go code in a condition", `<ui.GoIf Text="a"/>`, "ui/ui.weft:9:5: WEFT0013"},
		{"loop", "<ui.Loop Items={p.Items}/>", "a loop needs a key; write it in the island"},
		{"type", "<ui.When/>", "the type of its parameter At cannot be sent to the browser"},
		{"unknown parameter", "<ui.Good Size={1}/>", "9:15: WEFT0014: <ui.Good> cannot be used in this island: it has no parameter Size\n"},
		{"other type", "<ui.Good Text={1}/>", "9:21: WEFT0014: <ui.Good> cannot be used in this island: its parameter Text has the type string"},
		{"text for a number", `<ui.Good N="1"/>`, "its parameter N has the type int"},
		{"integer for a float", "<ui.Good F={p.N}/>", "its parameter F has the type float64"},
		{"missing struct", "<ui.Option/>", "set its parameter Items"},
		{"unexported field type", "<Point/>", "set its parameter At"},
		{"wrong parent", "<ui.Option Items={p.Items}/>", "ui/ui.weft:19:37: WEFT0005: <option> needs a valid explicit parent"},
		{"broken file", "<broken.Broken/>", "broken/broken.weft:3:"},
		{"handler", "<Slot on:click={() => 1}/>", "9:12: WEFT0014: <Slot> cannot be used in this island: it has no parameter on:click"},
		{"state in Go-only slot", "<Slot>{upper(open)}</Slot>", "9:13: WEFT0013"},
		{"no advice for the server", "\nif open {\n<Missing/>\n}\n", "11:2: WEFT0014: <Missing> cannot be used in this island: it is not declared in a .weft file of its package\n"},
		{"good", `<Slot><ui.Good Text="a" N={p.N} F={2}/></Slot><Point At={p.At}/>`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package views\n\nimport (\"fixture/ui\"; \"fixture/broken\")\n\ntype P struct { Items []string; N int; At point }\n" +
				"island component Other(p P) { <b></b> }\nisland component Test(p P) {\nstate open = false\n<div>" + tc.markup + "</div> }\n"
			_, diags := CompileAssets(filepath.Join(dir, "views", "test.weft"), []byte(src))
			var got strings.Builder
			for _, d := range diags {
				got.WriteString(d.String() + "\n")
			}
			if tc.want == "" && got.Len() > 0 || !strings.Contains(filepath.ToSlash(got.String()), tc.want) {
				t.Errorf("got %s\nwant %s", got.String(), tc.want)
			}
		})
	}
}

// The components of a route file belong to that file.
func TestIslandComponentsInRoutes(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "ui/ui.weft", "package ui\n\ncomponent Mark(On bool) { <b hidden={!On}>on</b> }\n")
	page := routeFile(t, dir, "app/shop/page.weft", `package app

import "fixture/ui"

type BoxProps struct { Name string }

island component Box(props BoxProps) {
	state on = false
	<div><Text Value={props.Name} /><ui.Mark On={on} /></div>
}

component Text(Value string) { <i>{Value}</i> }

component Page() { <Box Name="x" /> }
`)
	routeFile(t, dir, "app/shop/layout.weft", "package app\n\ncomponent Layout() { <main>{children}<Hidden/></main> }\n\ncomponent Hidden() { <b></b> }\n")
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	if out, err := goCommand(t, dir, "build", "./..."); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	write(t, page, bytes.Replace(read(t, page), []byte("<Text "), []byte("<Hidden /><Text "), 1))
	stderr.Reset()
	if status := RunGen([]string{dir}, &stderr); status != 1 || !strings.Contains(stderr.String(), "<Hidden> cannot be used in this island: it is not declared") {
		t.Errorf("gen status %d: %s", status, &stderr)
	}
}

// An element of a component can be at the same offset in its file as the canvas
// of the island in another file.
func TestIslandComponentNextToCanvas(t *testing.T) {
	dir := tempModule(t)
	const src = `package views

type P struct { Speed float64 }

island component Sky(p P) {
	state speed = p.Speed
	<script lang="glsl">
	uniform float speed;
	void main() { fragColor = vec4(speed); }
	</script>
	<div><canvas></canvas><Label Speed={1}/></div>
}
`
	const label = "component Label(Speed int) { <"
	at := strings.Index(src, "canvas>")
	routeFile(t, dir, "views/label.weft", "package views\n"+strings.Repeat("\n", at-len("package views\n"+label))+label+"b>{Speed}</b> }\n")
	out, diags := CompileAssets(filepath.Join(dir, "views", "sky.weft"), []byte(src))
	if len(diags) > 0 {
		t.Fatal(diags)
	}
	if n := strings.Count(string(out.Go), "data-w-b="); n != 1 {
		t.Errorf("%d elements have a binding, want only the canvas:\n%s", n, out.Go)
	}

	// A component may leave out its children, or show them twice.
	src2 := strings.Replace(src, "<canvas></canvas><Label Speed={1}/>", "<Label Speed={1}><canvas></canvas></Label>", 1)
	_, diags = CompileAssets(filepath.Join(dir, "views", "sky.weft"), []byte(src2))
	if len(diags) != 1 || !strings.Contains(diags[0].Message, "move the shader's <canvas> out of <Label>") {
		t.Errorf("got %v", diags)
	}
}
