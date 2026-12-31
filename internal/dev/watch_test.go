package dev

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/appbuild"
)

func TestClassifyAndIgnore(t *testing.T) {
	for path, want := range map[string]change{
		"weft.json": configSource, "sub/weft.json": 0, "main.go": goSource, "go.mod": goSource,
		"counter.weft": templateSource, "entry.js": scriptSource, "src/entry.ts": scriptSource,
		"app.css": styleSource, "page.html": htmlSource, "migrations/0001_a.sql": htmlSource, "counter_weft.go": 0,
		"counter_weft.client.ts": 0, "image.png": scriptSource, "notes.txt": 0,
		"public/logo.png": publicSource, "public/app.css": publicSource, "public/.well-known/security.txt": publicSource,
		"public2/a.css": styleSource, "app/public/logo.png": scriptSource, "package-lock.json": scriptSource, "tools/package-lock.json": 0,
	} {
		if got := classify(filepath.FromSlash(path)); got != want {
			t.Errorf("classify(%q) = %d, want %d", path, got, want)
		}
	}
	for path, want := range map[string]bool{
		".git/a.go": true, "sub/.git/a.js": true, "sub/node_modules/dep/index.ts": true,
		"vendor/dep/a.go": true, "webassets/raw/style.css": true, ".weft-build-012/next/a.go": true,
		"app/_weft.go": false, "webassets2/a.go": false, "sub/webassets/a.go": false,
		"public": false, "public/vendor/a.js": false, "public/.well-known/a.txt": false, "public/.env": true, "public/a/.git/b": true,
	} {
		if got := ignored(filepath.FromSlash(path), "webassets"); got != want {
			t.Errorf("ignored(%q) = %t, want %t", path, got, want)
		}
	}
}

func TestTouchesOthers(t *testing.T) {
	for _, tc := range []struct {
		dirs []string
		want bool
	}{
		{nil, false},
		{[]string{"."}, false},
		{[]string{"app"}, true},
		{[]string{".", "models"}, true}, // an island can use its types
	} {
		packages := make(map[string]bool)
		for _, dir := range tc.dirs {
			packages[dir] = true
		}
		if got := touchesOthers(appbuild.Config{}, packages); got != tc.want {
			t.Errorf("%v: got %t", tc.dirs, got)
		}
	}
}

func TestSnapshotChanges(t *testing.T) {
	dir := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"main.go", "entry.js", "view.weft", "view_weft.go",
		"view_weft.client.ts", "webassets/asset.js", "node_modules/demo/a.css", "sub/.git/a.ts"} {
		write(path, "before")
	}
	prev, err := snapshot(t.Context(), dir, "webassets", nil)
	if err != nil || len(prev) != 3 {
		t.Fatalf("first snapshot: %v, %v", prev, err)
	}
	now := time.Now().Add(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "main.go"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "view.weft")); err != nil {
		t.Fatal(err)
	}
	write("entry.js", "after!")
	// The size is the same, and the clock may not have moved since the first write.
	if err := os.Chtimes(filepath.Join(dir, "entry.js"), now, now); err != nil {
		t.Fatal(err)
	}
	write("webassets/asset.js", "ignored")
	write("app.css", "new")
	next, err := snapshot(t.Context(), dir, "webassets", prev)
	if err != nil {
		t.Fatal(err)
	}
	batch := make(edits)
	if !batch.compare(prev, next, "webassets") || len(batch) != 3 ||
		batch["entry.js"].kind != scriptSource || batch["view.weft"].kind != templateSource || !batch["view.weft"].deleted ||
		batch["app.css"].kind != styleSource || !batch["app.css"].created {
		t.Fatalf("unexpected batch: %v", batch)
	}
	var plan changes
	plan.add(batch)
	if !plan.goBuild || !plan.scripts || !plan.styles || !plan.packages["."] || plan.full {
		t.Fatalf("unexpected pipeline actions: %+v", plan)
	}

	// Modifying an existing .weft file marks weft without forcing goBuild.
	write("view.weft", "v1")
	prev, err = snapshot(t.Context(), dir, "webassets", nil)
	if err != nil {
		t.Fatal(err)
	}
	write("view.weft", "v2!")
	next, err = snapshot(t.Context(), dir, "webassets", prev)
	if err != nil {
		t.Fatal(err)
	}
	batch = make(edits)
	if !batch.compare(prev, next, "webassets") || len(batch) != 1 ||
		batch["view.weft"].kind != templateSource || batch["view.weft"].created || batch["view.weft"].deleted {
		t.Fatalf("unexpected weft edit batch: %v", batch)
	}
	plan = changes{}
	plan.add(batch)
	if !plan.weft || plan.goBuild || plan.full || !plan.packages["."] {
		t.Fatalf("expected weft-only plan, got %+v", plan)
	}
}

func TestPollDelayBacksOffForSlowScans(t *testing.T) {
	if got := pollDelay(time.Millisecond); got != pollInterval {
		t.Fatalf("fast scan delay = %v, want %v", got, pollInterval)
	}
	if got := pollDelay(24 * time.Millisecond); got != 192*time.Millisecond {
		t.Fatalf("slow scan delay = %v, want 192ms", got)
	}
}

func TestCSSChanges(t *testing.T) {
	manifest := func(version string) map[string][]byte {
		return map[string][]byte{"manifest.json": []byte(`{
			"entries": {"style":"/assets/style-` + version + `.css","page":"/assets/page-` + version + `.js"},
			"styles": {"page":"/assets/page-` + version + `.css","same":"/assets/same.css"}
		}`)}
	}
	want := []cssPair{{From: "/assets/page-A.css", To: "/assets/page-B.css"}, {From: "/assets/style-A.css", To: "/assets/style-B.css"}}
	if got := cssChanges(manifest("A"), manifest("B")); !slices.Equal(got, want) {
		t.Errorf("cssChanges = %v, want %v", got, want)
	}
}
