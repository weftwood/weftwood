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
		{"float", "type P struct { Value float64 }", "p P", "<div></div>", wireError, "outside the wire subset"},
		{"interface", "type P struct { Value any }", "p P", "<div></div>", wireError, "outside the wire subset"},
		{"recursive", "type P struct { Children []P }", "p P", "<div></div>", wireError, "recursive"},
		{"tag options", "type P struct { Value string `json:\"value,omitempty\"` }", "p P", "<div></div>", wireError, "without tag options"},
		{"duplicate tag", "type P struct { A string `json:\"value\"`; B string `json:\"value\"` }", "p P", "<div></div>", wireError, "unique JSON key"},
		{"unsafe integer", "type P struct{}", "p P", "state n = 9007199254740992\n<div>{n}</div>", exprError, "2^53"},
		{"subset", "type P struct{}", "p P", "state n = 1\n<div>{bad(n)}</div>", exprError, "only len"},
		{"nonbool condition", "type P struct{}", "p P", "state n = 1\n<div>\nif n { <b></b> }\n</div>", exprError, "must be boolean"},
		{"bool attribute", "type P struct{}", "p P", "state n = 1\n<div><input disabled={n}></div>", exprError, "requires a boolean"},
		{"URL attribute", "type P struct{}", "p P", "state n = 1\n<div><a href={n}>X</a></div>", exprError, "requires a string"},
		{"two roots", "type P struct{}", "p P", "<div></div><div></div>", islandError, "one real HTML root"},
		{"reserved comment", "type P struct{}", "p P", "<div><!--w:t1--></div>", islandError, "comment prefix"},
		{"reserved attribute", "type P struct{}", "p P", `<div data-w-b="1"></div>`, islandError, "reserved"},
		{"unkeyed state loop", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items { <li>{i}</li> }\n</ul>", islandError, "Go-only markup"},
		{"non-shared row", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items key={i} { <li><Other/></li> }\n</ul>", islandError, "browser-created"},
		{"invalid row shape", "type P struct{ Items []int }", "p P", "state items = p.Items\n<ul>\nfor _, i := range items key={i} { <li></li><li></li> }\n</ul>", islandError, "one real HTML row"},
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

func TestIslandRuntimeErrors(t *testing.T) {
	dir := tempModule(t)
	compileIn(t, dir, "limits", `package fixture
type Props struct { Value int64; Divisor int; Keys []string; Text string }
island component Limits(p Props) {
    state n = p.Value
    state keys = p.Keys
    <div>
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
}
