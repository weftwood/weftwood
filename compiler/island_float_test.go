package compiler

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/bundle"
)

const floatIslandSource = `package fixture

type Rate float64

type Point struct {
	X float64 ` + "`json:\"x\"`" + `
	Y float64 ` + "`json:\"y\"`" + `
}

type FloatProps struct {
	Price   Rate      ` + "`json:\"price\"`" + `
	Divisor float64   ` + "`json:\"divisor\"`" + `
	X       float64   ` + "`json:\"x\"`" + `
	Y       float64   ` + "`json:\"y\"`" + `
	Z       float64   ` + "`json:\"z\"`" + `
	Count   int64     ` + "`json:\"count\"`" + `
	Origin  Point     ` + "`json:\"origin\"`" + `
	Samples []float64 ` + "`json:\"samples\"`" + `
}

island component FloatIsland(props FloatProps) {
	state price = props.Price
	state divisor = props.Divisor
	state x = props.X
	state y = props.Y
	state z = props.Z
	state count = props.Count
	state origin = props.Origin
	state samples = props.Samples
	state oneInt = 1
	state oneFloat = 1.0
	state negZero = -0.0
	computed folded = 0.1 + 0.2
	computed foldedEq = 0.1 + 0.2 == 0.3
	computed folded3 = 1.0 + 1e-16 + 1e-16
	computed fmaAdd = x * y + z
	computed fmaSub = x * y - (-z)
	computed mixed = price * 2 + .5 + 5. + 1e3 + 1_000.25 + (-1) + float64(count) + float64(oneInt) + oneFloat
	computed ratio = (price + origin.X - origin.Y) / divisor
	computed neg = -price
	computed pos = +price
	computed cmp = price == 0 || price < 10 && price >= -10 && 0 <= price
	<script lang="ts">
		const refresh = (event: CustomEvent) => {
			const input = event.detail
			price.set(input.price)
			divisor.set(input.divisor)
			x.set(input.x)
			y.set(input.y)
			z.set(input.z)
			count.set(input.count)
			origin.set(input.origin)
			samples.set(input.samples)
		}
		const corrupt = (event: CustomEvent) => {
			price.set(event.detail)
		}
	</script>
	<section on:weft-update={refresh} on:weft-corrupt={corrupt} data-price={price} data-fma={fmaAdd}>
		<output id="price">{price}</output>
		<output id="negzero">{negZero}</output>
		<output id="folded">{folded}</output>
		<output id="folded-eq">{foldedEq}</output>
		<output id="folded3">{folded3}</output>
		<output id="fma-add">{fmaAdd}</output>
		<output id="fma-sub">{fmaSub}</output>
		<output id="mixed">{mixed}</output>
		<output id="ratio">{ratio}</output>
		<output id="unary">{neg}|{pos}</output>
		<output id="cmp">{cmp}|{price != 0}|{price > 1.5}|{price <= 1e21}|{len(samples)}</output>
		<input id="field" value={price}>
		if price > 0 {
			<span id="sign">pos</span>
		} else {
			<span id="sign">nonpos</span>
		}
	</section>
}
`

func TestIslandFloatGoExecution(t *testing.T) {
	dir := tempModule(t)
	weftPath := filepath.Join(dir, "float.weft")
	write(t, weftPath, []byte(floatIslandSource))
	out, diags := CompileAssets(weftPath, []byte(floatIslandSource))
	if len(diags) != 0 {
		t.Fatalf("CompileAssets: %v", diags)
	}
	write(t, filepath.Join(dir, "float_weft.go"), out.Go)
	write(t, filepath.Join(dir, "float_test.go"), []byte(`package fixture

import (
	"io"
	"math"
	"strings"
	"testing"
)

func renderOne(t *testing.T, p FloatProps) string {
	t.Helper()
	var buf strings.Builder
	if err := FloatIsland(&buf, p, nil); err != nil {
		t.Fatalf("FloatIsland(%+v): %v", p, err)
	}
	return buf.String()
}

func TestFloatConstantFoldingAndFMA(t *testing.T) {
	x := 1.0 + math.Ldexp(1, -52)
	y := 1.0 + math.Ldexp(1, -52)
	z := -(1.0 + math.Ldexp(2, -52))
	html := renderOne(t, FloatProps{
		Price:   Rate(math.Copysign(0, -1)),
		Divisor: 1,
		X:       x,
		Y:       y,
		Z:       z,
		Count:   3,
		Origin:  Point{X: 0.25, Y: 0.5},
		Samples: []float64{1e21, 1e-7},
	})
	for _, want := range []string{
		"\"price\":-0",
		"data-price=\"0\"",
		"data-fma=\"0\"",
		"<output id=\"price\"><!--w:t2-->0<!--/w:t2--></output>",
		"<output id=\"negzero\"><!--w:t3-->0<!--/w:t3--></output>",
		"<output id=\"folded\"><!--w:t4-->0.30000000000000004<!--/w:t4--></output>",
		"<output id=\"folded-eq\"><!--w:t5-->false<!--/w:t5--></output>",
		"<output id=\"folded3\"><!--w:t6-->1<!--/w:t6--></output>",
		"<output id=\"fma-add\"><!--w:t7-->0<!--/w:t7--></output>",
		"<output id=\"fma-sub\"><!--w:t8-->0<!--/w:t8--></output>",
		"<output id=\"mixed\"><!--w:t9-->2009.75<!--/w:t9--></output>",
		"<output id=\"ratio\"><!--w:t10-->-0.25<!--/w:t10--></output>",
		"<input data-w-b=\"18\" id=\"field\" value=\"0\">",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
}

func TestFloatFormattingBorders(t *testing.T) {
	for _, tc := range []struct {
		price float64
		want  string
	}{
		{0.1, "0.1"},
		{100, "100"},
		{1e21, "1e+21"},
		{1e-7, "1e-7"},
		{123456789012345680000, "123456789012345680000"},
		{math.Copysign(0, -1), "0"},
	} {
		html := renderOne(t, FloatProps{Price: Rate(tc.price), Divisor: 1})
		want := "data-price=\"" + tc.want + "\""
		if !strings.Contains(html, want) {
			t.Errorf("price=%v: missing %q in:\n%s", tc.price, want, html)
		}
	}
}

func TestFloatRuntimeErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		props FloatProps
		want  string
	}{
		{"NaN prop", FloatProps{Price: Rate(math.NaN()), Divisor: 1}, "Price:"},
		{"+Inf prop", FloatProps{Divisor: math.Inf(1)}, "Divisor:"},
		{"-Inf prop", FloatProps{Origin: Point{X: math.Inf(-1)}, Divisor: 1}, "Origin: X:"},
		{"slice NaN", FloatProps{Divisor: 1, Samples: []float64{math.NaN()}}, "Samples: [0]:"},
		{"div zero", FloatProps{Price: 1, Divisor: 0}, "division by zero"},
		{"div neg zero", FloatProps{Price: 1, Divisor: math.Copysign(0, -1)}, "division by zero"},
		{"mul overflow", FloatProps{Price: 1, Divisor: 1, X: 1e200, Y: 1e200}, "not finite"},
		{"add overflow", FloatProps{Price: 1, Divisor: 1, X: 1e308, Y: 1, Z: 1e308}, "not finite"},
		{"div overflow", FloatProps{Price: 1e308, Divisor: 1e-100}, "not finite"},
	} {
		err := FloatIsland(io.Discard, tc.props, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}
`))
	if output, err := goCommand(t, dir, "test", "-count=1", "-v", "."); err != nil {
		t.Fatalf("go test float fixture: %v\n%s", err, output)
	}
}

func TestIslandFloatParityWithNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping compiled float island Go/Node parity test")
	}

	dir := tempModule(t)
	weftPath := filepath.Join(dir, "float.weft")
	clientPath := filepath.Join(dir, "float_weft.client.ts")
	write(t, weftPath, []byte(floatIslandSource))
	out, diags := CompileAssets(weftPath, []byte(floatIslandSource))
	if len(diags) != 0 {
		t.Fatalf("CompileAssets: %v", diags)
	}
	write(t, filepath.Join(dir, "float_weft.go"), out.Go)
	write(t, clientPath, out.Client)

	// Generate a Go runner that renders fixed edge cases + deterministic random
	// float inputs and prints JSON {html, props} records.
	cmdDir := filepath.Join(dir, "cmd")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cmdDir, "main.go"), []byte(`package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"fixture"
	"github.com/weftwood/weftwood/render"
)

func main() {
	fmaX := 1.0 + math.Ldexp(1, -52)
	fmaY := 1.0 + math.Ldexp(1, -52)
	fmaZ := -(1.0 + math.Ldexp(2, -52))
	cases := []fixture.FloatProps{
		{Price: fixture.Rate(math.Copysign(0, -1)), Divisor: 1, X: fmaX, Y: fmaY, Z: fmaZ, Count: 0, Origin: fixture.Point{X: 0, Y: 0}},
		{Price: 0.1, Divisor: 0.2, X: 0.1, Y: 0.2, Z: 0.3, Count: 42, Origin: fixture.Point{X: 0.5, Y: -0.25}, Samples: []float64{1.5, 2.5}},
		{Price: 100, Divisor: 3, X: -1.5, Y: 2.25, Z: -0.125, Count: -9007199254740991, Origin: fixture.Point{X: 1e-6, Y: 1e-7}},
		{Price: 1e21, Divisor: 1e10, X: 1e-7, Y: 1e-6, Z: 1e-13, Count: 9007199254740991, Origin: fixture.Point{X: 1e20, Y: 123456789012345680000}},
		{Price: 123456789012345680000, Divisor: 1, X: 5e-324, Y: 2, Z: 1e-323, Count: 1},
		{Price: 1e-7, Divisor: -2, X: math.Float64frombits(0x000fffffffffffff), Y: 0.5, Z: 1e-308, Count: -7},
		{Price: 1e-6, Divisor: 7, X: math.Float64frombits(0x0010000000000000), Y: 3, Z: -1e-308, Count: 12},
		{Price: -1e21, Divisor: -3, X: 1e100, Y: 1e-100, Z: -1, Count: 0},
	}

	// Deterministic random finite float inputs in safe arithmetic ranges.
	state := uint64(0x123456789abcdef0)
	nextU64 := func() uint64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		return z ^ (z >> 31)
	}
	randFloat := func() float64 {
		for {
			// Exponent in [-80, 80] so products and sums stay finite.
			sign := nextU64() & 1
			exp := int64(nextU64()%161) - 80 + 1023
			mant := nextU64() & ((1 << 52) - 1)
			bits := (sign << 63) | (uint64(exp) << 52) | mant
			f := math.Float64frombits(bits)
			if !math.IsNaN(f) && !math.IsInf(f, 0) && f != 0 {
				return f
			}
		}
	}
	for i := range 50 {
		cases = append(cases, fixture.FloatProps{
			Price:   fixture.Rate(randFloat()),
			Divisor: randFloat(),
			X:       randFloat(),
			Y:       randFloat(),
			Z:       randFloat(),
			Count:   int64(nextU64()%2000000) - 1000000,
			Origin:  fixture.Point{X: randFloat(), Y: randFloat()},
			Samples: []float64{randFloat(), float64(i)},
		})
	}

	type record struct {
		HTML  string `+"`json:\"html\"`"+`
		Props any    `+"`json:\"props\"`"+`
	}
	out := make([]record, 0, len(cases))
	for _, p := range cases {
		var buf strings.Builder
		if err := fixture.FloatIsland(&buf, p, nil); err != nil {
			fmt.Fprintf(os.Stderr, "render failed for %+v: %v\n", p, err)
			os.Exit(1)
		}
		wire, err := render.WireState(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wire failed: %v\n", err)
			os.Exit(1)
		}
		out = append(out, record{HTML: buf.String(), Props: wire})
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`))
	goOut, err := goCommand(t, dir, "run", "./cmd")
	if err != nil {
		t.Fatalf("go run parity fixture: %v\n%s", err, goOut)
	}
	var records []struct {
		HTML  string          `json:"html"`
		Props json.RawMessage `json:"props"`
	}
	if err := json.Unmarshal([]byte(goOut), &records); err != nil {
		t.Fatalf("parse Go SSR output: %v\n%s", err, goOut)
	}

	// Bundle the compiled client island with the real embedded @weftwood/runtime
	// and @weftwood/runtime/dom, then run it in Node against the Go SSR records.
	entryPath := filepath.Join(dir, "entry.js")
	write(t, entryPath, []byte(`export { activate, flush } from "@weftwood/runtime";
import "./float_weft.client.ts";
`))
	bundled, err := bundle.Build(entryPath, bundle.Options{WorkingDir: dir})
	if err != nil {
		t.Fatalf("bundle float island: %v", err)
	}
	write(t, filepath.Join(dir, "island.mjs"), bundled)

	runnerPath := filepath.Join(dir, "runner.mjs")
	write(t, runnerPath, []byte(`
import { readFileSync } from "node:fs";
import { activate, flush } from "./island.mjs";

function decodeEntities(s) {
  return s.replace(/&quot;/g, '"').replace(/&#34;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replace(/&#13;/g, '\r');
}

class Node {
  constructor(nodeType, doc) {
    this.nodeType = nodeType;
    this.ownerDocument = doc;
    this.parentNode = null;
    this.childNodes = [];
  }
  get firstChild() { return this.childNodes[0] || null; }
  get firstElementChild() { return this.childNodes.find(n => n.nodeType === 1) || null; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.childNodes.indexOf(this);
    return i >= 0 && i + 1 < this.parentNode.childNodes.length ? this.parentNode.childNodes[i + 1] : null;
  }
  appendChild(child) {
    if (child.nodeType === 11) {
      for (const c of [...child.childNodes]) this.appendChild(c);
      return child;
    }
    child.remove();
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }
  before(node) {
    const p = this.parentNode;
    const i = p.childNodes.indexOf(this);
    const items = node.nodeType === 11 ? [...node.childNodes] : [node];
    for (const c of items) { c.remove(); c.parentNode = p; }
    p.childNodes.splice(i, 0, ...items);
  }
  remove() {
    if (!this.parentNode) return;
    const i = this.parentNode.childNodes.indexOf(this);
    if (i >= 0) this.parentNode.childNodes.splice(i, 1);
    this.parentNode = null;
  }
  cloneNode(deep) {
    const c = this._cloneShallow();
    if (deep) for (const child of this.childNodes) c.appendChild(child.cloneNode(true));
    return c;
  }
}

class TextNode extends Node {
  constructor(data, doc) { super(3, doc); this.data = String(data); }
  _cloneShallow() { return new TextNode(this.data, this.ownerDocument); }
}

class CommentNode extends Node {
  constructor(data, doc) { super(8, doc); this.data = String(data); }
  _cloneShallow() { return new CommentNode(this.data, this.ownerDocument); }
}

class Fragment extends Node {
  constructor(doc) { super(11, doc); }
  _cloneShallow() { return new Fragment(this.ownerDocument); }
}

class Element extends Node {
  constructor(tag, doc) {
    super(1, doc);
    this.localName = tag.toLowerCase();
    this.attrs = new Map();
    this.listeners = new Map();
    this.value = "";
    this.checked = false;
    this.mutations = 0;
  }
  _cloneShallow() {
    const el = new Element(this.localName, this.ownerDocument);
    for (const [k, v] of this.attrs) el.attrs.set(k, v);
    el.value = this.value;
    el.checked = this.checked;
    return el;
  }
  closest() { return null; }
  get dataset() {
    const obj = {};
    for (const [k, v] of this.attrs) {
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        obj[camel] = v;
      }
    }
    return obj;
  }
  hasAttribute(name) { return this.attrs.has(name); }
  getAttribute(name) { return this.attrs.has(name) ? this.attrs.get(name) : null; }
  setAttribute(name, value) {
    this.mutations++;
    this.attrs.set(name, String(value));
    if (this.localName === "input" && name === "value") this.value = String(value);
  }
  removeAttribute(name) { this.mutations++; this.attrs.delete(name); }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(fn);
  }
  removeEventListener(type, fn) { this.listeners.get(type)?.delete(fn); }
  dispatchEvent(ev) {
    for (const fn of [...(this.listeners.get(ev.type) || [])]) fn(ev);
    return true;
  }
  get textContent() {
    let s = "";
    for (const c of this.childNodes) {
      if (c.nodeType === 3) s += c.data;
      else if (c.nodeType === 1) s += c.textContent;
    }
    return s;
  }
  queryById(id) {
    if (this.getAttribute("id") === id) return this;
    for (const c of this.childNodes) {
      if (c.nodeType === 1) {
        const found = c.queryById(id);
        if (found) return found;
      }
    }
    return null;
  }
}

class TemplateElement extends Element {
  constructor(doc) { super("template", doc); this.content = new Fragment(doc); }
  set innerHTML(html) { this.content = parseHTML(html, this.ownerDocument); }
}

const VOID_TAGS = new Set(["input", "br", "hr", "img", "meta", "link"]);

function parseHTML(html, doc) {
  const root = new Fragment(doc);
  const stack = [root];
  const tokenRe = /<!--([\s\S]*?)-->|<\/([a-zA-Z0-9-]+)>|<([a-zA-Z0-9-]+)((?:\s+[^\s=/>]+(?:="[^"]*"|='[^']*')?)*)\s*(\/?)>|([^<]+)/g;
  let m;
  while ((m = tokenRe.exec(html)) !== null) {
    const parent = stack[stack.length - 1];
    if (m[1] !== undefined) {
      parent.appendChild(new CommentNode(m[1], doc));
    } else if (m[2] !== undefined) {
      stack.pop();
    } else if (m[3] !== undefined) {
      const el = new Element(m[3], doc);
      const attrRe = /([^\s=/>]+)(?:="([^"]*)"|='([^']*)')?/g;
      let a;
      while ((a = attrRe.exec(m[4])) !== null) {
        const val = decodeEntities(a[2] ?? a[3] ?? "");
        el.attrs.set(a[1], val);
        if (el.localName === "input" && a[1] === "value") el.value = val;
      }
      parent.appendChild(el);
      if (!m[5] && !VOID_TAGS.has(el.localName)) stack.push(el);
    } else if (m[6] !== undefined) {
      parent.appendChild(new TextNode(decodeEntities(m[6]), doc));
    }
  }
  return root;
}

const doc = {
  createElement(tag) { return tag === "template" ? new TemplateElement(doc) : new Element(tag, doc); },
  createTextNode(text) { return new TextNode(text, doc); },
};

function extractOutputs(root) {
  const ids = ["price", "negzero", "folded", "folded-eq", "folded3", "fma-add", "fma-sub", "mixed", "ratio", "unary", "cmp", "sign"];
  const result = {
    "data-price": root.getAttribute("data-price"),
    "data-fma": root.getAttribute("data-fma"),
    "field-attr": root.queryById("field").getAttribute("value"),
    "field-prop": root.queryById("field").value,
  };
  for (const id of ids) result[id] = root.queryById(id).textContent;
  return result;
}

const records = JSON.parse(readFileSync(0, "utf8"));

// Verify -0 reaches the browser through data-state JSON on case 0.
const firstState = JSON.parse(parseHTML(records[0].html, doc).firstElementChild.dataset.state);
if (!Object.is(firstState.price, -0)) {
  throw new Error("expected -0 in parsed data-state price, got " + firstState.price);
}

// 1. Adopt each SSR snapshot and verify zero mutations and exact match.
for (let i = 0; i < records.length; i++) {
  const frag = parseHTML(records[i].html, doc);
  const root = frag.firstElementChild;
  const before = extractOutputs(root);
  activate(root);
  flush();
  const after = extractOutputs(root);
  for (const [k, v] of Object.entries(before)) {
    if (after[k] !== v) {
      throw new Error("adopt mismatch on case " + i + " field " + k + ": SSR=" + JSON.stringify(v) + " JS=" + JSON.stringify(after[k]));
    }
  }
  if (root.mutations !== 0) {
    throw new Error("unexpected DOM mutation on SSR adoption for case " + i);
  }
}

// 2. Activate once on case 0, then dispatch weft-update for every case so JS
// computes and writes every binding from scratch, and compare against Go SSR.
const liveRoot = parseHTML(records[0].html, doc).firstElementChild;
activate(liveRoot);
flush();
for (let i = 1; i < records.length; i++) {
  const expected = extractOutputs(parseHTML(records[i].html, doc).firstElementChild);
  liveRoot.dispatchEvent(new CustomEvent("weft-update", { detail: records[i].props }));
  flush();
  const actual = extractOutputs(liveRoot);
  for (const [k, v] of Object.entries(expected)) {
    if (actual[k] !== v) {
      throw new Error("reactive update mismatch on case " + i + " field " + k + ": SSR=" + JSON.stringify(v) + " JS=" + JSON.stringify(actual[k]));
    }
  }
}

// 3. Verify browser throws on non-finite results (division by zero, overflow, NaN).
for (const [name, fn] of [
  ["div-zero", (r) => r.dispatchEvent(new CustomEvent("weft-update", { detail: { price: 1, divisor: 0, x: 1, y: 1, z: 1, count: 0, origin: { x: 0, y: 0 }, samples: [] } }))],
  ["overflow", (r) => r.dispatchEvent(new CustomEvent("weft-update", { detail: { price: 1, divisor: 1, x: 1e200, y: 1e200, z: 0, count: 0, origin: { x: 0, y: 0 }, samples: [] } }))],
  ["corrupt-NaN", (r) => r.dispatchEvent(new CustomEvent("weft-corrupt", { detail: NaN }))],
  ["corrupt-Inf", (r) => r.dispatchEvent(new CustomEvent("weft-corrupt", { detail: Infinity }))],
]) {
  const errRoot = parseHTML(records[0].html, doc).firstElementChild;
  activate(errRoot);
  flush();
  let threw = false;
  try {
    fn(errRoot);
    flush();
  } catch (err) {
    threw = err instanceof RangeError;
  }
  if (!threw) throw new Error("expected RangeError for " + name);
}

console.log("OK " + records.length);
`))

	cmd := exec.Command(node, runnerPath)
	cmd.Stdin = strings.NewReader(goOut)
	nodeOut, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node parity check failed: %v\n%s", err, nodeOut)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(nodeOut)), "OK ") {
		t.Fatalf("unexpected node output: %s", nodeOut)
	}
}
