package compiler

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
