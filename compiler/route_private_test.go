package compiler

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// privateApp writes an app with these files and returns its directory and what weft gen says.
func privateApp(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := tempModule(t)
	routeFile(t, dir, "weft.json", `{"routes":"app"}`)
	for name, src := range files {
		routeFile(t, dir, name, src)
	}
	return dir, genIn(dir)
}

func genIn(dir string) string {
	var stderr bytes.Buffer
	RunGen([]string{dir}, &stderr)
	return strings.ReplaceAll(stderr.String(), dir+string(filepath.Separator), "")
}

const privateRun = `package app

import (
	"fmt"
	"html"
	"net/http/httptest"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func visit(t *testing.T, path string) (int, string) {
	w := httptest.NewRecorder()
	Routes(route.Options{}).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w.Code, html.UnescapeString(w.Body.String())
}

func show(path string, code int, body string) string { return fmt.Sprintf("%s: %d\n%s", path, code, body) }
`

// runPrivate asks the app for pages and looks for texts in them.
func runPrivate(t *testing.T, dir string, pages map[string][]string) {
	t.Helper()
	var test strings.Builder
	test.WriteString(privateRun + "\nfunc TestPages(t *testing.T) {\n\tfor path, texts := range map[string][]string{\n")
	for _, path := range slices.Sorted(maps.Keys(pages)) {
		test.WriteString("\t\t" + backquoted(path) + ": {")
		for _, text := range pages[path] {
			test.WriteString(backquoted(text) + ", ")
		}
		test.WriteString("},\n")
	}
	test.WriteString("\t} {\n\t\tcode, body := visit(t, path)\n\t\tfor _, text := range texts {\n\t\t\tif !strings.Contains(body, text) {\n\t\t\t\tt.Errorf(\"no %s in %s\", text, show(path, code, body))\n\t\t\t}\n\t\t}\n\t}\n}\n")
	routeFile(t, dir, "app/pages_test.go", strings.Replace(test.String(), "\t\"testing\"\n", "\t\"strings\"\n\t\"testing\"\n", 1))
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Error(out)
	}
}

func backquoted(s string) string { return "`" + s + "`" }

func labelPage(text string) string {
	return "package app\n\nfunc levelLabel(n int) string { return \"" + text + "\" }\n\ncomponent Page() { <p>{levelLabel(1)}</p> }\n"
}

func TestPrivateNames(t *testing.T) {
	dir, out := privateApp(t, map[string]string{
		"app/layout.weft": "package app\nfunc levelLabel(n int) string { return \"of the layout\" }\ncomponent Layout() { <main><i>{levelLabel(1)}</i>{children}</main> }\n",
		"app/error.weft": "package app\nfunc levelLabel(n int) string { return \"of the error\" }\n" +
			"component Error() { <p>{levelLabel(1)}</p> }\n",
		"app/page.weft":                  labelPage("of the first"),
		"app/(admin)/b/[item]/page.weft": labelPage("of the second"),
		"app/(admin)/c/page.weft":        labelPage("of the third"),
		"app/fails/page.weft": "package app\nimport (\n\"errors\"\n\"net/http\"\n)\ntype Data struct{}\n" +
			"func load(_ *http.Request, _ Params) (Data, error) { return Data{}, errors.New(\"no\") }\ncomponent Page(data Data) { <p>x</p> }\n",
		"app/file/route.weft": "package app\nimport (\n\"io\"\n\"net/http\"\n)\nfunc levelLabel(n int) string { return \"of the file\" }\n" +
			"func GET(w http.ResponseWriter, _ *http.Request, _ Params) error { _, err := io.WriteString(w, levelLabel(1)); return err }\n",
		// What one file declares is for all of them, as before.
		"app/uses/page.weft": "package app\ncomponent Page() { <p>{only()}</p> }\n",
		"app/has/page.weft":  "package app\nfunc only() string { return \"of one file\" }\ncomponent Page() { <p>{only()}</p> }\n",
	})
	if out != "" {
		t.Fatal(out)
	}
	runPrivate(t, dir, map[string][]string{
		"/": {"of the first", "of the layout"}, "/b/7": {"of the second"}, "/c": {"of the third"}, "/file": {"of the file"},
		"/fails": {"of the error"}, "/uses": {"of one file"},
	})
}

// A page with everything that can have the name of a helper, and a page that only
// makes these names private.
func TestPrivateNamesKeepMeaning(t *testing.T) {
	const second = `package app

import _ "embed"

type row struct{ Other bool }
type pair[T any] struct{ A T }
type level int
type card struct{ X int }
const (
	zero = 5
	one = 6
)
var first, rest = 1, 2
var label = "b"
//go:embed note.txt
var note string
func twice[T any](v T) T { return v }
func (r row) text() string { return "second" }
func init() { label += "!" }
var _ = label

component Badge(Label string) { <b>second {Label}</b> }

component Page() {
	<p>{row{Other: true}.text()} {twice(pair[string]{A: "x"}).A} {int(level(3))} {zero + one} {first + rest} {label} {note} {card{X: 1}.X}</p>
	<Badge Label="x" />
}
`
	const page = `package app

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

type row struct {
	label string
	level ` + "`json:\"deep\"`" + `
	Zero  int
}
type level int

func (l level) String() string { return fmt.Sprintf("level %d", int(l)) }
func (r *row) text() string    { return r.label + "/" + r.level.String() }

type pair[T any] struct{ A, B T }

func twice[T any](v T) pair[T] { return pair[T]{A: v, B: v} }

const (
	zero = iota
	one
	two
)

func both() (string, int) { return "first", 2 }

var first, rest = both()

// label has a comment.
var label = "a"

func init() { label += "?" }
func init() { label += "?" }

var _ = label

//go:embed note.txt
var note string

type card struct {
	label string
	row   *row
}

func shadow(label string) string {
	first := label
	{
		label := struct{ label string }{label: first}
		first = label.label
	}
label:
	for range 3 {
		break label
	}
	return first
}

func data() string {
	v, _ := json.Marshal(struct {
		Row  pair[int] ` + "`json:\"row\"`" + `
		Rows []pair[int]
	}{Row: twice(1), Rows: []pair[int]{{A: 2, B: 3}}})
	return string(v)
}

func literals() string {
	rows := []*row{{label: label, level: 4}}
	cards := map[string]card{"label": {label: "c", row: rows[0]}}
	keys := map[string]int{label: one, first: two}
	list := [...]int{zero: 7, two: 9}
	return fmt.Sprint(cards["label"].label, cards["label"].row.text(), keys["a??"], keys["first"], list)
}

component Badge(Label string) { <b>first {Label}</b> }

component Page() {
	<p>{shadow("kept")} {data()} {literals()} {first} {rest} {label} {note}</p>
	for _, label := range ([]string{"x", "y"}) {
		<Badge Label={label} />
	}
}
`
	// The type level is embedded in the first page, so the second cannot have it too.
	files := map[string]string{"app/page.weft": page, "app/b/page.weft": strings.NewReplacer("type level int\n", "", "level(3)", "3").Replace(second), "app/note.txt": "a note"}
	dir, out := privateApp(t, files)
	if out != "" {
		t.Fatal(out)
	}
	runPrivate(t, dir, map[string][]string{
		"/":  {"kept ", `{"row":{"A":1,"B":1},"Rows":[{"A":2,"B":3}]}`, "ca??/level 41 2 [7 0 9]", "first 2 a?? a note", "<b>first x</b>", "<b>first y</b>"},
		"/b": {"second x 3 11 3 b! a note 1", "<b>second x</b>"},
	})

	// Maps have another order each time, but the code stays the same, also for an editor.
	wanted := map[string]string{
		"app/page.weft":   "Badge BadgeProps card first label note one pair rest row twice zero",
		"app/b/page.weft": "Badge BadgeProps card first label note one pair rest row twice zero",
	}
	code := func() string {
		pkg, err := AnalyzePackage(filepath.Join(dir, "app"), func(path string) ([]byte, error) { return os.ReadFile(path) })
		if err != nil {
			t.Fatal(err)
		}
		var all string
		for _, f := range pkg.Files {
			if got := read(t, f.GoPath); !bytes.Equal(got, f.Go) {
				t.Errorf("%s: weft build and the editor differ", f.Path)
			}
			rel, _ := filepath.Rel(dir, f.Path)
			if got := strings.Join(f.Private, " "); got != wanted[filepath.ToSlash(rel)] {
				t.Errorf("private in %s: %s", rel, got)
			}
			all += string(f.Go)
		}
		return all
	}
	want := code()
	for range 5 {
		if code() != want {
			t.Fatal("the generated code differs between runs")
		}
	}

	routeFile(t, dir, "app/b/page.weft", second)
	if out := genIn(dir); !strings.HasPrefix(filepath.ToSlash(out), "app/page.weft:11:2: WEFT0038: level is embedded here, which gives the field its name, so it cannot be private to this file; app/b/page.weft also declares level: give one of them another name") {
		t.Errorf("embedded: %s", out)
	}
}

// Go still reports what two files of the package declare if one is a Go file, and a
// name that one route file declares twice.
func TestNamesThatAreNotPrivate(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a Go file":       {"app/help.go": "package app\nfunc levelLabel(n int) string { return \"\" }\n"},
		"a test":          {"app/help_test.go": "package app\nfunc levelLabel(n int) string { return \"\" }\n"},
		"other files":     {"app/help_windows.go": "package app\nfunc levelLabel(n int) string { return \"\" }\n", "app/help_linux.go": "package app\nfunc levelLabel(n int) string { return \"\" }\n", "app/help_darwin.go": "package app\nfunc levelLabel(n int) string { return \"\" }\n"},
		"the route table": {"app/c/page.weft": "package app\nvar Path = 1\ncomponent Page() { <p>{Path}</p> }\n", "app/d/page.weft": "package app\nvar Path = 1\ncomponent Page() { <p>{Path}</p> }\n"},
		"the same file":   {"app/b/page.weft": strings.Replace(labelPage("b"), "component", "func levelLabel(n int) string { return \"\" }\ncomponent", 1)},
	} {
		files["app/page.weft"] = labelPage("a")
		if files["app/b/page.weft"] == "" {
			files["app/b/page.weft"] = labelPage("b")
		}
		dir, out := privateApp(t, files)
		if out != "" {
			t.Errorf("%s: %s", name, out)
		}
		if out, err := goCommand(t, dir, "vet", "./app"); err == nil || !strings.Contains(out, map[bool]string{true: "Path", false: "levelLabel"}[name == "the route table"]+" redeclared") {
			t.Errorf("%s: go vet says %s", name, out)
		}
	}
	// The tests in package app_test have names of their own.
	dir, out := privateApp(t, map[string]string{"app/page.weft": labelPage("a"), "app/b/page.weft": labelPage("b"),
		"app/outer_test.go": "package app_test\nfunc levelLabel() {}\nvar _ = levelLabel\n"})
	if vet, err := goCommand(t, dir, "vet", "./app"); out != "" || err != nil {
		t.Error(out, vet)
	}
}

func TestPrivateNameOfOthers(t *testing.T) {
	const both = "levelLabel is private to app/a/page.weft and app/b/page.weft, because both declare it; to share it, declare it once, in one of them or in a .go file of the routes directory"
	pages := map[string]string{"app/a/page.weft": labelPage("a"), "app/b/page.weft": labelPage("b")}
	for name, test := range map[string]struct {
		files map[string]string
		want  string
	}{
		"markup":    {map[string]string{"app/page.weft": "package app\ncomponent Page() {\n\t<p>{levelLabel(2)}</p>\n}\n"}, "app/page.weft:3:6: WEFT0038: " + both},
		"Go":        {map[string]string{"app/page.weft": "package app\nvar x = levelLabel(2)\ncomponent Page() { <p>{x}</p> }\n"}, "app/page.weft:2:9: WEFT0038: " + both},
		"a Go file": {map[string]string{"app/help.go": "package app\nvar x = levelLabel(2)\n"}, "app/help.go:2:9: WEFT0038: " + both},
		"a test":    {map[string]string{"app/help_test.go": "package app\nvar x = levelLabel(2)\n"}, "app/help_test.go:2:9: WEFT0038: " + both},
		"three":     {map[string]string{"app/c/page.weft": labelPage("c"), "app/page.weft": "package app\ncomponent Page() { <p>{levelLabel(2)}</p> }\n"}, "private to app/a/page.weft, app/b/page.weft and app/c/page.weft, because they all declare it"},
		"the props of a component": {map[string]string{
			"app/c/page.weft": "package app\ncomponent Card(Text string) { <b>{Text}</b> }\ncomponent Page() { <Card Text=\"c\" /> }\n",
			"app/d/page.weft": "package app\ntype CardProps struct{}\ncomponent Page() { <p>{CardProps{} == CardProps{}}</p> }\n",
			"app/page.weft":   "package app\ncomponent Page() { <Card Text=\"x\" /> }\n",
		}, "app/page.weft:2:21: WEFT0038: Card is private to app/c/page.weft, because another route file also declares CardProps"},
		"a built-in name": {map[string]string{
			"app/c/page.weft": "package app\nfunc max(a, b int) int { return a }\ncomponent Page() { <p>{max(1, 2)}</p> }\n",
			"app/d/page.weft": "package app\nfunc max(a, b int) int { return b }\ncomponent Page() { <p>{max(1, 2)}</p> }\n",
			"app/page.weft":   "package app\ncomponent Page() { <p>{max(1, 2)}</p> }\n",
		}, ""},
		"an import of all names": {map[string]string{
			"lib/lib.go":      "package lib\nfunc LevelLabel() string { return \"lib\" }\n",
			"app/help.go":     "package app\nimport . \"fixture/lib\"\nvar help = LevelLabel()\n",
			"app/page.weft":   "package app\nimport . \"fixture/lib\"\ncomponent Page() { <p>{LevelLabel()}</p> }\n",
			"app/c/page.weft": "package app\nfunc LevelLabel() string { return \"c\" }\ncomponent Page() { <p>{LevelLabel()}</p> }\n",
			"app/d/page.weft": "package app\nfunc LevelLabel() string { return \"d\" }\ncomponent Page() { <p>{LevelLabel()}</p> }\n",
		}, ""},
		"a method": {map[string]string{
			"app/c/page.weft": "package app\nfunc title() string { return \"\" }\ncomponent Page() { <p>{title()}</p> }\n",
			"app/d/page.weft": "package app\ntype note struct{}\nfunc (note) title() string { return \"\" }\ncomponent Page() { <p>{note{}.title()}</p> }\n",
			"app/page.weft":   "package app\ncomponent Page() { <p>{title()}</p> }\n",
		}, ""},
		"a local": {map[string]string{"app/page.weft": "package app\nfunc x(levelLabel string) string { return levelLabel }\ncomponent Page(  ) { <p>{x(\"\")}</p> }\n"}, ""},
	} {
		maps.Copy(test.files, pages)
		_, out := privateApp(t, test.files)
		if test.want == "" && out != "" || !strings.Contains(filepath.ToSlash(out), test.want) {
			t.Errorf("%s: %s", name, out)
		}
	}
}

// Shared functions, server functions, islands, forms and calculated values with the
// same names in two pages.
func TestPrivateNamesInTheBrowser(t *testing.T) {
	page := func(word string) string {
		return `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Qty int }
type Form struct{ Lines []Line }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func total(lines []Line) int { return len(lines) * ` + word + ` }

//weft:server
func save(r *http.Request, n int) (int, error) { return n + ` + word + `, nil }

type CounterProps struct{ Start int; Lines []Line }

island component Counter(props CounterProps) {
	state n = props.Start
	server call = save
	state lines = props.Lines
	computed big = total(lines)
	<button on:click={async () => n.set(await call(n()))}>{big} {n}</button>
}

component Page(form FormState) {
	<Counter Start={1} />
	<form method="post" action={form.URL}><output weft:calc={total(form.Values.Lines)}></output></form>
}
`
	}
	dir, out := privateApp(t, map[string]string{"app/page.weft": page("100"), "app/b/page.weft": page("200")})
	if out != "" {
		t.Fatal(out)
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatal(out)
	}
	table := string(read(t, filepath.Join(dir, "app/routes_weft.go")))
	ids := regexp.MustCompile(`"(save-[0-9a-f]+)"`).FindAllStringSubmatch(table, -1)
	if len(ids) != 2 || ids[0][1] == ids[1][1] || len(regexp.MustCompile(`ServerFunc\(weftRoute\w+_save\)`).FindAllString(table, -1)) != 2 {
		t.Errorf("the server functions are %v in\n%s", ids, table)
	}
	clients, _ := filepath.Glob(filepath.Join(dir, "app/*_weft.client.ts"))
	others, _ := filepath.Glob(filepath.Join(dir, "app/*/*_weft.client.ts"))
	clients = append(clients, others...)
	seen := make(map[string]int)
	for _, path := range clients {
		src := string(read(t, path))
		for _, word := range []string{"100", "200", ids[0][1], ids[1][1]} {
			if strings.Contains(src, word) {
				seen[word]++
			}
		}
	}
	for _, word := range []string{"100", "200", ids[0][1], ids[1][1]} {
		if seen[word] == 0 {
			t.Errorf("no browser code has %s: %v", word, clients)
		}
	}
}

// Two route roots of a module are two packages, which do not share names.
func TestPrivateNamesOfTwoRoots(t *testing.T) {
	dir := tempModule(t)
	for _, app := range []string{"one", "two"} {
		routeFile(t, dir, app+"/weft.json", `{"routes":"app"}`)
		routeFile(t, dir, app+"/app/page.weft", labelPage(app))
		if out := genIn(filepath.Join(dir, app)); out != "" {
			t.Fatal(out)
		}
		files, _ := filepath.Glob(filepath.Join(dir, app, "app/route_*_weft.go"))
		if len(files) != 1 || !strings.Contains(string(read(t, files[0])), "func levelLabel(") {
			t.Errorf("%s: %v", app, files)
		}
	}
}

// A longer name must not make gofmt break a line, or an error in it has another number.
func TestPrivateNamesKeepLines(t *testing.T) {
	src := strings.Replace(labelPage("a"), "return \"a\" }", "return \"a text with words that make the line long\" + missing }", 1)
	dir, out := privateApp(t, map[string]string{"app/page.weft": src, "app/b/page.weft": labelPage("b")})
	if out != "" {
		t.Fatal(out)
	}
	if out, _ := goCommand(t, dir, "vet", "./app"); !strings.Contains(out, "page.weft:3:") || !strings.Contains(out, "undefined: missing") {
		t.Errorf("go vet says %s", out)
	}
}

// While someone types, a file can have errors. Its names still count for the others.
func TestPrivateNamesOfBrokenFile(t *testing.T) {
	for name, broken := range map[string]string{
		"markup": strings.Replace(labelPage("a"), "</p>", "</b>", 1),
		"Go":     labelPage("a") + "\nvar x = = 1\n",
	} {
		dir, _ := privateApp(t, map[string]string{"app/page.weft": broken, "app/b/page.weft": labelPage("b")})
		pkg, err := AnalyzePackage(filepath.Join(dir, "app"), os.ReadFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range pkg.Files {
			if strings.Join(f.Private, " ") != "levelLabel" {
				t.Errorf("%s: private in %s: %v", name, f.Path, f.Private)
			}
		}
	}
}

// A key is a field or a variable, which only the type of the literal can tell.
func TestPrivateNamesAsKeys(t *testing.T) {
	page := func(word string) string {
		return "package app\nvar label = \"" + word + "\"\ncomponent Page() { <p>{shared{label: label}.label} {names{label: label}[label]} {lib.Names{label: label}[label]}</p> }\n"
	}
	dir, out := privateApp(t, map[string]string{
		"lib/lib.go":      "package lib\ntype Names map[string]string\n",
		"app/page.weft":   strings.Replace(page("a"), "var", "import \"fixture/lib\"\nvar", 1),
		"app/b/page.weft": strings.Replace(page("b"), "var", "import \"fixture/lib\"\nvar", 1),
		"app/c/page.weft": "package app\ntype shared struct{ label string }\ntype names map[string]string\ncomponent Page() { <p>{shared{}.label}</p> }\n",
	})
	if out != "" {
		t.Fatal(out)
	}
	runPrivate(t, dir, map[string][]string{"/": {"<p>a a a</p>"}, "/b": {"<p>b b b</p>"}})
}

// An island with the same name in two pages loads its own code, and a request can only
// call the server functions of the islands that the page renders.
func TestPrivateIslands(t *testing.T) {
	island := strings.TrimPrefix(islandSource("app", "Chart"), "package app\n")
	saver := "//weft:server\nfunc save(r *http.Request) error { return nil }\n" + serverIsland("Saver", "server call = save")
	page := "package app\nimport \"net/http\"\ncomponent Page() { <Chart Start={1} weft:load=\"visible\" /> }\n" + island + saver
	dir, out := privateApp(t, map[string]string{
		"app/page.weft": page, "app/b/page.weft": page,
	})
	if out != "" {
		t.Fatal(out)
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatal(out)
	}
	if table := string(read(t, filepath.Join(dir, "app/routes_weft.go"))); strings.Contains(table, "ServerFunc") {
		t.Errorf("a page can call what it does not render:\n%s", table)
	}
	for _, page := range []string{"app", "app/b"} {
		registered := regexp.MustCompile(`Runtime\.island\("(\w+_Chart)"`).FindStringSubmatch(string(read(t, filepath.Join(dir, page, "page_weft.client.ts"))))
		entry := string(read(t, filepath.Join(dir, page, "page_entry_weft.client.ts")))
		if registered == nil || !strings.Contains(entry, `"`+registered[1]+`"`) {
			t.Errorf("%s registers %v, its entry has\n%s", page, registered, entry)
		}
	}
}
