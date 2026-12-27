package compiler

import (
	goparser "go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The code for names is valid Go, and its copied parts are where they say.
func TestReadNames(t *testing.T) {
	seen := make(map[string]bool)
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".weft") {
			return nil
		}
		names, err := ReadNames(filepath.Dir(path), os.ReadFile)
		if err != nil || seen[names.Dir] {
			return err
		}
		seen[names.Dir] = true
		for _, f := range names.Files {
			src, err := os.ReadFile(f.Path)
			if err != nil {
				return err
			}
			if f.Failed != nil {
				t.Error(f.Failed)
				continue
			}
			copied := checkCopy(t, f.Path, string(src), f.Go)
			if _, err := goparser.ParseFile(token.NewFileSet(), "", f.Go.Text, 0); err != nil {
				t.Errorf("%s: %v\n%s", f.Path, err, f.Go.Text)
			}
			for _, i := range f.Islands {
				for at := range checkCopy(t, f.Path, string(src), i.Script(-1)) {
					copied[at] = true
				}
			}
			checkWords(t, f.Path, src, copied)
		}
		return nil
	})
	if err != nil || len(seen) < 20 {
		t.Errorf("read %d packages: %v", len(seen), err)
	}
}

func checkCopy(t *testing.T, path, src string, c Copy) map[int]bool {
	t.Helper()
	copied := make(map[int]bool)
	for i := range len(c.Text) {
		at, ok := c.Source(i)
		if ok && src[at] != c.Text[i] {
			t.Fatalf("%s: %q at %d is not what is at %d", path, c.Text[i:min(i+20, len(c.Text))], i, at)
		}
		copied[at] = copied[at] || ok
	}
	return copied
}

// checkWords looks for identifiers in the Go parts of a file that are missing.
func checkWords(t *testing.T, path string, src []byte, copied map[int]bool) {
	t.Helper()
	p := newParser(path, src)
	for _, f := range p.parse().goCode {
		var sc scanner.Scanner
		file := token.NewFileSet().AddFile("", -1, len(f.text))
		sc.Init(file, []byte(f.text), nil, 0)
		for {
			pos, kind, text := sc.Scan()
			if kind == token.EOF {
				break
			}
			if at := f.at + file.Offset(pos); kind == token.IDENT && !copied[at] {
				t.Errorf("%s: %s at %d is missing", path, text, at)
			}
		}
	}
}

// Half of a call has places after its end.
func TestReadNamesOfHalfWrittenSort(t *testing.T) {
	const call = `sortBy(items, props.On, item, item.Name, "a", "b")`
	for end := range len(call) {
		src := "package app\n\nisland component A(props P) {\n\tstate items = props.Items\n\tstate sorted = " + call[:end] + "\n\t<p>{len(items)}</p>\n}\n"
		dir := t.TempDir()
		path := filepath.Join(dir, "a.weft")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadNames(dir, os.ReadFile); err != nil {
			t.Errorf("%s: %v", call[:end], err)
		}
	}
}
