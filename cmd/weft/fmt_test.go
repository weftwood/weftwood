package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFormatCommand(t *testing.T) {
	dir := t.TempDir()
	const bad, good = "package a\ncomponent A() {\n  <p>a</p>\n}\n", "package a\n\ncomponent A() {\n\t<p>a</p>\n}\n"
	write := func(name, src string, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(want int, args ...string) (stdout, stderr string) {
		t.Helper()
		var out, errs bytes.Buffer
		if status := runFormat(args, &out, &errs); status != want {
			t.Fatalf("weft fmt %q: status %d, want %d\n%s%s", args, status, want, out.String(), errs.String())
		}
		return out.String(), errs.String()
	}
	is := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", path, got, err)
		}
	}

	page := write("app/(shop)/items/[id]/page.weft", bad, 0o600)
	private, _ := os.Stat(page) // Windows does not store 0600 as it is
	done := write("done.weft", good, 0o400)
	before, _ := os.Stat(done)
	var skipped []string
	for _, name := range []string{"node_modules/a.weft", "vendor/a.weft", ".git/a.weft", ".a.weft", "a.go", "a.weft.tmpl"} {
		skipped = append(skipped, write(name, bad, 0o644))
	}
	broken := write("broken.weft", "package a\n\ncomponent A() {\n<p>\n}\n", 0o644)

	if out, errs := run(1, "-check", dir); out != page+"\n" || !bytes.Contains([]byte(errs), []byte(broken+":4:1: WEFT0003")) {
		t.Errorf("-check: %q, %q", out, errs)
	}
	is(page, bad)
	if out, _ := run(1, dir); out != page+"\n" {
		t.Errorf("printed %q", out)
	}
	is(page, good)
	is(broken, "package a\n\ncomponent A() {\n<p>\n}\n")
	if info, err := os.Stat(page); err != nil || info.Mode() != private.Mode() {
		t.Errorf("mode = %v, %v, want %v", info.Mode(), err, private.Mode())
	}
	if after, _ := os.Stat(done); !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Error("a formatted file was written")
	}
	for _, path := range skipped {
		is(path, bad)
	}

	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if out, errs := run(0, "-check", dir); out+errs != "" {
		t.Errorf("-check after formatting: %q, %q", out, errs)
	}
	// A file that is named is formatted wherever it is.
	named := skipped[0]
	if out, _ := run(0, named, page); out != named+"\n" {
		t.Errorf("printed %q", out)
	}
	is(named, good)
	link := filepath.Join(dir, "link.weft")
	if err := os.Symlink(write("linked/a.weft", bad, 0o644), link); err == nil {
		run(0, link)
		if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
			t.Error("a link became a file")
		}
		is(link, good)
	}
	run(1, filepath.Join(dir, "missing"))
	run(1, skipped[4])
	run(2, "-unknown")
}
