package ui

import (
	"regexp"
	"strings"
	"testing"
)

// The colors for browsers without light-dark() repeat the main ones.
func TestFallbackColors(t *testing.T) {
	css, err := Source.ReadFile("registry/ui.css")
	if err != nil {
		t.Fatal(err)
	}
	main, fallback, _ := strings.Cut(string(css), "@supports not (color: light-dark(")
	fallback, _, _ = strings.Cut(fallback, "@theme")
	light, dark, _ := strings.Cut(fallback, `[data-theme="dark"]`)
	dark, system, _ := strings.Cut(dark, "@media (prefers-color-scheme: dark)")

	tokens := regexp.MustCompile(`(--ui-[\w-]+): light-dark\((oklch\([^)]*\)), (oklch\([^)]*\))\);`).FindAllStringSubmatch(main, -1)
	if len(tokens) == 0 || len(tokens) != strings.Count(main, ": light-dark(") {
		t.Fatalf("read %d of %d light-dark() colors", len(tokens), strings.Count(main, ": light-dark("))
	}
	for _, block := range []struct {
		name, css string
		value     int
	}{{"light", light, 2}, {"dark", dark, 3}, {"system dark", system, 3}} {
		if got := strings.Count(block.css, "--ui-"); got != len(tokens) {
			t.Errorf("%s fallback has %d colors, want %d", block.name, got, len(tokens))
		}
		for _, token := range tokens {
			if want := token[1] + ": " + token[block.value] + ";"; !strings.Contains(block.css, want) {
				t.Errorf("%s fallback is missing %s", block.name, want)
			}
		}
	}
}
