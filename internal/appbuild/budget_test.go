package appbuild

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/compiler"
	notesapp "github.com/weftwood/weftwood/examples/notes/app"
	notesassets "github.com/weftwood/weftwood/examples/notes/webassets"
	streamapp "github.com/weftwood/weftwood/examples/stream/app"
	streamassets "github.com/weftwood/weftwood/examples/stream/webassets"
	galleryapp "github.com/weftwood/weftwood/examples/ui-gallery/app"
	galleryassets "github.com/weftwood/weftwood/examples/ui-gallery/webassets"
	"github.com/weftwood/weftwood/route"
	siteapp "github.com/weftwood/weftwood/site/app"
	siteassets "github.com/weftwood/weftwood/site/webassets"
)

func weighApp(t *testing.T, dir string) (Config, []page) {
	t.Helper()
	cfg, err := ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	generated, status := compiler.GenerateApp(dir, true, os.Stderr)
	if status != 0 {
		t.Fatal("weft gen failed")
	}
	tree, app, err := prepareAssets(t.Context(), dir, cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, weighPages(cfg, generated.Pages, tree, app)
}

// The computed size of a page is what a browser downloads for it.
func TestPageWeights(t *testing.T) {
	scripts := regexp.MustCompile(`(?:<script type="module"(?: async)? src|<link rel="modulepreload" href)="([^"]+)"`)
	for _, app := range []struct {
		dir     string
		assets  *assets.Build
		routes  func(route.Options) http.Handler
		scripts []string
		urls    map[string]string // for pages with parameters
	}{
		{"examples/notes", notesassets.Build, func(o route.Options) http.Handler {
			notes := notesapp.WithNotebook(notesapp.Routes(o))
			r := httptest.NewRequest("POST", "/invoices", strings.NewReader("customer=Ada&lines.0.name=Bolts&lines.0.qty=1"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			notes.ServeHTTP(httptest.NewRecorder(), r) // for the page of an invoice
			return notes
		}, nil,
			map[string]string{"/notes/[id]": "/notes/welcome", "/invoices/[id]": "/invoices/invoice-1", "/docs/[...slug]": "/docs/a/b"}},
		{"examples/stream", streamassets.Build, streamapp.Routes, nil, nil},
		{"examples/ui-gallery", galleryassets.Build, galleryapp.Routes, []string{"gallery"}, nil},
		{"site", siteassets.Build, siteapp.Routes, nil, map[string]string{"/docs/[topic]": "/docs/build"}},
	} {
		t.Run(app.dir, func(t *testing.T) {
			dir, err := filepath.Abs(filepath.Join("../..", app.dir))
			if err != nil {
				t.Fatal(err)
			}
			cfg, pages := weighApp(t, dir)
			handler := app.assets.Mount(app.routes(route.Options{Assets: app.assets, Navigation: cfg.Navigation, Scripts: app.scripts}))
			get := func(url string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", url, nil)
				if strings.HasPrefix(url, assets.Prefix) {
					r.Header.Set("Accept-Encoding", "gzip")
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != 200 {
					t.Fatalf("GET %s: %d", url, w.Code)
				}
				return w
			}
			if len(pages) == 0 {
				t.Fatal("no pages")
			}
			for _, p := range pages {
				url := p.path
				if app.urls[url] != "" {
					url = app.urls[url]
				}
				var seen []string
				size := 0
				for _, m := range scripts.FindAllStringSubmatch(get(url).Body.String(), -1) {
					if !slices.Contains(seen, m[1]) {
						seen = append(seen, m[1])
						size += get(m[1]).Body.Len()
					}
				}
				if size == 0 || size != p.size {
					t.Errorf("%s loads %d B in %v, computed %d", url, size, seen, p.size)
				}
			}
		})
	}
}

func TestBudgetConfig(t *testing.T) {
	for config, want := range map[string]string{
		`{"js": 30}`:                      "",
		`{"js": 0}`:                       "",
		`{"routes": {"/": 1.5}}`:          "",
		`{"routes": {"/": null}}`:         "",
		`{}`:                              "budget needs a limit",
		`{"js": -1}`:                      "budget.js is negative",
		`{"js": 1, "routes": {"/a": -1}}`: "the budget of /a is negative",
		`{"css": 1}`:                      `unknown field "css"`,
		`{"js": "30 kB"}`:                 "cannot unmarshal string",
	} {
		dir := t.TempDir()
		write(t, dir, "weft.json", `{"output":"webassets","budget":`+config+`}`)
		write(t, dir, "app/page.weft", "package app\ncomponent Page() { <p>Hello</p> }\n")
		_, err := ReadConfig(dir)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", config, err, want)
		}
	}
	dir := t.TempDir()
	write(t, dir, "weft.json", `{"output":"webassets","js":{"a":{"path":"a.js"}},"budget":{"routes":{"/":1}}}`)
	if _, err := ReadConfig(dir); err == nil || !strings.Contains(err.Error(), "requires file-based routes") {
		t.Errorf("routes without pages: %v", err)
	}
}

func write(t *testing.T, dir, name, data string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBudget(t *testing.T) {
	dir := t.TempDir()
	const island = `component Page() { <Big Start={1}/> }
type BigProps struct { Start int }
island component Big(props BigProps) {
	state n = props.Start
	<button on:click={() => n.update(v => v + 1)}>{n}</button>
}
`
	write(t, dir, "app/layout.weft", "package app\nimport \"github.com/weftwood/weftwood/render\"\ncomponent Layout(head render.Children) { <html><head>{head}</head><body>{children}</body></html> }\n")
	write(t, dir, "app/page.weft", "package app\ncomponent Page() { <p>Hello</p> }\n")
	write(t, dir, "app/(tools)/edit/[id]/page.weft", "package app\n"+island)
	run := func(budget string, args ...string) (int, string) {
		t.Helper()
		write(t, dir, "weft.json", `{"output":"webassets"`+budget+`}`)
		var out bytes.Buffer
		return Run(append(args, dir), &out), out.String()
	}
	expect := func(budget string, status int, want ...string) {
		t.Helper()
		for _, args := range [][]string{nil, {"-check"}} {
			got, out := run(budget, args...)
			if got != status {
				t.Errorf("%s %v: status %d, want %d\n%s", budget, args, got, status, out)
			}
			for _, text := range want {
				if !strings.Contains(out, text) {
					t.Errorf("%s %v: no %q in\n%s", budget, args, text, out)
				}
			}
		}
	}

	expect("", 0, "; heaviest page /edit/[id] loads ")
	expect(`,"budget":{"js":50}`, 0)
	expect(`,"budget":{"js":0}`, 1, "/edit/[id] loads ", "over its budget of 0 kB", "  @weftwood/runtime\n", "  app/(tools)/edit/[id]/page.weft")
	expect(`,"budget":{"js":0,"routes":{"/edit/[id]":50}}`, 0)
	expect(`,"budget":{"js":0,"routes":{"/edit/[id]":null}}`, 0)
	expect(`,"budget":{"js":50,"routes":{"/edit/[id]":0.5}}`, 1, "over its budget of 0.5 kB")
	expect(`,"budget":{"routes":{"/edit/{id}":50}}`, 1, `budget for "/edit/{id}", which is not a page; the pages are /, /edit/[id]`)
	if _, out := run(`,"budget":{"js":0}`); strings.Contains(out, "/ loads") {
		t.Errorf("the page without islands has no scripts:\n%s", out)
	}
	if _, out := run("", "-pages"); !strings.Contains(out, "    0.0 kB  /\n") || !strings.Contains(out, " kB  /edit/[id]\n") {
		t.Errorf("weft build -pages:\n%s", out)
	}

	// Only one page has scripts, so it loads every file of the build.
	run("")
	files, err := filepath.Glob(filepath.Join(dir, "webassets/gzip/*.js"))
	chunks, _ := filepath.Glob(filepath.Join(dir, "webassets/gzip/chunks/*.js"))
	size := 0
	for _, file := range append(files, chunks...) {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		size += int(info.Size())
	}
	if _, pages := weighApp(t, dir); err != nil || size == 0 || pages[1].size != size {
		t.Errorf("%s loads %d B, computed %d (%v)", pages[1].path, size, pages[1].size, err)
	}

	// An app in a subdirectory has its own pages and budget.
	write(t, dir, "inner/weft.json", `{"output":"webassets"}`)
	write(t, dir, "inner/app/page.weft", "package app\ncomponent Page() { <p>Inner</p> }\n")
	if status, out := run(`,"budget":{"routes":{"/edit/[id]":50}}`, "-pages"); status != 0 || strings.Count(out, "  /\n") != 1 || !strings.Contains(out, "  /edit/[id]\n") {
		t.Errorf("with an inner app: %d\n%s", status, out)
	}

	// Without file-based routes, eager entries count together.
	dir = t.TempDir()
	write(t, dir, "a.js", `import "./shared.js"; console.log("a")`)
	write(t, dir, "b.js", `import "./shared.js"; console.log("b")`)
	write(t, dir, "lazy.js", `console.log("lazy")`)
	write(t, dir, "shared.js", `console.log("shared")`)
	const js = `,"js":{"a":{"path":"a.js"},"b":{"path":"b.js"},"lazy":{"path":"lazy.js","deferred":true}}`
	expect(js, 0, "; a page loads ")
	expect(js+`,"budget":{"js":0.1}`, 1, "a page with all eager entries loads", "  a.js\n", "  b.js\n", "  shared.js")
	if _, out := run(js + `,"budget":{"js":0.1}`); strings.Contains(out, "lazy.js") {
		t.Errorf("a deferred entry counts:\n%s", out)
	}
}

func TestModuleNames(t *testing.T) {
	for file, want := range map[string]string{
		"app/edit/page_weft.client.ts":                      "app/edit/page.weft",
		"app/edit/page_entry_weft.client.ts":                "app/edit/page.weft",
		"ui/data_entry_weft.client.ts":                      "ui/data_entry.weft",
		"client/main.js":                                    "client/main.js",
		"weftwood:runtime.js":                               "@weftwood/runtime",
		"app/routes_nav_weft.client.ts":                     "@weftwood/runtime",
		"node_modules/chart.js/dist/chart.js":               "chart.js",
		"node_modules/@a/b/index.js":                        "@a/b",
		"../node_modules/.pnpm/x@1/node_modules/x/index.js": "x",
	} {
		if got := moduleName(file); got != want {
			t.Errorf("%s: %s, want %s", file, got, want)
		}
	}
}
