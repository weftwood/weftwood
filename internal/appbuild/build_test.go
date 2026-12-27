package appbuild

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/assets"
)

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	config := `{
		"output": "webassets",
		"js": {
			"entry": {"path":"entry.js"},
			"sort": {"path":"sort.js"},
			"lazy": {"path":"lazy.js","deferred":true}
		},
		"css": {"style": {"path":"app.css"}}
	}`
	const src = `package app

type Props struct { Start int }
island component Counter(props Props) {
	state n = props.Start
	<div>{n}</div>
}
`
	write := func(base, name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(base, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"weft.json":    config,
		"counter.weft": src,
		"entry.js":     `import "./counter_weft.client.ts"; import {shared} from "./shared.js"; console.log(shared); import("./dynamic.js");`,
		"sort.js":      `import {shared} from "./shared.js"; console.log("sort", shared);`,
		"lazy.js":      `import {shared} from "./shared.js"; console.log("lazy", shared);`,
		"dynamic.js":   `import {inner} from "./inner.js"; console.log("dynamic", inner);`,
		"shared.js":    `import {inner} from "./inner.js"; export const shared = inner + Math.random();`,
		"inner.js":     `export const inner = Math.random();`,
		"app.css":      `body { margin: 0 }`,
	} {
		write(dir, name, value)
	}
	run := func(base string, check bool, want string) {
		t.Helper()
		var out bytes.Buffer
		err := build(t.Context(), base, check, false, &out)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("build(check=%v): %v\n%s", check, err, &out)
		}
	}
	run(dir, true, "weft gen failed")
	if _, err := os.Stat(filepath.Join(dir, "counter_weft.client.ts")); !os.IsNotExist(err) {
		t.Fatalf("check wrote files: %v", err)
	}
	run(dir, false, "")
	run(dir, true, "")

	output := filepath.Join(dir, "webassets")
	read := func(file fs.FS, name string) []byte {
		t.Helper()
		data, err := fs.ReadFile(file, name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	files := os.DirFS(output)
	app := assets.FromFS(files)
	manifest := app.Manifest()
	if len(manifest.Entries) != 4 || len(manifest.Preloads) != 2 ||
		len(app.Preloads("entry")) != 2 || !slices.Equal(app.Preloads("entry", "sort"), app.Preloads("entry")) ||
		len(app.Preloads("lazy", "style")) != 0 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	for _, preload := range app.Preloads("entry") {
		if !strings.HasPrefix(preload, "/assets/chunks/chunk-") {
			t.Fatalf("preloaded a non-static chunk: %s", preload)
		}
	}
	if dynamic, _ := fs.Glob(files, "raw/chunks/dynamic-*.js"); len(dynamic) != 1 {
		t.Fatalf("missing dynamic chunk: %v", dynamic)
	}
	style := strings.TrimPrefix(app.URL("style"), assets.Prefix)
	raw := read(files, "raw/"+style)
	zipped := read(files, "gzip/"+style)
	gz, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := io.ReadAll(gz)
	if err != nil || !bytes.Equal(raw, unzipped) || string(raw) != "body { margin: 0 }" {
		t.Fatalf("asset contents: %q, %v", unzipped, err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	copy := t.TempDir()
	if err := os.CopyFS(copy, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	run(copy, true, "")
	write(dir, "counter.weft", strings.Replace(src, "{n}", "{n + 1}", 1))
	run(dir, true, "weft gen failed")
	run(dir, false, "")
	if assets.FromFS(files).URL("entry") == app.URL("entry") {
		t.Fatal("recompiling the .weft source kept the stale entry hash")
	}

	write(output, "orphan.js", "previous generation")
	run(dir, true, "orphaned")
	run(dir, false, "")
	run(dir, true, "")
	write(output, "manifest.json", "{}")
	run(dir, true, "out of date")
	run(dir, false, "")
	if err := os.Remove(filepath.Join(output, generatedFile)); err != nil {
		t.Fatal(err)
	}
	run(dir, true, "missing generated files")
	run(dir, false, "")

	write(dir, "weft.json", strings.Replace(config, "webassets", "publicassets", 1))
	run(dir, true, "orphaned generated output")
	run(dir, false, "")
	run(dir, true, "")
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("previous generated package still exists: %v", err)
	}

	if err := os.Mkdir(output, 0o755); err != nil {
		t.Fatal(err)
	}
	write(output, "user.go", "package webassets")
	write(dir, "weft.json", config)
	run(dir, false, "already in use")
	if _, err := os.Stat(filepath.Join(output, "user.go")); err != nil {
		t.Fatal(err)
	}
}

func TestCompressionTypes(t *testing.T) {
	for _, path := range []string{"image.png", "image.jpg", "image.webp", "audio.mp3", "font.woff2", "data.zip", "file.gz"} {
		if compressible(path) {
			t.Errorf("%s is already compressed", path)
		}
	}
}

func TestRouteBuild(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const layout = `package app
import "github.com/weftwood/weftwood/render"
component Layout(head render.Children) {
	<html><head>{head}</head><body><LayoutIsland Start={0}/>{children}</body></html>
}
type LayoutIslandProps struct { Start int }
island component LayoutIsland(props LayoutIslandProps) { <output>{props.Start}</output> }
`
	const page = "package app\ncomponent Page() { <p>Hello</p> }\n"
	write("weft.json", `{"output":"webassets"}`)
	write("app/page.weft", page)
	write("app/layout.weft", layout)
	write("app/[id]/page.weft", `package app
component Page(params Params) { <h1>{params.ID}</h1><PageIsland Start={1}/> }
type PageIslandProps struct { Start int }
island component PageIsland(props PageIslandProps) { <output>{props.Start}</output> }
`)
	buildApp := func(check bool) {
		t.Helper()
		var log bytes.Buffer
		if err := build(t.Context(), dir, check, false, &log); err != nil {
			t.Fatalf("build check=%v: %v\n%s", check, err, &log)
		}
	}
	buildApp(false)
	buildApp(true)
	files := os.DirFS(filepath.Join(dir, "webassets"))
	manifest := assets.FromFS(files).Manifest()
	if len(manifest.Entries) != 3 || len(manifest.Preloads) != 3 || manifest.Entries["weft-route-start"] == "" {
		t.Fatalf("layout and page need separate registration entries and one starter: %+v", manifest)
	}
	routes, err := os.ReadFile(filepath.Join(dir, "app", "routes_weft.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(routes), "Entry: \"weft-route-") != 4 {
		t.Fatalf("root layout belongs to both pages and the fallback; detail entry belongs to one page: %s", routes)
	}

	write("app/layout.weft", "package app\ncomponent Layout() { <main>{children}</main> }\n")
	write("app/[id]/page.weft", page)
	buildApp(false)
	buildApp(true)
	if manifest := assets.FromFS(files).Manifest(); len(manifest.Entries) != 0 {
		t.Fatalf("server-only routes emitted assets: %+v", manifest)
	}
	for _, name := range []string{"routes_weft.client.ts", "layout_weft.client.ts", "[id]/page_weft.client.ts"} {
		if _, err := os.Stat(filepath.Join(dir, "app", filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("obsolete route TS file %s: %v", name, err)
		}
	}
	generated, err := fs.ReadFile(files, "assets_gen.go")
	if err != nil || !strings.Contains(string(generated), "go:embed manifest.json\n") {
		t.Fatalf("asset-free Go package should embed only the manifest: %s, %v", generated, err)
	}
}
