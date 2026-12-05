package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestBuildReportsErrors(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "bad.js")
	os.WriteFile(entry, []byte(`import x from "./missing.js"; x()`), 0o644)
	if _, err := Build(entry, Options{}); err == nil {
		t.Fatal("expected an error for a missing import")
	}
}
