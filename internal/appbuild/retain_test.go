package appbuild

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/assets"
)

type retainApp struct {
	t   *testing.T
	dir string
}

func newRetainApp(t *testing.T) retainApp {
	a := retainApp{t, t.TempDir()}
	a.write("weft.json", `{"output":"webassets",
		"js":{"main":{"path":"main.js"},"lazy":{"path":"lazy.js","deferred":true}},
		"css":{"style":{"path":"app.css"}}}`)
	a.write("shared.js", `export const shared = Math.random();`)
	a.write("main.js", `import {shared} from "./shared.js"; console.log(shared);`)
	return a
}

func (a retainApp) write(name, data string) {
	a.t.Helper()
	if err := os.WriteFile(filepath.Join(a.dir, name), []byte(data), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func (a retainApp) output() string { return filepath.Join(a.dir, "webassets") }

// release changes the app, builds it, and returns the build.
func (a retainApp) release(version string) *assets.Build {
	a.t.Helper()
	a.write("lazy.js", `import {shared} from "./shared.js"; console.log("lazy `+version+`", shared);`)
	a.write("app.css", "body { --version: "+version+" }")
	a.build(false, "")
	return assets.FromFS(os.DirFS(a.output()))
}

func (a retainApp) build(check bool, want string) {
	a.t.Helper()
	a.expect(build(a.t.Context(), a.dir, check, false, io.Discard), want)
}

func (a retainApp) retain(from string, keep int, want string) {
	a.t.Helper()
	a.expect(retain(a.dir, from, keep, io.Discard), want)
}

func (a retainApp) expect(err error, want string) {
	a.t.Helper()
	if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		a.t.Fatalf("got %v, want %q", err, want)
	}
}

func served(t *testing.T, b *assets.Build, url string) bool {
	t.Helper()
	ok := map[string]bool{}
	for _, encoding := range []string{"", "gzip"} {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.Header.Set("Accept-Encoding", encoding)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		ok[encoding] = w.Code == http.StatusOK && w.Header().Get("Content-Encoding") == encoding
	}
	if ok[""] != ok["gzip"] {
		t.Fatalf("%s: only one encoding is served: %v", url, ok)
	}
	return ok[""]
}

func TestRetain(t *testing.T) {
	a := newRetainApp(t)
	a.retain("", 3, "run weft build first")
	v1 := a.release("1")
	urls := func(b *assets.Build) []string {
		return append([]string{b.URL("lazy"), b.URL("style"), b.URL("main")}, b.Preloads("main")...)
	}
	check := func(b *assets.Build, wants map[*assets.Build]bool) {
		t.Helper()
		for old, want := range wants {
			for _, url := range []string{old.URL("lazy"), old.URL("style")} {
				if served(t, b, url) != want {
					t.Errorf("%s served = %v, want %v", url, !want, want)
				}
			}
		}
	}

	// Retaining must not look like a new build to open pages.
	a.retain("", 3, "")
	a.build(true, "")
	if again := assets.FromFS(os.DirFS(a.output())); again.BuildID() != v1.BuildID() {
		t.Error("retaining changed the build ID")
	}
	a.retain("", 3, "") // the same build again
	if r, err := readRetained(a.output()); err != nil || len(r.builds) != 1 || r.builds[0].ID != v1.BuildID() {
		t.Fatalf("retained %+v, %v", r.builds, err)
	}

	v2 := a.release("2")
	a.build(true, "")
	for _, url := range slices.Concat(urls(v1), urls(v2)) {
		if !served(t, v2, url) {
			t.Errorf("%s is not served", url)
		}
	}
	a.retain("", 2, "")
	v3 := a.release("3")
	check(v3, map[*assets.Build]bool{v1: true, v2: true, v3: true})
	a.retain("", 2, "")
	v4 := a.release("4")
	check(v4, map[*assets.Build]bool{v1: false, v2: true, v3: true, v4: true})
	// Files shared with a pruned build stay.
	for _, url := range v1.Preloads("main") {
		if !served(t, v4, url) {
			t.Errorf("shared chunk %s was pruned", url)
		}
	}

	// Damage is reported or repaired, never silently served.
	extra := filepath.Join(a.output(), "retained", "raw", "extra.js")
	if err := os.WriteFile(extra, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.build(true, "orphaned")
	a.build(false, "")
	a.build(true, "")
	lost := filepath.Join(a.output(), "retained", "raw", strings.TrimPrefix(v3.URL("lazy"), assets.Prefix))
	if err := os.Remove(lost); err != nil {
		t.Fatal(err)
	}
	a.build(false, "weft retain -keep 0")

	// -keep 0 must work on a damaged tree, as the message promises.
	a.retain("", 0, "")
	a.build(true, "")
	if _, err := os.Stat(filepath.Join(a.output(), "retained")); !os.IsNotExist(err) {
		t.Errorf("retained files remain: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(a.output(), generatedFile))
	if err != nil || bytes.Contains(source, []byte("retained")) {
		t.Errorf("generated source still embeds retained files: %v", err)
	}
}

// A CI job builds a new commit and takes the live files from a checkout of the
// deployed one, without committing anything back.
func TestRetainFrom(t *testing.T) {
	a := newRetainApp(t)
	live := func() string {
		dir := filepath.Join(t.TempDir(), "live")
		if err := os.CopyFS(dir, os.DirFS(a.output())); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	v1 := a.release("1")
	first := live()
	v2 := a.release("2")
	a.retain(first, 3, "")
	second := live()
	a.retain("", 0, "") // a fresh checkout has no retained files
	a.release("3")
	a.retain(second, 3, "")
	v3 := assets.FromFS(os.DirFS(a.output()))
	for _, old := range []*assets.Build{v1, v2, v3} {
		if !served(t, v3, old.URL("lazy")) {
			t.Errorf("%s is not served", old.URL("lazy"))
		}
	}
	a.retain(t.TempDir(), 3, "no weft build output")
}

func TestRetainRejectsBadIndex(t *testing.T) {
	a := newRetainApp(t)
	a.release("1")
	a.retain("", 3, "")
	index := filepath.Join(a.output(), "retained", "builds.json")
	for _, name := range []string{"../../../secret", "/etc/hosts", "a/../../b", ""} {
		if err := os.WriteFile(index, []byte(`{"builds":[{"id":"x","files":["`+name+`"]}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		a.build(false, "invalid file")
	}
	if err := os.WriteFile(index, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.build(false, "builds.json")
}

func TestRunRetainUsage(t *testing.T) {
	for _, args := range [][]string{{"a", "b"}, {"-keep", "-1"}, {"-nope"}} {
		if code := RunRetain(args, io.Discard); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code := RunRetain([]string{t.TempDir()}, io.Discard); code != 1 {
		t.Error("missing weft.json was accepted")
	}
}

// weft dev rewrites the output package on every edit.
func TestDevKeepsRetained(t *testing.T) {
	a := newRetainApp(t)
	v1 := a.release("1")
	a.retain("", 3, "")
	a.write("app.css", "body { color: red }")
	cfg, err := ReadConfig(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	dev := NewDevAssets(t.TempDir())
	defer dev.Close()
	tree, _, err := dev.Prepare(t.Context(), a.dir, cfg, true, true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := PublishAssets(a.dir, cfg, tree); err != nil {
		t.Fatal(err)
	}
	if b := assets.FromFS(os.DirFS(a.output())); b.URL("style") == v1.URL("style") || !served(t, b, v1.URL("style")) {
		t.Error("a dev build lost the retained files")
	}
	a.build(true, "")
}
