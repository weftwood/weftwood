package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serverIsland(name, decl string) string {
	return "type " + name + "Props struct{ Start int }\n\nisland component " + name + "(props " + name + "Props) {\n\tstate n = props.Start\n\t" +
		decl + "\n\t<script lang=\"ts\">\n\t\tconst go = async () => { await call() }\n\t</script>\n\t<button on:click={go}>{n}</button>\n}\n"
}

func TestServerFunctions(t *testing.T) {
	dir := tempModule(t)
	for name, src := range map[string]string{
		"weft.json":       `{"routes":"app"}`,
		"app/layout.weft": "package app\nimport \"fixture/ui\"\ncomponent Layout() { <main><ui.Search Start={1} />{children}</main> }\n",
		"app/page.weft":   "package app\ncomponent Page() { <p>Home</p> }\n",
		"app/notes/page.weft": "package app\nimport \"net/http\"\ncomponent Page() { <Like Start={1} /> }\n//weft:server\nfunc like(r *http.Request) error { return nil }\n" +
			serverIsland("Like", "server call = like"),
		"app/not-found.weft":    "package app\nimport \"fixture/ui\"\ncomponent NotFound() { <ui.Report Start={1} /> }\n",
		"app/empty/layout.weft": "package app\nimport \"fixture/lone\"\ncomponent Layout() { <main><lone.Lone Start={1} />{children}</main> }\n",
		"lone/lone.weft":        "package lone\nimport \"net/http\"\n//weft:server\nfunc Only(r *http.Request) error { return nil }\n" + serverIsland("Lone", "server call = Only"),
		"app/text/page.weft":    "package app\ncomponent Page() {\n<pre>\nserver = main\n</pre>\n}\n",
		"ui/search.weft": "package ui\nimport \"fixture/data\"\n" +
			serverIsland("Search", "server call = data.Find\n\tserver again = Here"),
		"ui/report.weft": "package ui\n" + serverIsland("Report", "server call = There"),
		"ui/here.go":     "package ui\nimport web \"net/http\"\n// Here is documented.\n//\n//weft:server\nfunc Here(_ *web.Request, options, new string, _ float64) error { return nil }\n//weft:server\nfunc There(*web.Request) error { return nil }\n",
		"data/data.go": "package data\nimport (\n\"net/http\"\n\"os\"\n\"fixture/models\"\n)\nvar _ = os.Args\n" +
			"//weft:server\nfunc Find(r *http.Request, q models.Query, n int) ([]models.Hit, error) { return nil, nil }\n",
		"models/models.go": "package models\ntype Query struct{ Text string `json:\"text\"` }\ntype Hit struct{ Title string; Score float64 }\n",
	} {
		routeFile(t, dir, name, src)
	}
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatalf("generated packages: %v\n%s", err, out)
	}

	search := string(read(t, filepath.Join(dir, "ui/search_weft.client.ts")))
	for _, want := range []string{
		`call = (q: { readonly "text": string }, n: number, options?: `,
		`.call<readonly ({ readonly "Score": number; readonly "Title": string })[]>("Find-`,
		`", [q, n], options);`,
		`again = (options1: string, new1: string, arg: number, options?: `,
		`.call<void>("Here-`,
	} {
		if !strings.Contains(search, want) {
			t.Errorf("no %s in\n%s", want, search)
		}
	}

	// Every page has the functions of its layouts and status pages. Only its own
	// page has like.
	table := string(read(t, filepath.Join(dir, "app/routes_weft.go")))
	for text, want := range map[string]int{"weftCalls0.Find)": 4, "weftCalls2.Here)": 4, "weftCalls2.There)": 4, "ServerFunc(like)": 1, `weftCalls0 "fixture/data"`: 1, `weftCalls2 "fixture/ui"`: 1, "fixture/lone": 0} {
		if got := strings.Count(table, text); got != want {
			t.Errorf("%s: %d times, want %d in\n%s", text, got, want, table)
		}
	}
}

func TestServerFunctionErrors(t *testing.T) {
	for _, test := range []struct{ decl, code, want string }{
		{"server call = data.Plain", "", "data.Plain is not a function with the comment //weft:server"},
		{"server call = data.Missing", "", "data.Missing is not a function"},
		{"server call = own", "//weft:server\nfunc own(r *http.Request) error { return nil }", "export own"},
		{"server call = data.Find(1)", "", "name a Go function"},
		{"server call = Own", "//weft:server\nfunc Own(q string) error { return nil }", "declare func Own(r *http.Request, ...) error"},
		{"server call = Own", "//weft:server\nfunc Own(r *http.Request) string { return \"\" }", "declare func Own"},
		{"server call = Own", "//weft:server\nfunc Own(r *http.Request, q ...string) error { return nil }", "declare func Own"},
		{"server call = Own", "//weft:server\nfunc Own[T any](r *http.Request, q T) error { return nil }", "declare func Own"},
		{"server call = Own", "//weft:server\nfunc Own(r *http.Request, q map[string]int) error { return nil }", "outside the wire subset"},
		{"server call = Own", "//weft:server\nfunc Own(r *http.Request) (*int, error) { return nil, nil }", "outside the wire subset"},
		{"server n = data.Find", "", `the name "n" is taken`},
		{"server props = data.Find", "", `the name "props" is taken`},
		{"server call = data.Find\n\tserver call = data.Find", "", `the name "call" is taken`},
		{"server call", "", "declare server as server name = expression"},
	} {
		dir := tempModule(t)
		routeFile(t, dir, "data/data.go", "package data\nimport \"net/http\"\nfunc Plain(r *http.Request) error { return nil }\n//weft:server\nfunc Find(r *http.Request) error { return nil }\n")
		path := filepath.Join(dir, "ui/search.weft")
		src := "package ui\nimport (\n\"net/http\"\n\"fixture/data\"\n)\nvar _ http.Request\nvar _ = data.Find\n" + test.code + "\n" + serverIsland("Search", test.decl)
		routeFile(t, dir, "ui/search.weft", src)
		_, diags := CompileAssets(path, []byte(src))
		if len(diags) == 0 || !strings.Contains(diags[0].Message, test.want) {
			t.Errorf("%s with %q: %v, want %q", test.decl, test.code, diags, test.want)
		}
	}
	for name, src := range map[string]string{
		"main": "package main\nimport \"net/http\"\n//weft:server\nfunc Own(r *http.Request) error { return nil }\n" + serverIsland("Search", "server call = Own"),
	} {
		dir := tempModule(t)
		routeFile(t, dir, "x.weft", src)
		if _, diags := CompileAssets(filepath.Join(dir, "x.weft"), []byte(src)); len(diags) == 0 || !strings.Contains(diags[0].Message, "cannot import package main") {
			t.Errorf("%s: %v", name, diags)
		}
	}
}

// A route file keeps its functions to itself, so the message says where the function is.
func TestServerFunctionOfAnotherRoute(t *testing.T) {
	const (
		page = "package app\ncomponent Page() { <Saver Start={1} /> }\n"
		has  = "package app\nimport \"net/http\"\n//weft:server\nfunc Save(r *http.Request) error { return nil }\ncomponent Page() { <p>A</p> }\n"
		none = "package app\nimport \"net/http\"\nfunc Save(r *http.Request) error { return nil }\ncomponent Page() { <p>A</p> }\n"
	)
	for _, test := range []struct{ name, file, src, want string }{
		{"another route", "app/a/[id]/page.weft", has, "Save is in app/a/[id]/page.weft, and a route file keeps its functions to itself; move it to this file or to a .go file in the routes directory"},
		{"no comment there", "app/a/page.weft", none, "Save is not a function with the comment //weft:server before it"},
		{"a .go file", "app/save.go", "package app\nimport \"net/http\"\n//weft:server\nfunc Save(r *http.Request) error { return nil }\n", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := tempModule(t)
			routeFile(t, dir, "weft.json", `{"routes":"app"}`)
			routeFile(t, dir, test.file, test.src)
			routeFile(t, dir, "app/b/page.weft", page+serverIsland("Saver", "server call = Save"))
			var stderr bytes.Buffer
			RunGen([]string{dir}, &stderr)
			if got := stderr.String(); test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Errorf("gen: %s", got)
			}
			pkg, err := AnalyzePackage(filepath.Join(dir, "app"), os.ReadFile)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, f := range pkg.Files {
				for _, d := range f.Diagnostics {
					got += d.Message + "\n"
				}
			}
			if test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Errorf("editor: %s", got)
			}
		})
	}
}

func TestReservedDataState(t *testing.T) {
	island := func(attr string) string {
		return "package x\ntype AProps struct{ Open bool }\nisland component A(props AProps) {\n\tstate open = props.Open\n\t<button " + attr + "={open} on:click={() => open.set(true)}>A</button>\n}\n"
	}
	if _, diags := CompileAssets("a.weft", []byte(island("data-state"))); len(diags) != 1 || diags[0].Code != islandError {
		t.Errorf("data-state: %v", diags)
	}
	// What the guide says to use instead.
	if _, diags := CompileAssets("a.weft", []byte(island("data-status"))); len(diags) != 0 {
		t.Errorf("data-status: %v", diags)
	}
}
