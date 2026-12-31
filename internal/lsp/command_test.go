package lsp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
)

func TestVetLine(t *testing.T) {
	for line, want := range map[string]string{
		"vet: other/other.go:3:9: undefined: G":           "other/other.go",
		`vet.exe: other\other.go:3:9: undefined: G`:       `other\other.go`,
		`C:\app\page.weft:3:9: undefined: G`:              `C:\app\page.weft`,
		"./main.go:3:9: result of fmt.Sprint is not used": "./main.go",
		"# example.com/app/other":                         "",
	} {
		got := ""
		if m := vetLine.FindStringSubmatch(line); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%s: file %q, want %q", line, got, want)
		}
	}
}

func TestCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles an app's imports")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":         "module example.com/app\n\ngo 1.26.0\n\nrequire github.com/weftwood/weftwood v0.0.0\n\nreplace github.com/weftwood/weftwood => " + root + "\n",
		"weft.json":      "{}",
		"app/page.weft":  "package app\n\nimport \"example.com/app/ui\"\n\ncomponent Page() {\n\t<p>\n\t\t<ui.Badge Text=\"a\" />\n\t</p>\n}\n",
		"ui/badge.weft":  "package ui\n\ncomponent Badge(Text string) {\n\t<b>{Text}</b>\n}\n",
		"other/other.go": "package other\n\nfunc F() int { return 1 }\n",
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		write(name, text)
	}
	check := func(want ...string) {
		t.Helper()
		for i, line := range want {
			file, rest, _ := strings.Cut(line, ":")
			want[i] = filepath.FromSlash(file) + ":" + rest
		}
		var out, errs bytes.Buffer
		status := Check([]string{"-json", dir}, &out, &errs)
		if (status != 0) != (len(want) != 0) || errs.Len() != 0 {
			t.Errorf("status %d: %s%s", status, out.String(), errs.String())
		}
		var got []string
		for line := range strings.Lines(out.String()) {
			var d compiler.Diagnostic
			if err := json.Unmarshal([]byte(line), &d); err != nil {
				t.Fatal(err)
			}
			d.File, _ = filepath.Rel(dir, d.File)
			got = append(got, d.String())
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check()
	// The generated files do not exist, so a changed prop shows in the page.
	write("ui/badge.weft", strings.ReplaceAll(files["ui/badge.weft"], "Text", "Label"))
	check("app/page.weft:7:13: GO: unknown field Text in struct literal of type ui.BadgeProps")
	write("ui/badge.weft", strings.ReplaceAll(files["ui/badge.weft"], "string", "bool"))
	check("ui/badge.weft:4:6: GO: bool cannot be shown as text; convert it to a string or an integer, for example with strconv or fmt.Sprint")
	write("ui/badge.weft", files["ui/badge.weft"]+"component Broken() { <p></b> }\n")
	check("ui/badge.weft:6:27: WEFT0003: expected </p>, found </b>")
	write("ui/badge.weft", files["ui/badge.weft"])
	write("other/other_test.go", "package other\n\nvar _ = G()\n")
	check("other/other_test.go:3:9: GO: undefined: G")
	write("other/other_test.go", "package other\n")

	err = filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if strings.HasSuffix(path, "_weft.go") {
			t.Errorf("weft check wrote %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// Deleted pages and components leave their Go behind until the next build.
	write("app/old/page.weft", "package app\n\ncomponent Page() {\n\t{gone}\n}\n")
	write("app/old.go", "package app\n\nconst gone = \"\"\n")
	write("ui/old.weft", "package ui\n\ncomponent Old() {\n\t<i>{gone}</i>\n}\n")
	write("ui/old.go", "package ui\n\nconst gone = \"\"\n")
	var errs bytes.Buffer
	if compiler.RunGen([]string{dir}, &errs) != 0 {
		t.Fatal(errs.String())
	}
	check()
	for _, name := range []string{"app/old", "app/old.go", "ui/old.weft", "ui/old.go"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	check()
	write("other/hand_weft.go", "package other\n\nvar _ = missing\n") // not generated, so it counts
	check("other/hand_weft.go:3:9: GO: undefined: missing")

}

func TestCheckAnalyzesOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles an app's imports")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":            "module example.com/app\n\ngo 1.26.0\n\nrequire github.com/weftwood/weftwood v0.0.0\n\nreplace github.com/weftwood/weftwood => " + root + "\n",
		"weft.json":         "{}",
		"ui/badge.weft":     "package ui\n\ncomponent Badge(Text string) {\n\t<b>{Text}</b>\n}\n",
		"app/a/b/page.weft": "package app\n\ncomponent Page() {\n\t<p>b</p>\n}\n",
		"app/a/page.weft":   "package app\n\nimport \"example.com/app/ui\"\n\ncomponent Page() {\n\t<ui.Badge Text=\"a\" />\n}\n",
		"app/c/page.weft":   "package app\n\ncomponent Page() {\n\t<p>c</p>\n}\n",
		"app/page.weft":     "package app\n\ncomponent Page() {\n\t<p>home</p>\n}\n",
		// A module of its own.
		"other/go.mod":     "module example.com/other\n\ngo 1.26.0\n",
		"other/hello.weft": "package other\n\ncomponent Hello() {\n\t<p>hello</p>\n}\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var analyzed []string
	defer func(old func(string, func(string) ([]byte, error)) (*compiler.Package, error)) { analyze = old }(analyze)
	analyze = func(d string, read func(string) ([]byte, error)) (*compiler.Package, error) {
		rel, _ := filepath.Rel(dir, d)
		analyzed = append(analyzed, filepath.ToSlash(rel))
		return compiler.AnalyzePackage(d, read)
	}
	for start, want := range map[string]string{".": "app other ui", "app": "app other ui"} {
		analyzed = nil
		var out, errs bytes.Buffer
		if status := Check([]string{filepath.Join(dir, start)}, &out, &errs); status != 0 || out.Len()+errs.Len() != 0 {
			t.Fatalf("%s: status %d: %s%s", start, status, out.String(), errs.String())
		}
		slices.Sort(analyzed)
		if got := strings.Join(analyzed, " "); got != want {
			t.Errorf("%s: analyzed %s, want %s", start, got, want)
		}
	}
}
