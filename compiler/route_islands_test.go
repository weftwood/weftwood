package compiler

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func islandSource(pkg, name string) string {
	return "package " + pkg + "\n\ntype " + name + "Props struct{ Start int }\n\nisland component " + name +
		"(props " + name + "Props) {\n\tstate n = props.Start\n\t<button type=\"button\" on:click={() => n.update(v => v + 1)}>{n}</button>\n}\n"
}

func TestSharedIslands(t *testing.T) {
	dir := tempModule(t) // module fixture
	files := map[string]string{
		"weft.json": `{"routes":"app"}`,
		// Each page reaches one island in a different way.
		"app/page.weft":             "package app\nimport \"fixture/ui\"\ncomponent Page() { <ui.Direct Start={1} /> }\n",
		"app/plain/page.weft":       "package app\nimport \"fixture/ui\"\ncomponent Page() { <ui.Plain /> }\n",
		"app/nested/page.weft":      "package app\nimport parts \"fixture/ui\"\ncomponent Page() { <parts.Wrapper /> }\n",
		"app/other/page.weft":       "package app\nimport \"fixture/ui\"\ncomponent Page() { <ui.Far /> }\n",
		"app/method/page.weft":      "package app\nimport \"fixture/ui\"\ncomponent Page() { <p>{ui.NewMenu().Label()}</p> }\n",
		"app/helper/page.weft":      "package app\ncomponent Page() { {shared()} }\n",
		"app/sibling/page.weft":     "package app\ncomponent Page() { <Local Start={1} /> }\n",
		"app/own/page.weft":         "package app\nimport \"fixture/ui\"\n" + strings.TrimPrefix(islandSource("app", "Local"), "package app\n") + "component Page() { <Local Start={1} /><ui.Direct Start={1} /> }\n",
		"app/init/page.weft":        "package app\nimport \"fixture/plugins\"\ncomponent Page() { <p>{plugins.Name()}</p> }\n",
		"plugins/name.go":           "package plugins\nvar render any\nfunc Name() string { _ = render; return \"\" }\n",
		"plugins/register.go":       "package plugins\nfunc init() { render = Plugin }\n",
		"plugins/plugin.weft":       islandSource("plugins", "Plugin"),
		"app/name/page.weft":        "package app\ntype row struct{ Direct string }\ncomponent Page() { <p>{row{Direct: \"x\"}.Direct}</p> }\n",
		"app/helper.go":             "package app\nimport \"fixture/ui\"\nfunc shared() string { _ = ui.Helper; return \"\" }\n",
		"ui/direct.weft":            islandSource("ui", "Direct"),
		"ui/helper.weft":            islandSource("ui", "Helper"),
		"ui/unused.weft":            islandSource("ui", "Unused"),
		"ui/plain.weft":             "package ui\ncomponent Plain() { <p>Plain</p> }\n",
		"ui/wrapper.weft":           "package ui\ncomponent Wrapper() { <Inner Start={2} /> }\n",
		"ui/inner.weft":             islandSource("ui", "Inner"),
		"ui/far.weft":               "package ui\nimport . \"fixture/ui/deep-parts\"\ncomponent Far() { <div>{Deep()}</div> }\n",
		"ui/deep-parts/deep.go":     "package deep\nfunc Deep() string { _ = Bottom; return \"\" }\n",
		"ui/deep-parts/bottom.weft": islandSource("deep", "Bottom"),
		"ui/menu.go":                "package ui\ntype Menu struct{}\nfunc NewMenu() *Menu { return &Menu{} }\n",
		"ui/menu_label.go":          "package ui\nfunc (m *Menu) Label() string { _ = MenuItem; return \"menu\" }\n",
		"ui/item.weft":              islandSource("ui", "MenuItem"),
	}
	for name, src := range files {
		routeFile(t, dir, name, src)
	}
	var stderr bytes.Buffer
	run := func(status int, args ...string) {
		t.Helper()
		stderr.Reset()
		if got := RunGen(append(args, dir), &stderr); got != status {
			t.Fatalf("gen status %d, want %d: %s", got, status, &stderr)
		}
	}
	run(0)
	run(0, "-check")
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatalf("generated packages: %v\n%s", err, out)
	}

	imports := func(page string) []string {
		var paths []string
		data, _ := os.ReadFile(filepath.Join(dir, "app", page, "page_weft.client.ts"))
		for line := range strings.Lines(string(data)) {
			if path, ok := strings.CutPrefix(line, `import "`); ok {
				paths = append(paths, strings.TrimSuffix(path, "\";\n"))
			}
		}
		return paths
	}
	for page, want := range map[string][]string{
		"":        {"../ui/direct_weft.client.ts"},
		"plain":   nil,
		"nested":  {"../../ui/inner_weft.client.ts"},
		"other":   {"../../ui/deep-parts/bottom_weft.client.ts"},
		"method":  {"../../ui/item_weft.client.ts"},
		"helper":  {"../../ui/helper_weft.client.ts"},
		"sibling": {"../own/page_weft.client.ts", "../../ui/direct_weft.client.ts"},
		"own":     {"../../ui/direct_weft.client.ts"},
		"init":    {"../../plugins/plugin_weft.client.ts"},
		"name":    nil,
	} {
		got := imports(page)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("page %q imports %v, want %v", page, got, want)
		}
	}
	own := string(read(t, filepath.Join(dir, "app/own/page_weft.client.ts")))
	if lines := strings.Split(strings.TrimSpace(own), "\n"); !strings.HasPrefix(lines[len(lines)-1], "//# sourceMappingURL=") {
		t.Errorf("the source map comment is not last:\n%s", own)
	}
	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil || len(entries) != 9 { // eight pages with islands and the startup module
		t.Errorf("entries: %v, %v", slices.Sorted(maps.Values(entries)), err)
	}

	// A page that stops using the island drops its module.
	routeFile(t, dir, "app/page.weft", basicRoute)
	run(0)
	if _, err := os.Stat(filepath.Join(dir, "app/page_weft.client.ts")); !os.IsNotExist(err) {
		t.Errorf("unused client module: %v", err)
	}

	routeFile(t, dir, "other/direct.weft", islandSource("other", "Direct"))
	run(0) // not used by any page
	routeFile(t, dir, "app/page.weft", "package app\nimport \"fixture/other\"\ncomponent Page() { <other.Direct Start={1} /> }\n")
	run(1)
	if !strings.Contains(stderr.String(), filepath.Join(dir, "ui/direct.weft")+":1:1: WEFT0018: island Direct has the same name as the one in "+filepath.Join(dir, "other/direct.weft")) {
		t.Errorf("conflict: %s", &stderr)
	}
}

func TestLateIslands(t *testing.T) {
	dir := tempModule(t)
	page := func(imports, markup string) string {
		return "package app\n" + imports + "\ncomponent Page() { " + markup + " }\n"
	}
	const ui = "import \"fixture/ui\""
	own := strings.TrimPrefix(islandSource("app", "Own"), "package app\n") + strings.TrimPrefix(islandSource("app", "Other"), "package app\n")
	files := map[string]string{
		"weft.json":              `{"routes":"app"}`,
		"app/page.weft":          page(ui, `<ui.Chart Start={1} weft:load="visible" />`),
		"app/both/page.weft":     page(ui, `<ui.Chart Start={1} weft:load="visible" /><ui.Chart Start={1} />`),
		"app/value/page.weft":    page(ui, `<ui.Chart Start={ui.Sample().Start} weft:load="idle" />`),
		"app/data/page.weft":     page(ui, `<p>{ui.Sample().Start}</p>`),
		"app/through/page.weft":  page(ui, `<ui.Section />`),
		"app/hidden/page.weft":   page(ui, `<ui.Renderer />`),
		"app/method/page.weft":   page(ui, `{ui.Box{}.Show()}`),
		"app/function/page.weft": page(ui, `<p>{ui.Name()}</p>`),
		"app/nested/page.weft":   page(ui, `<ui.Outer Start={1} weft:load="interaction" />`),
		"app/own/page.weft":      page("", `<Own Start={1} weft:load="visible" />`) + own,
		"app/mixed/page.weft":    strings.ReplaceAll(page("", `<Own2 Start={1} weft:load="visible" /><Other2 Start={1} />`)+own, "Own ", "Own2 "),
		"app/borrow/page.weft":   page("", `<Own Start={1} />`),
		"app/hand/page.weft":     "package app\nimport \"io\"\nimport \"fixture/ui\"\nimport \"github.com/weftwood/weftwood/render\"\nfunc hand() string { _ = ui.Chart(io.Discard, ui.ChartProps{}, nil, render.IslandOptions{On: render.OnVisible}); return \"\" }\ncomponent Page() { <p>{hand()}</p> }\n",

		// One declaration of the file is enough to render the island at once.
		"ui/chart.weft":          islandSource("ui", "Chart") + "func Sample() ChartProps { return ChartProps{Start: 3} }\n",
		"app/register/page.weft": page("import \"fixture/kinds\"", `<p>{kinds.Label()}</p>`),
		"kinds/kind.weft":        islandSource("kinds", "Kind") + "var registry = []any{Kind}\nfunc Label() string { return \"\" }\n",
		"ui/section.weft":        "package ui\ncomponent Section() { <h2>Sales</h2><Chart Start={1} weft:load=\"visible\" /> }\n",
		"ui/many.weft": islandSource("ui", "Many") + "component Renderer() { <Many Start={1} /> }\n" +
			"type Box struct{}\nfunc (Box) Show() string { _ = Many; return \"\" }\n",
		"ui/lookup.weft": islandSource("ui", "Found") + "func Name() string { return found(1) }\nfunc found(n int) string { if n > 0 { return Name() }; _ = Found; return \"\" }\n",
		"ui/outer.weft":  strings.Replace(islandSource("ui", "Outer"), "\t<button", "\t<div><server:Chart Start={1} weft:load=\"visible\" /><button", 1),
	}
	files["ui/outer.weft"] = strings.Replace(files["ui/outer.weft"], "</button>", "</button></div>", 1)
	files["app/mixed/page.weft"] = strings.NewReplacer("Own(", "Own2(", "OwnProps", "Own2Props", "Other(", "Other2(", "OtherProps", "Other2Props").Replace(files["app/mixed/page.weft"])
	for name, src := range files {
		routeFile(t, dir, name, src)
	}
	var stderr bytes.Buffer
	for _, args := range [][]string{{dir}, {"-check", dir}} {
		if RunGen(args, &stderr) != 0 {
			t.Fatalf("gen %v: %s", args, &stderr)
		}
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Fatalf("generated packages: %v\n%s", err, out)
	}

	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil {
		t.Fatal(err)
	}
	routeIDs := regexp.MustCompile(`weftRoute[0-9a-f]+`)
	chart := `__weftLazy(() => import("%s/chart_weft.client.ts"), "Chart");`
	for page, want := range map[string]string{
		".":        strings.Replace(chart, "%s", "../ui", 1),
		"both":     `import "../../ui/chart_weft.client.ts";`,
		"value":    strings.Replace(chart, "%s", "../../ui", 1),
		"through":  strings.Replace(chart, "%s", "../../ui", 1),
		"hidden":   `import "../../ui/many_weft.client.ts";`,
		"method":   `import "../../ui/many_weft.client.ts";`,
		"function": `import "../../ui/lookup_weft.client.ts";`,
		"register": `import "../../kinds/kind_weft.client.ts";`,
		"nested":   strings.Replace(chart, "%s", "../../ui", 1) + "\n" + `__weftLazy(() => import("../../ui/outer_weft.client.ts"), "Outer");`,
		"own":      `__weftLazy(() => import("./page_weft.client.ts"), "ID_Own", "ID_Other");`,
		"mixed":    "",
		"borrow":   `import "../own/page_weft.client.ts";`,
		"hand":     strings.Replace(chart, "%s", "../../ui", 1),
	} {
		folder := filepath.Join(dir, "app", page)
		entry := filepath.Join(folder, "page_weft.client.ts")
		if page == "own" {
			entry = filepath.Join(folder, "page_entry_weft.client.ts")
		}
		if !slices.Contains(slices.Collect(maps.Values(entries)), entry) {
			t.Errorf("%s is not an entry", entry)
			continue
		}
		var got []string
		for line := range strings.Lines(string(read(t, entry))) {
			if strings.HasPrefix(line, `import "`) || strings.HasPrefix(line, "__weftLazy(") {
				got = append(got, strings.TrimSpace(line))
			}
		}
		if got := routeIDs.ReplaceAllString(strings.Join(got, "\n"), "ID"); got != want {
			t.Errorf("page %s loads\n%s\nwant\n%s", page, got, want)
		}
	}

	names := regexp.MustCompile(`Runtime\.island\("(\w+)"`)
	var registered []string
	for _, m := range names.FindAllStringSubmatch(string(read(t, filepath.Join(dir, "app/own/page_weft.client.ts"))), -1) {
		registered = append(registered, strconv.Quote(m[1]))
	}
	entry := string(read(t, filepath.Join(dir, "app/own/page_entry_weft.client.ts")))
	if len(registered) != 2 || !strings.Contains(entry, ", "+strings.Join(registered, ", ")+");") {
		t.Errorf("the module registers %v, its entry has\n%s", registered, entry)
	}

	// Data that is declared next to an island does not need its code.
	if _, err := os.Stat(filepath.Join(dir, "app/data/page_weft.client.ts")); !os.IsNotExist(err) {
		t.Errorf("a page without islands has an entry: %v", err)
	}

	// Without weft:load, the module of the page is its entry again.
	routeFile(t, dir, "app/own/page.weft", strings.Replace(files["app/own/page.weft"], ` weft:load="visible"`, "", 1))
	if RunGen([]string{dir}, &stderr) != 0 {
		t.Fatal(&stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "app/own/page_entry_weft.client.ts")); !os.IsNotExist(err) {
		t.Errorf("unused entry: %v", err)
	}
	// An ordinary component has nothing to load.
	routeFile(t, dir, "app/page.weft", page(ui, `<ui.Section weft:load="visible" />`))
	if RunGen([]string{dir}, &stderr) != 0 {
		t.Fatal(&stderr)
	}
	out, err := goCommand(t, dir, "vet", "./app")
	if err == nil || !strings.Contains(out, "page.weft:3:44: too many arguments") {
		t.Errorf("a component with weft:load: %v\n%s", err, out)
	}
}

func TestModulePath(t *testing.T) {
	for in, want := range map[string]string{
		"module example.com/app\n\ngo 1.26\n":  "example.com/app",
		"// module no\nmodule \"quoted\" // x": "quoted",
		"go 1.26\n":                            "",
	} {
		if got := modulePath([]byte(in)); got != want {
			t.Errorf("modulePath(%q) = %q, want %q", in, got, want)
		}
	}
}
