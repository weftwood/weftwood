package guide

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/docs"
)

// The code in the tutorial is that of examples/reading-list, and the files that
// the reader writes are in it from the first line to the last.
func TestTutorialIsTheExample(t *testing.T) {
	source, err := docs.Files.ReadFile("tutorial.md")
	if err != nil {
		t.Fatal(err)
	}
	root := "../../examples/reading-list/"
	files := map[string]string{}
	for _, name := range []string{
		"migrations/0001_books.sql", "app/db.go", "app/books.go", "app/page.weft", "app/books/[id]/page.weft",
		"components/book-list.weft", "main_test.go", "main.go", "app/layout.weft",
	} {
		text, err := os.ReadFile(filepath.FromSlash(root + name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(text)
	}
	flat := func(s string) string {
		return regexp.MustCompile(`(?m)^\t+`).ReplaceAllString(strings.TrimSpace(s), "")
	}
	complete := map[string]bool{"main.go": true, "app/layout.weft": true} // the tutorial changes parts of these
	for _, m := range regexp.MustCompile("(?ms)^```(go|weft|sql)\n(.*?)^```$").FindAllStringSubmatch(string(source), -1) {
		code, found := m[2], false
		for name, text := range files {
			found = found || strings.Contains(flat(text), flat(code))
			complete[name] = complete[name] || text == code
		}
		// The list is a plain component before it is an island.
		if !found && !strings.Contains(code, "\ncomponent BookList(Books []BookItem)") {
			t.Errorf("this code is not in the example:\n%s", code)
		}
	}
	for name := range files {
		if !complete[name] {
			t.Errorf("the tutorial does not have all of %s", name)
		}
	}
}
