package dev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/navtest"
)

// Islands keep their state when an edit reloads the page.
func TestE2EChromeDevKeepsState(t *testing.T) {
	b := navtest.New(t, 3*time.Minute)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	for _, name := range []string{"assets", "render", "serve", "internal/negotiate", "examples/counter-weft"} {
		if err := os.CopyFS(filepath.Join(work, name), os.DirFS(filepath.Join(root, name))); err != nil {
			t.Fatal(err)
		}
	}
	app := filepath.Join(work, "examples/counter-weft")
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(app, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(app, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(text, old, new string) string {
		t.Helper()
		if !strings.Contains(text, old) {
			t.Fatalf("the example does not contain %q", old)
		}
		return strings.Replace(text, old, new, 1)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Two copies of the island, which only their position tells apart.
	main := replace(read("main.go"), "	if err := Tasks(", "	_ = Counter(&b, CounterProps{Start: start}, nil, counterConfig)\n	if err := Tasks(")
	write("main.go", main)
	view := read("counter.weft")

	binary := buildCLI(t, root, work)
	address, log, _ := startDevCLI(t, binary, "127.0.0.1:0", app)

	counts := func(first, second int) string {
		return fmt.Sprintf(`[...document.querySelectorAll("#count")].map((el) => el.textContent).join() === "%d,%d"`, first, second)
	}
	click := func(island, times int) {
		t.Helper()
		b.Eval(fmt.Sprintf(`for (let i = 0; i < %d; i++) document.querySelectorAll("#increment")[%d].click()`, times, island), nil)
	}
	heading := func(text string) string {
		return fmt.Sprintf(`document.querySelector("#counter-heading")?.textContent === %q && document.readyState === "complete"`, text)
	}

	b.Load("http://" + address + "/")
	b.WaitJS(counts(9, 9))
	click(1, 3)
	b.WaitJS(counts(9, 12))

	// Markup, script and Go edits. The restored state also updates the markup
	// that depends on it.
	write("counter.weft", replace(view, ">Counter</h2>", ">Markup</h2>"))
	b.WaitJS(heading("Markup"))
	b.WaitJS(counts(9, 12))
	b.WaitJS(`document.querySelectorAll("#threshold")[1].textContent === "Above 9: 12" && document.querySelectorAll("#count-input")[1].disabled`)
	script := replace(replace(view, ">Counter</h2>", ">Script</h2>"), "n => n + 1", "n => n + 10")
	write("counter.weft", script)
	b.WaitJS(heading("Script"))
	b.WaitJS(counts(9, 12))
	click(1, 1)
	b.WaitJS(counts(9, 22))
	// New markup around the same Go code needs no build, also in what the browser
	// creates and when another element gets a handler.
	builds := strings.Count(log.String(), "go build #")
	structure := replace(script, `<p class="text-sm text-slate-600" id="threshold">Above 9: {count}</p>`,
		`<div class="wrap"><p id="threshold">Above 9: <b>{count}</b></p><hr></div>`)
	structure = replace(structure, `<h2 class="text-xl font-semibold" id="counter-heading">Script</h2>`,
		`<header on:click={() => count.set(12)}><h2 id="counter-heading">Structure</h2></header>`)
	write("counter.weft", structure)
	b.WaitJS(heading("Structure"))
	b.WaitJS(counts(9, 22))
	b.WaitJS(`document.querySelectorAll(".wrap > hr").length === 1 && document.querySelector(".wrap b").textContent === "22"`)
	b.Eval(`document.querySelectorAll("header")[0].click()`, nil)
	b.WaitJS(counts(12, 22))
	b.WaitJS(`document.querySelectorAll(".wrap > hr").length === 2`)
	b.Eval(`document.querySelectorAll("#decrement")[0].click(); document.querySelectorAll("#decrement")[0].click(); document.querySelectorAll("#decrement")[0].click()`, nil)
	b.WaitJS(counts(9, 22))
	if got := strings.Count(log.String(), "go build #"); got != builds {
		t.Errorf("the structure edit ran go build\n%s", log.String())
	}
	write("counter.weft", script)
	b.WaitJS(heading("Script"))
	write("main.go", strings.ReplaceAll(main, "Counter and tasks", "Go edit"))
	b.WaitJS(`document.title === "Go edit" && document.readyState === "complete"`)
	b.WaitJS(counts(9, 22))

	// A manual reload starts again, also right after a reload that kept state.
	b.Load("http://" + address + "/")
	b.WaitJS(counts(9, 9))
	click(0, 1)
	b.WaitJS(counts(19, 9))

	// An initial value that the edit changes wins over the state.
	write("main.go", strings.ReplaceAll(main, "start := 9", "start := 4"))
	b.WaitJS(`document.title === "Counter and tasks" && document.readyState === "complete"`)
	b.WaitJS(counts(4, 4))

	// An island that is not active yet gets its state when it activates, also
	// after several edits.
	b.Load("http://" + address + "/?lazy=1&start=1")
	click(0, 1)
	b.WaitJS(counts(11, 1))
	for _, text := range []string{"Lazy 1", "Lazy 2", "Lazy 3"} {
		write("counter.weft", replace(script, ">Script</h2>", ">"+text+"</h2>"))
		b.WaitJS(heading(text))
	}
	b.WaitJS(counts(1, 1))
	click(0, 1)
	b.WaitJS(counts(21, 1))

	// The markup of a component in another package is also in the island, in what
	// the server renders and in what the browser creates.
	if err := os.Mkdir(filepath.Join(app, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	note := "package notes\n\ncomponent Note(N int) { <b class=\"note\">Note {N}</b> }\n"
	write("notes/notes.weft", note)
	write("counter.weft", "package main\n\nimport \"github.com/weftwood/weftwood/examples/counter-weft/notes\"\n"+
		strings.TrimPrefix(replace(replace(script, "</h2>", "</h2><notes.Note N={count} />"), "Above 9: {count}", "<notes.Note N={count} />"), "package main\n"))
	notes := func(texts string) string {
		return fmt.Sprintf(`[...document.querySelectorAll(".note")].map((el) => el.textContent).join() === %q && document.readyState === "complete"`, texts)
	}
	b.Load("http://" + address + "/?start=1")
	b.WaitJS(notes("Note 1,Note 1"))
	for _, edit := range []struct{ old, new, before, after string }{
		{"Note {N}", "Text {N}", "Text 1,Text 1", "Text 11,Text 11,Text 1"},
		{"Note {N}", "Sum {N + 1}", "Sum 12,Sum 12,Sum 2", "Sum 22,Sum 22,Sum 2"},
	} {
		write("notes/notes.weft", replace(note, edit.old, edit.new))
		b.WaitJS(notes(edit.before))
		click(0, 1)
		b.WaitJS(notes(edit.after))
	}

	// An edit of a shared function changes what both sides show.
	label := "package notes\n\nimport \"strconv\"\n\n//weft:shared\nfunc Label(n int) string { return \"First \" + strconv.Itoa(n) }\n"
	write("notes/label.go", label)
	write("notes/notes.weft", replace(note, "Note {N}", "{Label(N)}"))
	b.WaitJS(notes("First 21,First 21,First 1"))
	write("notes/label.go", replace(label, "First ", "Second "))
	b.WaitJS(notes("Second 21,Second 21,Second 1"))
	click(1, 1)
	b.WaitJS(notes("Second 21,Second 21,Second 11,Second 11"))

	// A state that started as an empty list keeps its rows.
	list := `package main

type Entry struct{ Name string }

island component Counter(props CounterProps) {
	state entries = []Entry{}
	<div>
		<h2 id="counter-heading">List</h2>
		<button id="increment" on:click={() => entries.update((all) => [...all, { Name: "n" + all.length }])}>Add</button>
		<ul>
			for _, entry := range entries key={entry.Name} {
				<li class="entry">{entry.Name}</li>
			}
		</ul>
	</div>
}
`
	entries := func(names string) string {
		return fmt.Sprintf(`[...document.querySelectorAll(".entry")].map((el) => el.textContent).join() === %q`, names)
	}
	write("counter.weft", list)
	b.WaitJS(heading("List"))
	b.WaitJS(entries(""))
	click(0, 2)
	b.WaitJS(entries("n0,n1"))
	write("counter.weft", replace(list, ">List</h2>", ">Edited</h2>"))
	b.WaitJS(heading("Edited"))
	b.WaitJS(entries("n0,n1"))
	write("counter.weft", script)
	b.WaitJS(heading("Script"))

	if problems := b.Problems(); len(problems) != 0 {
		t.Errorf("browser problems: %v", problems)
	}
	check := exec.CommandContext(t.Context(), binary, "build", "-check", app)
	check.Dir = work
	if output, err := check.CombinedOutput(); err != nil {
		t.Fatalf("weft build -check after the dev session: %v\n%s", err, output)
	}
}
