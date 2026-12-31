package guides

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/weftwood/weftwood/docs"
)

func each(blocks []Block, block func(Block), inline func(Inline)) {
	var pieces func([]Inline)
	pieces = func(list []Inline) {
		for _, in := range list {
			inline(in)
			pieces(in.Kids)
		}
	}
	for _, b := range blocks {
		block(b)
		pieces(b.Text)
		for _, item := range b.Items {
			each(item, block, inline)
		}
		for _, row := range append([][]Cell{b.Head}, b.Rows...) {
			for _, cell := range row {
				pieces(cell)
			}
		}
	}
}

// Every link in the guides leads somewhere.
func TestLinks(t *testing.T) {
	anchors := map[string]bool{}
	for _, g := range All {
		anchors["/docs/"+g.Name] = true
		for _, s := range g.Sections {
			anchors[s.Href()] = true
		}
	}
	links := 0
	for _, g := range All {
		each(g.Blocks, func(Block) {}, func(in Inline) {
			if in.Kind != Link {
				return
			}
			links++
			href := in.Href
			if strings.HasPrefix(href, "#") {
				href = "/docs/" + g.Name + href
			}
			if file, ok := strings.CutPrefix(href, Source); ok {
				file, _, _ = strings.Cut(file, "#")
				if _, err := os.Stat(filepath.Join("../..", file)); err != nil {
					t.Errorf("%s links to a file that does not exist: %s", g.Name, file)
				}
			} else if strings.HasPrefix(href, "/") && !anchors[href] {
				t.Errorf("%s has a broken link to %s", g.Name, href)
			}
		})
	}
	if links < 70 {
		t.Errorf("found only %d links", links)
	}
}

var markup = regexp.MustCompile("[^\\pL\\pN]+")

// No word of a guide is lost, and no markup is left in the text.
func TestNothingIsLost(t *testing.T) {
	href := regexp.MustCompile(`\]\([^)\s"]*[.#/][^)\s"]*\)`) // not the code F[T](r)
	for _, g := range All {
		source, err := docs.Files.ReadFile(g.Name + ".md")
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		got.WriteString(g.Title + " ")
		var walk func([]Block)
		walk = func(blocks []Block) {
			for _, b := range blocks {
				got.WriteString(b.Lang + " ")
				blockText(&got, Block{Text: b.Text, Source: b.Source, Head: b.Head, Rows: b.Rows})
				for _, item := range b.Items {
					walk(item)
				}
			}
		}
		walk(g.Blocks)
		letters := func(s string) string { return markup.ReplaceAllString(s, "") }
		numbered := regexp.MustCompile(`(?m)^\d{1,2}\. `).ReplaceAllString(string(source), "")
		want := letters(href.ReplaceAllString(numbered, "]"))
		if have := letters(got.String()); have != want {
			i := 0
			for i < min(len(have), len(want)) && have[i] == want[i] {
				i++
			}
			from := max(0, i-60)
			t.Errorf("%s differs:\nhave ...%.140s\nwant ...%.140s", g.Name, have[from:], want[from:])
		}
		each(g.Blocks, func(b Block) {
			if b.Kind == Code {
				var all strings.Builder
				for _, token := range b.Tokens {
					all.WriteString(token.Text)
					if !utf8.ValidString(token.Text) {
						t.Errorf("%s: a token cuts a character: %q", g.Name, token.Text)
					}
				}
				if all.String() != b.Source {
					t.Errorf("%s: highlighting changed %q", g.Name, b.Source)
				}
			}
			if b.Kind == Table {
				for _, row := range b.Rows {
					if len(row) != len(b.Head) {
						t.Errorf("%s: a row has %d cells, the head has %d: %s", g.Name, len(row), len(b.Head), plain(row[0]))
					}
				}
			}
		}, func(in Inline) {
			if in.Kind == Text && (strings.Contains(in.Text, "**") || strings.Contains(in.Text, "](") || strings.Contains(in.Text, "`")) {
				t.Errorf("%s: markup in the text: %q", g.Name, in.Text)
			}
		})
	}
}

func TestParse(t *testing.T) {
	text := func(s string) []Inline { return []Inline{{Kind: Text, Text: s}} }
	got := parse("# A `b` & C!\ntwo\n500. lines *em* 2*3\n\n- one\n  more\n\n  ```sh\n  # x\n    y\n  ```\n- two\n  - deep\n3. n\n\n| a | b |\n| --- | --- |\n| `x \\| y` | [**z**](u) <i>|\n## A\n## A", func(s string) string { return "/" + s })
	want := []Block{
		{Kind: Heading, Level: 1, ID: "a-b--c", Text: []Inline{{Kind: Text, Text: "A "}, {Kind: Code, Text: "b"}, {Kind: Text, Text: " & C!"}}},
		{Kind: Paragraph, Text: []Inline{{Kind: Text, Text: "two 500. lines "}, {Kind: Em, Kids: text("em")}, {Kind: Text, Text: " 2*3"}}},
		{Kind: List, Items: [][]Block{
			{{Kind: Paragraph, Text: text("one more")}, {Kind: Code, Lang: "sh", Source: "# x\n  y", Tokens: []Token{{"comment", "# x"}, {"", "\n  y"}}}},
			{{Kind: Paragraph, Text: text("two")}, {Kind: List, Items: [][]Block{{{Kind: Paragraph, Text: text("deep")}}}}},
		}},
		{Kind: Numbered, Items: [][]Block{{{Kind: Paragraph, Text: text("n")}}}},
		{Kind: Table, Head: []Cell{text("a"), text("b")}, Rows: [][]Cell{{
			{{Kind: Code, Text: "x | y"}},
			{{Kind: Link, Href: "/u", Kids: []Inline{{Kind: Strong, Kids: text("z")}}}, {Kind: Text, Text: " <i>"}},
		}}},
		{Kind: Heading, Level: 2, ID: "a", Text: text("A")},
		{Kind: Heading, Level: 2, ID: "a-1", Text: text("A")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestHighlight(t *testing.T) {
	got := Highlight("weft", "// it's\nisland component A(n int) {\n\t<p class=\"x\">it's {n + 1}</p>\n}")
	want := []Token{{"comment", "// it's"}, {"", "\n"}, {"keyword", "island"}, {"", " "}, {"keyword", "component"}, {"", " "}, {"name", "A"}, {"", "(n int) {\n\t"},
		{"tag", "<p"}, {"", " class="}, {"string", `"x"`}, {"", ">it's {n + "}, {"number", "1"}, {"", "}"}, {"tag", "</p"}, {"", ">\n}"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	// Words are only colored where they are code.
	for _, tc := range []struct{ lang, code, class, want string }{
		{"sh", "go install example.com/cmd/weft@latest\ncd shop && go tool weft dev", "keyword", "go cd go weft"},
		{"weft", `<button type="button">Go for 10 if {n > 1}</button>`, "keyword", ""},
		{"weft", `<button type="button">Go for 10 if {n > 1}</button>`, "number", "1"},
		{"weft", "on:click={() => add(1)}", "number", "1"},
		{"go", "for a > 1 {", "number", "1"},
	} {
		var got []string
		for _, token := range Highlight(tc.lang, tc.code) {
			if token.Class == tc.class {
				got = append(got, token.Text)
			}
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s in %s: %q, want %q", tc.class, tc.code, got, tc.want)
		}
	}
}

func TestSearch(t *testing.T) {
	for query, want := range map[string]string{
		"password reset":  "/docs/auth",
		"streaming":       "/docs/streaming",
		"webtest":         "/docs/testing",
		"tutorial":        "/docs/tutorial",
		"migrations":      "/docs/database",
		"file uploads":    "/docs/routing#",
		"tailwind":        "/docs/build",
		"  RATE   limit ": "/docs/ratelimit",
	} {
		hits := Search(query, 5)
		if len(hits) == 0 || !strings.HasPrefix(hits[0].Href, want) {
			t.Errorf("Search(%q) = %+v, want %s first", query, hits, want)
		}
	}
	if hits := Search("webtest", 3); len(hits) != 3 || !strings.EqualFold(hits[0].Match, "webtest") {
		t.Errorf("%+v", hits)
	}
	for _, query := range []string{"", " ", "zzzznothing", strings.Repeat("a ", 200)} {
		if hits := Search(query, 5); len(hits) != 0 {
			t.Errorf("Search(%q) = %+v", query, hits)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("- a\n\n  b\n1. c\n| x\n```")
	f.Fuzz(func(t *testing.T, s string) {
		blocks := parse(s, func(s string) string { return s })
		each(blocks, func(b Block) { _ = b.String() }, func(Inline) {})
	})
}
