package compiler

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestWireTypesOfOtherPackages(t *testing.T) {
	dir := tempModule(t)
	// The directory and the name of a package can differ.
	routeFile(t, dir, "store/item.go", `package models

import (
	"database/sql"

	level "fixture/shared"
)

type Items []Item

type Item struct {
	Name  string       `+"`json:\"name\"`"+`
	Level level.Level  `+"`json:\"level\"`"+`
	Tags  []level.Tag  `+"`json:\"tags\"`"+`
}

type hidden struct{ Name string }

type Listed struct{ Hidden []hidden }

type Row struct{ At sql.NullTime }

func Load(db *sql.DB) level.Level { return 0 }
`)
	routeFile(t, dir, "shared/level.go", "package shared\n\nimport \"fmt\"\n\ntype Level int\n\nfunc (l Level) String() string { return fmt.Sprint(int(l)) }\n")
	routeFile(t, dir, "shared/list.weft", "package shared\n\ntype Tag struct { Text string `json:\"text\"` }\n")
	routeFile(t, dir, "ui/list.weft", `package ui

import (
	"fixture/shared"
	"fixture/store"
)

type ListProps struct {
	Items models.Items
	Tag shared.Tag
}

island component List(props ListProps) {
	computed sorted = sortBy(props.Items, true, item, item.Name, "b")
	<ul data-tag={props.Tag.Text}>
		for _, item := range sorted key={item.Name} {
			<li>{item.Name}: {item.Level} {len(item.Tags)}</li>
		}
	</ul>
}

// Its props are declared elsewhere.
island component Card(item models.Item) {
	state level = item.Level
	<button on:click={() => level.set(level() + 1)}>{item.Name} {level}</button>
}
`)
	routeFile(t, dir, "ui/ui_test.go", `package ui

import (
	"strings"
	"testing"

	"fixture/shared"
	"fixture/store"
)

func Test(t *testing.T) {
	item := models.Item{Name: "a", Level: 3, Tags: []shared.Tag{{Text: "x"}}}
	var b strings.Builder
	if err := List(&b, ListProps{Items: models.Items{item, {Name: "b"}}, Tag: item.Tags[0]}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Card(&b, CardProps(item), nil); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if first, second := strings.Index(got, "data-k=\"b\""), strings.Index(got, "data-k=\"a\""); first < 0 || second < first || !strings.Contains(got, "data-tag=\"x\"") {
		t.Fatal(got)
	}
}
`)
	routeFile(t, dir, "app/page.weft", `package app

import m "fixture/store"

type BoxProps struct { Item m.Item }

island component Box(props BoxProps) {
	state open = false
	<button on:click={() => open.set(!open())}>{props.Item.Level} {open}</button>
}

component Page() { <Box Item={m.Item{Level: 4}} /> }
`)
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("gen status %d: %s", status, &stderr)
	}
	client := string(read(t, filepath.Join(dir, "ui", "list_weft.client.ts")))
	if want := `readonly "Items": readonly ({ readonly "level": number; readonly "name": string; readonly "tags": readonly ({ readonly "text": string })[] })[]`; !strings.Contains(client, want) {
		t.Errorf("client types lack %s:\n%s", want, client)
	}
	for _, args := range [][]string{{"build", "./..."}, {"test", "-count=1", "./ui"}} {
		if out, err := goCommand(t, dir, args...); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}

	// A change in the other package reaches the island.
	item := filepath.Join(dir, "store", "item.go")
	write(t, item, bytes.Replace(read(t, item), []byte(`json:"level"`), []byte(`json:"rank"`), 1))
	stderr.Reset()
	if status := RunGen([]string{"-check", dir}, &stderr); status != 1 || !strings.Contains(stderr.String(), "list_weft.client.ts is out of date") {
		t.Errorf("check status %d: %s", status, &stderr)
	}

	const list = "package ui\nimport \"fixture/store\"\n%s\nisland component Bad(p P) { computed rows = %s\n<div>{len(rows)}</div> }\n"
	for _, tc := range []struct{ name, decl, rows, want string }{
		{"unexported props", "", "len(p.Name)", "bad.weft:4:24: WEFT0012: island props must be a named"},
		{"other module", "type P struct { Row models.Row; Rows []string }", "p.Rows", "bad.weft:3:17: WEFT0012: this type is not declared in the app's Go module"},
		{"missing type", "type P struct { Rows []models.Nothing }", "p.Rows", "bad.weft:3:17: WEFT0012: this type is not declared"},
		{"unexported type", "type P = models.Listed", "p.Hidden", "WEFT0012: island props must be a named"},
		{"unexported element", "type P struct { Listed models.Listed }", `sortBy(p.Listed.Hidden, true, item, item.Name, "a")`, "sortBy needs elements of an exported type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(strings.Replace(list, "%s", tc.decl, 1), "%s", tc.rows, 1)
			if tc.decl == "" {
				src = strings.Replace(src, "p P", "p models.hidden", 1)
			}
			path := filepath.Join(dir, "ui", "bad.weft")
			_, diags := CompileAssets(path, []byte(src))
			var got []string
			for _, d := range diags {
				got = append(got, d.String())
			}
			if !strings.Contains(strings.Join(got, "\n"), tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
