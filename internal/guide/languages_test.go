package guide

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/docs"
)

// The code in the guide about languages is that of examples/languages, and the guide has
// all of each file that the reader writes. Only white space and the module path differ.
func TestLanguagesIsTheExample(t *testing.T) {
	source, err := docs.Files.ReadFile("languages.md")
	if err != nil {
		t.Fatal(err)
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	blocks := regexp.MustCompile("(?ms)^```(?:go|weft)\n(.*?)^```$").FindAllStringSubmatch(string(source), -1)
	found := make([]bool, len(blocks))
	for name, complete := range map[string]bool{
		"app/texts.go": true, "app/texts_test.go": true, "app/events.go": true, "app/lang.go": true, "app/format.go": true,
		"app/route.weft": true, "app/layout.weft": true, "app/not-found.weft": true, "app/language/route.weft": true,
		"app/[lang]/layout.weft": true, "app/[lang]/page.weft": true, "app/[lang]/events/[id]/page.weft": true,
		"main_test.go": true, "main.go": false,
	} {
		if !strings.Contains(string(source), "`"+name+"`") {
			t.Errorf("the guide does not name %s", name)
		}
		data, err := os.ReadFile(filepath.FromSlash("../../examples/languages/" + name))
		if err != nil {
			t.Fatal(err)
		}
		text := flat(strings.ReplaceAll(string(data), `"github.com/weftwood/weftwood/examples/languages/`, `"languages/`))
		rest := text
		for i, block := range blocks {
			if code := flat(block[1]); strings.Contains(text, code) {
				found[i] = true
				rest = strings.Replace(rest, code, "", 1)
			}
		}
		if complete && strings.TrimSpace(rest) != "" {
			t.Errorf("the guide does not have this part of %s:\n%s", name, rest)
		}
	}
	for i, block := range blocks {
		if !found[i] {
			t.Errorf("this code is not in the example:\n%s", block[1])
		}
	}
}
