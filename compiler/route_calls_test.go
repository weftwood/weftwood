package compiler

import (
	"bytes"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The layouts of a page decide who may call its functions, so a page must not get
// those of islands that it does not show, however close it comes to their files.
func TestCallsOfAPage(t *testing.T) {
	dir := tempModule(t)
	page := func(imports, markup string) string {
		return "package app\n" + imports + "\ncomponent Page() { " + markup + " }\n"
	}
	server := func(name string) string {
		return "//weft:server\nfunc " + name + "(r *http.Request) error { return nil }\n"
	}
	const web = "import \"net/http\"\n"
	files := map[string]string{
		"weft.json": `{"routes":"app"}`,
		"app/(protected)/layout.weft": "package app\nimport (\n\"net/http\"\n\"github.com/weftwood/weftwood/route\"\n)\ntype Data struct{}\n" +
			"func load(*http.Request, Params) (Data, error) { return Data{}, route.Status(401) }\ncomponent Layout() { <main>{children}</main> }\n",
		"app/(protected)/admin/page.weft": page(web, "<Admin Start={1} />") +
			"const Label = \"a\"\ntype Row struct{ Name string }\nvar Count = len(Label)\nfunc Format(s string) string { return s }\n" +
			"component Note() { <p>Note</p> }\ncomponent Panel() { <Admin Start={1} /> }\n" +
			server("wipe") + serverIsland("Admin", "server call = wipe"),

		// Things that are only declared beside the island.
		"app/constant/page.weft":  page("", "{Label}"),
		"app/type/page.weft":      page("", `{Row{Name: "x"}.Name}`),
		"app/variable/page.weft":  page("", "{Count}"),
		"app/function/page.weft":  page("", `{Format("x")}`),
		"app/component/page.weft": page("", "<Note />"),
		"app/through/page.weft":   page("", "{helper()}"),
		"app/helper.go":           "package app\nfunc helper() string { return Label }\nfunc other() any { return Panel }\n",
		// The page has the island in its file, but shows it nowhere.
		"app/unused/page.weft": page(web, "<p>None</p>") + server("lost") + serverIsland("Lost", "server call = lost"),
		"app/borrow/page.weft": page("", "<Lost Start={1} />"),

		// Ways to show an island.
		"app/panel/page.weft": page("", "<Panel />"),
		"app/data/page.weft": "package app\nimport \"net/http\"\ntype Data struct{ Body any }\nfunc load(*http.Request, Params) (Data, error) { return Data{Body: panels[\"admin\"]}, nil }\n" +
			"component Page(data Data) { <p>Data</p> }\n",
		"app/panels.go":         "package app\nvar panels = map[string]any{\"admin\": Panel}\n",
		"app/plugin/page.weft":  page("import \"fixture/plugins\"", "{plugins.Name()}"),
		"app/count/page.weft":   page("import \"fixture/plugins\"", "{plugins.Total}"),
		"plugins/plugins.go":    "package plugins\nvar all []any\nvar Total int\nfunc register(p any) { all = append(all, p) }\nfunc Name() string { _ = all; return \"\" }\n",
		"plugins/register.go":   "package plugins\nfunc init() {\n\tTotal = 1\n\tregister(Plugin)\n}\n",
		"plugins/plugin.weft":   "package plugins\n" + web + server("Plug") + serverIsland("Plugin", "server call = Plug"),
		"app/method/page.weft":  page("import \"fixture/ui\"", "{ui.New().Label()}"),
		"app/set/page.weft":     page("import \"fixture/ui\"", "{ui.Text()}"),
		"app/beside/page.weft":  page("import \"fixture/ui\"", "{ui.Open()}"),
		"ui/menu.go":            "package ui\ntype Menu struct{}\nfunc New() *Menu { return &Menu{} }\nvar current struct{ item any }\nvar db string\n",
		"ui/label.go":           "package ui\nfunc (m *Menu) Label() string { _ = Item; return \"\" }\nfunc Set() { db = \"open\"; current.item = Item }\nfunc Text() string { _ = current; return \"\" }\nfunc Open() string { return db }\n",
		"ui/item.weft":          "package ui\n" + web + server("Pick") + serverIsland("Item", "server call = Pick"),
		"app/shown/page.weft":   page("import \"fixture/ui\"", "{ui.ShownName()}{nothing()}"),
		"app/shown.go":          "package app\nimport \"fixture/ui\"\nfunc Show() { ui.Shown = Panel }\nfunc nothing() string { return \"\" }\n",
		"ui/shown.go":           "package ui\nvar Shown any\nfunc ShownName() string { _ = Shown; return \"\" }\n",
		"app/shadow/page.weft":  page("import \"fixture/ui\"", "{shadow(ui.Open())}"),
		"app/shadow_helpers.go": "package app\nfunc shadow(Panel string) string { return Panel }\n",
	}
	for name, src := range files {
		routeFile(t, dir, name, src)
	}
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatal(stderr.String())
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatalf("generated packages: %v\n%s", err, out)
	}
	table := string(read(t, filepath.Join(dir, "app/routes_weft.go")))
	got := make(map[string][]string)
	pattern := regexp.MustCompile(`Pattern:\s*"/([^"{]*)`)
	call := regexp.MustCompile(`ServerFunc\((?:\w+\.)?(\w+)\)`)
	at := pattern.FindAllStringSubmatchIndex(table, -1)
	for i, m := range at {
		end := len(table)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		name := strings.TrimSuffix(table[m[2]:m[3]], "/")
		got[name] = []string{}
		for _, c := range call.FindAllStringSubmatch(table[m[0]:end], -1) {
			got[name] = append(got[name], c[1])
		}
	}
	for name, want := range map[string][]string{
		"admin": {"wipe"}, "constant": {}, "type": {}, "variable": {}, "function": {}, "component": {}, "through": {},
		"unused": {}, "borrow": {"lost"}, "panel": {"wipe"}, "data": {"wipe"},
		"plugin": {"Plug"}, "count": {}, "method": {"Pick"}, "set": {"Pick"}, "beside": {}, "shadow": {}, "shown": {"wipe"},
	} {
		if calls, ok := got[name]; !ok || !slices.Equal(calls, want) {
			t.Errorf("/%s can call %v (found: %v), want %v", name, calls, ok, want)
		}
	}
}
