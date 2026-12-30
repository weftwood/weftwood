package ui

import (
	"math"
	"regexp"
	"strconv"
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

// WCAG 2.2 asks for 4.5:1 for text and 3:1 for the edges of controls.
func TestContrast(t *testing.T) {
	css, err := Source.ReadFile("registry/ui.css")
	if err != nil {
		t.Fatal(err)
	}
	main, _, _ := strings.Cut(string(css), "@supports not (color: light-dark(")
	number := `([\d.]+) ([\d.]+) ([\d.]+)`
	colors := map[string][2][3]float64{}
	for _, m := range regexp.MustCompile(`--ui-([\w-]+): light-dark\(oklch\(`+number+`\), oklch\(`+number+`\)\);`).FindAllStringSubmatch(main, -1) {
		var c [2][3]float64
		for i := range 6 {
			if c[i/3][i%3], err = strconv.ParseFloat(m[i+2], 64); err != nil {
				t.Fatal(err)
			}
		}
		colors[m[1]] = c
	}
	for _, pair := range []struct {
		text, on string
		least    float64
	}{
		{"foreground", "background", 7},
		{"foreground", "card", 7},
		{"foreground", "muted", 7},
		{"muted-foreground", "background", 4.5},
		{"muted-foreground", "card", 4.5},
		{"muted-foreground", "muted", 4.5},
		{"primary-foreground", "primary", 4.5},
		{"primary", "background", 4.5},
		{"primary", "card", 4.5},
		{"card", "destructive", 4.5},
		{"destructive", "background", 4.5},
		{"card", "success", 4.5},
		{"card", "warning", 4.5},
		{"input", "background", 3},
		{"input", "card", 3},
	} {
		text, ok := colors[pair.text]
		on, ok2 := colors[pair.on]
		if !ok || !ok2 {
			t.Fatalf("no color %s or %s", pair.text, pair.on)
		}
		for i, scheme := range []string{"light", "dark"} {
			a, b := luminance(text[i]), luminance(on[i])
			if got := (max(a, b) + 0.05) / (min(a, b) + 0.05); got < pair.least {
				t.Errorf("%s: %s on %s has a contrast of %.2f, want %.1f", scheme, pair.text, pair.on, got, pair.least)
			}
		}
	}
}

// luminance is the relative luminance of an oklch() color, clipped to sRGB.
func luminance(c [3]float64) float64 {
	sin, cos := math.Sincos(c[2] * math.Pi / 180)
	a, b := c[1]*cos, c[1]*sin
	l := math.Pow(c[0]+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(c[0]-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(c[0]-0.0894841775*a-1.2914855480*b, 3)
	clip := func(v float64) float64 { return min(max(v, 0), 1) }
	return 0.2126*clip(4.0767416621*l-3.3077115913*m+0.2309699292*s) +
		0.7152*clip(-1.2684380046*l+2.6097574011*m-0.3413193965*s) +
		0.0722*clip(-0.0041960863*l-0.7034186147*m+1.7076147010*s)
}
