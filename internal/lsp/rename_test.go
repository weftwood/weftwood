package lsp

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// mark is a marked part of a file: «Card» is a use of a name that a rename
// changes, and «CardProps→PanelProps» is one that becomes something else.
type mark struct {
	path       string
	start, end int
	text, to   string
}

type project struct {
	*client
	root  string
	files map[string]string
	marks []mark
}

// newProject writes a module. Each file starts with a line such as "-- a.weft --".
func newProject(t *testing.T, files string) *project {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	p := &project{client: start(t), root: root, files: make(map[string]string)}
	p.write("go.mod", "module example.com/app\n\ngo 1.26.0\n\nrequire github.com/weftwood/weftwood v0.0.0\n\nreplace github.com/weftwood/weftwood => "+repository+"\n")
	for _, file := range strings.Split("\n"+strings.TrimSpace(files), "\n-- ")[1:] {
		name, src, _ := strings.Cut(file, " --\n")
		path := filepath.Join(root, filepath.FromSlash(name))
		var plain strings.Builder
		for {
			before, rest, found := strings.Cut(src, "«")
			plain.WriteString(before)
			if !found {
				break
			}
			var text string
			text, src, _ = strings.Cut(rest, "»")
			text, to, _ := strings.Cut(text, "→")
			p.marks = append(p.marks, mark{path, plain.Len(), plain.Len() + len(text), text, to})
			plain.WriteString(text)
		}
		p.files[path] = plain.String() + "\n"
		p.write(name, p.files[path])
	}
	return p
}

func (p *project) write(name, src string) {
	p.t.Helper()
	path := filepath.Join(p.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) ask(method, path string, offset int, more map[string]any) (json.RawMessage, *rpcError) {
	p.t.Helper()
	params := map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path)}, "position": newText(p.files[path]).position(offset),
	}
	maps.Copy(params, more)
	return p.try("textDocument/"+method, params)
}

func (p *project) rename(path string, offset int, to string) (map[string][]textEdit, string) {
	p.t.Helper()
	raw, failure := p.ask("rename", path, offset, map[string]any{"newName": to})
	if failure != nil {
		if failure.Code != requestFailed {
			p.t.Errorf("the error has the code %d", failure.Code)
		}
		return nil, failure.Message
	}
	var result struct{ Changes map[string][]textEdit }
	if err := json.Unmarshal(raw, &result); err != nil {
		p.t.Fatal(err)
	}
	return result.Changes, ""
}

// check renames from each marked place, and compares the edits and the
// references with the marks.
func (p *project) check(to string) {
	p.t.Helper()
	var name string
	var places, edits []string
	for _, m := range p.marks {
		if m.to == "" {
			name = m.text
		}
		text := m.to
		if text == "" {
			text = to
		}
		r := newText(p.files[m.path]).span(m.start, m.end)
		places = append(places, p.show(uriOf(m.path), r))
		edits = append(edits, p.show(uriOf(m.path), r)+" "+text)
	}
	slices.Sort(places)
	slices.Sort(edits)
	differ := func(what string, m mark, got, want []string) {
		p.t.Helper()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			missing := slices.DeleteFunc(slices.Clone(want), func(s string) bool { return slices.Contains(got, s) })
			extra := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return slices.Contains(want, s) })
			p.t.Errorf("%s at %s: missing %q, extra %q", what, p.at(m), missing, extra)
		}
	}
	for _, m := range p.marks {
		if m.to != "" && !strings.HasPrefix(m.to, name+":") {
			continue // CardProps is not Card
		}
		changes, failure := p.rename(m.path, m.start, to)
		if failure != "" {
			p.t.Errorf("rename at %s: %s", p.at(m), failure)
			continue
		}
		var got []string
		for uri, list := range changes {
			for _, e := range list {
				got = append(got, p.show(uri, e.Range)+" "+e.NewText)
			}
		}
		differ("rename", m, got, edits)
		differ("references", m, p.references(m.path, m.end, true), places)
		raw, failed := p.ask("prepareRename", m.path, m.start, nil)
		var ready struct {
			Range       textRange
			Placeholder string
		}
		if failed != nil || json.Unmarshal(raw, &ready) != nil || ready.Placeholder != name ||
			ready.Range != newText(p.files[m.path]).span(m.start, m.end) {
			p.t.Errorf("prepareRename at %s: %s %v", p.at(m), raw, failed)
		}
	}
}

func (p *project) references(path string, offset int, declaration bool) []string {
	p.t.Helper()
	raw, failure := p.ask("references", path, offset, map[string]any{"context": map[string]any{"includeDeclaration": declaration}})
	var list []location
	if failure != nil || json.Unmarshal(raw, &list) != nil {
		p.t.Fatalf("references: %s %v", raw, failure)
	}
	var places []string
	for _, l := range list {
		places = append(places, p.show(l.URI, l.Range))
	}
	return places
}

// show writes a place as file:line:column-column, as LSP counts them.
func (p *project) show(uri string, r textRange) string {
	path, _ := pathOf(uri)
	rel, _ := filepath.Rel(p.root, path)
	return fmt.Sprintf("%s:%d:%d-%d", filepath.ToSlash(rel), r.Start.Line+1, r.Start.Character, r.End.Character)
}

func (p *project) at(m mark) string {
	return p.show(uriOf(m.path), newText(p.files[m.path]).span(m.start, m.end))
}

func TestRenameTypeOfEmptyList(t *testing.T) {
	p := newProject(t, `
-- store/store.go --
package store

type «Item» struct{ Name string }
-- parts/rows.weft --
package parts

import "example.com/app/store"

type RowsProps struct{}

island component Rows(props RowsProps) {
	state rows = []store.«Item»{}
	<p>{len(rows)}</p>
}
`)
	p.check("Entry")
}

func TestRename(t *testing.T) {
	for _, test := range renames {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			newProject(t, test.files).check(test.to)
		})
	}
}

var renames = []struct{ name, to, files string }{
	{"field with the name of its column", "Heading", notes("«Title» string `db:\"title\"`") + `

type Times struct{ Created string }

func title(n Note) string { return n.«Title» }`},
	{"field that no query fills", "Heading", notes("Title string") + `

type Times struct{ Created string }

type Page struct{ «Title» string; Note Note }

func title(p Page) string { return p.«Title» + p.Note.Title }`},
	{"component", "Panel", `
-- components/card.weft --
package components

// Card is a box. Card stays here.
component «Card»(Title string) {
	<section class="Card" data-card="Card" title={Title}>Card {children}</section>
}

component Cards() {
	<p>é😀 {"Card"}</p><b>é😀</b><«Card» Title="Card"><i>x</i></«Card»>
	<«Card» Title="b" />
	<Cardinal />
}

component Cardinal() {
	<p>Card</p>
}
-- components/card_test.go --
package components

import "testing"

func TestCard(t *testing.T) {
	_ = «Card»(«CardProps→PanelProps»{Title: "Card"})
}
-- components/outer_test.go --
package components_test

import "example.com/app/components"

var _ = components.«Card»
-- page/page.weft --
package page

import ui "example.com/app/components"

component Home() {
	<ui.«Card» Title="Card">
		if true {
			<ui.«Card» Title="b"></ui.«Card»>
		}
	</ui.«Card»>
}
-- main.go --
package main

import "example.com/app/components"

type Card struct{}

func main() {
	props := components.«CardProps→PanelProps»{Title: "Card"} // Card
	/* é😀 */ _ = components.«Card»(props)
}
`},
	{"island component", "Panel", `
-- card.weft --
package app

type CardProps struct {
	Title string
}

island component «Card»(props CardProps) {
	state title = props.Title
	<p>{title}</p>
}

component Cards() {
	<«Card» Title="a"></«Card»>
}
-- use.go --
package app

func use(p CardProps) { «Card»(p) }
`},
	{"prop of another package", "Heading", `
-- card.weft --
package app

component Card(«Title» string, size int) {
	<section title={«Title»} data-title="Title">Title é😀 {«Title» + "Title"}
		if «Title» != "" {
			<Card «Title»={«Title»} size={size} />
		}
		for _, Title := range names() {
			<b title={Title}>{Title}</b>
		}
	</section>
}

func names() []string { return nil }
-- other/other.weft --
package other

import "example.com/app"

component Other(Title string) {
	<p title="Title">é😀 {Title}</p><app.Card «Title»="Title"></app.Card>
}
-- other/use.go --
package other

import "example.com/app"

type other struct{ Title string }

var title = app.Card(app.CardProps{«Title»: other{Title: "Title"}.Title})
`},
	{"prop in the package", "heading", `
-- card.weft --
package app

component Card(«title» string, size int) {
	<p title={«title»}>title {len(«title») + size}</p>
}

component Cards(title string) {
	<Card «title»={title} size={len(CardProps{«title»: title}.«title»)} />
}
`},
	{"prop of an island", "Limit", `
-- counter.weft --
package app

type CounterProps struct {
	«Max» int ` + "`json:\"Max\"`" + `
}

island component Counter(props CounterProps) {
	state count = props.«Max»
	<script lang="ts">
		const add = () => count.set(Math.min(count() + 1, props.Max))
	</script>
	<button on:click={add}>{count} / {props.«Max»}</button>
}

component Counters() {
	<Counter «Max»={3} />
}
`},
	{"prop of an island without a JSON name", "Limit", `
-- counter.weft --
package app

type CounterProps struct {
	«Max» int
}

island component Counter(props CounterProps) {
	state count = props.«Max»
	<script lang="ts">
		const add = () => count.set(Math.min(count() + 1, props.«Max→Limit»))
	</script>
	<button on:click={add}>{count} / {props.«Max»}</button>
}
`},
	{"the props of an island", "input", `
-- counter.weft --
package app

type CounterProps struct {
	Max int
}

island component Counter(«props» CounterProps) {
	state count = «props».Max
	<script lang="ts">
		const add = () => count.set(«props».Max)
		const other = (props: number) => props + 1
	</script>
	<button on:click={add} title="props">{count} / {«props».Max}</button>
}
`},
	{"state", "total", `
-- counter.weft --
package app

type CounterProps struct {
	Start int
}

func add(count int) int { return count }

island component Counter(props CounterProps) {
	state «count» = props.Start
	state other = 0
	computed double = «count» * 2
	<script lang="ts">
		// count
		type Reader = { count: number }
		const text = "é😀 count"; const add = () => «count».update((n) => n + 1)
		const shown = ` + "`count ${«count»()}`" + `
		function shadowed(count: number) {
			return count + 1
		}
		const more = () => {
			for (const count of [1, 2]) other.set(count)
			const { count: renamed, ...rest } = { count: 1 }
			return { «count→count: total», a: «count»(), b: rest, count: renamed, c: ({ count }: { count: number }) => count }.count
		}
	</script>
	<button on:click={() => { «count».set(0); add() }} class="count" data-count={«count»}>
		<i>é😀 {«count»}</i> {double} count
		<b on:click={(count) => shadowed(count.detail)}>x</b>
	</button>
}

island component Other(props CounterProps) {
	state count = props.Start
	<script lang="ts">
		const add = () => count.set(1)
	</script>
	<b on:click={add}>{count}</b>
}
`},
	{"computed", "twice", `
-- counter.weft --
package app

type CounterProps struct {
	Start int
}

island component Counter(props CounterProps) {
	state count = props.Start
	computed «double» = count * 2
	<script lang="ts">
		const show = () => console.log(«double»(), "double")
	</script>
	<button on:click={show} title="double">{«double»}</button>
}
`},
	{"state in a type", "total", `
-- counter.weft --
package app

type CounterProps struct {
	Start int
}

island component Counter(props CounterProps) {
	state «count» = props.Start
	<script lang="ts">
		// typeof count
		const read = (signal: typeof «count», text = "count") => signal() + text
		type Value = ReturnType<typeof «count»>
	</script>
	<button on:click={() => console.log(read(«count»), 1 as Value)}>{«count»}</button>
}
`},
	{"server function", "lookup", `
-- search.weft --
package app

import "net/http"

//weft:server
func Find(r *http.Request, text string) ([]string, error) { return nil, nil }

type SearchProps struct {
	Start string
}

island component Search(props SearchProps) {
	state text = props.Start
	server «find» = Find
	<script lang="ts">
		const run = async () => { const found = await «find»(text()); text.set([1].find((n) => n > 0) + found[0]) }
	</script>
	<button on:click={run}>find {text}</button>
}
`},
	{"the Go function of a server name", "Search", `
-- search.weft --
package app

import "net/http"

//weft:server
func «Find»(r *http.Request, text string) ([]string, error) { return nil, nil }

type SearchProps struct {
	Start string
}

island component Finder(props SearchProps) {
	state text = props.Start
	server find = «Find»
	<script lang="ts">
		const run = async () => text.set((await find("Find"))[0])
	</script>
	<button on:click={run}>Find {text}</button>
}
-- use.go --
package app

var find = «Find»
`},
	{"state of a row", "note", rowProject("draft", "«draft»")},
	{"item of a row", "entry", rowProject("row", "«row»")},
	{"uniform", "heat", `
-- glow.weft --
package app

type GlowProps struct {
	Warm bool
}

island component Glow(props GlowProps) {
	state «warm» = props.Warm
	<script lang="ts">
		const toggle = () => «warm».update((v) => !v)
	</script>
	<script lang="glsl">
		uniform bool «warm»;
		// warm
		void main() {
			color = vec4(«warm» ? 1.0 : 0.0);
		}
	</script>
	<div>
		<canvas></canvas>
		<button on:click={toggle} aria-pressed={«warm»}>warm</button>
	</div>
}
`},
	{"type", "Entry", `
-- list.weft --
package app

type «Item» struct {
	Item string
}

component List(items []«Item») {
	<ul>
		for _, item := range items {
			<li title="Item">{item.Item} {«Item»{Item: "Item"}.Item}</li>
		}
	</ul>
}
-- page/page.weft --
package page

import "example.com/app"

component Home() {
	<app.List items={nil} />
	<p>é😀 {len([]app.«Item»{{Item: "a"}})}</p>
}
`},
	{"field", "Label", `
-- list.go --
package app

type Item struct {
	«Name» string ` + "`json:\"Name\"`" + `
	Other struct{ Name string }
}

func (i Item) name() string { return i.«Name» + i.Other.Name }
-- list.weft --
package app

component List(items []Item) {
	for _, item := range items {
		<b>é😀 {item.«Name»}</b>{item.Other.Name}
		if name := item.«Name»; name != "Name" {
			<i title={name}>Name</i>
		}
	}
}
-- page/page.weft --
package page

import "example.com/app"

func first(items []app.Item) string { return items[0].«Name» }

component Home() {
	<p>{first([]app.Item{{«Name»: "Name"}})}</p>
}
`},
	{"function", "caption", `
-- list.weft --
package app

func «label»(label string) string { return label }

component List(items []string) {
	<ul title={«label»("label")}>
		for _, item := range items {
			<li>{«label»(item)}</li>
		}
		for _, label := range items {
			<li>{label}</li>
		}
	</ul>
}
-- list_test.go --
package app

import "testing"

func TestLabel(t *testing.T) {
	if «label»("label") != "label" {
		t.Error("label")
	}
}
`},
	{"loop variable", "entry", `
-- list.weft --
package app

component List(items []string) {
	for _, «item» := range items {
		<b title={«item»}>é😀 {«item»} item</b>
		if «item» == "item" {
			for _, item := range items {
				<b>{item}</b>
			}
		} else if other := «item»; other != "" {
			<i>{other}{«item»}</i>
		}
	}
	for _, item := range items {
		<b>{item}</b>
	}
}
`},
	{"variable of a type switch", "found", `
-- show.go --
package app

func show(v any) string {
	switch «value» := v.(type) {
	case string:
		return «value»
	case error:
		return «value».Error()
	}
	return "value"
}
-- show.weft --
package app

component Show(v any) {
	<p>{show(v)}</p>
}
`},
	{"in files with build constraints", "Entry", `
-- item.weft --
package app

type «Item» struct{}

component Show(item «Item») {
	<p>x</p>
}
-- other_plan9.go --
package app

var plan9 «Item»
-- tagged.go --
//go:build special && !race

package app

var special «Item»
`},
	{"field of a form", "Mail", `
-- app/page.weft --
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Form struct {
	«Email» string ` + "`name:\"email\" required:\"true\"`" + `
}

func action(r *http.Request, _ Params, form Form, errs *route.FormErrors) error {
	if form.«Email» == "" {
		errs.Set("email", "Email")
	}
	return nil
}

component Page(form FormState) {
	<form method="post">
		<input name="email" value={form.Fields.«Email».Value()}>
	</form>
}
`},
	{"component of a page", "Panel", `
-- app/page.weft --
package app

component Page() {
	<«Card» text="Card" />
}

component «Card»(text string) {
	<p>{text}</p>
}
-- app/about/page.weft --
package app

component Page() {
	<p title="Card">Card</p><«Card» text="a" />
}
`},
}

func TestReferences(t *testing.T) {
	p := newProject(t, `
-- card.weft --
package app

// «Card» is a «Card».
component Card(title string) {
	<p class="«title»" «title»="«Card»">«title» {title + "«title»"}</p><!-- «title» -->
	<script lang="ts">const «title» = 1</script>
}

component Cards() {
	<b>é😀</b><Card title="x"></Card>
}
`)
	for _, m := range p.marks {
		if raw, failure := p.ask("prepareRename", m.path, m.start, nil); failure != nil || string(raw) != "null" {
			t.Errorf("prepareRename at %s: %s %v", p.at(m), raw, failure)
		}
		if list := p.references(m.path, m.start, true); list != nil {
			t.Errorf("references at %s: %q", p.at(m), list)
		}
		if _, failure := p.rename(m.path, m.start, "other"); failure != "there is no name here that can be renamed" {
			t.Errorf("rename at %s: %q", p.at(m), failure)
		}
	}
	path := filepath.Join(p.root, "card.weft")
	at := find(t, p.files[path], "<|Card title")
	// é is one UTF-16 unit, and 😀 is two.
	if got := p.references(path, at, true); !slices.Equal(got, []string{"card.weft:4:10-14", "card.weft:10:12-16", "card.weft:10:29-33"}) {
		t.Errorf("got %q", got)
	}
	if got := p.references(path, at, false); !slices.Equal(got, []string{"card.weft:10:12-16", "card.weft:10:29-33"}) {
		t.Errorf("without the declaration: got %q", got)
	}
}

// Names that cannot get another name still have references.
func TestReferencesOfOtherModules(t *testing.T) {
	p := newProject(t, "-- a.weft --\npackage app\n\nimport \"strings\"\n\ncomponent A(x string) {\n\t<p title={strings.«ToUpper»(x)}>{strings.ToUpper(\"ToUpper\")}</p>\n}\n"+
		"-- a.go --\npackage app\n\nimport \"strings\"\n\nvar b = strings.ToUpper")
	want := []string{"a.go:5:16-23", "a.weft:6:19-26", "a.weft:6:40-47"}
	if got := p.references(p.marks[0].path, p.marks[0].start, true); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// The text in the editor counts, also before it is saved.
func TestRenameUnsavedFiles(t *testing.T) {
	p := newProject(t, `
-- card.weft --
package app

component «Card»() {
	<p>x</p>
}

component Cards() {
	<«Card» /><b>é😀</b><«Card»></«Card»>
}
-- use.go --
package app

func use() { «Card»(CardProps{}) }
-- new.go --
package app
`)
	p.marks = append(p.marks, mark{filepath.Join(p.root, "use.go"), find(t, p.files[filepath.Join(p.root, "use.go")], "(|CardProps"), 0, "CardProps", "PanelProps"})
	last := &p.marks[len(p.marks)-1]
	last.end = last.start + len("CardProps")
	for path, src := range p.files {
		p.write(filepath.Base(path), "package app\n\nvar Old = 1\n")
		p.open(path, "package app\n")
		p.change(path, src)
	}
	p.check("Panel")

	// A closed file is as it is on the disk.
	use := filepath.Join(p.root, "use.go")
	_ = p.out.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uriOf(use)}})
	p.marks = slices.DeleteFunc(p.marks, func(m mark) bool { return m.path == use })
	p.write("new.go", "package app\n")
	p.check("Panel")

	// Saved files that changed count too.
	p.write("use.go", "package app\n\nvar b = Card\n")
	p.files[use] = "package app\n\nvar b = Card\n"
	p.marks = append(p.marks, mark{use, 21, 25, "Card", ""})
	p.check("Panel")
}

// A module beside this one can change, and so can go.mod.
func TestRenameAfterDependencyChanges(t *testing.T) {
	p := newProject(t, `
-- item.go --
package app

type Item struct{ «Name» string }
-- a.weft --
package app

import "example.com/dep"

component A(items []Item) {
	<p>{dep.First(items).«Name»}</p>
}`)
	mod, err := os.ReadFile(filepath.Join(p.root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	refused := func(when string) {
		t.Helper()
		if _, failure := p.rename(p.marks[0].path, p.marks[0].start, "Title"); !strings.HasPrefix(failure, "Go cannot tell what Name refers to at a.weft:6") {
			t.Errorf("%s: %q", when, failure)
		}
	}
	refused("without the module")
	p.write("dep/go.mod", "module example.com/dep\n\ngo 1.26.0\n")
	p.write("dep/dep.go", "package dep\n")
	p.write("go.mod", string(mod)+"\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ./dep\n")
	refused("without the function")
	p.write("dep/first.go", "package dep\n\nfunc First[T any](list []T) T { return list[0] }\n")
	p.check("Title")
}

// An answer for a text that is no longer there would damage the file.
func TestRenameWhileTyping(t *testing.T) {
	p := newProject(t, strings.Replace(card, "Card", "«Card»", 1))
	m := p.marks[0]
	p.open(m.path, p.files[m.path])
	raw, _ := json.Marshal(map[string]any{
		"textDocument": map[string]any{"uri": uriOf(m.path)}, "position": newText(p.files[m.path]).position(m.start), "newName": "Panel",
	})
	id := json.RawMessage("1000")
	if err := p.out.send(message{ID: id, Method: "textDocument/rename", Params: raw}); err != nil {
		t.Fatal(err)
	}
	p.change(m.path, "\n"+p.files[m.path])
	for {
		answer := p.receive(time.After(20 * time.Second))
		if string(answer.ID) != string(id) {
			continue
		}
		if answer.Error == nil || answer.Error.Code != contentModified {
			t.Errorf("got %+v", answer)
		}
		return
	}
}

func TestRenameIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("measures time")
	}
	c := start(t)
	begin := time.Now()
	for _, test := range []struct{ path, marker, to string }{
		{"workbench/board.weft", "state |tasks", "items"},
		{"workbench/board.weft", "component |SortControl", "SortButton"},
		{"../site/components/search.weft", "state |hits", "matches"},
		{"ui-gallery/app/layout.weft", "type |ThemeToggleProps", ""},
		{"auth/app/(auth)/login/page.weft", "<|AuthCard>", "AuthBox"},
	} {
		path, src := example(t, test.path)
		if !strings.Contains(src, strings.Replace(test.marker, "|", "", 1)) {
			t.Fatalf("%s has no %s", path, test.marker)
		}
		c.open(path, src)
		for _, method := range []string{"references", "rename"} {
			if test.to == "" && method == "rename" {
				continue
			}
			var times []time.Duration
			for i := range 11 {
				edited := src + strings.Repeat("\n", i+1)
				c.change(path, edited)
				begin := time.Now()
				c.request("textDocument/"+method, map[string]any{
					"textDocument": map[string]any{"uri": uriOf(path)}, "newName": test.to,
					"position": newText(edited).position(find(t, edited, test.marker)),
				})
				times = append(times, time.Since(begin))
			}
			first := times[0]
			slices.Sort(times)
			t.Logf("%s of %s in %s: first %v, median %v, max %v", method, test.marker, test.path, first, times[5], times[10])
		}
	}
	t.Logf("everything: %v", time.Since(begin))
}

// Each of these has one mark, where the rename starts. early is for those that
// an editor learns before it asks for the new name.
func TestRenameRefusals(t *testing.T) {
	for _, test := range refusals {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, test.files)
			m := p.marks[0]
			changes, failure := p.rename(m.path, m.start, test.to)
			if failure != test.message || changes != nil {
				t.Errorf("got %q\nwant %q\n%v", failure, test.message, changes)
			}
			_, failed := p.ask("prepareRename", m.path, m.start, nil)
			if test.early && (failed == nil || failed.Message != test.message) || !test.early && failed != nil {
				t.Errorf("prepareRename: %+v", failed)
			}
		})
	}
}

const card = `
-- card.weft --
package app

component Card(Title string) {
	<p>{Title}</p>
}
`

const counter = `
-- counter.weft --
package app

type CounterProps struct {
	Start int
}

island component Counter(props CounterProps) {
	state count = props.Start
	state other = 0
	<script lang="ts">
		SCRIPT
	</script>
	<button on:click={() => other.set(count())}>{count} {other}</button>
}
`

func counterWith(name, script string) string {
	return strings.Replace(strings.Replace(counter, "state "+name, "state «"+name+"»", 1), "SCRIPT", script, 1)
}

func glow(shader string) string {
	return `
-- glow.weft --
package app

type GlowProps struct {
	Warm bool
}

island component Glow(props GlowProps) {
	state «warm» = props.Warm
	<script lang="glsl">
		uniform bool warm;
		` + shader + `
	</script>
	<div><canvas></canvas><b>{warm}</b></div>
}
`
}

// notes has a query that fills a struct.
func notes(field string) string {
	return `
-- notes.go --
package app

import "github.com/weftwood/weftwood/query"

type Note struct {
	Times
	` + field + `
}

var all = query.New[*Note]("SELECT * FROM notes")`
}

const page = `
-- app/page.weft --
package app

component Page() {
	<p>x</p>
}
`

var refusals = []struct {
	name, to string
	early    bool
	message  string
	files    string
}{
	{"column", "Heading", false, "the query at notes.go:10 finds the column of Title by its name; give the field a tag such as `db:\"column\"` first", notes("«Title» string")},
	{"column of a shared struct", "Added", false, "the query at notes.go:10 finds the column of Created by its name; give the field a tag such as `db:\"column\"` first", notes("Title string") + "\n\ntype Times struct{ «Created» string }"},
	{"keyword", "func", false, "func is a keyword of Go", "-- a.go --\npackage app\n\nvar «a» = 1"},
	{"not a name", "a-b", false, `"a-b" is not a valid name; use letters, digits and _, and do not start with a digit`, "-- a.go --\npackage app\n\nvar «a» = 1"},
	{"empty", " ", false, `"" is not a valid name; use letters, digits and _, and do not start with a digit`, "-- a.go --\npackage app\n\nvar «a» = 1"},
	{"kept name", "weftRouteX", false, "names such as weftRouteX are kept for generated code", "-- a.go --\npackage app\n\nvar «a» = 1"},
	{"lowercase component", "card", false, "the name of a component starts with an uppercase letter from A to Z, and card does not", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</p>\n}"},
	{"accented component", "Écran", false, "the name of a component starts with an uppercase letter from A to Z, and Écran does not", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</p>\n}"},
	{"component exists", "Panel", false, "Box cannot be renamed to Panel: card.weft:11 would have an error: duplicate component Panel", card + "\ncomponent «Box»() {\n\t<p>x</p>\n}\n\ncomponent Panel() {\n\t<p>x</p>\n}"},
	{"component name of a Go function", "Panel", false, "Box cannot be renamed to Panel: card.weft:7 would have an error: Panel redeclared in this block", card + "\ncomponent «Box»() {\n\t<p>x</p>\n}\n-- a.go --\npackage app\n\nfunc Panel() {}"},
	{"props type exists", "Panel", false, "Box cannot be renamed to Panel: card.weft:7 would have an error: PanelProps redeclared in this block", card + "\ncomponent «Box»() {\n\t<p>x</p>\n}\n-- a.go --\npackage app\n\ntype PanelProps struct{}"},
	{"prop exists", "Size", false, `Title cannot be renamed to Size: a.weft:3 would have an error: invalid or duplicate prop "Size"`, "-- a.weft --\npackage app\n\ncomponent Card(«Title» string, Size string) {\n\t<p>{Title}{Size}</p>\n}"},
	{"hidden by a loop variable", "row", false, "title cannot be renamed to row: that name already has another meaning at a.weft:5", "-- a.weft --\npackage app\n\ncomponent List(rows []string, «title» string) {\n\tfor _, row := range rows {\n\t\t<p title={row}>{title}</p>\n\t}\n}"},
	{"hides another", "title", false, "row cannot be renamed to title: that name already has another meaning at a.weft:5", "-- a.weft --\npackage app\n\ncomponent List(rows []string, title string) {\n\tfor _, «row» := range rows {\n\t\t<p title={row}>{title}</p>\n\t}\n}"},
	{"hides a function", "caption", false, "title cannot be renamed to caption: a.weft:6 would have an error: invalid operation: cannot call caption (variable of type string): string is not a function", "-- a.weft --\npackage app\n\nfunc caption(s string) string { return s }\n\ncomponent Card(«title» string) {\n\t<p>{caption(title)}</p>\n}"},
	{"makes a field private", "title", false, "Title cannot be renamed to title: b/b.go:5 would have an error: cannot refer to unexported field title in struct literal of type app.CardProps", "-- a.weft --\npackage app\n\ncomponent Card(«Title» string) {\n\t<p>{Title}</p>\n}\n-- b/b.go --\npackage b\n\nimport \"example.com/app\"\n\nvar _ = app.CardProps{Title: \"x\"}"},
	{"state exists", "other", false, `count cannot be renamed to other: counter.weft:9 would have an error: state name "other" conflicts with a shared name; choose another identifier`, counterWith("count", "")},
	{"keyword of JavaScript", "class", false, `count cannot be renamed to class: counter.weft:8 would have an error: invalid island TypeScript: Expected identifier but found "class"`, counterWith("count", "")},
	{"state name of a script", "add", false, `count cannot be renamed to add: counter.weft:11 would have an error: invalid island TypeScript: The symbol "add" has already been declared`, counterWith("count", "const add = 1")},
	{"state hidden in a script", "n", false, "count cannot be renamed to n: that name already has another meaning at counter.weft:11", counterWith("count", "const add = (n: number) => count() + n")},
	{"state that hides a global name", "console", false, "count cannot be renamed to console: that name already has another meaning at counter.weft:11", counterWith("count", "console.log(1)")},
	{"typeof and another meaning", "total", false, "counter.weft:8: the script has the type typeof count and also uses the name count for something else; rename that first", counterWith("count", "type A = typeof count; const add = (count: number) => count")},
	{"script with an error", "total", false, `counter.weft:8: the script has an error; fix it first: Expected identifier but found "="`, counterWith("count", "const = count")},
	{"name of a script", "total", true, "in the scripts of an island, only its props, state, computed values, server functions and row items can be followed", strings.Replace(counter, "SCRIPT", "const «add» = 1", 1)},
	{"error in the file", "Panel", true, "a.weft:4 has an error; fix it first: expected </p>, found </b>", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</b>\n}"},
	{"error in a file that uses it", "Panel", false, "b.weft:7 has an error; fix it first: unclosed <p>", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</p>\n}\n-- b/b.weft --\npackage b\n\nimport \"example.com/app\"\n\ncomponent B() {\n\t<app.Card />\n\t<p>\n}"},
	{"error in a Go file that uses it", "Panel", false, "b.go:3 has an error; fix it first: expected operand, found '}'", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</p>\n}\n-- b.go --\npackage app\n\nfunc x() { Card( }"},
	{"use that Go does not know", "Label", false, "Go cannot tell what Name refers to at b.go:3", "-- a.weft --\npackage app\n\ntype Item struct{ «Name» string }\n\ncomponent Card(item Item) {\n\t<p>{item.Name}</p>\n}\n-- b.go --\npackage app\n\nvar x = missing().Name"},
	{"unknown name", "Label", true, "missing cannot be followed, because Go does not know it here", "-- a.weft --\npackage app\n\ncomponent Card() {\n\t<p>{«missing»}</p>\n}"},
	{"file with constraints", "Panel", false, "b.go:1 has build constraints that weft lsp cannot meet, and it uses the name Card", "-- a.weft --\npackage app\n\ncomponent «Card»() {\n\t<p>x</p>\n}\n-- b.go --\n//go:build a && b && !c\n\npackage app\n\nvar b = Card"},
	{"uniform in a macro", "heat", false, "the shader uses the name warm for something else too, or in a macro; rename that first", glow("#define W warm\n\t\tvoid main() { color = vec4(W ? 1.0 : 0.0); }")},
	{"uniform with a name of GLSL", "vec2", false, "vec2 has a meaning in GLSL, and the shader uses this state", glow("void main() { color = vec4(warm ? 1.0 : 0.0); }")},
	{"type of Go", "text", true, "string is part of Go", "-- a.weft --\npackage app\n\ncomponent Card(title «string») {\n\t<p>{title}</p>\n}"},
	{"standard library", "Up", true, "ToUpper belongs to Go's standard library (strings)", "-- a.weft --\npackage app\n\nimport \"strings\"\n\ncomponent Card(title string) {\n\t<p>{strings.«ToUpper»(title)}</p>\n}"},
	{"another module", "Meta", true, "Metadata belongs to another module (github.com/weftwood/weftwood/route)", "-- a.go --\npackage app\n\nimport \"github.com/weftwood/weftwood/route\"\n\nvar m route.«Metadata»"},
	{"package name", "text", true, "str is the name of a package, which weft lsp does not rename", "-- a.weft --\npackage app\n\nimport str \"strings\"\n\ncomponent Card(title string) {\n\t<p>{«str».ToUpper(title)}</p>\n}"},
	{"method", "Title", true, "Name is a method. Interfaces find methods by their name, so weft lsp does not rename them", "-- a.go --\npackage app\n\ntype T int\n\nfunc (T) «Name»() string { return \"\" }"},
	{"main", "start", true, "Go runs the function main because of its name", "-- a.go --\npackage main\n\nfunc «main»() {}"},
	{"embedded field", "Thing", false, "Item is embedded in a struct at a.go:5, which gives the field its name", "-- a.go --\npackage app\n\ntype «Item» struct{}\n\ntype List struct{ Item }"},
	{"generated props type", "PanelProps", true, "CardProps is generated for the component Card; rename the component instead", "-- a.weft --\npackage app\n\ncomponent Card(title string) {\n\t<p>{title}</p>\n}\n-- b.go --\npackage app\n\nvar b «CardProps»"},
	{"props type of a variable", "PanelProps", true, "<Card> finds its props by the name CardProps; rename Card instead", "-- a/a.weft --\npackage a\n\ncomponent Card(Title string) {\n\t<p>{Title}</p>\n}\n-- b/b.weft --\npackage b\n\nimport \"example.com/app/a\"\n\nvar Card = a.Card\n\ntype «CardProps» = a.CardProps\n\ncomponent B() {\n\t<Card Title=\"x\" />\n}"},
	{"generated file", "b", true, "this file is generated; use the .weft file", "-- a_weft.go --\npackage app\n\nvar «a» = 1"},
	{"declared in a generated file", "Row", true, "Item is declared in a generated file, a.go:5", "-- a.go --\n// Code generated by sqlc. DO NOT EDIT.\n\npackage app\n\ntype Item struct{}\n-- b.weft --\npackage app\n\ncomponent Card(item «Item») {\n\t<p>x</p>\n}"},
	{"used in a generated file", "Row", false, "a.go:5 uses Item, and it is a generated file", "-- a.go --\n// Code generated by sqlc. DO NOT EDIT.\n\npackage app\n\nvar x Item\n-- b.weft --\npackage app\n\ntype «Item» struct{}\n\ncomponent Card(item Item) {\n\t<p>x</p>\n}"},
	{"page", "Home", true, "the router knows Page by its name, so it must keep it", strings.Replace(page, "Page", "«Page»", 1)},
	{"layout", "Frame", true, "the router knows Layout by its name, so it must keep it", page + "\n-- app/layout.weft --\npackage app\n\ncomponent «Layout»() {\n\t<html lang=\"en\"><head><title>x</title></head><body>{children}</body></html>\n}"},
	{"metadata", "about", true, "the router knows metadata by its name, so it must keep it", "-- app/page.weft --\npackage app\n\nimport \"github.com/weftwood/weftwood/route\"\n\nfunc «metadata»(_ Params) route.Metadata { return route.Metadata{} }\n\ncomponent Page() {\n\t<p>x</p>\n}"},
	{"load", "read", true, "the router knows load by its name, so it must keep it", "-- app/page.weft --\npackage app\n\nimport \"net/http\"\n\ntype Data struct{ Name string }\n\nfunc «load»(r *http.Request, _ Params) (Data, error) { return Data{}, nil }\n\ncomponent Page(data Data) {\n\t<p>{data.Name}</p>\n}"},
	{"data of a page", "Value", true, "the router knows Data by its name, so it must keep it", "-- app/page.weft --\npackage app\n\nimport \"net/http\"\n\ntype «Data» struct{ Name string }\n\nfunc load(r *http.Request, _ Params) (Data, error) { return Data{}, nil }\n\ncomponent Page(data Data) {\n\t<p>{data.Name}</p>\n}"},
	{"prop of a page", "value", true, "the router knows data by its name, so it must keep it", "-- app/page.weft --\npackage app\n\nimport \"net/http\"\n\ntype Data struct{ Name string }\n\nfunc load(r *http.Request, _ Params) (Data, error) { return Data{}, nil }\n\ncomponent Page(«data» Data) {\n\t<p>{data.Name}</p>\n}"},
	{"parameters of a page", "Args", true, "the router knows Params by its name, so it must keep it", "-- app/page.weft --\npackage app\n\nimport \"github.com/weftwood/weftwood/route\"\n\nfunc metadata(_ «Params») route.Metadata { return route.Metadata{} }\n\ncomponent Page() {\n\t<p>x</p>\n}"},
	{"path of a page", "Info", true, "About is generated, from the names of the files and directories of the routes", page + "\n-- app/about/page.weft --\npackage app\n\ncomponent Page() {\n\t<a href={Path.«About»()}>x</a>\n}"},
	{"form field", "Mail", true, "Email also names the field \"email\" in the browser; give it the tag `name:\"email\"` to keep that name there, then rename it", "-- app/page.weft --\npackage app\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/weftwood/weftwood/route\"\n)\n\ntype Form struct {\n\t«Email» string\n}\n\nfunc action(r *http.Request, _ Params, form Form, errs *route.FormErrors) error { return nil }\n\ncomponent Page(form FormState) {\n\t<form method=\"post\"><input name=\"email\"></form>\n}"},
	{"field that a script may use", "Begin", false, "the browser knows the field Start by its Go name, and the code at counter.weft:11 may use it; give the field the tag `json:\"Start\"` to keep that name there, then rename it", strings.Replace(strings.Replace(counter, "Start int", "«Start» int", 1), "SCRIPT", "const { Start } = props", 1)},
	{"field that an imported script may use", "Begin", false, "the browser knows the field Start by its Go name, and the code at add.ts:1 may use it; give the field the tag `json:\"Start\"` to keep that name there, then rename it", strings.Replace(strings.Replace(counter, "Start int", "«Start» int", 1), "SCRIPT", "import { add } from \"./add\"\n\t\tadd(props)", 1) + "-- add.ts --\nexport const add = (props: any) => props.Start"},
	{"another module of the repository", "Panel", false, "tools/main.go:5 may use Card, and it belongs to another Go module", strings.Replace(card, "Card", "«Card»", 1) + "-- tools/go.mod --\nmodule example.com/tools\n-- tools/main.go --\npackage main\n\nimport \"example.com/app\"\n\nvar x = app.Card"},
}

func rowProject(name, marked string) string {
	files := `
-- list.weft --
package app

type Row struct {
	ID    string
	Title string
}

type ListProps struct {
	Rows []Row
}

island component List(props ListProps) {
	state rows = props.Rows
	<script lang="ts">
		const draft = "a", row = 1
		console.log(draft, row)
	</script>
	<ul>
		for _, ROW := range rows key={ROW.ID} {
			state DRAFT = ROW.Title
			<script lang="ts">
				const save = () => { console.log(DRAFT(), ROW().Title, "draft row") }
				const other = (draft: string, row: string) => draft + row
			</script>
			<li on:click={() => DRAFT.set("")}>é😀 {DRAFT} {ROW.Title} draft row <i on:click={save}>x</i></li>
		}
	</ul>
}
`
	for _, word := range []string{"draft", "row"} {
		text := word
		if word == name {
			text = marked
		}
		files = strings.ReplaceAll(files, strings.ToUpper(word), text)
	}
	return files
}
