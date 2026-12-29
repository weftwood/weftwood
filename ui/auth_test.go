package ui

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Every class that the pages of the auth recipe use has a rule in ui.css.
func TestAuthStyles(t *testing.T) {
	css, err := Source.ReadFile("registry/ui.css")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := fs.Glob(Source, "registry/auth/*.weft.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	classes := regexp.MustCompile(`class="([^"]*)"`)
	found := 0
	for _, page := range pages {
		data, err := Source.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range classes.FindAllStringSubmatch(string(data), -1) {
			for _, class := range strings.Fields(m[1]) {
				found++
				if !regexp.MustCompile(`\.` + regexp.QuoteMeta(class) + `\b`).Match(css) {
					t.Errorf("%s: ui.css has no rule for %q", page, class)
				}
			}
		}
	}
	if found == 0 {
		t.Error("no classes found")
	}
}
