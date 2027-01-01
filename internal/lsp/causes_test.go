package lsp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
)

// causesApp writes an app whose page imports the Go package w.
func causesApp(t *testing.T, files map[string]string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("compiles an app's imports")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, "app")
	all := map[string]string{
		"go.mod":        "module t\n\ngo 1.26.0\n\nrequire (\n\tgithub.com/weftwood/weftwood v0.0.0\n\texample.com/ext v0.0.0\n)\n\nreplace (\n\tgithub.com/weftwood/weftwood => " + root + "\n\texample.com/ext => ../ext\n)\n",
		"weft.json":     "{}",
		"app/page.weft": pageWith("t/w", "w.A()"),
		"w/w.go":        "package w\n\nfunc A() string { return missing }\n",
		"../ext/go.mod": "module example.com/ext\n\ngo 1.26.0\n",
		"../ext/e.go":   "package ext\n\nfunc A() string { return \"\" }\n",
	}
	for name, text := range files {
		all[name] = text
	}
	for name, text := range all {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if text == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func pageWith(path, expr string) string {
	return "package app\n\nimport \"" + path + "\"\n\ncomponent Page() {\n\t<p>{" + expr + "}</p>\n}\n"
}

func TestCheckShowsCauseOfBrokenImport(t *testing.T) {
	const good = "package w\n\nfunc A() string { return \"\" }\n"
	const viaV = "package w\n\nimport \"t/v\"\n\nfunc A() string { return v.B() }\n"
	both := "package app\n\nimport (\n\t\"t/v\"\n\t\"t/w\"\n)\n\ncomponent Page() {\n\t<p>{w.A()}{v.B()}</p>\n}\n"
	badge := "package ui\n\ncomponent B() {\n\t<p>{nope}</p>\n}\n"
	for _, test := range []struct {
		name  string
		start string // the directory to check
		files map[string]string
		want  []string // the start of each error
	}{
		{"direct", "", nil, []string{"w/w.go:3:26: GO: undefined: missing"}},
		{"through a correct package", "", map[string]string{"w/w.go": viaV, "v/v.go": "package v\n\nfunc B() string { return missing }\n"},
			[]string{"v/v.go:3:26: GO: undefined: missing"}},
		{"syntax error", "", map[string]string{"w/w.go": "package w\n\nfunc A() string { return ) }\n"},
			[]string{"w/w.go:3:26: GO: syntax error: unexpected )"}},
		{"syntax error through a correct package", "", map[string]string{"w/w.go": viaV, "v/v.go": "package v\n\nfunc B() string { return ) }\n"},
			[]string{"v/v.go:3:26: GO: syntax error: unexpected )"}},
		{"no package clause", "", map[string]string{"w/w.go": "func A() {}\n"}, []string{"w/w.go:1:1: GO: expected 'package'"}},
		{"only a test", "", map[string]string{"w/w.go": good, "w/w_test.go": "package w\n\nvar _ = G()\n"},
			[]string{"w/w_test.go:3:9: GO: undefined: G"}},
		{"two packages", "", map[string]string{"app/page.weft": both, "v/v.go": "package v\n\nfunc B() string { return gone }\n"},
			[]string{"v/v.go:3:26: GO: undefined: gone", "w/w.go:3:26: GO: undefined: missing"}},
		{"one cause of two imports", "", map[string]string{"app/page.weft": both, "w/w.go": viaV, "v/v.go": "package v\n\nfunc B() string { return gone }\n"},
			[]string{"v/v.go:3:26: GO: undefined: gone"}},
		{"and a .weft file with a Go error", "", map[string]string{"ui/b.weft": badge},
			[]string{"ui/b.weft:4:6: GO: undefined: nope", "w/w.go:3:26: GO: undefined: missing"}},
		{"and a .weft file that does not compile", "", map[string]string{"ui/b.weft": "package ui\n\ncomponent B() {\n\t<p></b>\n}\n"},
			[]string{"ui/b.weft:4:7: WEFT0003: "}},
		{"and a missing package", "", map[string]string{"app/page.weft": both},
			[]string{"app/page.weft:4:2: GO: could not import t/v (package t/v is not in std", "w/w.go:3:26: GO: undefined: missing"}},
		{"a .weft file through a Go package", "", map[string]string{"ui/b.weft": badge, "w/w.go": "package w\n\nimport \"t/ui\"\n\nvar _ = ui.B\n\nfunc A() string { return \"\" }\n"},
			[]string{"ui/b.weft:4:6: GO: undefined: nope"}},
		{"a .weft file outside the directory", "app", map[string]string{"app/page.weft": pageWith("t/ui", "ui.X"), "ui/x.go": "package ui\n\nconst X = \"\"\n", "ui/b.weft": badge},
			[]string{"ui/b.weft:4:6: GO: undefined: nope"}},
		{"a Go file next to a .weft file", "", map[string]string{"app/page.weft": pageWith("t/ui", "ui.X"), "ui/x.go": "package ui\n\nconst X = gone\n", "ui/b.weft": "package ui\n\ncomponent B() {\n\t<p>b</p>\n}\n"},
			[]string{"ui/x.go:3:11: GO: undefined: gone"}},
		{"the same name in a Go and a .weft file", "app", map[string]string{"app/page.weft": pageWith("t/ui", "ui.X"), "ui/x.go": "package ui\n\nconst X = \"\"\n\nfunc B() {}\n", "ui/b.weft": "package ui\n\ncomponent B() {\n\t<p>b</p>\n}\n"},
			[]string{"ui/x.go:5:6: GO: B redeclared in this block\n\tb.weft:3:11: other declaration of B"}},
		{"import cycle", "", map[string]string{"w/w.go": viaV, "v/v.go": "package v\n\nimport \"t/w\"\n\nfunc B() string { return w.A() }\n"},
			[]string{"app/page.weft:3:8: GO: could not import t/w (import cycle not allowed: t/w imports t/v imports t/w)"}},
		{"import cycle further away", "", map[string]string{
			"w/w.go": viaV, "v/v.go": "package v\n\nimport \"t/u\"\n\nfunc B() string { return u.C() }\n", "u/u.go": "package u\n\nimport \"t/v\"\n\nfunc C() string { return v.B() }\n"},
			[]string{"app/page.weft:3:8: GO: could not import t/w (import cycle not allowed: t/v imports t/u imports t/v)"}},
		{"no such package", "", map[string]string{"w/w.go": ""}, []string{"app/page.weft:3:8: GO: could not import t/w (package t/w is not in std"}},
		{"no such package further away", "", map[string]string{"w/w.go": "package w\n\nimport \"example.com/none\"\n\nfunc A() string { return none.X }\n"},
			[]string{"w/w.go:3:8: GO: no required module provides package example.com/none; to add it:\n\tgo get example.com/none"}},
		{"no such module", "", map[string]string{"app/page.weft": pageWith("example.com/none", "none.X")},
			[]string{"app/page.weft:3:8: GO: could not import example.com/none (no required module provides package"}},
		{"error in another module", "", map[string]string{"app/page.weft": pageWith("example.com/ext", "ext.A()"), "../ext/e.go": "package ext\n\nfunc A() string { return missing }\n"},
			[]string{"../ext/e.go:3:26: GO: undefined: missing"}},
		{"no Go file to blame", "", map[string]string{"w/w.go": good, "w/w.s": "nonsense\n"},
			[]string{"app/page.weft:3:8: GO: could not import t/w: it has errors"}},
		{"vet in a .weft file", "", map[string]string{"w/w.go": good, "ui/b.weft": "package ui\n\nimport \"fmt\"\n\ncomponent B() {\n\t<p>{fmt.Sprintf(\"%d\", \"x\")}</p>\n}\n"},
			[]string{"ui/b.weft:6:19: GO: fmt.Sprintf format %d has arg \"x\" of wrong type string"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := causesApp(t, test.files)
			for _, asJSON := range []bool{false, true} {
				args := []string{filepath.Join(dir, test.start)}
				if asJSON {
					args = append([]string{"-json"}, args...)
				}
				var out, errs bytes.Buffer
				if status := Check(args, &out, &errs); status != 1 || errs.Len() != 0 {
					t.Fatalf("status %d: %s%s", status, out.String(), errs.String())
				}
				if strings.Contains(out.String(), "weft-lsp-") || strings.Contains(out.String(), "weft-check-") {
					t.Errorf("names a temporary file:\n%s", out.String())
				}
				text := out.String()
				if asJSON {
					text = ""
					for line := range strings.Lines(out.String()) {
						var d compiler.Diagnostic
						if err := json.Unmarshal([]byte(line), &d); err != nil {
							t.Fatal(err)
						}
						if d.Severity != "error" || d.Code != goError && d.Code != "WEFT0003" {
							t.Errorf("%+v", d)
						}
						text += d.String() + "\n"
					}
				}
				// What does not start with a path belongs to the line before it.
				var got []string
				for line := range strings.Lines(text) {
					if strings.HasPrefix(line, "\t") && len(got) != 0 {
						got[len(got)-1] += line
						continue
					}
					got = append(got, line)
				}
				ok := len(got) == len(test.want)
				for i := 0; ok && i < len(got); i++ {
					file, rest, _ := strings.Cut(test.want[i], ":")
					ok = strings.HasPrefix(got[i], filepath.Join(dir, filepath.FromSlash(file))+":"+rest)
				}
				if !ok {
					t.Errorf("json %v: got\n%swant\n%s", asJSON, text, strings.Join(test.want, "\n"))
				}
			}
		})
	}
}

func TestEditorShowsCauseOfBrokenImport(t *testing.T) {
	dir := causesApp(t, map[string]string{
		"w/w.go": "package w\n\nimport \"t/v\"\n\nfunc A() string { return v.B() }\n",
		"v/v.go": "package v\n\nfunc B() string { return f() }\n\nfunc f(int) string { return \"\" }\n",
	})
	path := filepath.Join(dir, "app", "page.weft")
	c := start(t)
	c.open(path, pageWith("t/w", "w.A()"))
	want := "could not import t/w: it has errors: " + filepath.Join("v", "v.go") + ":3:26: not enough arguments in call to f"
	c.wait(path, func(list []diagnostic) bool { return len(list) == 1 && list[0].Message == want })

	if err := os.WriteFile(filepath.Join(dir, "v", "v.go"), []byte("package v\n\nfunc B() string { return \"\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = c.out.notify("workspace/didChangeWatchedFiles", map[string]any{})
	c.wait(path, none)
}
