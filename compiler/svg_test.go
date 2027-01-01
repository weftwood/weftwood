package compiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/weftwood/weftwood/compiler/testdata/svg"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/webtest"
)

const svgDir = "testdata/svg"

// svgValues are values that must stay text, and how a browser reads them.
var svgValues = []struct{ value, parsed string }{
	{`"`, `"`},
	{`'`, `'`},
	{`<b>&amp;</b>`, `<b>&amp;</b>`},
	{`]]>`, `]]>`},
	{`<![CDATA[x]]>`, `<![CDATA[x]]>`},
	{`</svg><script>alert(1)</script>`, `</svg><script>alert(1)</script>`},
	{`</title></text><script>`, `</title></text><script>`},
	{`" onload="alert(1)`, `" onload="alert(1)`},
	{"a\x00b", "a\uFFFDb"},
	{"a\xffb", "a\xffb"}, // a browser shows U+FFFD; x/net/html keeps the byte
}

func parseSVG(t *testing.T, markup string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<!doctype html><body>" + markup))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// svgNodes returns the elements with a name, or all of them for "".
func svgNodes(n *html.Node, name string) []*html.Node {
	var found []*html.Node
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && (name == "" || d.Data == name) {
			found = append(found, d)
		}
	}
	return found
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

func TestSVGText(t *testing.T) {
	for _, v := range svgValues {
		var b strings.Builder
		if err := svg.Text(&b, svg.TextProps{V: v.value}, nil); err != nil {
			t.Fatal(err)
		}
		doc := parseSVG(t, b.String())
		var names []string
		for _, n := range svgNodes(doc, "")[3:] { // after html, head and body
			names = append(names, n.Data)
			if n.Namespace != "svg" {
				t.Errorf("%q: <%s> is not in the SVG", v.value, n.Data)
			}
		}
		if got := strings.Join(names, " "); got != "svg title desc text tspan textPath" {
			t.Errorf("%q: elements %s in %s", v.value, got, &b)
			continue
		}
		for name, want := range map[string]string{
			"title": "a " + v.parsed + " b", "desc": v.parsed, "text": "c " + v.parsed + " d" + v.parsed + v.parsed,
		} {
			if name != "text" {
				want = strings.ReplaceAll(want, "\uFFFD", "") // as in HTML, NUL is left out there
			}
			if got := nodeText(svgNodes(doc, name)[0]); got != want {
				t.Errorf("%q: <%s> has %q, want %q", v.value, name, got, want)
			}
		}
	}
}

// The same with the parser of Chrome.
func TestE2EChromeSVGValues(t *testing.T) {
	b := navtest.New(t, time.Minute)
	for _, v := range svgValues {
		var markup strings.Builder
		if err := errors.Join(svg.Text(&markup, svg.TextProps{V: v.value}, nil), svg.Attributes(&markup, svg.AttributesProps{V: v.value}, nil)); err != nil {
			t.Fatal(err)
		}
		source, err := json.Marshal(markup.String())
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Names, Title, Desc, Text string
			Attrs                    []string
		}
		b.Eval(`(() => {
			const body = new DOMParser().parseFromString(`+string(source)+`, "text/html").body, text = (s) => body.querySelector(s).textContent;
			const all = [...body.querySelectorAll("*")];
			return {
				Names: all.map((n) => (n instanceof SVGElement) + n.localName).join(" "), Title: text("title"), Desc: text("desc"), Text: text("text"),
				Attrs: [...new Set([...body.querySelector("g").attributes].map((a) => a.value))],
			};
		})()`, &got)
		p := strings.ToValidUTF8(v.parsed, "\uFFFD")
		title := strings.ReplaceAll(v.parsed, "\uFFFD", "")
		title = strings.ToValidUTF8(title, "\uFFFD")
		if got.Names != "truesvg truetitle truedesc truetext truetspan truetextPath truesvg trueg" ||
			got.Title != "a "+title+" b" || got.Desc != title || got.Text != "c "+p+" d"+p+p || !slices.Equal(got.Attrs, []string{p}) {
			t.Errorf("%q: %+v", v.value, got)
		}
	}
}

func TestSVGAttributes(t *testing.T) {
	names := slices.Sorted(strings.FieldsSeq("x x1 x2 y y1 y2 cx cy r rx ry d points viewBox transform pathLength offset dx dy rotate textLength startOffset " +
		"stroke-dasharray stroke-dashoffset fill-opacity stroke-opacity stop-opacity font-size text-anchor"))
	for _, v := range svgValues {
		var b strings.Builder
		if err := svg.Attributes(&b, svg.AttributesProps{V: v.value}, nil); err != nil {
			t.Fatal(err)
		}
		doc := parseSVG(t, b.String())
		if n := len(svgNodes(doc, "")); n != 5 {
			t.Fatalf("%q: %d elements in %s", v.value, n, &b)
		}
		var got []string
		for _, a := range svgNodes(doc, "g")[0].Attr {
			got = append(got, a.Key)
			if a.Val != v.parsed {
				t.Errorf("%s is %q, want %q", a.Key, a.Val, v.parsed)
			}
		}
		if slices.Sort(got); !slices.Equal(got, names) {
			t.Errorf("%q: attributes %q, want %q", v.value, got, names)
		}
	}
}

func TestSVGLines(t *testing.T) {
	var b strings.Builder
	if err := svg.Lines(&b, svg.LinesProps{V: "x"}, nil); err != nil {
		t.Fatal(err)
	}
	// As in HTML, a title keeps its lines.
	want := "<svg><title>\n\t\t\tOne x\n\t\t\ttwo\n\t\t</title><text>One xtwo</text></svg>"
	if b.String() != want {
		t.Errorf("got  %q\nwant %q", &b, want)
	}
}

func TestSVGBlocks(t *testing.T) {
	const start, end = `<svg><defs><linearGradient id="fade">`, `</svg>`
	for _, tc := range []struct {
		name  string
		props svg.NestedProps
		want  string
	}{
		{"nil", svg.NestedProps{}, `</linearGradient><symbol id="dot" viewBox="0 0 2 2"></symbol></defs><line x1="0"/>`},
		{"nil in g", svg.NestedProps{On: true}, `</linearGradient><symbol id="dot" viewBox="0 0 2 2"><circle r="1"/></symbol></defs><g></g>`},
		{"empty group", svg.NestedProps{Groups: [][]int{{}}}, `</linearGradient><symbol id="dot" viewBox="0 0 2 2"></symbol></defs><path d="M0 0"/>`},
		{"groups", svg.NestedProps{On: true, Groups: [][]int{{1, -2}, nil}},
			`<stop offset="1" stop-color="red"/><stop offset="-2" stop-color="red"/></linearGradient>` +
				`<symbol id="dot" viewBox="0 0 2 2"><circle r="1"/></symbol></defs>` +
				`<g><!-- group --><g><rect id="same" x="1"/><rect id="same" x="-2"/></g><!-- group --><g></g></g>`},
	} {
		var b strings.Builder
		if err := svg.Nested(&b, tc.props, nil); err != nil {
			t.Fatal(err)
		}
		if b.String() != start+tc.want+end {
			t.Errorf("%s: got  %s\nwant %s", tc.name, &b, start+tc.want+end)
		}
	}
}

// What was possible before gives the same bytes, in one piece.
func TestSVGFixed(t *testing.T) {
	const want = "<svg viewBox=\"0 0 24 24\"><title> A\n\tB </title><text>1 &lt; 2 {x}</text><path d=\"M5 12h14\"/></svg>"
	var b strings.Builder
	if err := svg.Fixed(&b, svg.FixedProps{}, nil); err != nil || b.String() != want {
		t.Errorf("%v: got %q", err, &b)
	}
	out, diags := CompileAssets(filepath.Join(svgDir, "traps.weft"), read(t, filepath.Join(svgDir, "traps.weft")))
	if len(diags) != 0 || !slices.Contains(out.Literals, want) {
		t.Errorf("%v: not one of %q", diags, out.Literals)
	}
}

func TestSVGInEmail(t *testing.T) {
	_, err := mail.New(svg.Lines, svg.LinesProps{V: "x"})
	if err == nil || !strings.Contains(err.Error(), "svg") {
		t.Errorf("got %v", err)
	}
}

func TestSVGErrors(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "parts.weft", `package p

component Value(V string) { <svg><g><text>{V}</text></g></svg> }
component Loop(V []string) { <svg>
	for range V { <path d="M0 0"/> }
</svg> }
component If(V bool) { <svg><g>
	if V { <path d="M0 0"/> }
</g></svg> }
component Good(V string) { <svg viewBox={V}><text>fixed</text></svg> }
`)
	const island = "type T struct{ S string; B bool; L []string }\nisland component I(p T) {\n<div>"
	const fixed = "the children of an SVG in an island must be static; put values that change in its attributes, or draw the SVG in a server component"
	for _, tc := range []struct{ name, src, at, want string }{
		{"text in a shape", "component P(s string) {\n<svg><g>{s}</g></svg>\n}", "4:9", "<g> shows no text; put the {expression} in <text>, <tspan>"},
		{"text in the svg", "component P(s string) {\n<svg>{s}</svg>\n}", "4:6", "<svg> shows no text"},
		{"text in an if", "component P(s string) {\n<svg><text>a</text>\nif s != \"\" {\n{s}\n}\n</svg>\n}", "6:1", "<svg> shows no text"},
		{"children", "component P() {\n<svg><text>{children}</text></svg>\n}", "4:12", "{children} cannot be inside an SVG"},
		{"children in a title", "component P() {\n<svg><title>{children}</title></svg>\n}", "4:13", "{children} cannot be inside an SVG"},
		{"markup in a title", "component P() {\n<svg><title><tspan></tspan></title></svg>\n}", "4:13", "<title> in an SVG accepts text only"},
		{"markup in a desc", "component P() {\n<svg><desc><g/></desc></svg>\n}", "4:12", "<desc> in an SVG accepts text only"},
		{"component", "component P() {\n<svg>\nif true {\n<Good V=\"a\"/>\n}\n</svg>\n}", "6:2", "unsupported SVG element <Good>"},
		{"await", "component P(x int) {\n<svg>\nawait v := x {\n<g/>\n}\n</svg>\n}", "5:1", "put other blocks around the <svg>"},
		{"live", "component P(x int) {\n<svg><g>\nlive v := x {\n<g/>\n}\n</g></svg>\n}", "5:1", "put other blocks around the <svg>"},
		{"fill", "component P(s string) {\n<svg fill={s}/>\n}", "4:6", "set a CSS variable with style:--name={...}"},
		{"stop-color", "component P(s string) {\n<svg stop-color={s}/>\n}", "4:6", "choose between classes"},
		{"typo", "component P(s string) {\n<svg viewbox={s}/>\n}", "4:6", "SVG attribute names are case-sensitive"},
		{"click", "component P(s string) {\n<svg on:click={s}/>\n}", "4:6", "unsupported SVG attribute"},
		{"field", "component P(s string) {\n<svg weft:field={s}/>\n}", "4:6", "unsupported SVG attribute"},
		{"calc", "component P(s string) {\n<svg><text weft:calc={s}/></svg>\n}", "4:12", "unsupported SVG attribute"},
		{"island text", island + "<svg><text>{p.S}</text></svg></div>\n}", "5:17", fixed},
		{"island title", island + "<svg><title>{p.S}</title></svg></div>\n}", "5:18", fixed},
		{"island if", island + "<svg>\nif p.B {\n<g/>\n}\n</svg></div>\n}", "6:1", fixed},
		{"island for", island + "<svg>\nfor _, s := range p.L key={s} {\n<g/>\n}\n</svg></div>\n}", "6:1", fixed},
		{"text of a component in an island", island + "<Value V={p.S}/></div>\n}", "5:7", fixed},
		{"for of a component in an island", island + "<Loop V={p.L}/></div>\n}", "5:7", fixed},
		{"if of a component in an island", island + "<If V={p.B}/></div>\n}", "5:7", "draw the SVG in a server component; if it never changes, use <server:If .../>"},
		{"component in an island", island + "<Good V={p.S}/><server:Value V={p.S}/></div>\n}", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, diags := CompileAssets(filepath.Join(dir, "x.weft"), []byte("package p\n\n"+tc.src+"\n"))
			if tc.want == "" {
				if len(diags) != 0 {
					t.Error(diags)
				}
				return
			}
			if out.Go != nil || len(diags) == 0 || !strings.Contains(diags[0].String(), "x.weft:"+tc.at+": WEFT00") ||
				!strings.Contains(diags[0].String(), svgError) || !strings.Contains(diags[0].Message, tc.want) {
				t.Errorf("got %v, want %s %s", diags, tc.at, tc.want)
			}
		})
	}

	// Each name that can hold a URL, CSS, an id or a font stays fixed.
	for _, name := range strings.Fields("href xlink:href id fill stroke color stop-color clip-path mask marker-start marker-mid marker-end font-family xmlns xmlns:xlink style") {
		if _, diags := Compile("x.weft", []byte("package p\ncomponent P(s string) { <svg "+name+"={s}/> }\n")); len(diags) == 0 || diags[0].Code != svgError {
			t.Errorf("%s: %v", name, diags)
		}
	}
}

func TestSVGFloats(t *testing.T) {
	for n, want := range map[float64]string{12.5: "12.5", -0.1: "-0.1", 3: "3", 1e21: "1e+21"} {
		var b strings.Builder
		want = `<svg width="` + want + `"><circle cx="` + want + `" fill-opacity="0.1"/></svg>`
		if err := svg.Floats(&b, svg.FloatsProps{X: n, Share: 0.1}, nil); err != nil || b.String() != want {
			t.Errorf("%g: %v, got %s, want %s", n, err, &b, want)
		}
	}
	// As in HTML, a float in text needs a format, and a class is no number.
	dir := tempModule(t)
	compileIn(t, dir, "float", "package fixture\ncomponent P(n float64) {\n  <svg class={n}>\n<text>{n}</text></svg>\n}\n")
	out, err := goCommand(t, dir, "build", ".")
	for _, at := range []string{"float.weft:3:15:", "float.weft:4:8:"} {
		if err == nil || !strings.Contains(out, at) || !strings.Contains(out, "float64 does not satisfy") {
			t.Errorf("go build: %v, want %s in\n%s", err, at, out)
		}
	}

	for n, want := range map[float64]string{0.1: "0.1", 1e21: "1e+21", math.Copysign(0, -1): "0"} {
		var b strings.Builder
		if err := svg.Gauge(&b, svg.GaugeProps{X: n}, nil); err != nil || !strings.Contains(b.String(), ` cx="`+want+`"`) {
			t.Errorf("%g: %v\n%s", n, err, &b)
		}
	}
	for _, n := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := svg.Gauge(&strings.Builder{}, svg.GaugeProps{X: n}, nil); err == nil {
			t.Errorf("%g: no error", n)
		}
	}
}

func TestSVGAccessibility(t *testing.T) {
	for body, warns := range map[string]bool{
		"<button><svg><title>{name}</title></svg></button>":                                      false,
		"<button><svg><text>{name}</text></svg></button>":                                        false,
		"<button><svg>\nif ok {\n<title>{name}</title>\n}\n</svg></button>":                      false,
		"<button><svg><title></title></svg></button>":                                            true,
		"<button><svg>\nfor range name {\n<path d={name}/>\n}\n</svg></button>":                  true,
		"<svg>\nfor range name {\n<linearGradient id=\"g\"/>\n}\n</svg>":                         false,
		"<button><svg aria-hidden=\"true\"><title>{name}</title></svg></button>":                 true,
		"<svg>\nfor range name {\n<text role=\"img\" aria-label={name}>{name}</text>\n}\n</svg>": false,
	} {
		out, diags := Compile("x.weft", []byte("package p\ncomponent P(name string, ok bool) {\n"+body+"\n}\n"))
		if out == nil || (len(diags) != 0) != warns {
			t.Errorf("%s: %v", body, diags)
		}
	}
}

func TestSVGFormat(t *testing.T) {
	for _, name := range []string{"chart.weft", "traps.weft"} {
		src := read(t, filepath.Join(svgDir, name))
		if out, diags := Format(name, src, nil); len(diags) != 0 || !bytes.Equal(out, src) {
			t.Errorf("%v\n%s", diags, out)
		}
	}
	const src = "package p\n\ncomponent P(a []int) {\n<svg>\nfor _,n:=range a {\n<text x={ n }>{ n }</text>\nif n>1 {\n<title>{ n } x</title>\n}else{\n<g/>\n}\n}\n</svg>\n}\n"
	const want = "package p\n\ncomponent P(a []int) {\n\t<svg>\n\t\tfor _, n := range a {\n\t\t\t<text x={n}>{n}</text>\n\t\t\tif n > 1 {\n\t\t\t\t<title>{n} x</title>\n\t\t\t} else {\n\t\t\t\t<g />\n\t\t\t}\n\t\t}\n\t</svg>\n}\n"
	once, diags := Format("x.weft", []byte(src), nil)
	if len(diags) != 0 || string(once) != want {
		t.Fatalf("%v\n%s", diags, once)
	}
	if twice, _ := Format("x.weft", once, nil); !bytes.Equal(once, twice) {
		t.Errorf("the second time:\n%s", twice)
	}
}

// The chart of the guide is the one in testdata/svg, which compiles.
func TestSVGGuide(t *testing.T) {
	guide, err := os.ReadFile("../docs/compiler.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(guide), "\n### Charts\n")
	section, _, _ = strings.Cut(section, "\n### ")
	blocks := regexp.MustCompile("(?s)```go\n(.*?)```").FindAllStringSubmatch(section, -1)
	chart := strings.ReplaceAll(string(read(t, filepath.Join(svgDir, "chart.weft"))), "\t", "    ")
	if len(blocks) != 2 {
		t.Fatalf("%d blocks of code in the section Charts", len(blocks))
	}
	for _, block := range blocks {
		if !strings.Contains(chart, block[1]) {
			t.Errorf("this is not in testdata/svg/chart.weft:\n%s", block[1])
		}
	}
}

func TestSVGChart(t *testing.T) {
	names := []string{"Mon", "Tue", "Wed"}
	for _, tc := range []struct {
		counts []int
		points string
	}{
		{nil, ""},
		{[]int{7}, "200,60"},
		{[]int{7, 7, 7}, "20,60 200,60 380,60"},
		{[]int{0, 0}, "20,60 380,60"},
		{[]int{4, 8, 6}, "20,100 200,20 380,60"},
		{[]int{-4, 4}, "20,100 380,20"},
	} {
		if got := svg.NewChart("Stock", names, tc.counts); got.Points != tc.points || len(got.Days) != len(tc.counts) {
			t.Errorf("%v: %+v, want %s", tc.counts, got, tc.points)
		}
	}
	var b strings.Builder
	if err := svg.Draw(&b, svg.DrawProps{Of: svg.NewChart("Lamps & co", names, []int{4, 8})}, nil); err != nil {
		t.Fatal(err)
	}
	want := `<svg viewBox="0 0 400 120" role="img" aria-label="Lamps &amp; co"><polyline points="20,100 380,20" fill="none" stroke="currentColor" stroke-width="2"/>` +
		`<circle cx="20" cy="100" r="3"><title>Mon: 4</title></circle><text x="20" y="100" dy="-8" text-anchor="middle">4</text>` +
		`<circle cx="380" cy="20" r="3"><title>Tue: 8</title></circle></svg>`
	if b.String() != want {
		t.Errorf("got  %s\nwant %s", &b, want)
	}
}

var svgGauge = svg.GaugeProps{X: 1.5, Spots: []svg.Spot{{ID: "a", X: 2}, {ID: "b", X: 3}}, Chart: "Stock"}

// SVG properties such as cx are read-only objects, so the browser has to set the
// attribute, and new elements need the SVG namespace.
func TestE2EChromeSVGInIsland(t *testing.T) {
	app, err := svg.App(svgDir, svgGauge)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	b := navtest.New(t, time.Minute)
	b.Load(srv.URL + "/")
	b.WaitJS(`!!document.querySelector("[data-island]")`)
	check := func(step string, want ...string) {
		t.Helper()
		var got []string
		b.Eval(`[...document.querySelectorAll("#top circle, #branch circle, li circle")].map((c) =>
			c.parentNode.id + (c.closest("li")?.dataset.k ?? "") + " " + c.cx.baseVal.value + " " + c.r.baseVal.value + " " +
			(c instanceof SVGCircleElement) + " " + (c.previousSibling?.points.numberOfItems ?? ""))`, &got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q\nwant %q", step, got, want)
		}
	}
	check("at first", "top 1.5 1 true 2", "a 2 1.5 true 2", "a 1 1 true ", "b 3 1.5 true 2", "b 1 1 true ")
	click := func(n string) { b.Eval(`document.querySelectorAll("button")[`+n+`].click()`, nil) }
	click("0")
	b.WaitJS(`!!document.querySelector("#branch")`)
	check("after a click", "top 7.5 1 true 3", "branch 7.5 1 true 3", "a 3 7.5 true 3", "a 2 1 true ", "b 4 7.5 true 3", "b 2 1 true ", "new 9 7.5 true 3", "new 2 1 true ")
	click("1")
	b.WaitJS(`document.querySelector("#top circle").cx.baseVal.value === 8.5`)
	check("after two", "top 8.5 1 true 3", "branch 8.5 1 true 3", "a 3 8.5 true 3", "a 2 1 true ", "b 4 8.5 true 3", "b 2 1 true ", "new 9 8.5 true 3", "new 2 1 true ")
	var server string
	b.Eval(`document.querySelector("polyline[points]").getAttribute("points") + document.scripts.length + document.querySelector("svg[role=img] circle title").textContent`, &server)
	if server != "0,0 1,1 2,21Mon: 3" {
		t.Errorf("got %q", server)
	}
	if problems := b.Problems(); len(problems) != 0 {
		t.Error(problems)
	}
}

func TestSVGInIsland(t *testing.T) {
	app, err := svg.App(svgDir, svgGauge)
	if err != nil {
		t.Fatal(err)
	}
	page := webtest.Open(t, app, "/")
	page.Click("Change")
	if got := page.HTML(); strings.Count(got, `cx="7.5"`) != 2 || strings.Count(got, `r="7.5"`) != 3 {
		t.Errorf("got %s", got)
	}
}
