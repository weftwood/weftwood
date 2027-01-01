package lsp

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const privatePages = `
-- app/page.weft --
package app

import "strconv"

type row struct{ Level int }

func «levelLabel»(r row) string { return strconv.Itoa(r.Level) }

component Badge(Text string) { <b>{Text}</b> }

component Page() {
	<p title={«levelLabel»(row{Level: 1})}>{«levelLabel»(row{})}</p>
	<Badge Text="a" />
}
-- app/b/page.weft --
package app

type row struct{ Level string }

func levelLabel(r row) string { return r.Level }

component Badge(Text string, Size int) { <b>{Text}{Size}</b> }

component Page() {
	<p>{levelLabel(row{Level: "x"})}</p>
	<Badge Text="a" Size={1} />
}
`

func TestPrivateRename(t *testing.T) {
	for _, test := range []struct{ name, to, files string }{
		{"function", "levelText", privatePages},
		{"type", "line", strings.NewReplacer("«levelLabel»", "levelLabel", "type row struct{ Level int }", "type «row» struct{ Level int }",
			"(r row) string { return strconv", "(r «row») string { return strconv", "row{Level: 1}", "«row»{Level: 1}", "row{})", "«row»{})").Replace(privatePages)},
		{"component", "Mark", strings.NewReplacer("«levelLabel»", "levelLabel", "component Badge(Text string) {", "component «Badge»(Text string) {",
			"<Badge Text=\"a\" />", "<«Badge» Text=\"a\" />").Replace(privatePages)},
		{"prop", "Words", strings.NewReplacer("«levelLabel»", "levelLabel", "component Badge(Text string) { <b>{Text}", "component Badge(«Text» string) { <b>{«Text»}",
			"<Badge Text=\"a\" />", "<Badge «Text»=\"a\" />").Replace(privatePages)},
		{"component with props in Go", "Mark", strings.NewReplacer("«levelLabel»", "levelLabel", "component Badge(Text string) {", "func use(p «BadgeProps→MarkProps») string { return p.Text }\n\ncomponent «Badge»(Text string) {",
			"<Badge Text=\"a\" />", "<«Badge» Text=\"a\" />").Replace(privatePages)},
		{"island with its own type of props", "Clock", `
-- app/page.weft --
package app

type TickProps struct{ Start int }

island component «Tick»(props TickProps) {
	state n = props.Start
	<button on:click={() => n.update(v => v + 1)}>{n}</button>
}

component Page() { <«Tick» Start={1} /> }
-- app/b/page.weft --
package app

type TickProps struct{ Start int }

func Tick(p TickProps) int { return p.Start }

component Page() { <p>{Tick(TickProps{})}</p> }
`},
		{"server function", "keep", `
-- app/page.weft --
package app

import "net/http"

//weft:server
func «save»(r *http.Request) error { return nil }

type SaverProps struct{}

island component Saver(props SaverProps) {
	server call = «save»
	<button on:click={() => call()}>Save</button>
}

component Page() { <Saver /> }
-- app/b/page.weft --
package app

func save() string { return "" }

component Page() { <p>{save()}</p> }
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			newProject(t, test.files).check(test.to)
		})
	}
}

// A new name can become private, which must not take it from a third file.
func TestPrivateRenameRefused(t *testing.T) {
	p := newProject(t, `
-- app/page.weft --
package app

func «first»() string { return "a" }

component Page() { <p>{first()}</p> }
-- app/b/page.weft --
package app

func second() string { return "b" }

component Page() { <p>{second()}</p> }
-- app/c/page.weft --
package app

component Page() { <p>{second()}</p> }
`)
	_, failure := p.rename(p.marks[0].path, p.marks[0].start, "second")
	if !strings.Contains(failure, "second is private to app/b/page.weft and app/page.weft") {
		t.Errorf("rename: %q", failure)
	}
}

func TestPrivatePropsRefused(t *testing.T) {
	const page = `
package app

import "example.com/app/ui"

var Card = ui.Card

type «CardProps» = ui.CardProps

component Page() { <Card Text="a" /> }
`
	p := newProject(t, "\n-- app/page.weft --"+page+"-- app/b/page.weft --"+page+"-- ui/card.weft --\npackage ui\n\ncomponent Card(Text string) { <p>{Text}</p> }\n")
	_, failure := p.rename(p.marks[0].path, p.marks[0].start, "Words")
	if !strings.Contains(failure, "<Card> finds its props by the name CardProps") {
		t.Errorf("rename: %q", failure)
	}
}

// Two islands with the same name can share the type of their props.
func TestPrivateIslandHover(t *testing.T) {
	const island = `
package app

island component Tick(props TickProps) {
	state n = props.Start
	<button on:click={() => n.update(v => v + 1)}>{n}</button>
}

component Page() { <Tick Start={1} /> }
`
	p := newProject(t, "\n-- app/page.weft --"+island+"-- app/b/page.weft --"+island+"-- app/props.go --\npackage app\n\ntype TickProps struct{ Start int }\n")
	path := filepath.Join(p.root, "app/page.weft")
	p.open(path, p.files[path])
	p.wait(path, none)
	waitForGo(p.client, path, p.files[path], "<Ti|ck Start")
	if got := p.hover(path, p.files[path], "<Ti|ck Start"); got != "component Tick(Start int)" {
		t.Errorf("hover: %q", got)
	}
}

func TestPrivateNamesInVet(t *testing.T) {
	list := goOutput("app/page.weft:3:4: call of weftRouteed57407ef0415afb_note copies lock value", "/x", overlay{}, nil)
	if len(list) != 1 || list[0].Message != "call of note copies lock value" {
		t.Errorf("%v", list)
	}
}

func TestPrivateNamesInTheEditor(t *testing.T) {
	p := newProject(t, privatePages)
	c, first, second := p.client, filepath.Join(p.root, "app/page.weft"), filepath.Join(p.root, "app/b/page.weft")
	src, other := p.files[first], p.files[second]
	c.open(first, src)
	c.open(second, other)
	c.wait(first, none)
	c.wait(second, none)
	waitForGo(c, first, src, "strconv.It|oa")

	for _, test := range []struct{ path, src, at, hover, definition string }{
		{first, src, "{level|Label(row{})}", "func levelLabel(r row) string", "page.weft:levelLabel:7"},
		{second, other, "{level|Label(row", "func levelLabel(r row) string", "page.weft:levelLabel:5"},
		{first, src, "<Bad|ge", "component Badge(Text string)", "page.weft:Badge:9"},
		{second, other, "<Bad|ge", "component Badge(Text string, Size int)", "page.weft:Badge:7"},
	} {
		if got := c.hover(test.path, test.src, test.at); got != test.hover {
			t.Errorf("hover at %s: %q", test.at, got)
		}
		if got := c.definition(test.path, test.src, test.at); got != test.definition {
			t.Errorf("definition at %s: %q", test.at, got)
		}
	}
	names := c.complete(first, strings.Replace(src, "{levelLabel(row{})}", "{le|}", 1))
	if n := strings.Count(" "+strings.Join(names, " ")+" ", " levelLabel "); n != 1 || strings.Contains(strings.Join(names, " "), "weftRoute") {
		t.Errorf("completion of a name: %v", names)
	}
	tags := c.complete(first, strings.Replace(src, "<Badge Text=\"a\" />", "<Ba|", 1))
	if len(tags) != 1 || tags[0] != "Badge" {
		t.Errorf("completion of a component: %v", tags)
	}
	props := c.complete(first, strings.Replace(src, "<Badge Text=\"a\" />", "<Badge | />", 1))
	if len(props) != 1 || props[0] != "Text" {
		t.Errorf("completion of a prop: %v", props)
	}
	c.change(first, src)

	// The message of Go has the name of the file. The text is not saved.
	wrong := func(message string) func([]diagnostic) bool {
		return func(list []diagnostic) bool {
			return slices.ContainsFunc(list, func(d diagnostic) bool { return strings.Contains(d.Message, message) })
		}
	}
	c.change(first, strings.Replace(src, "levelLabel(row{})", "levelLabel(1)", 1))
	c.wait(first, wrong("cannot use 1 (untyped int constant) as row value in argument to levelLabel"))

	// A third file loses the name when the second file declares it, and gets it back.
	c.change(second, "package app\n\ncomponent Page() { <p>{levelLabel(row{})}</p> }\n")
	c.change(first, src)
	c.wait(second, none)
	third := filepath.Join(p.root, "app/c/page.weft")
	p.write("app/c/page.weft", "package app\n\ncomponent Page() { <p>C</p> }\n")
	c.open(third, labelled)
	c.wait(second, wrong("levelLabel is private to app/c/page.weft and app/page.weft"))
	c.change(third, "package app\n\ncomponent Page() { <p>C</p> }\n")
	c.wait(second, none)

	// The last Go of a file with errors can have other private names than the file now.
	// What Go says of the other files would then be wrong.
	c.change(third, labelled)
	c.change(second, other)
	c.hover(second, other, "pack|age") // the answer comes after the diagnostics
	c.change(first, src+"\ncomponent Broken() { <p></div> }\n")
	c.wait(first, func(list []diagnostic) bool { return len(list) != 0 })
	c.change(third, "package app\n\ncomponent Page() { <p>C</p> }\n")
	c.change(second, "package app\n\ncomponent Page() { <p>{levelLabel(row{})}</p> }\n")
	c.hover(second, "package app", "pack|age")
	c.wait(second, none)

	// A Go file has no list that a later one could replace.
	p.write("app/help.go", "package app\n\nvar _ = levelLabel\n")
	c.change(first, src)
	c.change(second, other)
	c.wait(first, none)
	c.hover(second, other, "pack|age")
	if list := c.diags[filepath.Join(p.root, "app/help.go")]; len(list) != 0 {
		t.Errorf("the editor shows %v", list)
	}
}

const labelled = "package app\n\ntype row struct{}\n\nfunc levelLabel(r row) string { return \"\" }\n\ncomponent Page() { <p>{levelLabel(row{})}</p> }\n"

func TestCheckPrivateNames(t *testing.T) {
	p := newProject(t, privatePages+`
-- app/help.go --
package app

var _ = levelLabel
`)
	run := func() string {
		var out, errs bytes.Buffer
		Check([]string{p.root}, &out, &errs)
		return out.String() + errs.String()
	}
	if got := run(); !strings.Contains(got, filepath.Join("app", "help.go")+":3:9: WEFT0038: levelLabel is private to app/b/page.weft and app/page.weft") {
		t.Errorf("weft check: %s", got)
	}
	p.write("app/help.go", "package app\n")
	if got := run(); got != "" {
		t.Errorf("weft check: %s", got)
	}
	p.write("app/help.go", "package app\n\nfunc levelLabel() {}\n")
	if got := run(); !strings.Contains(got, "levelLabel redeclared") {
		t.Errorf("weft check: %s", got)
	}
	p.write("app/help.go", "package app\n")
	p.write("app/page.weft", strings.Replace(p.files[filepath.Join(p.root, "app/page.weft")], "levelLabel(row{})", "levelLabel(1)", 1))
	if got := run(); !strings.Contains(got, "as row value in argument to levelLabel") || strings.Contains(got, "weftRoute") {
		t.Errorf("weft check: %s", got)
	}
}
