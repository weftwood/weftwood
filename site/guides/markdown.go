package guides

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Kind says what a Block or an Inline is.
type Kind string

const (
	Heading   Kind = "heading"
	Paragraph Kind = "paragraph"
	Code      Kind = "code"
	List      Kind = "list"
	Numbered  Kind = "numbered"
	Table     Kind = "table"

	Text   Kind = "text"
	Strong Kind = "strong"
	Em     Kind = "em"
	Link   Kind = "link"
)

// Block is a part of a guide. Which fields are set depends on Kind.
type Block struct {
	Kind  Kind
	Level int      // of a heading
	ID    string   // of a heading
	Text  []Inline // of a heading or paragraph

	Lang   string // of code
	Source string
	Tokens []Token

	Items [][]Block // of a list

	Head []Cell // of a table
	Rows [][]Cell
}

// Cell is a cell of a table.
type Cell []Inline

// Inline is a piece of text. Strong, Em and Link have more pieces inside.
type Inline struct {
	Kind Kind
	Text string
	Href string
	Kids []Inline
}

// parse reads the part of Markdown that the guides use. link gives the address
// for each link. Anything else in the source, HTML included, stays plain text.
func parse(source string, link func(string) string) []Block {
	p := parser{link: link, ids: map[string]int{}}
	return p.blocks(strings.Split(strings.TrimRight(source, "\n"), "\n"))
}

type parser struct {
	link func(string) string
	ids  map[string]int
}

func (p *parser) blocks(lines []string) []Block {
	var out []Block
	for i := 0; i < len(lines); {
		line := lines[i]
		switch marker, ordered := listMarker(line); {
		case strings.TrimSpace(line) == "":
			i++
		case strings.HasPrefix(line, "```"):
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != "```" {
				end++
			}
			lang, code := strings.TrimPrefix(line, "```"), strings.Join(lines[i+1:end], "\n")
			out = append(out, Block{Kind: Code, Lang: lang, Source: code, Tokens: Highlight(lang, code)})
			i = end + 1
		case headingLevel(line) > 0:
			level := headingLevel(line)
			text := p.inline(strings.TrimSpace(line[level:]))
			out = append(out, Block{Kind: Heading, Level: level, Text: text, ID: p.id(plain(text))})
			i++
		case strings.HasPrefix(line, "|") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "| -"):
			b := Block{Kind: Table, Head: p.row(line)}
			for i += 2; i < len(lines) && strings.HasPrefix(lines[i], "|"); i++ {
				b.Rows = append(b.Rows, p.row(lines[i]))
			}
			out = append(out, b)
		case marker > 0:
			b := Block{Kind: List}
			if ordered {
				b.Kind = Numbered
			}
			for i < len(lines) {
				marker, same := listMarker(lines[i])
				if marker == 0 || same != ordered {
					break
				}
				item := []string{lines[i][marker:]}
				for i++; i < len(lines); i++ {
					text := strings.TrimLeft(lines[i], " ")
					indent := len(lines[i]) - len(text)
					// Blank lines belong to the item if more of it follows.
					if text == "" && !(i+1 < len(lines) && strings.HasPrefix(lines[i+1], "  ")) {
						break
					}
					if text != "" && indent == 0 {
						break
					}
					item = append(item, lines[i][min(indent, marker):])
				}
				b.Items = append(b.Items, p.blocks(item))
				for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
					i++
				}
			}
			out = append(out, b)
		default:
			start := i
			for i++; i < len(lines); i++ {
				// As in CommonMark, only 1. starts a list inside a paragraph, so
				// that a line can begin with "500. ".
				marker, ordered := listMarker(lines[i])
				if strings.TrimSpace(lines[i]) == "" || marker > 0 && (!ordered || strings.HasPrefix(lines[i], "1. ")) || headingLevel(lines[i]) > 0 || strings.HasPrefix(lines[i], "```") || strings.HasPrefix(lines[i], "|") {
					break
				}
			}
			var words []string
			for _, l := range lines[start:i] {
				words = append(words, strings.TrimSpace(l))
			}
			out = append(out, Block{Kind: Paragraph, Text: p.inline(strings.Join(words, " "))})
		}
	}
	return out
}

// listMarker returns the width of a list marker with its space, or 0.
func listMarker(line string) (width int, ordered bool) {
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
		return 2, false
	}
	digits := len(line) - len(strings.TrimLeft(line, "0123456789"))
	if digits > 0 && digits < 4 && strings.HasPrefix(line[digits:], ". ") {
		return digits + 2, true
	}
	return 0, false
}

func headingLevel(line string) int {
	n := len(line) - len(strings.TrimLeft(line, "#"))
	if n > 0 && n <= 6 && strings.HasPrefix(line[n:], " ") {
		return n
	}
	return 0
}

func (p *parser) row(line string) []Cell {
	line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
	var cells []Cell
	start := 0
	for i := 0; i <= len(line); i++ {
		if i == len(line) || line[i] == '|' && (i == 0 || line[i-1] != '\\') {
			cells = append(cells, p.inline(strings.ReplaceAll(strings.TrimSpace(line[start:i]), `\|`, "|")))
			start = i + 1
		}
	}
	return cells
}

func (p *parser) inline(s string) []Inline {
	var out []Inline
	start := 0
	add := func(end, next int, in Inline) {
		if end > start {
			out = append(out, Inline{Kind: Text, Text: s[start:end]})
		}
		out = append(out, in)
		start = next
	}
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case rest[0] == '`':
			ticks := len(rest) - len(strings.TrimLeft(rest, "`"))
			if end := strings.Index(rest[ticks:], rest[:ticks]); end >= 0 {
				code := rest[ticks : ticks+end]
				if ticks > 1 {
					code = strings.TrimSpace(code)
				}
				next := i + ticks + end + ticks
				add(i, next, Inline{Kind: Code, Text: code})
				i = next
				continue
			}
		case strings.HasPrefix(rest, "**"):
			if end := closing(rest[2:], "**"); end > 0 {
				next := i + 4 + end
				add(i, next, Inline{Kind: Strong, Kids: p.inline(rest[2 : 2+end])})
				i = next
				continue
			}
		case rest[0] == '*' && len(rest) > 1 && rest[1] != ' ' && (i == 0 || !isWord(s[i-1])):
			if end := closing(rest[1:], "*"); end > 0 {
				next := i + 2 + end
				add(i, next, Inline{Kind: Em, Kids: p.inline(rest[1 : 1+end])})
				i = next
				continue
			}
		case rest[0] == '[':
			if middle := closing(rest, "]("); middle > 0 {
				if end := strings.IndexByte(rest[middle:], ')'); end > 0 {
					href := rest[middle+2 : middle+end]
					next := i + middle + end + 1
					add(i, next, Inline{Kind: Link, Href: p.link(href), Kids: p.inline(rest[1:middle])})
					i = next
					continue
				}
			}
		}
		i++
	}
	if start < len(s) {
		out = append(out, Inline{Kind: Text, Text: s[start:]})
	}
	return out
}

// closing finds mark in s, outside of code.
func closing(s, mark string) int {
	code := false
	for i := range len(s) {
		if s[i] == '`' {
			code = !code
		}
		if !code && strings.HasPrefix(s[i:], mark) {
			return i
		}
	}
	return -1
}

func isWord(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// plain is the text of a piece without its markup.
func plain(list []Inline) string {
	var b strings.Builder
	for _, in := range list {
		b.WriteString(in.Text)
		b.WriteString(plain(in.Kids))
	}
	return b.String()
}

// id makes the same anchors as GitHub, so that links in the guides work in both
// places.
func (p *parser) id(title string) string {
	id := strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			return unicode.ToLower(r)
		}
		return -1
	}, title)
	n := p.ids[id]
	p.ids[id]++
	if n > 0 {
		id += "-" + strconv.Itoa(n)
	}
	return id
}

func (b Block) String() string {
	return fmt.Sprintf("%s %q", b.Kind, plain(b.Text)+b.Source)
}
