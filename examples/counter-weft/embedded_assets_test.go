//go:build !weftdev

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/weftwood/weftwood/examples/counter-weft/webassets"
)

func TestEmbeddedAssetsIgnoreDevEnvironment(t *testing.T) {
	if want := os.Getenv("WEFT_TEST_EMBEDDED_URL"); want != "" {
		if got := webassets.Build.URL("style"); got != want {
			t.Fatalf("loaded a disk manifest: style URL %q, want %q", got, want)
		}
		for url, status := range map[string]int{want: 200, "/assets/poison.css": 404} {
			res := httptest.NewRecorder()
			webassets.Build.ServeHTTP(res, httptest.NewRequest(http.MethodGet, url, nil))
			if res.Code != status || res.Body.String() == "poison" {
				t.Fatalf("asset %q was not served from the embed: %d", url, res.Code)
			}
		}
		res := httptest.NewRecorder()
		newHandler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/__weft/events", nil))
		if res.Code != http.StatusNotFound {
			t.Fatalf("production app exposed a dev route: %d", res.Code)
		}
		return
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "raw"), 0o755); err != nil {
		t.Fatal(err)
	}
	url := webassets.Build.URL("style")
	for file, data := range map[string]string{
		"manifest.json":             `{"entries":{"style":"/assets/poison.css"}}`,
		"raw/poison.css":            "poison",
		"raw/" + filepath.Base(url): "poison",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	test, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), test, "-test.run=^TestEmbeddedAssetsIgnoreDevEnvironment$")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "WEFT_DEV_ASSETS="+dir, "WEFT_DEV_MANIFEST=manifest.json", "WEFT_TEST_EMBEDDED_URL="+url)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("embedded build with dev environment: %v\n%s", err, output)
	}
}
