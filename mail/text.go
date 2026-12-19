package mail

import (
	"strconv"
	"strings"
	"unicode"
)

var (
	paragraphs = words("blockquote dl h1 h2 h3 h4 h5 h6 ol p pre table ul")
	lines      = words("address article aside body caption center dd details div dt fieldset figcaption figure footer header hgroup li main menu nav section summary tbody tfoot thead tr")
)

// textWriter lays out the plain text alternative. Breaks and spaces stay
// pending until the next visible character, so none of them trail.
type textWriter struct {
	out    strings.Builder
	breaks int
	space  bool
	pre    bool
	indent string
	marker string // replaces indent on the next line
	start  int    // offset of the first character since it was set to -1
	cells  bool   // inside a data table, where a row is one line
}

func plainText(n *node) string {
	var w textWriter
	w.nodes(n.children)
	lines := strings.Split(w.out.String(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func (w *textWriter) nodes(nodes []*node) {
	for _, n := range nodes {
		w.node(n)
	}
}

func (w *textWriter) block(breaks int) {
	w.breaks = max(w.breaks, breaks)
	w.space = false
}

// write adds visible text that must stay in one piece.
func (w *textWriter) write(s string) {
	if w.out.Len() == 0 || w.breaks > 0 {
		if w.out.Len() > 0 {
			w.out.WriteString(strings.Repeat("\n", w.breaks))
		}
		if w.marker != "" {
			w.out.WriteString(w.marker)
		} else {
			w.out.WriteString(w.indent)
		}
		w.marker = ""
	} else if w.space {
		w.out.WriteByte(' ')
	}
	w.breaks, w.space = 0, false
	if w.start < 0 {
		w.start = w.out.Len()
	}
	w.out.WriteString(s)
}

func (w *textWriter) text(s string) {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if w.pre {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		for i, line := range strings.Split(s, "\n") {
			if i > 0 {
				w.breaks++
			}
			if line = printable(line); line != "" {
				w.write(line)
			}
		}
		return
	}
	word := -1
	flush := func(end int) {
		if word >= 0 {
			if visible := printable(s[word:end]); visible != "" {
				w.write(visible)
			}
			word = -1
		}
	}
	for i, r := range s {
		if unicode.IsSpace(r) {
			flush(i)
			w.space = true
		} else if word < 0 {
			word = i
		}
	}
	flush(len(s))
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func (w *textWriter) node(n *node) {
	if n.tag == "" {
		w.text(n.text)
		return
	}
	if n.tag == "head" || n.tag == "title" || n.tag == "style" || n.hidden() {
		return
	}
	breaks := 0
	switch {
	case (n.tag == "ul" || n.tag == "ol") && w.indent != "":
		breaks = 1
	case paragraphs[n.tag]:
		breaks = 2
	case lines[n.tag]:
		breaks = 1
	}
	if breaks > 0 {
		w.block(breaks)
		defer w.block(breaks)
	}
	switch n.tag {
	case "br":
		w.breaks = min(w.breaks+1, 2)
		w.space = false
	case "hr":
		w.block(2)
		w.write("---")
		w.block(2)
	case "img":
		w.text(n.attrs["alt"])
	case "a":
		w.link(n)
	case "pre":
		outer := w.pre
		w.pre = true
		w.nodes(n.children)
		w.pre = outer
	case "ul", "ol":
		w.list(n)
	case "table":
		outer := w.cells
		w.cells = n.attrs["role"] != "presentation"
		w.nodes(n.children)
		w.cells = outer
	case "tr":
		if w.cells {
			w.row(n)
		} else {
			w.nodes(n.children)
		}
	case "td", "th":
		w.block(1)
		w.nodes(n.children)
		w.block(1)
	default:
		w.nodes(n.children)
	}
}

func (w *textWriter) link(n *node) {
	href := n.attrs["href"]
	outer := w.start
	w.start = -1
	w.nodes(n.children)
	label := ""
	if w.start >= 0 {
		label = w.out.String()[w.start:]
	}
	if outer >= 0 || w.start < 0 {
		w.start = outer
	}
	if href == "" || strings.HasPrefix(href, "#") {
		return
	}
	address := strings.TrimPrefix(strings.TrimPrefix(href, "mailto:"), "tel:")
	switch label {
	case "":
		w.write(href)
	case href, address:
	default:
		trailing := w.space
		w.space = true
		w.write("(" + href + ")")
		w.space = trailing
	}
}

func (w *textWriter) list(n *node) {
	number, _ := strconv.Atoi(n.attrs["start"])
	if n.attrs["start"] == "" {
		number = 1
	}
	outer := w.indent
	for _, item := range n.children {
		if item.tag != "li" {
			w.node(item)
			continue
		}
		marker := "- "
		if n.tag == "ol" {
			marker = strconv.Itoa(number) + ". "
			number++
		}
		w.block(1)
		w.marker, w.indent = outer+marker, outer+"  "
		w.node(item)
		w.marker, w.indent = "", outer
	}
}

func (w *textWriter) row(n *node) {
	var cells []string
	for _, cell := range n.children {
		if (cell.tag == "td" || cell.tag == "th") && !cell.hidden() {
			cells = append(cells, strings.Join(strings.Fields(plainText(cell)), " "))
		}
	}
	if strings.Join(cells, "") != "" {
		w.write(strings.TrimRight(strings.Join(cells, " | "), " "))
	}
}
