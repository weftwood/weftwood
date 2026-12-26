package bundle

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fileWith(t *testing.T, app *App, pattern string) string {
	t.Helper()
	var found []string
	for url := range app.Files {
		if regexp.MustCompile("^" + pattern + "$").MatchString(url) {
			found = append(found, url)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d files match %s in %v", len(found), pattern, slices.Sorted(maps.Keys(app.Files)))
	}
	return found[0]
}

func TestPackageStylesAndFiles(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"node_modules/map/package.json":  `{"name":"map","main":"map.js"}`,
		"node_modules/map/map.js":        `import icon from "./marker@2x.png"; export const map = () => icon;`,
		"node_modules/map/marker@2x.png": "png bytes",
		"node_modules/map/map.css": `.map{background:url(marker@2x.png)}
.dot{background:url(data:image/gif;base64,R0lGODlhAQABAAAAACw=)}
.logo{background:url(/logo.png)}`,
		"node_modules/lazy/index.js": `import "./lazy.css"; export default "lazy package";`,
		"node_modules/lazy/lazy.css": `.lazy{color:red}`,
		"page.js":                    `import "map/map.css"; import { map } from "map"; console.log(map()); import("lazy").then(console.log);`,
		"plain.js":                   `console.log("plain");`,
	})
	app, err := BuildApp(map[string]string{"page": "./page.js", "plain": "./plain.js"}, Options{Minify: true, WorkingDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	style := app.Styles["page"]
	if len(app.Styles) != 1 || !regexp.MustCompile(`^/assets/page-[A-Z0-9]{8}\.css$`).MatchString(style) {
		t.Fatalf("styles: %v", app.Styles)
	}
	css := string(app.Files[style])
	marker := fileWith(t, app, `/assets/files/marker@2x-[A-Z0-9]{8}\.png`)
	for _, want := range []string{marker, ".lazy{color:red}", `/logo.png`, "data:image/gif;base64,"} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet lacks %s:\n%s", want, css)
		}
	}
	if !strings.Contains(string(app.Files[app.Manifest["page"]]), `"`+marker+`"`) {
		t.Error("script does not have the URL of the image it imports")
	}
	for url := range app.Files {
		if strings.HasPrefix(url, "/assets/chunks/") && strings.HasSuffix(url, ".css") {
			t.Errorf("%s is never loaded", url)
		}
	}
}

func TestURLAndWorkerImports(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"node_modules/pkg/package.json":    `{"name":"pkg","exports":{"./worker":"./dist/worker.mjs"}}`,
		"node_modules/pkg/dist/worker.mjs": `import { shared } from "./shared.mjs"; import wasm from "./code.wasm"; postMessage([shared, wasm]);`,
		"node_modules/pkg/dist/shared.mjs": `export const shared = "from the package";`,
		"node_modules/pkg/dist/code.wasm":  "\x00asm",
		"sum.ts":                           `import { offset } from "./offset"; onmessage = (e: MessageEvent<number>) => postMessage(e.data + offset);`,
		"offset.ts":                        `export const offset: number = 41;`,
		"data.json":                        `{"raw":true}`,
		"page.js": `import data from "./data.json?url"; import Sum from "./sum.ts?worker"; import pkg from "pkg/worker?worker&url";
console.log(data, new Sum({ name: "sum" }), pkg);`,
	})
	var builder AppBuilder
	t.Cleanup(builder.Close)
	build := func() *App {
		t.Helper()
		app, err := builder.Rebuild(map[string]string{"page": "./page.js"}, Options{Minify: true, WorkingDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	app := build()
	page := string(app.Files[app.Manifest["page"]])
	data := fileWith(t, app, `/assets/files/data-[A-Z0-9]{8}\.json`)
	sum := fileWith(t, app, `/assets/files/sum-[A-Z0-9]{8}\.js`)
	worker := fileWith(t, app, `/assets/files/worker-[A-Z0-9]{8}\.js`)
	wasm := fileWith(t, app, `/assets/files/code-[A-Z0-9]{8}\.wasm`)
	for _, want := range []string{data, sum, worker, "new Worker("} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s:\n%s", want, page)
		}
	}
	if string(app.Files[data]) != `{"raw":true}` {
		t.Errorf("?url changed the file: %s", app.Files[data])
	}
	if code := string(app.Files[worker]); !strings.Contains(code, "from the package") || !strings.Contains(code, wasm) || strings.Contains(code, "import") {
		t.Errorf("worker is not one self-contained module:\n%s", code)
	}

	// A rebuild follows edits inside a worker and forgets its old file.
	writeFiles(t, dir, map[string]string{"offset.ts": `export const offset: number = 42;`})
	app = build()
	next := fileWith(t, app, `/assets/files/sum-[A-Z0-9]{8}\.js`)
	if next == sum || !strings.Contains(string(app.Files[app.Manifest["page"]]), next) {
		t.Errorf("worker URL did not follow the edit: %s then %s", sum, next)
	}

	writeFiles(t, dir, map[string]string{"offset.ts": `export const offset = ;`})
	if _, err := builder.Rebuild(map[string]string{"page": "./page.js"}, Options{Minify: true, WorkingDir: dir}); err == nil || !strings.Contains(err.Error(), "offset.ts:1:") {
		t.Errorf("error inside a worker: %v", err)
	}
}

func TestMissingPackageHint(t *testing.T) {
	for source, want := range map[string]string{
		`import "uplot";`:                   "run npm install uplot",
		`import "leaflet/dist/leaflet.css"`: "run npm install leaflet",
		`import "@tiptap/core/x";`:          "run npm install @tiptap/core",
		`import w from "pkg/w.js?worker";`:  "run npm install pkg",
		`import "./missing.js";`:            "",
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"page.js": source})
		_, err := BuildApp(map[string]string{"page": "./page.js"}, Options{WorkingDir: dir})
		if err == nil {
			t.Errorf("%s: no error", source)
		} else if _, hint, _ := strings.Cut(err.Error(), "npm package, "); hint != want {
			t.Errorf("%s: %v", source, err)
		}
	}
}
