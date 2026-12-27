package webtest

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// There is no layout, but the page's CSS still decides what a person sees:
// this file reads the rules that set display or visibility.

type displayRule struct {
	selector, property, value string
	important                 bool
	layer, specificity        int
}

var parsedSheets sync.Map // [32]byte to *sheet

func (w *window) displayRules(sheets [][]string) goja.Value {
	var all []displayRule
	layers := map[string]int{}
	for _, s := range sheets {
		href, text := s[0], s[1]
		if href != "" {
			res, err := w.b.sheet(href)
			if err != nil {
				continue
			}
			text = res
		}
		key := sha256.Sum256([]byte(text))
		parsed, ok := parsedSheets.Load(key)
		if !ok {
			parsed, _ = parsedSheets.LoadOrStore(key, readSheet(text))
		}
		sh := parsed.(*sheet)
		for _, name := range sh.layers {
			if _, ok := layers[name]; !ok {
				layers[name] = len(layers)
			}
		}
		for _, r := range sh.rules {
			// Rules outside every layer win.
			r.layer = len(layers) + 1<<20
			if r.layerName != "" {
				r.layer = layers[r.layerName]
			}
			all = append(all, r.displayRule)
		}
	}
	slices.SortStableFunc(all, func(a, b displayRule) int {
		return cmp.Or(cmp.Compare(a.layer, b.layer), cmp.Compare(a.specificity, b.specificity))
	})
	out := make([]any, len(all))
	for i, r := range all {
		out[i] = w.vm.NewArray(r.selector, r.property, r.value, r.important)
	}
	return w.vm.NewArray(out...)
}

// sheet returns a stylesheet's text, which rarely changes during a test.
func (b *browser) sheet(href string) (string, error) {
	if text, ok := b.sheets[href]; ok {
		return text, nil
	}
	res, err := b.subresource(href, "style")
	if err != nil {
		if !errors.Is(err, errOutside) {
			b.problem("stylesheet %v", err)
		}
		return "", err
	}
	b.sheets[href] = string(res.body)
	return b.sheets[href], nil
}

type sheetRule struct {
	displayRule
	layerName string
}

type sheet struct {
	rules  []sheetRule
	layers []string
}

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssTag     = regexp.MustCompile(`(^|[\s>+~(,])[a-zA-Z][\w-]*`)
	cssClass   = regexp.MustCompile(`\.(?:[-\w\x{80}-\x{ffff}]|\\.)+|\[[^\]]*\]|:[a-z-]+`)
	cssID      = regexp.MustCompile(`#(?:[-\w\x{80}-\x{ffff}]|\\.)+`)
	cssWhere   = regexp.MustCompile(`:where\([^()]*(?:\([^()]*\)[^()]*)*\)`)
	cssIs      = regexp.MustCompile(`:(?:is|not|has)\(`)
)

func readSheet(text string) *sheet {
	s := &sheet{}
	s.block(cssComment.ReplaceAllString(text, " "), nil, "")
	return s
}

func (s *sheet) layer(name string) {
	if !slices.Contains(s.layers, name) {
		s.layers = append(s.layers, name)
	}
}

// block reads rules and, inside a rule, declarations.
func (s *sheet) block(text string, parents []string, layer string) {
	for text != "" {
		i := cssIndex(text, ";{")
		if i < 0 {
			s.declaration(text, parents, layer)
			return
		}
		prelude := strings.TrimSpace(text[:i])
		if text[i] == ';' {
			if names, ok := strings.CutPrefix(prelude, "@layer"); ok {
				for name := range strings.SplitSeq(names, ",") {
					s.layer(joinLayer(layer, strings.TrimSpace(name)))
				}
			} else {
				s.declaration(prelude, parents, layer)
			}
			text = text[i+1:]
			continue
		}
		body := text[i+1:]
		end := cssEnd(body)
		inner := body[:end]
		text = strings.TrimPrefix(body[end:], "}")
		switch at, arg, _ := strings.Cut(prelude, " "); {
		case !strings.HasPrefix(prelude, "@"):
			s.block(inner, nest(parents, splitSelectors(prelude)), layer)
		case strings.HasPrefix(at, "@media"):
			if mediaMatches(strings.TrimPrefix(prelude, "@media")) {
				s.block(inner, parents, layer)
			}
		case at == "@layer":
			name := strings.TrimSpace(arg)
			if name == "" {
				name = "(" + strconv.Itoa(len(s.layers)) + ")"
			}
			name = joinLayer(layer, name)
			s.layer(name)
			s.block(inner, parents, name)
		case strings.HasPrefix(at, "@supports"):
			s.block(inner, parents, layer)
		}
	}
}

func joinLayer(outer, name string) string {
	if outer == "" {
		return name
	}
	return outer + "." + name
}

func (s *sheet) declaration(text string, parents []string, layer string) {
	name, value, ok := strings.Cut(text, ":")
	name = strings.ToLower(strings.TrimSpace(name))
	if !ok || name != "display" && name != "visibility" {
		return
	}
	value = strings.ToLower(strings.TrimSpace(value))
	value, important := strings.CutSuffix(value, "important")
	value = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "!"))
	for _, p := range parents {
		if strings.Contains(p, "::") {
			continue
		}
		s.rules = append(s.rules, sheetRule{displayRule{selector: p, property: name, value: value, important: important, specificity: specificity(p)}, layer})
	}
}

// nest combines the selectors of a nested rule with those around it.
func nest(parents, selectors []string) []string {
	if parents == nil {
		return selectors
	}
	around := parents[0]
	if len(parents) > 1 {
		around = ":is(" + strings.Join(parents, ",") + ")"
	}
	out := make([]string, len(selectors))
	for i, sel := range selectors {
		if strings.Contains(sel, "&") {
			// & after a type selector or before one, as in "&:hover" or ".dark &".
			out[i] = strings.ReplaceAll(sel, "&", around)
		} else {
			out[i] = around + " " + sel
		}
	}
	return out
}

func splitSelectors(s string) []string {
	var out []string
	for {
		i := cssIndex(s, ",")
		if i < 0 {
			return append(out, strings.TrimSpace(s))
		}
		out = append(out, strings.TrimSpace(s[:i]))
		s = s[i+1:]
	}
}

func specificity(selector string) int {
	s := cssWhere.ReplaceAllString(selector, "")
	s = cssIs.ReplaceAllString(s, " ")
	ids := len(cssID.FindAllString(s, -1))
	s = cssID.ReplaceAllString(s, "")
	classes := len(cssClass.FindAllString(s, -1))
	s = cssClass.ReplaceAllString(s, "")
	return ids*1_000_000 + classes*1000 + len(cssTag.FindAllString(s, -1))
}

// cssIndex finds the first of chars outside strings, escapes and brackets.
func cssIndex(s, chars string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '"' || c == '\'':
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case depth == 0 && strings.IndexByte(chars, c) >= 0:
			return i
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth = max(0, depth-1)
		}
	}
	return -1
}

// cssEnd finds the } that closes a block.
func cssEnd(s string) int {
	depth := 0
	for at := 0; ; {
		i := cssIndex(s[at:], "{}")
		if i < 0 {
			return len(s)
		}
		at += i
		if s[at] == '{' {
			depth++
		} else if depth--; depth < 0 {
			return at
		}
		at++
	}
}

// ---------- media queries ----------

// The screen is 1280 by 720 pixels with a mouse, in light mode.
const screenWidth, screenHeight = 1280, 720

func mediaMatches(query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return true
	}
	for _, q := range splitSelectors(query) {
		if mediaCondition(q) {
			return true
		}
	}
	return false
}

func mediaCondition(q string) bool {
	q = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(q), "only "))
	if rest, ok := strings.CutPrefix(q, "not "); ok {
		return !mediaCondition(rest)
	}
	if left, right, ok := cutWord(q, "or"); ok {
		return mediaCondition(left) || mediaCondition(right)
	}
	if left, right, ok := cutWord(q, "and"); ok {
		return mediaCondition(left) && mediaCondition(right)
	}
	switch q {
	case "all", "screen":
		return true
	}
	if !strings.HasPrefix(q, "(") || !strings.HasSuffix(q, ")") {
		return false
	}
	inner := strings.TrimSpace(q[1 : len(q)-1])
	if strings.HasPrefix(inner, "(") || strings.HasPrefix(inner, "not ") {
		return mediaCondition(inner)
	}
	return mediaFeature(inner)
}

// cutWord splits s around the first word outside brackets.
func cutWord(s, word string) (string, string, bool) {
	depth := 0
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 && i > 0 && strings.HasPrefix(s[i:], word) && (s[i-1] == ' ' || s[i-1] == ')') &&
			i+len(word) < len(s) && (s[i+len(word)] == ' ' || s[i+len(word)] == '(') {
			return s[:i], s[i+len(word):], true
		}
	}
	return "", "", false
}

var comparison = regexp.MustCompile(`\s*(<=|>=|<|>|=)\s*`)

func mediaFeature(f string) bool {
	if name, value, ok := strings.Cut(f, ":"); ok {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch name {
		case "min-width":
			return screenWidth >= pixels(value)
		case "max-width":
			return screenWidth <= pixels(value)
		case "min-height":
			return screenHeight >= pixels(value)
		case "max-height":
			return screenHeight <= pixels(value)
		case "width":
			return pixels(value) == screenWidth
		case "hover", "any-hover":
			return value == "hover"
		case "pointer", "any-pointer":
			return value == "fine"
		case "orientation":
			return value == "landscape"
		case "prefers-color-scheme":
			return value == "light"
		case "prefers-reduced-motion", "prefers-contrast", "prefers-reduced-transparency":
			return value == "no-preference"
		case "scripting":
			return value == "enabled"
		case "update":
			return value == "fast"
		}
		return false
	}
	ops := comparison.FindAllStringSubmatch(f, -1)
	if ops == nil {
		return f == "width" || f == "height" || f == "hover" || f == "pointer" || f == "color"
	}
	parts := comparison.Split(f, -1)
	size := func(s string) float64 {
		switch strings.TrimSpace(s) {
		case "width":
			return screenWidth
		case "height":
			return screenHeight
		}
		return pixels(s)
	}
	for i, op := range ops {
		a, b := size(parts[i]), size(parts[i+1])
		if !map[string]bool{"<=": a <= b, ">=": a >= b, "<": a < b, ">": a > b, "=": a == b}[op[1]] {
			return false
		}
	}
	return true
}

func pixels(s string) float64 {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' && r != '-' })
	if i < 0 {
		i = len(s)
	}
	n, _ := strconv.ParseFloat(s[:i], 64)
	switch s[i:] {
	case "rem", "em":
		return n * 16
	}
	return n
}
