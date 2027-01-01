package lsp

import (
	"bytes"
	"flag"
	"fmt"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/tsc"
)

var everyName = flag.Bool("every-name", false, "rename every name of the examples and the site, and build them each time")

// TestRenameEveryName gives each name in the .weft files of an app another one,
// builds the app, and renames it back. It takes minutes, so it needs a flag:
//
//	go test ./internal/lsp -run TestRenameEveryName -every-name -v
//
// A part of it always runs, for the smallest app.
func TestRenameEveryName(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app many times")
	}
	for _, app := range []string{
		"examples/hello-weft", "examples/counter-weft", "examples/workbench", "examples/auth", "examples/notes", "examples/shader",
		"examples/stream", "examples/ui-gallery", "examples/libraries", "examples/languages", "site", "benchmarks/weft",
		"compiler/testdata/fields", "compiler/testdata/islands",
	} {
		if !*everyName && app != "examples/hello-weft" {
			continue
		}
		t.Run(strings.ReplaceAll(app, "/", "-"), func(t *testing.T) {
			t.Parallel()
			renameAll(t, app)
		})
	}
}

type anyName struct {
	path, name, kind string
	at               int
}

func renameAll(t *testing.T, app string) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	copyRepository(t, root)
	dir := filepath.Join(root, filepath.FromSlash(app))
	original := readTree(t, dir)
	m := newModule(moduleRoot(dir))
	load := func() {
		t.Helper()
		if err := m.load(func(string) ([]byte, error) { return nil, errNotOpen }, filepath.Join(dir, "x")); err != nil {
			t.Fatal(err)
		}
	}
	load()
	build := func(args ...string) error {
		cmd := goCommand(dir, args...)
		cmd.Env = append(os.Environ(), "GOFLAGS=-trimpath -p=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("go %s: %w\n%s", args[0], err, out)
		}
		return nil
	}
	generate := func() error {
		var errs bytes.Buffer
		if compiler.RunGen([]string{dir}, &errs) != 0 {
			return fmt.Errorf("weft gen: %s", errs.String())
		}
		return nil
	}
	scripts := func() string {
		binary, err := tsc.Installed()
		if err != nil || binary == "" || !wantsTypeScript(dir) {
			return ""
		}
		var packages []*compiler.Package
		if err := eachPackage(dir, readDisk, nil, func(pkg *compiler.Package) error {
			if hasScripts(pkg) {
				packages = append(packages, pkg)
			}
			return nil
		}); err != nil || len(packages) == 0 {
			return ""
		}
		list, err := scriptErrors(binary, packages, readDisk)
		if err != nil {
			return err.Error()
		}
		var text strings.Builder
		for _, d := range list {
			fmt.Fprintln(&text, d.File, d.Line, d.Code)
		}
		return text.String()
	}
	packages := "./..."
	if app == "examples/libraries" {
		packages = "./app" // its assets need npm
	}
	if err := build("build", "-o", os.DevNull, packages); err != nil {
		t.Fatal(err)
	}
	scriptsBefore := scripts()
	if binary, err := tsc.Installed(); wantsTypeScript(dir) && (err != nil || binary == "") {
		t.Log("TypeScript is not installed, so scripts are not checked")
	}

	names := allNames(m, dir)
	renamed, refused := make(map[string]int), make(map[string]int)
	failed := 0
	quoted := regexp.MustCompile(`\S+:\d+|` + "`[^`]*`" + `|"[^"]*"`)
	for _, n := range names {
		load()
		label := fmt.Sprintf("%s %s in %s", n.kind, n.name, strings.TrimPrefix(n.path, root))
		other := "fresh" + strings.ToUpper(n.name[:1]) + n.name[1:]
		if token.IsExported(n.name) {
			other = "Fresh" + n.name
		}
		edits, err := m.rename(n.path, n.at, other)
		if err != nil {
			reason := strings.ReplaceAll(quoted.ReplaceAllString(err.Error(), "…"), n.name, "NAME")
			refused[n.kind+": "+reason]++
			t.Logf("refused %s: %v", label, err)
			continue
		}
		problem := func() error {
			code := false
			tests := false // that a missed use would break
			for path, src := range original {
				tests = tests || strings.HasSuffix(path, "_test.go") && hasWord(src, n.name)
			}
			for path, list := range edits {
				src, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if err := os.WriteFile(path, []byte(apply(string(src), list)), 0o644); err != nil {
					return err
				}
				code = code || strings.HasSuffix(path, ".weft")
			}
			if err := generate(); err != nil {
				return err
			}
			if err := build("build", "-o", os.DevNull, packages); err != nil {
				return err
			}
			if tests {
				if err := build("vet", packages); err != nil {
					return err
				}
			}
			if code && n.kind != "component" {
				if after := scripts(); after != scriptsBefore {
					return fmt.Errorf("TypeScript: %s", after)
				}
			}
			at := n.at
			for _, e := range edits[n.path] {
				if e.start < n.at {
					at += len(e.text) - (e.end - e.start)
				}
			}
			load()
			back, err := m.rename(n.path, at, n.name)
			if err != nil {
				return fmt.Errorf("rename back: %w", err)
			}
			for path, list := range back {
				src, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if err := os.WriteFile(path, []byte(apply(string(src), list)), 0o644); err != nil {
					return err
				}
			}
			if err := generate(); err != nil {
				return err
			}
			now := readTree(t, dir)
			for path, text := range now {
				if original[path] != text {
					return fmt.Errorf("%s is not as it was", path)
				}
			}
			if len(now) != len(original) {
				return fmt.Errorf("%d files became %d", len(original), len(now))
			}
			return nil
		}()
		if problem == nil {
			renamed[n.kind]++
			continue
		}
		failed++
		t.Errorf("%s: %v", label, problem)
		for path, text := range original {
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var report strings.Builder
	for _, kind := range slices.Sorted(maps.Keys(renamed)) {
		fmt.Fprintf(&report, "\n  renamed %d × %s", renamed[kind], kind)
	}
	for _, reason := range slices.Sorted(maps.Keys(refused)) {
		fmt.Fprintf(&report, "\n  refused %d × %s", refused[reason], reason)
	}
	t.Logf("SUMMARY %s: %d names, %d failed%s", app, len(names), failed, report.String())
}

// allNames lists what the .weft files under dir declare.
func allNames(m *module, dir string) []anyName {
	var list []anyName
	seen := make(map[string]bool)
	for _, p := range m.packages {
		if p.dir != dir && !strings.HasPrefix(p.dir, dir+string(filepath.Separator)) {
			continue
		}
		m.need([]*goPackage{p})
		u := m.unit(p, unitFull)
		for _, f := range p.files {
			if f.names == nil || f.syntax == nil {
				continue
			}
			kinds := make(map[int]string)
			for _, c := range compiler.Components(f.path, []byte(f.src)) {
				kinds[c.Name.At] = "component"
				for _, param := range c.Params {
					kinds[param.Name.At] = "prop"
				}
				for _, s := range c.States {
					kinds[s.Name.At] = "state"
				}
			}
			for id := range u.info.Defs {
				at, ok := m.source(f, id)
				if m.fset.File(id.Pos()) != m.fset.File(f.syntax.Pos()) || !ok || id == f.syntax.Name || id.Name == "_" {
					continue
				}
				n := anyName{f.path, f.short(id.Name), kinds[at], at}
				if n.kind == "" {
					n.kind = "Go name"
				}
				if key := fmt.Sprint(f.path, at); !seen[key] {
					seen[key] = true
					list = append(list, n)
				}
			}
		}
	}
	slices.SortFunc(list, func(a, b anyName) int {
		if a.path != b.path {
			return strings.Compare(a.path, b.path)
		}
		return a.at - b.at
	})
	return list
}

func copyRepository(t *testing.T, to string) {
	t.Helper()
	from, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		rel, _ := filepath.Rel(from, path)
		if entry.IsDir() {
			if name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
