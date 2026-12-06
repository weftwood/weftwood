package uikit

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUpdateRegistryVersion(t *testing.T) {
	dir := t.TempDir()
	r := registry{"1.0", fstest.MapFS{
		"registry/control.weft.tmpl": {Data: []byte("original control\n")},
		"registry/ui.css":            {Data: []byte("original css\n")},
	}, map[string]component{
		"input": {files: []string{"control.weft"}, deps: []string{"theme"}},
		"theme": {files: []string{"ui.css"}},
	}}
	run := func(command, name string) error {
		t.Helper()
		return r.run(command, dir, []string{name}, io.Discard)
	}
	if err := run("add", "input"); err != nil {
		t.Fatal(err)
	}

	control := filepath.Join(dir, "components/control.weft")
	if err := os.WriteFile(control, []byte("locally changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.version = "2.0"
	r.source = fstest.MapFS{
		"registry/control.weft.tmpl": {Data: []byte("new control\n")},
		"registry/ui.css":            {Data: []byte("new css\n")},
		"registry/tokens.css":        {Data: []byte("new tokens\n")},
	}
	r.items["theme"] = component{files: []string{"ui.css", "tokens.css"}}
	if err := run("update", "input"); err == nil || !strings.Contains(err.Error(), "components/control.weft") {
		t.Fatalf("update conflict = %v", err)
	}

	for name, want := range map[string]string{
		"control.weft": "locally changed\n", "ui.css": "new css\n", "tokens.css": "new tokens\n",
	} {
		got, err := os.ReadFile(filepath.Join(dir, "components", name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	state, err := readLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if state.RegistryVersion != "2.0" ||
		state.Files["components/control.weft"].RegistryVersion != "1.0" ||
		state.Files["components/control.weft"].SHA256 != digest([]byte("original control\n")) ||
		state.Files["components/ui.css"].SHA256 != digest([]byte("new css\n")) ||
		state.Files["components/tokens.css"].RegistryVersion != "2.0" {
		t.Fatalf("unexpected lock after partial update: %+v", state)
	}

	// Restore the original baseline and retry through the normal update path.
	if err := os.WriteFile(control, []byte("original control\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run("update", "input"); err != nil {
		t.Fatal(err)
	}
	var diff bytes.Buffer
	if err := r.run("diff", dir, nil, &diff); err != nil || diff.Len() != 0 {
		t.Fatalf("diff after update = %q, %v", diff.String(), err)
	}
}
