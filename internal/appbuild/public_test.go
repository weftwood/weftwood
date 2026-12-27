package appbuild

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/assets"
)

func TestPublicBuild(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(check bool, want string) {
		t.Helper()
		var out bytes.Buffer
		err := build(t.Context(), dir, check, false, &out)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("build(check=%v) = %v, want %q\n%s", check, err, want, &out)
		}
	}
	write("weft.json", `{"output":"webassets","routes":"app","css":{"style":{"path":"app.css"}}}`)
	write("app/page.weft", "package app\ncomponent Page() { <p>Home</p> }\n")
	write("app/pricing/page.weft", "package app\ncomponent Page() { <p>Pricing</p> }\n")
	write("app/docs/[...slug]/page.weft", "package app\ncomponent Page() { <p>Docs</p> }\n")
	write("app.css", `@font-face { src: url("/fonts/a.woff2") } a { background: url(/missing.png) }`)
	run(false, "")
	before, err := os.ReadFile(filepath.Join(dir, "webassets/manifest.json"))
	if err != nil || bytes.Contains(before, []byte("public")) {
		t.Fatalf("manifest without public files: %s, %v", before, err)
	}

	write("public/fonts/a.woff2", "font")
	write("public/robots.txt", strings.Repeat("User-agent: *\n", 20))
	write("public/tiny.txt", "x")
	write("public/docs/guide.pdf", "pdf") // more specific than the page with a parameter
	write("public/.well-known/security.txt", "Contact: x")
	write("public/.env", "SECRET=1")
	write("public/.git/config", "secret")
	run(true, "out of date")
	run(false, "")
	run(true, "")

	output := filepath.Join(dir, "webassets")
	b := assets.FromFS(os.DirFS(output))
	public := b.Manifest().Public
	for _, url := range []string{"/fonts/a.woff2", "/robots.txt", "/tiny.txt", "/docs/guide.pdf", "/.well-known/security.txt"} {
		if len(public[url]) != 16 {
			t.Errorf("no hash for %s", url)
		}
		delete(public, url)
	}
	if len(public) != 0 {
		t.Errorf("unexpected public files: %v", public)
	}
	for name, want := range map[string]bool{"robots.txt": true, "tiny.txt": false, "fonts/a.woff2": false} {
		if _, err := os.Stat(filepath.Join(output, "public/gzip", name)); (err == nil) != want {
			t.Errorf("compressed %s: %v", name, err)
		}
	}
	css, err := os.ReadFile(filepath.Join(output, "raw", strings.TrimPrefix(b.URL("style"), assets.Prefix)))
	if err != nil || string(css) != `@font-face { src: url("`+b.PublicURL("/fonts/a.woff2")+`") } a { background: url(/missing.png) }` {
		t.Errorf("css = %s, %v", css, err)
	}
	embed, err := os.ReadFile(filepath.Join(output, generatedFile))
	if err != nil || !bytes.Contains(embed, []byte("all:public\n")) {
		t.Errorf("embed: %s, %v", embed, err)
	}

	// Retained builds only need the files that have a hash in their name.
	if err := retain(dir, "", 1, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	run(true, "")
	if _, err := os.Stat(filepath.Join(output, "retained/raw/public")); err == nil {
		t.Error("public files were retained")
	}

	first := b.URL("style")
	write("public/fonts/a.woff2", "new font")
	run(true, "orphaned") // the stylesheet has a new name
	run(false, "")
	if next := assets.FromFS(os.DirFS(output)); next.URL("style") == first || next.BuildID() == b.BuildID() {
		t.Error("a changed font kept the stylesheet URL or the build ID")
	}

	const component = "package x\ncomponent X() { <p>x</p> }\n"
	for name, want := range map[string]string{
		"public/pricing":      "same URL as the page",
		"public/secret.go":    "visible to everyone",
		"public/a/view.weft":  "visible to everyone",
		"public/assets/a.txt": "is for the files that weft build generates",
		"public/my file.txt":  "use only ASCII letters",
	} {
		write(name, component)
		run(false, want)
		_ = os.Remove(filepath.Join(dir, "public/a/view_weft.go"))
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../weft.json", filepath.Join(dir, "public/link.json")); err != nil {
		t.Fatal(err)
	}
	run(false, "not a regular file")
	if err := os.RemoveAll(filepath.Join(dir, "public")); err != nil {
		t.Fatal(err)
	}
	run(false, "")
	if after, err := os.ReadFile(filepath.Join(output, "manifest.json")); err != nil || !bytes.Equal(before, after) {
		t.Errorf("removing public/ left %s, %v", after, err)
	}

	write("weft.json", `{"output":"public","routes":"app"}`)
	run(false, "choose another output")
}

func TestVersionURLs(t *testing.T) {
	manifest := assets.Manifest{Public: map[string]string{"/a.svg": "h1", "/b(1).png": "h2"}}
	for in, want := range map[string]string{
		`url(/a.svg)`:                  `url(/a.svg?v=h1)`,
		`URL( '/a.svg' )`:              `URL( '/a.svg?v=h1' )`,
		`url("/a.svg#icon")`:           `url("/a.svg?v=h1#icon")`,
		`url("/b(1).png")`:             `url("/b(1).png?v=h2")`,
		`url(/a.svg),url(/a.svg)`:      `url(/a.svg?v=h1),url(/a.svg?v=h1)`,
		`url(/a.svg?v=mine)`:           `url(/a.svg?v=mine)`,
		`url(a.svg)`:                   `url(a.svg)`,
		`url(//cdn.example.com/a.svg)`: `url(//cdn.example.com/a.svg)`,
		`url(https://x.test/a.svg)`:    `url(https://x.test/a.svg)`,
		`url(/other.svg)`:              `url(/other.svg)`,
		`curl(/a.svg)`:                 `curl(/a.svg)`,
	} {
		if got := string(versionURLs([]byte(in), manifest)); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
}
