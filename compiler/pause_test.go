package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestLivePause(t *testing.T) {
	const (
		button = `<button type="button" data-weft-pause="live">Pause</button>`
		first  = "app/a/page.weft:9:2" // the first live block of the first page
		page   = "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\ntype Data struct{ X route.Live[int] }\n" +
			"func load(*http.Request, Params) (Data, error) { return Data{}, nil }\ncomponent Page(data Data) {\n" +
			"\tlive n := data.X {\n<p>{n}</p>\n}\n\tlive m := data.X {\n<p>{m}</p>\n}\n}\n"
	)
	for _, test := range []struct {
		name  string
		want  string // where the warning is, or "" for none
		files map[string]string
	}{
		{"none", first, nil},
		{"button", "", map[string]string{"app/b/page.weft": "package app\ncomponent Page() { " + button + " }\n"}},
		{"component", "", map[string]string{
			"app/b/page.weft": "package app\nimport \"fixture/ui\"\ncomponent Page() { <ui.Bar /> }\n",
			"ui/bar.weft":     "package ui\ncomponent Bar() { " + button + " }\n"}},
		{"unused component", first, map[string]string{"ui/bar.weft": "package ui\ncomponent Bar() { " + button + " }\n"}},
		{"another value", first, map[string]string{"app/b/page.weft": "package app\ncomponent Page() { <button data-weft-pause=\"video\">Pause</button> }\n"}},
		{"dynamic", "", map[string]string{"app/b/page.weft": "package app\nvar mode = \"live\"\ncomponent Page() { <button data-weft-pause={mode}>Pause</button> }\n"}},
		{"script", "", map[string]string{"app/b/page.weft": "package app\ntype P struct{}\nisland component I(props P) {\n<script lang=\"ts\">\n$root.dataset.weftPause = \"live\"\n</script>\n<p>x</p>\n}\ncomponent Page() { <I /> }\n"}},
		{"custom element", "", map[string]string{"app/b/page.weft": "package app\ncomponent Page() { <pause-button></pause-button> }\n"}},
		{"Go", "", map[string]string{
			"app/b/page.weft": "package app\ncomponent Page() { <p>{pause()}</p> }\n",
			"app/pause.go":    "package app\nfunc pause() string { return `data-weft-pause` }\n"}},
		{"another module", "", map[string]string{"app/b/page.weft": "package app\nimport \"example.com/ui\"\ncomponent Page() { <ui.Bar /> }\n"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := tempModule(t)
			routeFile(t, dir, "weft.json", `{"routes":"app"}`)
			routeFile(t, dir, "app/a/page.weft", page)
			routeFile(t, dir, "app/z/page.weft", page)
			for name, src := range test.files {
				routeFile(t, dir, name, src)
			}
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); status != 0 {
				t.Fatal(stderr.String())
			}
			var got []string
			for line := range strings.Lines(stderr.String()) {
				var d Diagnostic
				if err := json.Unmarshal([]byte(line), &d); err != nil {
					t.Fatal(err, line)
				}
				if d.Code != pauseWarning || d.Severity != "warning" || d.EndColumn != d.Column+len("live") {
					t.Errorf("unexpected: %+v", d)
				}
				rel, _ := filepath.Rel(dir, d.File)
				got = append(got, fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), d.Line, d.Column))
			}
			if strings.Join(got, " ") != test.want {
				t.Errorf("warnings at %v, want %q", got, test.want)
			}
		})
	}
}
