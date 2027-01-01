package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/bundle"
)

func TestIslandDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		name, decl, params, body, code, want string
	}{
		{"arity", "type P struct{}", "", "<div></div>", wireError, "exactly one"},
		{"unnamed type", "", "p struct{ X int }", "<div></div>", wireError, "named"},
		{"private", "type P struct { private string }", "p P", "<div></div>", wireError, "exported"},
		{"map", "type P struct { Lookup map[int]string }", "p P", "<div></div>", wireError, "outside the wire subset"},
		{"pointer", "type P struct { Value *string }", "p P", "<div></div>", wireError, "outside the wire subset"},
		{"float32", "type P struct { Value float32 }", "p P", "<div></div>", wireError, "use float64"},
		{"named float32", "type F float32\ntype P struct { Value F }", "p P", "<div></div>", wireError, "use float64"},
		{"interface", "type P struct { Value any }", "p P", "<div></div>", wireError, "outside the wire subset"},
		{"recursive", "type P struct { Children []P }", "p P", "<div></div>", wireError, "recursive"},
		{"tag options", "type P struct { Value string `json:\"value,omitempty\"` }", "p P", "<div></div>", wireError, "without tag options"},
		{"duplicate tag", "type P struct { A string `json:\"value\"`; B string `json:\"value\"` }", "p P", "<div></div>", wireError, "unique JSON key"},
		{"unsafe integer", "type P struct{}", "p P", "state n = 9007199254740992\n<div>{n}</div>", exprError, "2^53"},
		{"hex float", "type P struct{}", "p P", "state x = 0x1p-2\n<div>{x}</div>", exprError, "hexadecimal float"},
		{"imaginary literal", "type P struct{}", "p P", "state x = 1i\n<div>{x}</div>", exprError, "imaginary"},
		{"overflowing float literal", "type P struct{}", "p P", "state x = 1e309\n<div>{x}</div>", exprError, "finite"},
		{"float remainder", "type P struct{ V float64 }", "p P", "state x = p.V % 2\n<div>{x}</div>", exprError, "% is not supported on floats"},
		{"float remainder literal", "type P struct{ V float64 }", "p P", "state x = p.V % 1.0\n<div>{x}</div>", exprError, "% is not supported on floats"},
		{"mix int and float props", "type P struct{ N int; V float64 }", "p P", "state x = p.N + p.V\n<div>{x}</div>", exprError, "cannot mix integer and float"},
		{"mix int state and float", "type P struct{}", "p P", "state n = 1\ncomputed x = n + 0.5\n<div>{x}</div>", exprError, "cannot mix integer and float"},
		{"mix int prop and float literal", "type P struct{ N int }", "p P", "computed ok = p.N == 1.5\n<div>{ok}</div>", exprError, "cannot mix integer and float"},
		{"int conversion rejected", "type P struct{ V float64 }", "p P", "computed n = int(p.V)\n<div>{n}</div>", exprError, "only len"},
		{"float64 bad arg", "type P struct{}", "p P", `computed x = float64("1")` + "\n<div>{x}</div>", exprError, "integer or float"},
		{"float64 arity", "type P struct{}", "p P", "computed x = float64(1, 2)\n<div>{x}</div>", exprError, "one argument"},
		{"float key in keyed for", "type P struct{ Items []float64 }", "p P", "<ul>\nfor _, x := range p.Items key={x} { <li>{x}</li> }\n</ul>", exprError, "string or integer row key"},
		{"float if condition", "type P struct{ V float64 }", "p P", "<div>\nif p.V { <b></b> }\n</div>", exprError, "must be boolean"},
		{"float bool attribute", "type P struct{ V float64 }", "p P", "<div><input disabled={p.V}></div>", exprError, "requires a boolean"},
		{"float URL attribute", "type P struct{ V float64 }", "p P", "<div><a href={p.V}>X</a></div>", exprError, "requires a string"},
		{"shadow float64 builtin", "type float64 int\ntype P struct{}", "p P", "<div></div>", islandError, "shadows a Go builtin"},
		{"subset", "type P struct{}", "p P", "state n = 1\n<div>{bad(n)}</div>", exprError, "only len"},
		{"nonbool condition", "type P struct{}", "p P", "state n = 1\n<div>\nif n { <b></b> }\n</div>", exprError, "must be boolean"},
		{"bool attribute", "type P struct{}", "p P", "state n = 1\n<div><input disabled={n}></div>", exprError, "requires a boolean"},
		{"URL attribute", "type P struct{}", "p P", "state n = 1\n<div><a href={n}>X</a></div>", exprError, "requires a string"},
		{"two roots", "type P struct{}", "p P", "<div></div><div></div>", islandError, "one real HTML root"},
		{"reserved comment", "type P struct{}", "p P", "<div><!--w:t1--></div>", islandError, "comment prefix"},
		{"reserved attribute", "type P struct{}", "p P", `<div data-w-b="1"></div>`, islandError, "reserved"},
		{"reserved attribute without a value", "type P struct{}", "p P", `<div data-state></div>`, islandError, "data-state is reserved"},
		{"unkeyed state loop", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items { <li>{i}</li> }\n</ul>", islandError, "Go-only markup"},
		{"non-shared row", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items key={i} { <li><Other/></li> }\n</ul>", islandError, "<Other> cannot be used in this island"},
		{"invalid row shape", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items key={i} {\nif i > 0 { <li></li> }\n}\n</ul>", islandError, "start each row"},
		{"row state collision", "type P struct{ Rows []string }", "p P", "<ul>\nfor _, row := range p.Rows key={row} {\nstate row = row\n<li></li>\n}\n</ul>", islandError, "conflicts with a shared name"},
		{"row state placement", "type P struct{ Rows []string }", "p P", "<ul>\nfor _, row := range p.Rows key={row} {\n<li>\nstate draft = row\n</li>\n}\n</ul>", islandError, "before the markup"},
		{"row state outside key", "type P struct{ Rows []string }", "p P", "<div>\nfor _, row := range p.Rows {\nstate draft = row\n}\n</div>", islandError, "before the markup"},
		{"computed expression", "type P struct{}", "p P", "computed n = lookup()\n<div>{n}</div>", exprError, "only len"},
		{"sort flag", "type P struct{ Rows []string }", "p P", `computed rows = sortBy(p.Rows, "yes", item, item, "first")
<div>{len(rows)}</div>`, exprError, "boolean enable flag"},
		{"sort key", "type P struct{ Rows []int }", "p P", `computed rows = sortBy(p.Rows, true, item, item, "first")
<div>{len(rows)}</div>`, exprError, "needs a string key"},
		{"sort order", "type P struct{ Rows []string }", "p P", `computed rows = sortBy(p.Rows, true, item, item, "first", "first")
<div>{len(rows)}</div>`, exprError, "order repeats"},
		{"opaque child slot", "type P struct{}", "p P", "<div><server:Other><b></b></server:Other></div>", islandError, "self-closing"},
		{"opaque child state", "type P struct{}", "p P", "state value = 1\n<div><server:Other Foo={value}/></div>", islandError, "Go-only markup cannot reference state"},
		{"opaque child in reactive branch", "type P struct{}", "p P", "state show = true\n<div>\nif show { <server:Other/> }\n</div>", islandError, "browser-created"},
		{"opaque child in keyed row", "type P struct{ Rows []string }", "p P", "<ul>\nfor _, row := range p.Rows key={row} { <li><server:Other/></li> }\n</ul>", islandError, "browser-created"},
		{"opaque child in restricted parent", "type P struct{}", "p P", "<div><select><server:Other/></select></div>", islandError, "restricts its children"},
		{"opaque child with handler", "type P struct{}", "p P", "<div><server:Other on:click={() => 1}/></div>", islandError, "move event bindings"},
		{"text in table", "type P struct{}", "p P", "<table><tbody>{1}</tbody></table>", islandError, "interpolate text inside"},
		{"specialized input", "type P struct{}", "p P", `<div><input type="file" value={"x"}></div>`, islandError, "static type"},
		{"image input", "type P struct{}", "p P", `<div><input type="image" value={"x"}></div>`, islandError, "static type"},
		{"textarea value", "type P struct{ T string }", "p P", `<div><textarea value={p.T}></textarea></div>`, islandError, "<textarea>{text}</textarea>"},
		{"text around a textarea value", "type P struct{ T string }", "p P", "<div><textarea> {p.T}</textarea></div>", islandError, "not even spaces"},
		{"selected", "type P struct{ On bool }", "p P", `<div><select><option selected={p.On}>A</option></select></div>`, islandError, "value={...} on the <select>"},
		{"option without a value", "type P struct{ T string }", "p P", `<div><select value={p.T}><option>A</option></select></div>`, formControlError, "a value to compare with"},
		{"Go-only choice with new options", "type P struct{ T string; Rows []string }", "p P", "state rows = p.Rows\n<div><select value={f(p.T)}>\nfor _, row := range rows key={row} { <option value={row}>{row}</option> }\n</select></div>", exprError, "only len"},
		{"missing fence", "type P struct{}", "p P", "<button on:click={handler}></button>", scriptError, "TypeScript fence"},
		{"event call", "type P struct{}", "p P", "<button on:click={factory()}></button>", scriptError, "identifier or arrow"},
		{"event comma", "type P struct{}", "p P", "<button on:click={() => a, b}></button>", scriptError, "identifier or arrow"},
		{"event case", "type P struct{}", "p P", "<button on:Click={() => 1}></button>", scriptError, "lowercase"},
		{"invalid TypeScript", "type P struct{}", "p P", "<script lang=\"ts\">\nconst x: = 1\n</script><div></div>", scriptError, "TypeScript"},
		{"inline handler", "type P struct{}", "p P", `<button onclick="1"></button>`, unsafeContext, "unsupported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := "package p\n" + tt.decl + "\nisland component A(" + tt.params + ") {\n" + tt.body + "\n}\n"
			out, diags := compile("island.weft", []byte(src), nil)
			for _, d := range diags {
				if d.Code != tt.code || !strings.Contains(d.Message, tt.want) {
					continue
				}
				if out.Go != nil || out.Client != nil {
					t.Fatalf("generated an artifact despite %v", d)
				}
				if tt.name == "subset" && (d.Line != 5 || d.Column != 7 || d.EndLine != 5 || d.EndColumn != 13) {
					t.Fatalf("expected span to cover bad(n), got %+v", d)
				}
				if tt.name == "invalid TypeScript" && d.Line != 5 {
					t.Fatalf("expected the .weft script location, got %+v", d)
				}
				return
			}
			t.Fatalf("want %s containing %q, got %v", tt.code, tt.want, diags)
		})
	}
}

func TestIslandPackageAndClientGen(t *testing.T) {
	dir := tempModule(t)
	source := filepath.Join(dir, "fixture.weft")
	client := filepath.Join(dir, "fixture_weft.client.ts")
	write(t, filepath.Join(dir, "props.go"), []byte("package fixture\ntype Props struct { Rows []Row }\n"))
	write(t, filepath.Join(dir, "row.weft"), []byte("package fixture\ntype Row struct { ID string }\n"))
	write(t, source, []byte(`package fixture
island component Fixture(p Props) {
    state rows = p.Rows
    <ul>
        for _, row := range rows key={row.ID} { <li>{row.ID}</li> }
    </ul>
}
`))
	var stderr bytes.Buffer
	run := func(want int, args ...string) {
		t.Helper()
		stderr.Reset()
		if got := RunGen(append(args, dir), &stderr); got != want {
			t.Fatalf("RunGen %v = %d, want %d: %s", args, got, want, &stderr)
		}
	}
	run(0)
	run(0, "-check")
	if output, err := goCommand(t, dir, "build", "."); err != nil {
		t.Fatalf("compile generated package: %v\n%s", err, output)
	}
	generated := read(t, client)
	write(t, client, append(bytes.Clone(generated), ' '))
	run(1, "-check")
	if !strings.Contains(stderr.String(), "_weft.client.ts is out of date") {
		t.Fatalf("missing stale client diagnostic: %s", &stderr)
	}
	run(0)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	run(1, "-check")
	if !strings.Contains(stderr.String(), "_weft.client.ts is out of date (source") {
		t.Fatalf("missing orphan client diagnostic: %s", &stderr)
	}
	write(t, source, []byte("package fixture\ncomponent Fixture() { <div></div> }\n"))
	run(1, "-check")
	if !strings.Contains(stderr.String(), "source has no islands") {
		t.Fatalf("missing obsolete client diagnostic: %s", &stderr)
	}
	run(0)
	run(0, "-check")
}

func TestIslandExecution(t *testing.T) {
	output, err := goCommand(t, ".", "run", "./testdata/islands")
	if err != nil {
		t.Fatalf("execute generated SSR: %v\n%s", err, output)
	}
	var cases []struct{ HTML string }
	if err := json.Unmarshal([]byte(output), &cases); err != nil || len(cases) != 3 {
		t.Fatalf("invalid fixture cases: %v\n%s", err, output)
	}
	for _, want := range []string{`data-island="Fixture"`, `data-weft="0"`, `&lt;img src=x&gt;&#13;�`, `href="#ZgotmplZ"`, `data-k="3&#13;"`} {
		if !strings.Contains(cases[1].HTML, want) {
			t.Errorf("generated SSR is missing %q", want)
		}
	}
	if strings.Contains(cases[1].HTML, "<img") || strings.Contains(cases[1].HTML, "on:") {
		t.Fatal("generated SSR contained active markup from a binding")
	}
}

func TestIslandRowStateSSR(t *testing.T) {
	output, err := goCommand(t, ".", "run", "./testdata/islands", "row-state")
	if err != nil {
		t.Fatalf("render the generated row state fixture: %v\n%s", err, output)
	}
	html := string(output)
	last := -1
	for _, id := range []string{"3", "2", "1", "4"} {
		index := strings.Index(html, `data-k="`+id+`"`)
		if index <= last {
			t.Fatalf("wrong SSR row order at %s: %s", id, html)
		}
		last = index
	}
	for _, want := range []string{`value="other-a" aria-invalid="false"`, `data-island="FixtureWidget"`, "<!--w:o"} {
		if !strings.Contains(html, want) {
			t.Errorf("generated SSR is missing %q", want)
		}
	}
}

// The page holds only the props that the browser reads.
func TestIslandWire(t *testing.T) {
	for _, tt := range []struct{ name, script, markup, state string }{
		{"none", "", `<p title={p.Name}>{p.Name}<b>{p.Count + 1}</b></p>`, "NoState"},
		{"event only", "const go = () => {};", `<button aria-label={p.Name} on:click={go}>Go</button>`, "NoState"},
		{"fixed branch", "", "<p>\nif p.Open { <b>{p.Name}</b> } else { <i>{p.Count}</i> }\n</p>", "NoState"},
		{"state", "state n = p.Count", `<p title={p.Name}>{n}</p>`, `WireState(p, "count")`},
		{"mixed value", "state open = p.Open", `<p hidden={open && p.Count > 1} title={p.Name}></p>`, `WireState(p, "Open", "count")`},
		{"created branch", "state open = p.Open", "<p>\nif open { <b>{p.Name}</b> }\n</p>", `WireState(p, "Name", "Open")`},
		{"script", "console.log(p.Name, p?.Open, p.Name);", `<p>{p.Count}</p>`, `WireState(p, "Name", "Open")`},
		{"other names", "const up = { x: 1 }, p2 = up.x, $p = p2;", `<p>{p.Count}</p>`, "NoState"},
		{"whole props", "send(p);", `<p>{p.Count}</p>`, "WireState(p)"},
		{"destructured", "const { Name } = p;", `<p>{p.Count}</p>`, "WireState(p)"},
		{"adjacent uses", "send(p.Name,p,p.Open);", `<p>{p.Count}</p>`, "WireState(p)"},
		{"computed key", `send(p["Na" + "me"]);`, `<p>{p.Count}</p>`, "WireState(p)"},
		{"method", `p.hasOwnProperty("Name");`, `<p>{p.Count}</p>`, "WireState(p)"},
		{"escaped name", "send(\\u0070);", `<p>{p.Count}</p>`, "WireState(p)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			declarations := ""
			switch {
			case strings.HasPrefix(tt.script, "state "):
				declarations = tt.script
			case tt.script != "":
				declarations = "<script lang=\"ts\">\n" + tt.script + "\n</script>"
			}
			src := "package x\ntype P struct { Name string; Open bool; Count int `json:\"count\"` }\nisland component C(p P) {\n" + declarations + "\n" + tt.markup + "\n}\n"
			out, diags := compile("c.weft", []byte(src), nil)
			if len(diags) > 0 {
				t.Fatal(diags)
			}
			if got := string(out.Go); !strings.Contains(got, "."+tt.state+"\n") {
				t.Fatalf("want %s in\n%s", tt.state, got)
			}
		})
	}
}

func TestIslandRuntimeErrors(t *testing.T) {
	dir := tempModule(t)
	compileIn(t, dir, "limits", `package fixture
type Props struct { Value int64; Divisor int; Keys []string; Text string }
island component Limits(p Props) {
    state n = p.Value
    state keys = p.Keys
    state text = p.Text
    <div title={text}>
        <p>{(n + 1) / p.Divisor}</p>
        <ul>
            for _, key := range keys key={key} { <li>{key}</li> }
        </ul>
    </div>
}
`)
	write(t, filepath.Join(dir, "limits_test.go"), []byte(`package fixture
import ("io"; "testing"; "strings")
func TestErrors(t *testing.T) {
    for _, tc := range []struct{ props Props; want string }{
        {Props{Value: 1<<53}, "wire integer"},
        {Props{Value: 1<<53-1, Divisor: 1}, "integer exceeds"},
        {Props{Value: 1}, "division by zero"},
        {Props{Text: "\xff"}, "valid UTF-8"},
        {Props{Divisor: 1, Keys: []string{"\x00","�"}}, "duplicate list key"},
    } {
        if err := Limits(io.Discard, tc.props, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
            t.Errorf("Limits(%+v) = %v, want %q", tc.props, err, tc.want)
        }
    }
}
`))
	output, err := goCommand(t, dir, "test", ".")
	if err != nil {
		t.Fatalf("evaluate generated error cases: %v\n%s", err, output)
	}
}

func TestIslandScriptImports(t *testing.T) {
	const source = `package views

type P struct{ N int }

island component One(props P) {
	<script lang="ts">
		// The chart library.
		import Chart, { type Options, "odd name" as odd } from "chart" // drawn on a canvas
		import "chart/style.css";
		import data from './data.json' with { type: "json" }
		import * as d3 from "d3"; import type { X } from "x"

		const options: Options = {}
		const chart = new Chart($root, options, odd, data, d3)
		const lazy = import("lazy"), here = import.meta.url
	</script>
	<div>{props.N}</div>
}

island component Two(props P) {
	<script lang="ts">import { type Other, "odd name" as odd, extra } from "chart"
		import { default as Chart } from "chart"
		importantCall(Chart, odd, extra)
	</script>
	<div></div>
}

island component Three(props P) {
	<script lang="ts">
		import("lazy").then(console.log)
	</script>
	<div></div>
}
`
	out, diags := compile("views.weft", []byte(source), nil)
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	top, _, _ := strings.Cut(string(out.Client), "__weftRuntime.island(")
	for _, want := range []string{
		`import Chart, { type Options, "odd name" as odd } from "chart"` + "\n",
		`import "chart/style.css";` + "\n",
		`import data from './data.json' with { type: "json" }` + "\n",
		`import * as d3 from "d3";` + "\n",
		`import type { X } from "x"` + "\n",
	} {
		if !strings.Contains(top, want) {
			t.Errorf("%q is not at the top of the module:\n%s", want, out.Client)
		}
	}
	for _, want := range []string{
		"const chart = new Chart($root, options, odd, data, d3)\n\t\tconst lazy = import(\"lazy\"), here = import.meta.url",
		"importantCall(Chart, odd, extra)", `import("lazy").then(console.log)`,
	} {
		if !strings.Contains(string(out.Client), want) {
			t.Errorf("module lacks %q:\n%s", want, out.Client)
		}
	}
}

func TestIslandImportErrors(t *testing.T) {
	for _, tt := range []struct {
		script string
		line   int
		want   string
	}{
		{"\nimport { a } fron \"x\"\n", 5, "invalid import"},
		{"\nimport { a, } from \"x\"\nimport { a } from \"y\"\n", 6, "already imports a from \"x\" as a"},
		{"\nimport a from \"x\"\nimport b, * as a from \"x\"\n", 6, "already imports default from"},
		{"\nimport { b, c as a } from \"x\"\nimport {\n a } from \"x\"\n", 6, "already imports c from"},
		{"\nconst a = 1\nimport b from \"b\"\n", 6, "before other code"},
		{"\nimport a from \"x\"\nconst b: = 1\n", 6, "invalid island TypeScript"},
	} {
		source := "package views\ntype P struct{}\nisland component One(props P) {\n<script lang=\"ts\">" + tt.script + "</script>\n<div></div>\n}\n"
		_, diags := compile("views.weft", []byte(source), nil)
		if len(diags) == 0 || diags[0].Code != scriptError || diags[0].Line != tt.line || !strings.Contains(diags[0].Message, tt.want) {
			t.Errorf("%q: %v", tt.script, diags)
		}
	}
}

func TestIslandBundleSourceMapping(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fixture.weft")
	client := filepath.Join(dir, "fixture_weft.client.ts")
	line := `      const emoji = "🌲"; const load = () => import("./missing")`
	src := "package p\ntype P struct{}\nisland component Fixture(p P) {\n    <script lang=\"ts\">\n" + line +
		"\n    </script><button on:click={load}>Load</button>\n}\n"
	write(t, source, []byte(src))
	out, diags := CompileAssets(source, []byte(src))
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	write(t, client, out.Client)
	_, err := bundle.Build(client, bundle.Options{})
	want := fmt.Sprintf("fixture.weft:5:%d: Could not resolve", strings.Index(line, `"./missing"`)+1)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("bundle error = %v, want %q", err, want)
	}

	line = "\t\tconst emoji = 1"
	src = "package p\ntype P struct{}\nisland component Fixture(p P) {\n\t<script lang=\"ts\">\n\t\timport \"uplot\"\n" + line +
		"\n\t</script><button on:click={() => emoji}>Load</button>\n}\n"
	if out, diags = CompileAssets(source, []byte(src)); len(diags) != 0 {
		t.Fatal(diags)
	}
	write(t, client, out.Client)
	_, err = bundle.Build(client, bundle.Options{})
	if want = `fixture.weft:5:10: Could not resolve "uplot"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("bundle error = %v, want %q", err, want)
	}
}
