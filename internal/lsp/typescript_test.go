package lsp

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/compiler"
)

const scriptPage = `package app

type Item struct {
	ID   string
	Done bool ` + "`json:\"done\"`" + `
}

type ListProps struct {
	Items []Item
	Start int
}

component Page() {
	<List Items={nil} Start={1} />
}

island component List(props ListProps) {
	state items = props.Items
	state count = props.Start
	computed many = count > 1
	<script lang="ts">
		import { twice } from "../lib/twice.ts"
		import { typed } from "typed"
		import untyped from "untyped"
		import "typed/style.css"

		const wrong: number = "😀"; const after: number = "x"
		props.Missing
		count.set("two")
		items().push({ ID: "a", done: true })
		items.update((all) => [...all, { ID: "b", done: 1 }])
		many().toFixed()
		twice("3")
		typed("3")
		untyped.anything.goes()
		$root.reset() // the root is a form
		const ok = (n: number) => count.update((c) => twice(c) + n + typed(1))
	</script>
	<form>
		<input name="q" aria-label="Text" on:input={(event) => count.set(event.currentTarget.value)}>
		<button type="button" on:click={() => ok(1)} on:keydown={(event) => event.nope}>{count}</button>
		<ul>
			for _, item := range items key={item.ID} {
				state open = item.Done
				<script lang="ts">
					const toggle = () => open.set(item().ID)
				</script>
				<li><button type="button" on:click={toggle} on:custom={(event) => event.detail}>{item.ID}</button></li>
			}
		</ul>
	</form>
}
`

var scriptFiles = map[string]string{
	"go.mod":                            "module example.com/app\n\ngo 1.26.0\n",
	"weft.json":                         `{"typescript": true}`,
	"app/page.weft":                     scriptPage,
	"lib/twice.ts":                      "export const twice = (n: number): number => n * 2\nexport const bad: string = 1\n",
	"node_modules/typed/package.json":   `{"name": "typed", "exports": {".": {"types": "./index.d.ts", "default": "./index.js"}, "./style.css": "./style.css"}}`,
	"node_modules/typed/index.d.ts":     "export function typed(n: number): number\n",
	"node_modules/typed/index.js":       "export const typed = (n) => n\n",
	"node_modules/typed/style.css":      "",
	"node_modules/untyped/index.js":     "export default {}\n",
	"node_modules/untyped/package.json": `{"name": "untyped", "main": "index.js"}`,
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func reportOwnErrors(t *testing.T) {
	ownError = func(message string) { t.Errorf("generated code: %s", message) }
	t.Cleanup(func() { ownError = nil })
}

func scriptsIn(t *testing.T, dir string) []compiler.Diagnostic {
	t.Helper()
	var packages []*compiler.Package
	if err := eachPackage(dir, readDisk, nil, func(pkg *compiler.Package) error {
		for _, f := range pkg.Files {
			if len(f.Diagnostics) != 0 {
				t.Fatalf("%v", f.Diagnostics)
			}
		}
		packages = append(packages, pkg)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	list, err := checkScripts(packages, t.Output())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestScriptErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads TypeScript")
	}
	reportOwnErrors(t)
	dir := writeFiles(t, scriptFiles)
	var got []string
	for _, d := range scriptsIn(t, dir) {
		rel, err := filepath.Rel(dir, d.File)
		if err != nil || !filepath.IsLocal(rel) {
			rel = filepath.Base(d.File) // the temporary directory is behind a link
		}
		lines := strings.Split(scriptFiles[filepath.ToSlash(rel)], "\n")
		if rel == "twice.ts" {
			lines = strings.Split(scriptFiles["lib/twice.ts"], "\n")
		}
		if d.Line > len(lines) || d.EndLine != d.Line {
			t.Fatalf("%v", d)
		}
		line := lines[d.Line-1]
		got = append(got, filepath.Base(rel)+" "+strings.TrimLeft(line[:d.Column-1], "\t")+"|"+line[d.Column-1:d.EndColumn-1]+" "+d.Message)
	}
	slices.Sort(got)
	want := []string{
		`page.weft <button type="button" on:click={() => ok(1)} on:keydown={(event) => event.|nope Property 'nope' does not exist on type`,
		`page.weft <input name="q" aria-label="Text" on:input={(event) => count.set(|event Argument of type 'string'`,
		`page.weft const toggle = () => open.set(|item Argument of type 'string'`,
		`page.weft const wrong: number = "😀"; const |after Type 'string'`,
		`page.weft const |wrong Type 'string'`,
		`page.weft count.set(|" Argument of type 'string'`,
		`page.weft items().|push Property 'push' does not exist on type 'readonly`,
		`page.weft items.update((all) => [...all, { ID: "b", |done Type 'number'`,
		`page.weft items.update((all) => [|. Type`,
		`page.weft many().|toFixed Property 'toFixed' does not exist on type 'boolean'`,
		`page.weft props.|Missing Property 'Missing' does not exist on type`,
		`page.weft twice(|" Argument of type 'string'`,
		`page.weft typed(|" Argument of type 'string'`,
		`twice.ts export const |bad Type 'number'`,
	}
	matches := len(got) == len(want)
	for _, w := range want {
		matches = matches && slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, w) })
	}
	if !matches {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if err := os.WriteFile(filepath.Join(dir, "weft.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if list := scriptsIn(t, dir); len(list) != 0 {
		t.Errorf("not asked for: %v", list)
	}
}

// The compiler's own code has no type errors, and neither do the examples.
func TestScriptsOfExamples(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads TypeScript")
	}
	reportOwnErrors(t)
	for _, dir := range []string{"counter-weft", "notes", "shader", "stream", "workbench", "../site"} {
		dir, err := filepath.Abs(filepath.Join("../../examples", dir))
		if err != nil {
			t.Fatal(err)
		}
		if !wantsTypeScript(dir) {
			t.Errorf("%s does not ask for TypeScript", dir)
		}
		begin := time.Now()
		for _, d := range scriptsIn(t, dir) {
			t.Error(d)
		}
		t.Logf("%s: %v", filepath.Base(dir), time.Since(begin).Round(time.Millisecond))
	}
	fixture, err := os.ReadFile("../../compiler/testdata/islands/fixture.weft")
	if err != nil {
		t.Fatal(err)
	}
	dir := writeFiles(t, map[string]string{"go.mod": "module example.com/app\n\ngo 1.26.0\n", "weft.json": `{"typescript": true}`, "fixture.weft": string(fixture)})
	for _, d := range scriptsIn(t, dir) {
		t.Error(d)
	}
}

// A state that starts as []Row{} is a list of rows, not an empty tuple.
func TestScriptsWithEmptyList(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads TypeScript")
	}
	reportOwnErrors(t)
	const src = "package app\n\ntype Row struct {\n\tID   int\n\tName string `json:\"name\"`\n}\n\ntype P struct{}\n\nisland component A(p P) {\n" +
		"\tstate rows = []Row{}\n\t<button on:click={() => rows.set([{ ID: 1, name: \"a\" }])}>{len(rows)}</button>\n}\n"
	files := map[string]string{"go.mod": "module example.com/app\n\ngo 1.26.0\n", "weft.json": `{"typescript": true}`, "a.weft": src}
	if list := scriptsIn(t, writeFiles(t, files)); len(list) != 0 {
		t.Errorf("a right row: %v", list)
	}
	files["a.weft"] = strings.Replace(src, `name: "a"`, "name: 2", 1)
	if list := scriptsIn(t, writeFiles(t, files)); len(list) != 1 || list[0].Code != "TS2322" || list[0].Line != 12 {
		t.Errorf("a wrong field: %v", list)
	}
}

func TestCheckReportsScripts(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads TypeScript")
	}
	dir := writeFiles(t, map[string]string{
		"go.mod":    "module example.com/app\n\ngo 1.26.0\n",
		"weft.json": `{"typescript": true}`,
		"a.weft":    "package app\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\tstate n = p.N\n\t<p on:click={() => n.set(p.n)}>{n}</p>\n}\n",
	})
	var out bytes.Buffer
	if status := Check([]string{dir}, &out, io.Discard); status != 1 ||
		!strings.HasSuffix(strings.TrimSpace(out.String()), "a.weft:7:29: TS2551: Property 'n' does not exist on type '{ readonly N: number; }'. Did you mean 'N'?") {
		t.Errorf("status %d: %s", status, out.String())
	}
}

// Without TypeScript, for example offline, the other errors still show.
func TestCheckWithoutTypeScript(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles an app's imports")
	}
	t.Setenv("WEFT_TSC_BIN", filepath.Join(t.TempDir(), "absent"))
	dir := writeFiles(t, map[string]string{
		"go.mod":    "module example.com/app\n\ngo 1.26.0\n",
		"weft.json": `{"typescript": true}`,
		"a.weft":    "package app\n\ntype P struct{ N int }\n\nvar x int = \"a\"\n\nisland component A(p P) {\n\tstate n = p.N\n\t<p on:click={() => n.set(1)}>{n}</p>\n}\n",
	})
	var out, errs bytes.Buffer
	status := Check([]string{dir}, &out, &errs)
	if status != 1 || !strings.Contains(out.String(), "a.weft:5:13: GO: ") || !strings.Contains(errs.String(), "run TypeScript: ") {
		t.Errorf("status %d: %s%s", status, out.String(), errs.String())
	}
}

func TestEditorReportsScripts(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads TypeScript")
	}
	path, src := example(t, "counter-weft/counter.weft")
	c := start(t)
	c.open(path, src)
	c.wait(path, none)
	broken := strings.Replace(src, "<script lang=\"ts\">", "<script lang=\"ts\">\n\t\tcount.set(\"one\")", 1)
	c.change(path, broken)
	c.wait(path, func(list []diagnostic) bool {
		if len(list) != 1 || list[0].Code != "TS2345" || list[0].Source != "typescript" {
			return false
		}
		tx := newText(broken)
		return tx.offset(list[0].Range.Start) == strings.Index(broken, `"one"`)
	})
	c.change(path, src)
	c.wait(path, none)
}
