package bundle

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
)

func TestBuildResolvesEmbeddedRuntime(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.js")
	src := `import { signal, effect } from "@weftwood/runtime";
const s = signal(1); effect(() => { globalThis.out = s() * 2; });`
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Build(entry, Options{Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 || strings.Contains(string(out), "@weftwood/runtime") {
		t.Fatalf("runtime import was not bundled:\n%s", out)
	}
}

// Every page with an island loads what is left.
func TestBuildLeavesOutUnusedRuntime(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "entry.js")
	src := `import { island, start } from "@weftwood/runtime";
import { sites, text } from "@weftwood/runtime/dom";
island("A", (el) => text(sites(el).range("t1"), () => "a")); start();`
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Build(entry, Options{Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, unused := range []string{"TextEncoder", "moveBefore", "selectedOptions"} {
		if strings.Contains(string(out), unused) {
			t.Errorf("the bundle has %s, which this entry does not use:\n%s", unused, out)
		}
	}
}

func TestBuildReportsErrors(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "bad.js")
	os.WriteFile(entry, []byte(`import x from "./missing.js"; x()`), 0o644)
	if _, err := Build(entry, Options{}); err == nil {
		t.Fatal("expected an error for a missing import")
	}
}

func TestBuildAppSharesRuntimeAndHashesOutputs(t *testing.T) {
	dir := t.TempDir()
	entries := map[string]string{"first": filepath.Join(dir, "a.js"), "second-entry": filepath.Join(dir, "b.js")}
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(entries[name], []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("first", `import { island, start } from "@weftwood/runtime"; island("First", () => {}); start();`)
	write("second-entry", `import { island } from "@weftwood/runtime"; island("Second", () => {});`)
	build := func() *App {
		t.Helper()
		app, err := BuildApp(entries, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	app := build()
	if len(app.Files) != 3 || len(app.Manifest) != 2 {
		t.Fatalf("expected two entries and one shared chunk: %v, %d files", app.Manifest, len(app.Files))
	}
	var runtime string
	hashed := regexp.MustCompile(`^/assets/(chunks/)?[\w-]+-[A-Z0-9]{8}\.js$`)
	for url, js := range app.Files {
		if !hashed.MatchString(url) {
			t.Errorf("unexpected asset name %q", url)
		}
		if bytes.Contains(js, []byte("function island(")) {
			if runtime != "" {
				t.Fatal("runtime definition is duplicated")
			}
			runtime = url
		}
	}
	if !strings.HasPrefix(runtime, "/assets/chunks/") {
		t.Fatalf("runtime was not emitted as a shared chunk: %q", runtime)
	}
	for name, url := range app.Manifest {
		if !strings.HasPrefix(url, "/assets/"+name+"-") ||
			!bytes.Contains(app.Files[url], []byte(`"`+runtime+`"`)) {
			t.Errorf("entry %q at %q does not import %q", name, url, runtime)
		}
	}
	if identical := build(); !reflect.DeepEqual(app, identical) {
		t.Fatal("identical inputs changed the manifest or output files")
	}
	write("first", `import { island, start } from "@weftwood/runtime"; island("Updated", () => {}); start();`)
	updated := build()
	if updated.Manifest["first"] == app.Manifest["first"] {
		t.Fatal("changing entry content did not change its hash")
	}
	if updated.Manifest["second-entry"] != app.Manifest["second-entry"] {
		t.Fatal("unrelated entry changed URL")
	}
}

func TestBuildAppReportsErrors(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "broken.js")
	if err := os.WriteFile(entry, []byte(`import "./missing.js";`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildApp(map[string]string{"broken": entry}, Options{}); err == nil || !strings.Contains(err.Error(), "missing.js") {
		t.Fatalf("expected an error naming the missing import, got %v", err)
	}
}

func TestAppBuilderMatchesColdBuild(t *testing.T) {
	for _, minify := range []bool{false, true} {
		name := "unminified"
		if minify {
			name = "minified"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			opt := Options{WorkingDir: dir, Minify: minify}
			entries := map[string]string{"main": "main.ts", "island": "island.ts"}
			write := func(file, source string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, file), []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var builder AppBuilder
			defer builder.Close()
			compare := func() *App {
				t.Helper()
				incremental, err := builder.Rebuild(entries, opt)
				if err != nil {
					t.Fatal(err)
				}
				cold, err := BuildApp(entries, opt)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(incremental, cold) {
					t.Fatal("incremental output differs from a cold build")
				}
				return incremental
			}
			write("main.ts", `import { count } from "./count"; console.log(count);`)
			write("island.ts", `import { count } from "./count"; console.log(count * 2);`)
			write("count.ts", `export const count: number = 42;`)
			first := compare()
			initialContext := builder.context

			write("count.ts", `export const count: number = ;`)
			if _, err := builder.Rebuild(entries, opt); err == nil {
				t.Fatal("expected a TypeScript syntax error")
			}
			write("count.ts", `export const count: number = 43;`)
			updated := compare()
			if initialContext != builder.context || first.Manifest["main"] == updated.Manifest["main"] {
				t.Fatal("expected a reused context and a changed entry hash")
			}

			delete(entries, "island")
			withoutIsland := compare()
			if initialContext == builder.context || withoutIsland.Manifest["island"] != "" {
				t.Fatal("expected a replacement context with the removed entry gone")
			}
		})
	}
}

func TestBuildAppManifestContainsOnlyNamedEntries(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"main.js":  `globalThis.load = () => import("./extra.js");`,
		"extra.js": `export const extra = 1;`,
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app, err := BuildApp(map[string]string{"main": filepath.Join(dir, "main.js")}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(app.Manifest) != 1 || app.Manifest["main"] == "" || len(app.Files) != 2 {
		t.Fatalf("want one named entry and two files, got %v, %d files", app.Manifest, len(app.Files))
	}
}

func TestBuildResolvesShaderAndOmitsWhenUnused(t *testing.T) {
	dir := t.TempDir()
	shaderEntry := filepath.Join(dir, "shader.js")
	plainEntry := filepath.Join(dir, "plain.js")
	if err := os.WriteFile(shaderEntry, []byte(`import { shader } from "@weftwood/runtime/shader"; export { shader };`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plainEntry, []byte(`import { signal } from "@weftwood/runtime"; export const s = signal(1);`), 0o644); err != nil {
		t.Fatal(err)
	}
	withShader, err := Build(shaderEntry, Options{Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withShader), "@weftwood/runtime/shader") || !strings.Contains(string(withShader), "WEBGL_lose_context") {
		t.Fatalf("shader module was not bundled:\n%s", withShader)
	}
	withoutShader, err := Build(plainEntry, Options{Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"WEBGL_lose_context", "KHR_parallel_shader_compile", "u_resolution"} {
		if strings.Contains(string(withoutShader), forbidden) {
			t.Fatalf("non-shader bundle unexpectedly included %q", forbidden)
		}
	}
}

func TestBuildResolvesLateAndNavSplitsDynamically(t *testing.T) {
	dir := t.TempDir()
	lateEntry := filepath.Join(dir, "late.js")
	navEntry := filepath.Join(dir, "nav.js")
	if err := os.WriteFile(lateEntry, []byte(`import { startLate } from "@weftwood/runtime/late"; startLate();`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(navEntry, []byte(`import { startNav } from "@weftwood/runtime/nav"; startNav();`), 0o644); err != nil {
		t.Fatal(err)
	}
	app, err := BuildApp(map[string]string{"nav": navEntry, "late": lateEntry}, Options{Minify: true, WorkingDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	navCode := string(app.Files[app.Manifest["nav"]])
	if strings.Contains(navCode, "TextDecoderStream") || strings.Contains(navCode, "customElements") {
		t.Fatalf("nav entry inlined late.js instead of dynamically importing it:\n%s", navCode)
	}
	if !strings.Contains(navCode, `import("/assets/chunks/late-`) {
		t.Fatalf("nav entry did not dynamically import split late chunk:\n%s", navCode)
	}
	if strings.Contains(navCode, "autocomplete") || !strings.Contains(navCode, `import("/assets/chunks/fields-`) {
		t.Fatalf("nav entry did not dynamically import the fields chunk:\n%s", navCode)
	}
	// late.js must NOT be statically preloaded by nav!
	for _, imp := range app.StaticImports["nav"] {
		if bytes.Contains(app.Files[imp], []byte("TextDecoderStream")) || bytes.Contains(app.Files[imp], []byte("autocomplete")) {
			t.Fatalf("nav statically imports the late or fields chunk %s", imp)
		}
	}
}

// It reads what the compiler generates, so both have to agree.
func TestKeepStateOnlyChangesDevScripts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.weft")
	source := `package a

type Row struct{ ID string }

type AProps struct {
	Open bool
	Rows []Row
}

island component A(props AProps) {
	state open = props.Open
	state mine = 1
	state rows = props.Rows
	<button type="button" on:click={() => mine.set(2)} hidden={open}>{mine} {len(rows)}</button>
}
`
	out, diags := compiler.CompileAssets(path, []byte(source))
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	entry := filepath.Join(dir, "a_weft.client.ts")
	if err := os.WriteFile(entry, out.Client, 0o644); err != nil {
		t.Fatal(err)
	}
	production, err := Build(entry, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(production), "weft-dev") {
		t.Error("the production bundle contains development code")
	}
	dev, err := Build(entry, Options{KeepState: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"weft-dev-state"`, `state(__weftRoot, "open", `, `state(__weftRoot, "mine", 1)`, `state(__weftRoot, "rows", props["Rows"])`} {
		if !strings.Contains(string(dev), want) {
			t.Errorf("the development bundle does not contain %s", want)
		}
	}
}
