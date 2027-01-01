package compiler

import (
	"bytes"
	"flag"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update generated compiler golden files")

func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/*/*.weft")
	if err != nil || len(files) == 0 {
		t.Fatalf("find fixtures: %v (%d found)", err, len(files))
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src := read(t, path)
			got, diags := CompileAssets(path, src)
			if len(diags) > 0 {
				t.Fatalf("Compile: %v", diags)
			}
			formatted, err := format.Source(got.Go)
			if err != nil || !bytes.Equal(formatted, got.Go) {
				t.Fatalf("generated file is not gofmt-stable: %v", err)
			}
			base := strings.TrimSuffix(path, ".weft")
			for suffix, output := range map[string][]byte{"_weft.go": got.Go, "_weft.client.ts": got.Client} {
				if output == nil {
					continue
				}
				golden := base + suffix
				if *update {
					write(t, golden, output)
				}
				if !bytes.Equal(output, read(t, golden)) {
					t.Fatalf("generated file differs from %s; run go test ./compiler -run TestGolden -update", golden)
				}
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			other, _ := CompileAssets(abs, src)
			if !bytes.Equal(other.Go, got.Go) || !bytes.Equal(other.Client, got.Client) {
				t.Fatal("output depends on working directory or absolute path")
			}
		})
	}
}

func TestDiagnostics(t *testing.T) {
	tests := []struct {
		name, body, code, severity, message string
		line, col                           int
	}{
		{"bad_attribute", `<div {key}="value"></div>`, "WEFT0001", "error", "static attribute name", 3, 6},
		{"bare_attribute", `<p class>a</p>`, "WEFT0001", "error", `attribute "class" needs a quoted or dynamic value`, 3, 4},
		{"bare_runtime_attribute", `<a data-weft-prefetch href="/">a</a>`, "WEFT0001", "error", `attribute "data-weft-prefetch" needs`, 3, 4},
		{"bare_runtime_marker", `<p data-weft>a</p>`, "WEFT0001", "error", `attribute "data-weft" needs`, 3, 4},
		{"bare_data_name", `<p data->a</p>`, "WEFT0001", "error", `attribute "data-" needs`, 3, 4},
		{"bare_data_twice", `<p data-a data-A>a</p>`, "WEFT0006", "error", `duplicate attribute "data-a"`, 3, 11},
		{"bare_data_component", `<Card data-a/>`, "WEFT0001", "error", "invalid attribute name", 3, 7},
		{"bare_data_svg", `<svg data-a/>`, "WEFT0016", "error", "unsupported SVG attribute", 3, 6},
		{"jsx_condition", `<p>{ok && <b>yes</b>}</p>`, "WEFT0002", "error", "if ok {", 3, 5},
		{"jsx_map", `<ul>{items.map(t => <li>{t.Name}</li>)}</ul>`, "WEFT0002", "error", "for _, item := range items {", 3, 6},
		{"ternary", `<p>{ok ? "a" : "b"}</p>`, "WEFT0002", "error", "no ?: operator", 3, 5},
		{"two_braces", `{{.Name}}`, "WEFT0002", "error", "one pair of braces", 3, 2},
		{"react_event", `<button onClick={save}>a</button>`, "WEFT0008", "error", "with on:click={...}", 3, 9},
		{"react_attribute", `<p className="a">b</p>`, "WEFT0028", "warning", `"className" is not an HTML attribute; use class`, 3, 4},
		{"react_key", `<p key="a">b</p>`, "WEFT0028", "warning", "range items key={item.ID} {", 3, 4},
		{"select_option_value", `<select value={x}><option>A</option></select>`, "WEFT0025", "error", "a value to compare with", 3, 20},
		{"select_selected", `<select value={x}><optgroup label="a"><option value="a" selected>A</option></optgroup></select>`, "WEFT0025", "error", "remove selected", 3, 57},
		{"select_multiple", `<select multiple value={x}></select>`, "WEFT0025", "error", "chooses one option", 3, 9},
		{"select_component", `<select value={x}><Options/></select>`, "WEFT0025", "error", "in the same component", 3, 20},
		{"select_children", `<select value={x}>{children}</select>`, "WEFT0025", "error", "in the same component", 3, 20},
		{"select_fixed_value", `<select value="a"><option>a</option></select>`, "WEFT0028", "warning", "browsers ignore a fixed value", 3, 9},
		{"textarea_value", `<textarea value={x}></textarea>`, "WEFT0028", "warning", "<textarea>{text}</textarea>", 3, 11},
		{"bad_expression", `<p>{1+}</p>`, "WEFT0002", "error", "expected operand", 3, 7},
		{"mismatched_tag", `<div><b></div>`, "WEFT0003", "error", "expected </b>", 3, 11},
		{"text_close_case", `<title>a</TITLE>`, "WEFT0003", "error", "expected </title>, found </TITLE>", 3, 11},
		{"raw_close_case", `<script>a = "</SCRIPT>"</script>`, "WEFT0003", "error", "expected </script>, found </SCRIPT>", 3, 16},
		{"unclosed_tag", `<div>`, "WEFT0003", "error", "unclosed <div>", 3, 1},
		{"html_self_close", `<div/>`, "WEFT0003", "error", "explicit closing tag", 3, 1},
		{"void_content", `<img alt="">oops</img>`, "WEFT0004", "error", "void <img>", 3, 19},
		{"list_nesting", `<div><li></li></div>`, "WEFT0005", "error", "direct child", 3, 7},
		{"list_nesting_if", "<div>\nif ok {\n<li></li>\n}\n</div>", "WEFT0005", "error", "direct child", 5, 2},
		{"list_nesting_child", `<Card><div><li></li></div></Card>`, "WEFT0005", "error", "direct child", 3, 13},
		{"paragraph_nesting", `<p><span><div></div></span></p>`, "WEFT0005", "error", "inside <p>", 3, 11},
		{"link_nesting", `<a><span><a></a></span></a>`, "WEFT0005", "error", "inside <a>", 3, 11},
		{"button_nesting", `<button><span tabindex="0"></span></button>`, "WEFT0005", "error", "inside <button>", 3, 10},
		{"table_nesting", `<table><tr><td></td></tr></table>`, "WEFT0005", "error", "explicit <thead>", 3, 9},
		{"dupe_attribute", `<div id="1" ID="2"></div>`, "WEFT0006", "error", "duplicate attribute", 3, 13},
		{"missing_alt", `<img src="/a">`, "WEFT0007", "warning", "missing an alt", 3, 1},
		{"event_attr", `<button onClick={foo}></button>`, "WEFT0008", "error", "dynamic \"onclick\"", 3, 9},
		{"inline_event", `<button onclick="go()">a</button>`, "WEFT0008", "error", "with on:click={...}", 3, 9},
		{"base_href", `<base href={foo}>`, "WEFT0008", "error", "every relative URL", 3, 7},
		{"style_attr", `<p style={foo}></p>`, "WEFT0008", "error", "dynamic \"style\"", 3, 4},
		{"srcdoc", `<iframe srcdoc={foo}></iframe>`, "WEFT0008", "error", "dynamic \"srcdoc\"", 3, 9},
		{"url_list", `<link imagesrcset={foo}>`, "WEFT0008", "error", "dynamic \"imagesrcset\"", 3, 7},
		{"script_src", `<script src={foo}></script>`, "WEFT0008", "error", "dynamic \"src\"", 3, 9},
		{"meta_content", `<meta content={foo}>`, "WEFT0008", "error", "dynamic \"content\"", 3, 7},
		{"script_content", `<script>{foo}</script>`, "WEFT0008", "error", "raw text", 3, 9},
		{"style_content", `<style>{foo}</style>`, "WEFT0008", "error", "raw text", 3, 8},
		{"reserved_event", `<button on:click={foo}></button>`, "WEFT0009", "error", "client interactivity is not supported", 3, 9},
		{"reserved_expression", `<p>{signal(0)}</p>`, "WEFT0009", "error", "client interactivity is not supported", 3, 5},
		{"reserved_signal_assignment", `count := signal(0)`, "WEFT0009", "error", "client interactivity is not supported", 3, 1},
		{"reserved_island", `island`, "WEFT0009", "error", "client interactivity is not supported", 3, 1},
		{"bad_component", `<Bad-name/>`, "WEFT0010", "error", "invalid component name", 3, 2},
		{"load_mode", `<Chart weft:load="soon" />`, "WEFT0010", "error", `use weft:load="visible", "idle" or "interaction"; without it, the island loads with the page`, 3, 8},
		{"load_dynamic", `<Chart weft:load={mode} />`, "WEFT0010", "error", `use weft:load="visible"`, 3, 8},
		{"load_bare", `<Chart weft:load />`, "WEFT0010", "error", `use weft:load="visible"`, 3, 8},
		{"load_element", `<div weft:load="visible"></div>`, "WEFT0010", "error", "weft:load belongs on an island component", 3, 6},
		{"load_element_bare", `<div weft:load></div>`, "WEFT0010", "error", "weft:load belongs on an island component", 3, 6},
		{"load_twice", `<Chart weft:load="idle" weft:load="idle" />`, "WEFT0006", "error", "duplicate attribute", 3, 25},
		{"bad_qualified_component", `<ui.card/>`, "WEFT0010", "error", "invalid component name \"ui.card\"", 3, 2},
		{"qualified_mismatch", `<ui.Card></ui.Button>`, "WEFT0003", "error", "expected </ui.Card>, found </ui.Button>", 3, 12},
		{"qualified_twice", `<a.b.Card/>`, "WEFT0010", "error", "invalid component name", 3, 2},
		{"svg_qualified", `<svg><ui.Icon/></svg>`, "WEFT0016", "error", "unsupported SVG element", 3, 7},
		{"svg_script", `<svg><script/></svg>`, "WEFT0016", "error", "unsupported SVG element", 3, 7},
		{"svg_style", `<svg><style/></svg>`, "WEFT0016", "error", "unsupported SVG element", 3, 7},
		{"svg_foreign", `<svg><foreignObject/></svg>`, "WEFT0016", "error", "unsupported SVG element", 3, 7},
		{"svg_event", `<svg onLoad="fail()"/>`, "WEFT0016", "error", "unsupported SVG attribute", 3, 6},
		{"svg_use", `<svg><use href="https://example.com/#icon"/></svg>`, "WEFT0016", "error", "same-document #fragment", 3, 17},
		{"svg_xlink", `<svg><use xlink:href="/icon.svg#i"/></svg>`, "WEFT0016", "error", "same-document #fragment", 3, 23},
		{"svg_dynamic_url", `<svg><use href={link}/></svg>`, "WEFT0016", "error", "static literal", 3, 11},
		{"svg_paint_url", `<svg fill="url(https://example.com/#i)"/>`, "WEFT0016", "error", "without an external URL", 3, 12},
		{"svg_dynamic_paint", `<svg stroke={paint}/>`, "WEFT0016", "error", "static literal", 3, 6},
		{"svg_dynamic_text", `<svg><g>{name}</g></svg>`, "WEFT0016", "error", "<g> shows no text", 3, 9},
		{"svg_attr_case", `<svg viewbox="0 0 1 1"/>`, "WEFT0016", "error", "case-sensitive", 3, 6},
		{"svg_tag_case", `<svg><lineargradient/></svg>`, "WEFT0016", "error", "case-sensitive", 3, 7},
		{"svg_close_case", `<svg><linearGradient></lineargradient></svg>`, "WEFT0003", "error", "expected </linearGradient>", 3, 24},
		{"mathml", `<math><mi>x</mi></math>`, "WEFT0008", "error", "not supported", 3, 2},
		{"depth_limit", strings.Repeat("<div>", maxDepth) + strings.Repeat("</div>", maxDepth), "WEFT0011", "error", "nesting exceeds", 3, maxDepth*5 + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, diags := Compile("file.weft", []byte("package p\ncomponent Page() {\n"+tt.body+"\n}\n"))
			for _, d := range diags {
				if d.Code == tt.code && d.Severity == tt.severity && d.File == "file.weft" &&
					d.Line == tt.line && d.Column == tt.col && strings.Contains(d.Message, tt.message) {
					if (out == nil) != (tt.severity == "error") {
						t.Fatalf("output presence did not match severity: %v", diags)
					}
					return
				}
			}
			t.Fatalf("want %s %s at %d:%d containing %q, got %v", tt.severity, tt.code, tt.line, tt.col, tt.message, diags)
		})
	}
}

func TestValidMarkup(t *testing.T) {
	for _, body := range []string{
		`<my-menu once="true" onselect="first"></my-menu>`,
		`<base href="/app/">`,
		`<link rel="canonical" href={name}>`,
	} {
		if _, diags := Compile("file.weft", []byte("package p\ncomponent Page(name string) {\n"+body+"\n}\n")); len(diags) != 0 {
			t.Errorf("%s: %v", body, diags)
		}
	}
}

func TestBareDataAttributes(t *testing.T) {
	const body = "<p data-a>a</p>\n<input data-b/>\n<input data-c>\n<input data-d />\n<p data-e\n>a</p>\n<p Data-F class=\"x\" data-g data-h=\"\">a</p>"
	for name, src := range map[string]string{
		"server": "package p\ncomponent Page() {\n<div>" + body + "</div>\n}\n",
		"island": "package p\ntype P struct{}\nisland component C(p P) {\n<div>" + body + "</div>\n}\n",
	} {
		out, diags := CompileAssets("file.weft", []byte(src))
		for _, d := range diags {
			if d.Severity == "error" {
				t.Errorf("%s: %v", name, d)
			}
		}
		html := strings.Join(out.Literals, "")
		for _, want := range []string{"<p data-a>", "<input data-b>", "<input data-c>", "<input data-d>", "<p data-e>", `<p data-f class="x" data-g data-h="">`} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: no %s in %s", name, want, html)
			}
		}
	}
}

func TestRecovery(t *testing.T) {
	out, diags := Compile("file.weft", []byte(`package p
component First() {
	<div><strong></div>
	<img alt="" imagesrcset={foo}>
}
component Second() { <p><li></li></p> }
`))
	if out != nil || len(diags) != 3 || diags[0].Code != tagError ||
		diags[1].Code != unsafeContext || diags[2].Code != nestingError {
		t.Fatalf("unexpected recovery: %v", diags)
	}
}

func TestBareCompositeLiteral(t *testing.T) {
	for _, tt := range []struct {
		body, message string // no message: any other result
		col           int
	}{
		{`for _, x := range []string{"a", "b"} { <p>{x}</p> }`, "([]string{...})", 19},
		{`for _, x := range map[string][]int{"a": {1}} { <p>x</p> }`, "(map[string][]int{...})", 19},
		{`for _, x := range [...]item{{1}, {2}} { <p>x</p> }`, "([...]item{...})", 19},
		{"for _, x := range []string{\n\"a\",\n} { <p>x</p> }", "([]string{...})", 19},
		{`if v := pkg.T{1}; v.OK { <p>x</p> }`, "(pkg.T{...})", 9},
		{`if x == struct{}{} { <p>x</p> }`, "", 0},
		{`for _, x := range ([]string{"a"}) { <p>{x}</p> }`, "", 0},
		{`for _, x := range f([]string{"a"}) { <p>{x}</p> }`, "", 0},
		{`if x := { <p>x</p> } {x}`, "", 0},
		{`if x := ) { <p>x</p> }`, "", 0},
	} {
		_, diags := Compile("file.weft", []byte("package p\ncomponent Page() {\n"+tt.body+"\n}\n"))
		if tt.message == "" {
			for _, d := range diags {
				if strings.Contains(d.Message, "composite literal") {
					t.Errorf("%s: %v", tt.body, d)
				}
			}
			continue
		}
		// The one mistake is reported once, and the body is still parsed.
		if len(diags) != 1 || diags[0].Code != goSyntaxError || diags[0].Line != 3 || diags[0].Column != tt.col ||
			!strings.Contains(diags[0].Message, tt.message) {
			t.Errorf("%s: got %v", tt.body, diags)
		}
	}
}

func FuzzParser(f *testing.F) {
	for _, src := range []string{
		"package p\ntype P struct { Start int }\nisland component A(props P){\nstate n = props.Start\n<script lang=\"ts\">const inc = () => n.update(x => x + 1)</script><div><button on:click={inc}>{n}</button></div>}",
		"package p\ntype P struct { Rows []string }\nisland component A(props P){\nstate rows = props.Rows\n<ul>\nfor _, row := range rows key={row} { <li>{row}</li> }\n</ul>}",
		`package p
type P struct { Rows []string }
component Widget() { <input> }
island component A(props P) {
    computed rows = sortBy(props.Rows, true, label, label, "first")
    <section>
        <server:Widget/>
        <ul>
            for _, label := range rows key={label} {
                state draft = label
                <li><input value={draft} on:input={(event) => draft.set(event.currentTarget.value)}></li>
            }
        </ul>
    </section>
}`,
		"package p\ntype P struct { Nested []P }\nisland component A(props P){ <div></div> }",
		"package p\ntype P struct{}\nisland component A(props P){ <script lang=\"ts\"> ! }",
		"", "package p", "package p\ncomponent A(){<i>{x}</i>}",
		"package p\ncomponent A(){\nfor _, x := range []int{1,2} {\n<p>{x}</p>\n}\n}",
		"package p\ncomponent A(){\nfor _, x := range ([]int{1,2}) {\n<p>{x}</p>\n}\n}",
		"package p\ncomponent A(s string){<p x={fmt.Sprintf(\"%v\", \"}\")}>{s}</p>}",
		"package p\ncomponent A() { <b></p><!--x--> <input disabled /> }",
		"package p\ncomponent A() { <style>body {{ margin: 0 }</style> }",
		`package p
component Icon(label string) {
	<svg viewBox="0 0 24 24" aria-label={label}><defs><linearGradient id="g"/></defs><path fill="url(#g)" d="M5 12h14"/></svg>
}`,
		`package p
component Unsafe() { <svg><foreignObject><div>bad</div></foreignObject><use xlink:href="&#x2f;other.svg#i"/></svg> }`,
		"package p\ncomponent A() { " + strings.Repeat("<b>", maxDepth+1),
	} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		out, diagnostics := compile("fuzz.weft", []byte(src), nil)
		for _, d := range diagnostics {
			if d.Line < 1 || d.Column < 1 || d.File != "fuzz.weft" {
				t.Fatalf("invalid diagnostic position: %+v", d)
			}
			if d.Severity == "error" && (out.Go != nil || out.Client != nil) {
				t.Fatalf("generated output despite error: %v", d)
			}
		}
	})
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func write(t *testing.T, path string, src []byte) {
	t.Helper()
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
}
