package uikit

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/ui"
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

func TestRouteRecipeInstallDiffUpdate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module github.com/acme/saas\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "weft.json"), []byte(`{"output":"webassets","routes":"pages"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Run("add", dir, []string{"auth"}, &out); err != nil {
		t.Fatalf("add auth: %v", err)
	}

	for _, rel := range []string{
		"components/input.weft",
		"components/button.weft",
		"components/label.weft",
		"components/card.weft",
		"components/field-error.weft",
		"components/ui.css",
		"components/LICENSE",
		"pages/auth.go",
		"pages/(auth)/login/page.weft",
		"pages/(auth)/signup/page.weft",
		"pages/(auth)/logout/page.weft",
		"pages/auth_email.go",
		"pages/(auth)/signup/confirm/page.weft",
		"pages/(auth)/forgot-password/page.weft",
		"pages/(auth)/reset-password/page.weft",
		"emails/layout.weft",
		"emails/auth.weft",
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("missing installed file %s: %v", rel, err)
		}
	}

	authGo, err := os.ReadFile(filepath.Join(dir, "pages/auth.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(authGo), "package pages\n") {
		t.Errorf("auth.go did not use configured routes package: %s", authGo)
	}
	if !strings.Contains(string(authGo), `"github.com/acme/saas/components"`) {
		t.Errorf("auth.go did not resolve components import from go.mod: %s", authGo)
	}

	authEmail, err := os.ReadFile(filepath.Join(dir, "pages/auth_email.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(authEmail), `"github.com/acme/saas/emails"`) {
		t.Errorf("auth_email.go did not resolve the emails import: %s", authEmail)
	}

	var diff bytes.Buffer
	if err := Run("diff", dir, nil, &diff); err != nil || diff.Len() != 0 {
		t.Fatalf("fresh auth install diff = %q, %v", diff.String(), err)
	}

	// Local edit to a route file is shown by diff and preserved by update.
	loginPath := filepath.Join(dir, "pages/(auth)/login/page.weft")
	orig, err := os.ReadFile(loginPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := append(orig, []byte("\n// custom login edit\n")...)
	if err := os.WriteFile(loginPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	diff.Reset()
	if err := Run("diff", dir, []string{"auth"}, &diff); err != nil {
		t.Fatalf("diff auth: %v", err)
	}
	if !strings.Contains(diff.String(), "+++ local/pages/(auth)/login/page.weft") || !strings.Contains(diff.String(), "+// custom login edit") {
		t.Errorf("unexpected diff output:\n%s", diff.String())
	}
	if err := Run("update", dir, []string{"auth"}, io.Discard); err == nil || !strings.Contains(err.Error(), "pages/(auth)/login/page.weft is locally modified") {
		t.Fatalf("update modified route file = %v, want conflict", err)
	}
	got, err := os.ReadFile(loginPath)
	if err != nil || !bytes.Equal(got, edited) {
		t.Fatalf("update overwrote locally modified login page")
	}
}

func TestInvalidRoutesConfigRejected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "weft.json"), []byte(`{"routes":"../escape"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run("add", dir, []string{"auth"}, io.Discard); err == nil {
		t.Fatal("expected invalid routes path to be rejected")
	}
}

func TestEmailRecipe(t *testing.T) {
	dir := t.TempDir()
	if err := Run("add", dir, []string{"email"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"LICENSE", "layout.weft", "button.weft", "welcome.weft"} {
		if _, err := os.Stat(filepath.Join(dir, "emails", name)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "components")); !os.IsNotExist(err) {
		t.Errorf("the email recipe touched components: %v", err)
	}
	var stderr bytes.Buffer
	if status := compiler.RunGen([]string{dir}, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("weft gen: %s", stderr.String())
	}
	var diff bytes.Buffer
	if err := Run("diff", dir, nil, &diff); err != nil || diff.Len() != 0 {
		t.Fatalf("fresh install diff = %q, %v", diff.String(), err)
	}
	if err := Run("update", dir, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// Otherwise weft fmt would make an installed file count as modified.
func TestRegistryIsFormatted(t *testing.T) {
	var names []string
	for name := range builtin.items {
		names = append(names, name)
	}
	files, err := builtin.files(names, appContext{"app", "example.com/app/components", "example.com/app/emails"})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.path, ".weft") {
			continue
		}
		out, diags := compiler.Format(file.path, file.data, nil)
		if len(diags) != 0 || !bytes.Equal(out, file.data) {
			t.Errorf("%s is not formatted %v", file.Source, diags)
		}
	}
}

// An app with the components of v0.11.0 gets those that take words in other languages.
func TestUpdateFromLastRelease(t *testing.T) {
	dir := t.TempDir()
	names := []string{"dialog", "sheet", "toast", "table", "theme-toggle", "combobox"}
	old := fstest.MapFS{}
	for _, name := range []string{"ui.css", "LICENSE", "combobox.ts"} {
		data, err := ui.Source.ReadFile("registry/" + name)
		if name == "combobox.ts" {
			data, err = os.ReadFile("testdata/v0.11.0/combobox.ts")
		}
		if err != nil {
			t.Fatal(err)
		}
		old["registry/"+name] = &fstest.MapFile{Data: data}
	}
	for _, name := range names {
		data, err := os.ReadFile("testdata/v0.11.0/" + name + ".weft.tmpl")
		if err != nil {
			t.Fatal(err)
		}
		old["registry/"+name+".weft.tmpl"] = &fstest.MapFile{Data: data}
	}
	if err := (registry{"0.11.0", old, builtin.items}).run("add", dir, names, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Run("update", dir, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	for file, prop := range map[string]string{
		"dialog.weft": "Trigger, Close string", "sheet.weft": "Side, Close string", "toast.weft": "Label, Dismiss string",
		"table.weft": "Previous, Next string", "theme-toggle.weft": "Label, Light, Dark, System string",
		"combobox.weft": "NoSuggestions, Suggestion, Suggestions, Selected string", "combobox.ts": "status.dataset",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, "components", file)); err != nil || !strings.Contains(string(got), prop) {
			t.Errorf("%s has no %s after weft update: %v", file, prop, err)
		}
	}
	var diff bytes.Buffer
	if err := Run("diff", dir, nil, &diff); err != nil || diff.Len() != 0 {
		t.Errorf("diff after update = %q, %v", diff.String(), err)
	}
	var stderr bytes.Buffer
	if status := compiler.RunGen([]string{dir}, &stderr); status != 0 {
		t.Errorf("weft gen: %s", stderr.String())
	}
}
