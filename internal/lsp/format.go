package lsp

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/weftwood/weftwood/compiler"
)

// format returns the edits that weft fmt would make, or nil if the file has
// errors, which the editor already shows.
func (s *server) format(path string) any {
	src, err := s.read(path)
	if err != nil {
		return nil
	}
	out, diags := compiler.Format(path, src, s.read)
	if len(diags) != 0 {
		return nil
	}
	after := string(out)
	if strings.Contains(string(src), "\r\n") { // the editor decides about line endings
		after = strings.ReplaceAll(strings.ReplaceAll(after, "\r\n", "\n"), "\n", "\r\n")
	}
	return lineEdits(string(src), after)
}

// lineEdits returns small edits that turn before into after, two versions of a
// text that differ mostly in space. The cursor and folds stay where they are.
func lineEdits(before, after string) []textEdit {
	t := newText(before)
	a, b := strings.SplitAfter(before, "\n"), strings.SplitAfter(after, "\n")
	codeA, codeB := withoutSpace(a), withoutSpace(b)
	edits := []textEdit{}
	at := 0
	replace := func(old, text string) {
		start, end := 0, 0
		for start < min(len(old), len(text)) && old[start] == text[start] {
			start++
		}
		for start > 0 && start < len(old) && !utf8.RuneStart(old[start]) {
			start--
		}
		for end < min(len(old), len(text))-start && old[len(old)-end-1] == text[len(text)-end-1] {
			end++
		}
		for end > 0 && !utf8.RuneStart(old[len(old)-end]) {
			end--
		}
		if old != text {
			edits = append(edits, textEdit{t.span(at+start, at+len(old)-end), text[start : len(text)-end]})
		}
		at += len(old)
	}
	for i, j := 0, 0; i < len(a) || j < len(b); {
		skipA, skipB := nextPair(codeA[i:], codeB[j:])
		replace(strings.Join(a[i:i+skipA], ""), strings.Join(b[j:j+skipB], ""))
		i, j = i+skipA, j+skipB
		if i < len(a) && j < len(b) {
			replace(a[i], b[j])
			i, j = i+1, j+1
		}
	}
	return edits
}

// nextPair returns how many lines to skip in a and b, as few as possible, to
// lines that are the same.
func nextPair(a, b []string) (int, int) {
	for skip := range min(200, len(a)+len(b)) {
		for i := range skip + 1 {
			if j := skip - i; i < len(a) && j < len(b) && a[i] == b[j] {
				return i, j
			}
		}
	}
	return len(a), len(b)
}

func withoutSpace(lines []string) []string {
	code := make([]string, len(lines))
	for i, line := range lines {
		code[i] = strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, line)
	}
	return code
}
