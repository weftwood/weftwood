package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

const liveSource = `package views

import "github.com/weftwood/weftwood/route"

component Page(price route.Live[int], late route.Later[route.Live[int]]) {
	<p>
		live music tonight
	</p>
	<table>
		<tbody>
			live p := price {
				if p > 1 {
					<tr><td>{p}</td></tr>
				}
			}
		</tbody>
	</table>
	await l := late {
		live _ := l {
			<p>now</p>
		}
	}
}
`

func TestLiveCodegen(t *testing.T) {
	out, diags := CompileAssets("page.weft", []byte(liveSource))
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	if !out.hasLive || !out.hasAwait {
		t.Errorf("hasLive %v, hasAwait %v", out.hasLive, out.hasAwait)
	}
	code := string(out.Go)
	places := regexp.MustCompile(`\.LiveBlock[^"]*("[^"]*")`).FindAllStringSubmatch(code, -1)
	if len(places) != 2 || places[0][1] == places[1][1] {
		t.Errorf("places %q in\n%s", places, code)
	}
	if strings.Count(code, ".LiveValue") != 2 || !strings.Contains(code, "live music tonight") {
		t.Errorf("unexpected code:\n%s", code)
	}
	out, diags = CompileAssets("page.weft", []byte("package views\n\ncomponent P() {\n\t<p>a</p>\n}\n"))
	if len(diags) != 0 || out.hasLive || strings.Contains(string(out.Go), "weftwood/route") {
		t.Errorf("a page without live blocks: %v\n%s", diags, out.Go)
	}
}

func TestLiveDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, body, code, message string }{
		{"nested", "live a := x {\n\t<b>\n\tlive b := x {\n{b}\n}\n</b>\n}", "WEFT0027", "a live block cannot be in another one"},
		{"await", "live a := x {\n\tawait b := y {\n{b}\n}\n}", "WEFT0027", "put the live block in the await block"},
		{"children", "live a := x {\n\t<b>{children}</b>\n}", "WEFT0027", "{children} cannot be in a live block"},
		{"no value", "live a := {\n}", "WEFT0002", "expected expression after :="},
		{"no block", "live a := x", "WEFT0002", "expected { after live expression"},
		{"form", "live a := x {\n<p>{a} {form.URL}</p>\n<p>{form.Error}</p>\n}", "WEFT0027", "errors of the form outside the live block"},
		{"pending", "live a := x {\n{a}\n} pending {\n<b>c</b>\n}", "WEFT0027", "a live block has no pending part"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := CompileAssets("page.weft", []byte("package views\n\nfunc f() {}\n\ncomponent P(x X, y Y, form FormState) {\n"+tc.body+"\n}\n"))
			if len(diags) == 0 || diags[0].Code != tc.code || !strings.Contains(diags[0].Message, tc.message) || diags[0].Severity != "error" {
				t.Fatalf("got %v, want %q", diags, tc.message)
			}
		})
	}
	_, diags := CompileAssets("page.weft", []byte("package views\ntype Props struct{ A string }\nisland component I(props Props) {\n<p>\nlive a := props.A {\n{a}\n}\n</p>\n}\n"))
	if len(diags) == 0 || diags[0].Code != "WEFT0027" || !strings.Contains(diags[0].Message, "live is not supported in island") || diags[0].Line != 5 {
		t.Errorf("in an island: %v", diags)
	}
}

// Text can start with a word that has a meaning after an await block, and a form in a
// live block can have its address.
func TestLiveThenText(t *testing.T) {
	src := "package views\n\ncomponent P(x X, editForm EditFormState) {\n\tlive n := x {\n\t\t<form action={editForm.URL}>{n}</form>\n\t}\n\tpending {count}\n}\n"
	if _, diags := CompileAssets("page.weft", []byte(src)); len(diags) != 0 {
		t.Error(diags)
	}
	if got, err := Format("page.weft", []byte(src), nil); err != nil || string(got) != src {
		t.Errorf("formatted, with %v:\n%s", err, got)
	}
}

func TestLiveRoutes(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/live\n\ngo 1.26\n",
		"app/layout.weft": "package app\n\nimport \"github.com/weftwood/weftwood/render\"\n\ncomponent Layout(head render.Children) {\n" +
			"\t<html lang=\"en\"><head>{head}</head><body>{children}</body></html>\n}\n",
		"app/page.weft":       "package app\n\ncomponent Page() {\n\t<p>plain</p>\n}\n",
		"app/price/page.weft": "package app\n\nimport \"example.com/live/parts\"\n\ncomponent Page() {\n\t<parts.Price />\n}\n",
		"parts/price.weft": "package parts\n\nimport \"github.com/weftwood/weftwood/route\"\n\n" +
			"component Price(P route.Live[int]) {\n\tlive p := P {\n\t\t<b>{p}</b>\n\t}\n}\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, path, []byte(src))
	}
	var stderr bytes.Buffer
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	table, err := os.ReadFile(filepath.Join(dir, "app", routeGoFile))
	if err != nil {
		t.Fatal(err)
	}
	// Only the page that uses the component loads the live module.
	if strings.Count(string(table), "Live: true") != 1 {
		t.Errorf("table:\n%s", table)
	}
	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil || entries[route.LiveEntry] == "" || entries[route.LateEntry] != "" {
		t.Errorf("entries %v, %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "parts/price.weft"), []byte("package parts\n\ncomponent Price() {\n\t<b>1</b>\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeLiveJSFile)); !os.IsNotExist(err) {
		t.Errorf("the live entry is still there: %v", err)
	}
}
