//go:build weftdev

package assets

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLiveAssetManifest(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	replaceManifest := func(data string) {
		t.Helper()
		write("next.json", data)
		if err := os.Rename(filepath.Join(dir, "next.json"), filepath.Join(dir, "manifest.json")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "raw"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("raw/a.css", "a")
	write("raw/b.css", "b")
	replaceManifest(`{"entries":{"style":"/assets/a.css"}}`)
	build := FromDevDir(dir, "")
	get := func(want string) {
		t.Helper()
		url := build.URL("style")
		if url != "/assets/"+want+".css" {
			t.Fatalf("stylesheet = %q, want %s.css", url, want)
		}
		res := httptest.NewRecorder()
		build.ServeHTTP(res, httptest.NewRequest("GET", url, nil))
		if res.Code != http.StatusOK || res.Body.String() != want {
			t.Fatalf("GET %s: %d %q", url, res.Code, res.Body.String())
		}
	}
	get("a")
	replaceManifest(`{"entries":{"style":"/assets/b.css"}}`)
	get("b")
	replaceManifest("incomplete")
	get("b")
}
