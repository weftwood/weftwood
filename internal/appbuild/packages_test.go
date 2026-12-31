package appbuild

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/assets"
)

func TestImportedStyles(t *testing.T) {
	dir := t.TempDir()
	writeWatchFile(t, dir, "map.js", `import "./map.css"; console.log("map");`)
	writeWatchFile(t, dir, "map.css", `.map { color: red }`)
	cfg := Config{Output: "webassets", JS: map[string]js{"map": {Path: "map.js"}}}

	var log bytes.Buffer
	dev := NewDevAssets(t.TempDir())
	t.Cleanup(dev.Close)
	prepare := func(want string) string {
		t.Helper()
		tree, _, err := dev.Prepare(t.Context(), dir, cfg, false, false, &log)
		if err != nil {
			t.Fatal(err, log.String())
		}
		var manifest assets.Manifest
		if err := json.Unmarshal(tree["manifest.json"], &manifest); err != nil {
			t.Fatal(err)
		}
		file := "raw/" + strings.TrimPrefix(manifest.Styles["map"], assets.Prefix)
		if string(tree[file]) != want || tree["gzip/"+strings.TrimPrefix(file, "raw/")] == nil {
			t.Fatalf("%s: %q, want %q", file, tree[file], want)
		}
		return file
	}
	first := prepare(".map{color:red}\n")
	// In weft dev, a change to a stylesheet does not count as a script change.
	writeWatchFile(t, dir, "map.css", `.map { color: blue }`)
	if second := prepare(".map{color:#00f}\n"); second == first {
		t.Error("the stylesheet kept its URL")
	}

	cfg.JS["map"] = js{Path: "map.js", Deferred: true}
	if _, _, err := prepareAssets(t.Context(), dir, cfg, &log); err == nil || !strings.Contains(err.Error(), `deferred entry "map" imports CSS`) {
		t.Errorf("deferred entry: %v", err)
	}
}

func writeWatchFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
