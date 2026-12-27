package lsp

import (
	"net/url"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// text is a document with an index of its lines. Offsets count bytes and the
// protocol's characters count UTF-16 units.
type text struct {
	src   string
	lines []int
}

func newText(src string) *text {
	t := &text{src: src, lines: []int{0}}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			t.lines = append(t.lines, i+1)
		}
	}
	return t
}

// line returns the offsets of the zero-based line, without its newline.
func (t *text) line(n int) (start, end int) {
	if n < 0 {
		return 0, 0
	}
	if n >= len(t.lines) {
		return len(t.src), len(t.src)
	}
	start, end = t.lines[n], len(t.src)
	if n+1 < len(t.lines) {
		end = t.lines[n+1] - 1
	}
	return start, end
}

func (t *text) offset(p position) int {
	start, end := t.line(p.Line)
	units := 0
	for i, r := range t.src[start:end] {
		if units >= p.Character {
			return start + i
		}
		units += utf16.RuneLen(r)
	}
	return end
}

func (t *text) position(at int) position {
	at = t.runeStart(min(max(at, 0), len(t.src)))
	n := sort.SearchInts(t.lines, at+1) - 1
	units := 0
	for _, r := range t.src[t.lines[n]:at] {
		units += utf16.RuneLen(r)
	}
	return position{n, units}
}

// runeStart moves an offset out of the middle of a character.
func (t *text) runeStart(at int) int {
	for at > 0 && at < len(t.src) && !utf8.RuneStart(t.src[at]) {
		at--
	}
	return at
}

// name returns the end of what to mark for an error at the given offset: a name,
// or else one character.
func (t *text) name(at int) (start, end int) {
	start = t.runeStart(at)
	if _, end = t.word(start); end > start {
		return start, end
	}
	_, size := utf8.DecodeRuneInString(t.src[start:])
	return start, start + size
}

func (t *text) span(start, end int) textRange {
	return textRange{t.position(start), t.position(end)}
}

// byteColumn is the offset of a one-based line and byte column.
func (t *text) byteColumn(line, column int) int {
	start, end := t.line(line - 1)
	return min(start+max(column-1, 0), end)
}

// lineColumn is the opposite of byteColumn.
func (t *text) lineColumn(at int) (line, column int) {
	line = sort.SearchInts(t.lines, at+1)
	return line, at - t.lines[line-1] + 1
}

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf
}

// word returns the bounds of the identifier that touches at.
func (t *text) word(at int) (start, end int) {
	start, end = at, at
	for start > 0 && wordByte(t.src[start-1]) {
		start--
	}
	for end < len(t.src) && wordByte(t.src[end]) {
		end++
	}
	return start, end
}

func pathOf(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		path = strings.TrimPrefix(path, "/")
	}
	return filepath.Clean(filepath.FromSlash(path)), true
}

func uriOf(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}
