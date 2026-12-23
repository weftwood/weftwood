package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUICommands(t *testing.T) {
	dir := t.TempDir()
	var out, stderr bytes.Buffer
	run := func(command string, want int, names ...string) string {
		t.Helper()
		out.Reset()
		stderr.Reset()
		args := append([]string{"-dir", dir}, names...)
		if status := runUI(command, args, &out, &stderr); status != want {
			t.Fatalf("weft %s %v = %d, want %d\n%s", command, names, status, want, stderr.String())
		}
		return out.String() + stderr.String()
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	run("add", 2)
	run("add", 1, "input", "unknown")
	if _, err := os.Stat(filepath.Join(dir, "components")); !os.IsNotExist(err) {
		t.Fatalf("invalid add created components: %v", err)
	}
	run("add", 0, "input", "textarea")
	for _, name := range []string{"input.weft", "textarea.weft", "field-error.weft", "ui.css", "LICENSE"} {
		read("components/" + name)
	}
	lock := read("weft-ui.lock.json")
	for _, field := range []string{`"registryVersion":`, `"sha256":`, `"license": "MIT"`, `"source": "github.com/weftwood/weftwood/ui/registry/input.weft.tmpl"`} {
		if !bytes.Contains(lock, []byte(field)) {
			t.Errorf("lock missing %s", field)
		}
	}
	if diff := run("diff", 0); diff != "" {
		t.Fatalf("fresh installation diff: %s", diff)
	}

	path := filepath.Join(dir, "components", "input.weft")
	edited := append(read("components/input.weft"), []byte("\n// My customization\n")...)
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if diff := run("diff", 0, "input"); !strings.Contains(diff, "+++ local/components/input.weft") ||
		!strings.Contains(diff, "+// My customization\n") || strings.Contains(diff, "textarea.weft") {
		t.Errorf("input diff: %s", diff)
	}
	if result := run("update", 1, "input"); !strings.Contains(result, "components/input.weft is locally modified") {
		t.Errorf("update result: %s", result)
	}
	run("add", 0, "input")
	if !bytes.Equal(read("components/input.weft"), edited) || !bytes.Equal(read("weft-ui.lock.json"), lock) {
		t.Fatal("commands overwrote a local edit or changed its recorded baseline")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if diff := run("diff", 0); !strings.Contains(diff, "+++ /dev/null") || !strings.Contains(diff, "-component Input") {
		t.Errorf("removed file diff: %s", diff)
	}
	run("update", 1)
	run("update", 1, "button")
}

func TestUIAddCollision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "components")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	button := filepath.Join(path, "button.weft")
	if err := os.WriteFile(button, []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := runUI("add", []string{"-dir", dir, "label", "button"}, &stdout, &stderr); status != 1 {
		t.Fatalf("add collision returned %d: %s", status, stderr.String())
	}
	got, err := os.ReadFile(button)
	if err != nil || string(got) != "custom" {
		t.Fatalf("local button changed: %q, %v", got, err)
	}
	for _, missing := range []string{"components/label.weft", "components/ui.css", "weft-ui.lock.json"} {
		if _, err := os.Stat(filepath.Join(dir, missing)); !os.IsNotExist(err) {
			t.Errorf("%s created despite a conflict: %v", missing, err)
		}
	}
}

func TestUIAddAuth(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if status := runUI("add", []string{"-dir", dir, "auth"}, &stdout, &stderr); status != 0 {
		t.Fatalf("add auth returned %d: %s", status, stderr.String())
	}
	for _, rel := range []string{
		"components/input.weft",
		"components/button.weft",
		"components/label.weft",
		"components/card.weft",
		"components/field-error.weft",
		"app/auth.go",
		"app/(auth)/login/page.weft",
		"app/(auth)/signup/page.weft",
		"app/(auth)/logout/page.weft",
		"app/auth_email.go",
		"app/(auth)/signup/confirm/page.weft",
		"app/(auth)/forgot-password/page.weft",
		"app/(auth)/reset-password/page.weft",
		"emails/auth.weft",
		"weft-ui.lock.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
}
