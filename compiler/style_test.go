package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// style:--name={...} becomes an attribute, and only the pages that can show one
// load the CSS and the script that read it.
func TestStyleVariables(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "app/layout.weft", `package app

import "github.com/weftwood/weftwood/render"

component Layout(head render.Children) {
	<!doctype html>
	<html lang="en"><head>{head}</head><body>{children}</body></html>
}
`)
	routeFile(t, dir, "app/page.weft", "package app\n\ncomponent Page() {\n\t<p>None</p>\n}\n")
	routeFile(t, dir, "app/bars/page.weft", `package app

import "fixture/ui"

component Page() {
	<ui.Bar Share={78.1} Color="#2563eb" />
}
`)
	routeFile(t, dir, "ui/bar.weft", `package ui

type Percent float32

component Bar(Share Percent, Color string) {
	<div class="bar" style:--share={Share}></div>
	<svg viewBox="0 0 1 1"><rect style:--bar_color-2={Color} width="1" height="1"/></svg>
	<b style:--share="5">Fixed</b>
}

component Unused() {
	<i style:--unused={1}></i>
}
`)
	routeFile(t, dir, "ui/other.weft", `package ui

component Other() {
	<i style:--other={1}></i>
}

type GaugeProps struct {
	Level float64 `+"`json:\"level\"`"+`
}

island component Gauge(props GaugeProps) {
	state level = props.Level
	<button on:click={() => level.set(1)} style:--level={level / 2} style:--start={props.Level} style:--half={half(props.Level)}>Full</button>
}

func half(n float64) float64 { return n / 2 }
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	module, err := os.ReadFile(filepath.Join(dir, "app", routeStyleJSFile))
	want := routeHeader + `import "@weftwood/runtime/style.css?bar_color-2,share,unused";
import { startStyle } from "@weftwood/runtime/style";
startStyle(["bar_color-2", "share", "unused"]);
`
	if err != nil || string(module) != want {
		t.Errorf("module: %v\n%s", err, module)
	}
	routes, err := os.ReadFile(filepath.Join(dir, "app", routeGoFile))
	if err != nil || strings.Count(string(routes), "Style: true") != 1 {
		t.Errorf("the pages that load it: %v\n%s", err, routes)
	}
	routeFile(t, dir, "ui/bar_test.go", `package ui

import (
	"strings"
	"testing"
)

func TestBar(t *testing.T) {
	var b strings.Builder
	if err := Bar(&b, BarProps{Share: 78.1, Color: "\"><script>"}, nil); err != nil {
		t.Fatal(err)
	}
	want := `+"`"+`<div class="bar" data-style-share="78.1"></div><svg viewBox="0 0 1 1"><rect data-style-bar_color-2="&#34;&gt;&lt;script&gt;" width="1" height="1"/></svg><b data-style-share="5">Fixed</b>`+"`"+`
	if b.String() != want {
		t.Errorf("got %s", b.String())
	}
}
`)
	client, err := os.ReadFile(filepath.Join(dir, "ui/other_weft.client.ts"))
	if err != nil || !strings.Contains(string(client), `"data-style-level", () => `) || strings.Contains(string(client), "data-style-start") {
		t.Errorf("the island: %v\n%s", err, client)
	}
	if output, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Errorf("%v\n%s", err, output)
	}

	// Without such a style, the module goes away.
	routeFile(t, dir, "app/bars/page.weft", "package app\n\ncomponent Page() {\n\t<p>None</p>\n}\n")
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeStyleJSFile)); !os.IsNotExist(err) {
		t.Errorf("the module is still there: %v", err)
	}
}

func TestStyleVariableErrors(t *testing.T) {
	for source, want := range map[string]string{
		`<p style:width={1}></p>`:             "style: sets a CSS variable",
		`<p style:--Width={1}></p>`:           "in lowercase",
		`<p style:--={1}></p>`:                "style: sets a CSS variable",
		`<p style:--width></p>`:               "needs a {Go expression}",
		`<Bar style:--width={1} />`:           "of an HTML element",
		`<p style={"width: 1px"}></p>`:        "set a CSS variable with style:--name={...}",
		`<p style:--a={1} style:--a={2}></p>`: "",
	} {
		_, diags := Compile("x.weft", []byte("package x\ncomponent Bar() { <b></b> }\ncomponent X() { "+source+" }\n"))
		if len(diags) == 0 || !strings.Contains(diags[0].Message, want) {
			t.Errorf("%s: %v, want %q", source, diags, want)
		}
	}
}
