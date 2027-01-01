package compiler

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmptyLists(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "store/item.go", `package models

type Item struct {
	Name string `+"`json:\"name\"`"+`
}

type Items []Item
`)
	routeFile(t, dir, "ui/row.go", "package ui\n\ntype Row struct {\n\tID    int64 `json:\"id\"`\n\tParts []Part\n}\n\ntype Rows []Row\n")
	routeFile(t, dir, "ui/part.weft", "package ui\n\ntype Part struct{ Text string }\n")
	// Only a state names the imported package here.
	routeFile(t, dir, "ui/lists.weft", `package ui

import m "fixture/store"

type ListsProps struct{ Names []string }

island component Lists(props ListsProps) {
	state rows = []Row{}
	state named = Rows{ }
	state grid = [][]Row{}
	state texts = []string{}
	state numbers = []int64{}
	state prices = []float64{}
	state items = []m.Item{}
	state others = m.Items{}
	state inline = []struct{ Size int }{}
	computed none = len(rows) == 0 && len(named) + len(grid) + len(numbers) + len(prices) + len(others) + len(inline) == 0
	computed sorted = sortBy(items, true, item, item.Name, "b")
	<div data-none={none}>
		<ul>
			for _, row := range rows key={row.ID} { <li>{len(row.Parts)}</li> }
		</ul>
		<ol>
			for _, item := range sorted key={item.Name} { <li>{item.Name}</li> }
		</ol>
		<menu>
			for _, name := range props.Names key={name} {
				state picked = []Part{}
				<li title={name}>
					{len(picked)}
					<b>{len(texts)}</b>
				</li>
			}
		</menu>
	</div>
}
`)
	routeFile(t, dir, "app/page.weft", `package app

type Row struct{ ID string }

type BoxProps struct{}

island component Box(props BoxProps) {
	state rows = []Row{}
	<p>{len(rows)}</p>
}

component Page() { <Box /> }
`)
	routeFile(t, dir, "ui/ui_test.go", `package ui

import (
	"strings"
	"testing"
)

func Test(t *testing.T) {
	var b strings.Builder
	if err := Lists(&b, ListsProps{Names: []string{"a", "b"}}, nil); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{"data-none=\"true\"", "<ul data-w-b=\"4\"></ul>", "title=\"b\"", "-->0<!--"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	code := string(read(t, filepath.Join(dir, "ui", "lists_weft.go")))
	client := string(read(t, filepath.Join(dir, "ui", "lists_weft.client.ts")))
	// An empty list and not nil.
	for _, want := range []string{"[]Row{}", "Rows{}", "[][]Row{}", "[]string{}", "[]m.Item{}", "m.Items{}", "[]Part{}"} {
		if !strings.Contains(code, want) {
			t.Errorf("no %s in\n%s", want, code)
		}
	}
	const row = `{ readonly "Parts": readonly ({ readonly "Text": string })[]; readonly "id": number }`
	for name, typ := range map[string]string{
		"rows": row, "named": row, "grid": "readonly (" + row + ")[]", "texts": "string", "numbers": "number", "prices": "number",
		"items": `{ readonly "name": string }`, "others": `{ readonly "name": string }`, "inline": `{ readonly "Size": number }`,
		"picked": `{ readonly "Text": string }`,
	} {
		if want := "const " + name + " = __weftRuntime.signal<readonly (" + typ + ")[]>([]);"; !strings.Contains(client, want) {
			t.Errorf("no %s in\n%s", want, client)
		}
	}
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestEmptyListErrors(t *testing.T) {
	const only = "a state can only start with an empty list, such as []Row{}; pass other values as props"
	const shared = "this expression cannot be evaluated in both Go and the browser"
	for _, test := range []struct{ name, line, code, message string }{
		{"elements", "state x = []Row{{ID: 1}}", exprError, only},
		{"strings", `state x = []string{"a"}`, exprError, only},
		{"struct", "state x = Row{}", exprError, only},
		{"map", "state x = map[string]int{}", exprError, only},
		{"array", "state x = [2]int{}", exprError, only},
		{"counted array", "state x = [...]int{}", exprError, only},
		{"nil", "state x = nil", exprError, "unknown shared name nil"},
		{"conversion", "state x = []Row(nil)", exprError, "only len"},
		{"inside", "state x = len([]Row{})", exprError, shared},
		{"compared", "state x = len(p.Rows) == len([]Row{})", exprError, shared},
		{"computed", "computed x = []Row{}", exprError, shared},
		{"list of maps", "state x = []map[string]int{}", wireError, "type map[string]int is outside the wire subset"},
		{"pointers", "state x = []*Row{}", wireError, "outside the wire subset"},
		{"float32", "state x = []float32{}", wireError, "use float64 instead of float32"},
		{"private field", "state x = []Secret{}", wireError, "wire field hidden must be exported"},
		{"inline private field", "state x = []struct{ hidden int }{}", wireError, "wire field hidden must be exported"},
		{"recursive", "state x = []Tree{}", wireError, "recursive wire type"},
		{"unknown", "state x = []Missing{}", wireError, "not declared in the app's Go module"},
		{"unknown name", "state x = Missing{}", wireError, "not declared in the app's Go module"},
		{"parameter", "state x = []p.Row{}", exprError, "rename the island props parameter"},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := "package x\ntype Row struct{ ID int }\ntype Secret struct{ hidden int }\ntype Tree struct{ Next []Tree }\n" +
				"type P struct{ Rows []Row }\nisland component C(p P) {\n" + test.line + "\n<p>{1}</p>\n}\n"
			_, diags := compile("c.weft", []byte(src), nil)
			if len(diags) == 0 || diags[0].Code != test.code || !strings.Contains(diags[0].Message, test.message) {
				t.Errorf("got %v, want %s %s", diags, test.code, test.message)
			} else if d := diags[0]; d.Line != 7 && test.name != "private field" && test.name != "recursive" {
				t.Errorf("at the wrong place: %v", d)
			}
		})
	}
	t.Run("markup", func(t *testing.T) {
		_, diags := compile("c.weft", []byte("package x\ntype P struct{ N int }\nisland component C(p P) {\nstate n = p.N\n<p>{len([]int{}) + n}</p>\n}\n"), nil)
		if len(diags) != 1 || !strings.Contains(diags[0].Message, shared) {
			t.Error(diags)
		}
	})
	t.Run("row", func(t *testing.T) {
		_, diags := compile("c.weft", []byte("package x\ntype P struct{ N []int }\nisland component C(p P) {\n<ul>\nfor _, n := range p.N key={n} {\nstate x = []int{1}\n<li>{n}</li>\n}\n</ul>\n}\n"), nil)
		if len(diags) != 1 || diags[0].Line != 6 || !strings.Contains(diags[0].Message, only) {
			t.Error(diags)
		}
	})
}
