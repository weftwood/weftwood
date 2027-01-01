package compiler

import (
	"fmt"
	goparser "go/parser"
	"go/token"
	"html"
	"regexp"
	"strings"
)

const maxDepth = 256

type parser struct {
	src          string
	bytes        []byte
	file         *token.File
	i            int
	depth        int
	ancestors    []string
	parent       string // the element around this markup, or "" if it is in another component
	island       bool
	svg          bool
	inLive       bool
	styles       []string // CSS variables of style:--name={...}
	forms        []string // parameters of the component with the state of a form
	masked       []byte   // the Go code, with spaces for the components
	draft        []byte   // the same, also if it has syntax errors
	packageName  string
	lineName     string
	fileID       string
	islandPrefix string
	diagnostics  []Diagnostic
	read         func(path string) ([]byte, error) // other files of the module; nil reads the disk
	refs         *references
	private      map[string]bool // see routeSource
	emptyLists   []fragment      // types of the states of islands that start as []T{}
}

func (p *parser) position(at int) token.Position {
	at = min(max(at, 0), len(p.src))
	pos := p.file.PositionFor(p.file.Pos(at), false)
	if pos.Line == 0 {
		pos.Line, pos.Column = 1, 1
	}
	if at == len(p.src) && strings.HasSuffix(p.src, "\n") {
		pos.Line++
		pos.Column = 1
	}
	return pos
}

func (p *parser) report(at int, code, severity, message string, args ...any) {
	if len(p.diagnostics) >= 50 {
		if severity != "error" {
			return
		}
		// Preserve failure even if previous warnings filled the list.
		p.diagnostics = p.diagnostics[:49]
	}
	pos := p.position(at)
	p.diagnostics = append(p.diagnostics, Diagnostic{
		File: pos.Filename, Line: pos.Line, Column: pos.Column,
		Code: code, Severity: severity, Message: fmt.Sprintf(message, args...),
	})
}

func (p *parser) error(at int, code, message string, args ...any) {
	p.report(at, code, "error", message, args...)
}

func (p *parser) span(f fragment, code, message string, args ...any) {
	p.error(f.at, code, message, args...)
	pos := p.position(f.at + len(f.text))
	d := &p.diagnostics[len(p.diagnostics)-1]
	d.EndLine, d.EndColumn = pos.Line, pos.Column
}

func (p *parser) client(at int) {
	p.error(at, clientSyntax, "client interactivity is not supported here; use an island component with state and on:event bindings")
}

func (p *parser) parse() program {
	var result program
	var regions []fragment
	masked := append([]byte(nil), p.bytes...)
	seen := make(map[string]bool)
	for p.i < len(p.src) {
		start := p.i
		p.i = p.nextComponent(start)
		regions = append(regions, fragment{p.src[start:p.i], start})
		if p.eof() {
			break
		}
		begin := p.i
		// nextComponent has already matched an exact Go identifier.
		// A following HTML name character such as '-' is a separate Go token.
		p.island = p.take("island")
		if p.island {
			p.goSpace()
			if !p.word("component") {
				p.client(begin)
				p.skipTo("\n")
				maskRegion(masked[begin:p.i])
				continue
			}
		}
		c := p.parseComponent()
		p.island = false
		if c.name.text != "" {
			if seen[c.name.text] {
				p.error(c.name.at, componentError, "duplicate component %s", c.name.text)
			}
			seen[c.name.text] = true
			result.components = append(result.components, c)
		}
		maskRegion(masked[begin:p.i])
	}
	p.draft = masked
	fs := token.NewFileSet()
	f, err := goparser.ParseFile(fs, "", masked, goparser.AllErrors|goparser.SkipObjectResolution)
	if err != nil {
		p.goErrors(0, err)
		return result
	}
	p.masked = masked
	p.packageName = f.Name.Name
	end := fs.PositionFor(f.Name.End(), false).Offset
	if len(result.components) > 0 && result.components[0].name.at < end {
		p.error(result.components[0].name.at, syntaxError, "package clause must precede components")
	}
	result.header = fragment{p.src[:end], 0}
	for _, r := range regions {
		if r.at+len(r.text) <= end {
			continue
		}
		if r.at < end {
			r = fragment{r.text[end-r.at:], end}
			// A Go package clause may end with an explicit semicolon.
			if suffix := strings.TrimLeft(r.text, " \t"); strings.HasPrefix(suffix, ";") {
				r.at += len(r.text) - len(suffix) + 1
				r.text = suffix[1:]
			}
		}
		result.goCode = append(result.goCode, r)
	}
	return result
}

func maskRegion(src []byte) {
	for i, b := range src {
		if b != '\n' {
			src[i] = ' '
		}
	}
}

func (p *parser) parseComponent() component {
	p.i += len("component")
	p.goSpace()
	name := p.name()
	c := component{name: name}
	if !upperStart(name.text) || !token.IsIdentifier(name.text) {
		p.error(name.at, componentError, "expected an uppercase Go component name")
	}
	p.goSpace()
	if !p.take("(") {
		p.error(p.i, syntaxError, "expected ( before component parameters")
		return c
	}
	params, ok := p.balanced(token.RPAREN)
	if !ok {
		return c
	}
	c.params = p.params(params)
	p.forms = nil
	for _, param := range c.params {
		if strings.HasSuffix(param.typ.text, "FormState") {
			p.forms = append(p.forms, regexp.QuoteMeta(param.name.text))
		}
	}
	p.goSpace()
	if !p.take("{") {
		if p.word("island") {
			p.client(p.i)
		} else {
			p.error(p.i, syntaxError, "expected { before component markup")
		}
		return c
	}
	if p.island {
		c.island = p.islandPrelude(true)
	}
	c.body = p.block()
	return c
}

// An island or row prelude contains one-line declarations followed by
// optional TypeScript and (for islands) GLSL fences. The fences are consumed
// before entering the HTML parser.
func (p *parser) islandPrelude(allowGLSL bool) *islandDecl {
	d := &islandDecl{}
	p.goSpace()
	for p.word("state") || p.word("computed") || p.word("server") {
		kind := p.name()
		p.horizontalSpace()
		name := p.name()
		p.horizontalSpace()
		if !token.IsIdentifier(name.text) || name.text == "_" || !p.take("=") {
			p.error(name.at, islandError, "declare %s as %s name = expression on its own line", kind.text, kind.text)
			p.skipTo("\n")
			p.goSpace()
			continue
		}
		start := p.i
		p.skipTo("\n")
		raw := p.src[start:p.i]
		text := strings.TrimSpace(raw)
		init := fragment{text, start + strings.Index(raw, text)}
		switch {
		case kind.text != "server":
			d.states = append(d.states, stateDecl{name, init, kind.text == "computed"})
		case allowGLSL:
			d.servers = append(d.servers, serverDecl{name, init})
		default:
			p.span(kind, islandError, "declare server functions at the top of the island, not in a row")
		}
		p.goSpace()
	}
	for {
		saved := p.i
		if d.script != nil || d.glsl != nil {
			p.goSpace()
		}
		switch {
		case p.has(`<script lang="ts">`):
			tagStart := p.i
			p.i += len(`<script lang="ts">`)
			start := p.i
			end := strings.Index(p.src[start:], "</script>")
			if end < 0 {
				p.error(start, scriptError, "close the client script with </script>")
				p.i = len(p.src)
				return d
			}
			body := fragment{p.src[start : start+end], start}
			p.i = start + end + len("</script>")
			if d.script != nil {
				p.error(tagStart, scriptError, "an island or row can have at most one <script lang=\"ts\">")
			} else {
				d.script = &body
			}
		case p.has(`<script lang="glsl">`):
			tagStart := p.i
			p.i += len(`<script lang="glsl">`)
			start := p.i
			end := strings.Index(p.src[start:], "</script>")
			if end < 0 {
				p.error(start, shaderError, "close the GLSL shader with </script>")
				p.i = len(p.src)
				return d
			}
			body := fragment{p.src[start : start+end], start}
			p.i = start + end + len("</script>")
			switch {
			case !allowGLSL:
				p.error(tagStart, islandError, "<script lang=\"glsl\"> is not allowed in keyed rows")
			case d.glsl != nil:
				p.error(tagStart, shaderError, "an island can have at most one <script lang=\"glsl\">")
			default:
				d.glsl = &body
			}
		default:
			p.i = saved
			return d
		}
	}
}

func (p *parser) block() []node {
	nodes := p.sequence(false)
	if !p.take("}") {
		p.error(p.i, syntaxError, "expected } after markup block")
	}
	return nodes
}

func (p *parser) sequence(inElement bool) []node {
	if p.depth == maxDepth {
		p.error(p.i, limitError, "markup nesting exceeds %d levels", maxDepth)
		p.i = len(p.src)
		return nil
	}
	p.depth++
	defer func() { p.depth-- }()
	var nodes []node
	for !p.eof() && !p.has("}") {
		start := p.i
		switch {
		case p.has("</"):
			if inElement {
				saved := p.i
				p.i += 2
				name := strings.ToLower(p.name().text)
				p.i = saved
				if p.svg || !voidTags[name] || upperStart(p.src[p.i+2:]) {
					return nodes
				}
			}
			p.unexpectedClose(p.closeTag(p.svg))
		case p.has("<!--"):
			if s := p.htmlComment(); s != "" {
				nodes = append(nodes, literal(s))
			}
		case p.take("<!doctype html>"):
			if p.svg {
				p.error(start, svgError, "a doctype is unsupported inside SVG")
			}
			nodes = append(nodes, literal("<!doctype html>"))
		case p.has("<"):
			if el, ok := p.parseElement(); ok {
				nodes = append(nodes, el)
			}
		case p.take("{/*"):
			p.templateComment()
		case p.take("{"):
			value := p.expression()
			if p.svg {
				p.svgValue(start, value)
			}
			if p.inLive && value.text == "children" {
				p.span(value, awaitError, "{children} cannot be in a live block, whose content the server renders again")
			}
			nodes = append(nodes, interpolation{value})
		case p.controlAt(p.i):
			kind := p.name()
			if p.svg {
				p.svgControl(kind)
			}
			switch kind.text {
			case "if", "for":
				nodes = append(nodes, p.parseControl(kind))
			case "await", "live":
				nodes = append(nodes, p.parseAwait(kind))
			case "state", "computed":
				p.span(kind, islandError, "declare %s before the markup of an island or keyed row", kind.text)
				p.skipTo("\n}")
			default:
				p.client(kind.at)
				// Resume at the next line or enclosing closer.
				p.skipTo("\n}")
			}
		default:
			for !p.eof() && !strings.ContainsRune("<{}", rune(p.src[p.i])) && !p.controlAt(p.i) {
				p.i++
			}
			if text := normalizeText(p.src[start:p.i]); text != "" {
				nodes = append(nodes, literal(html.EscapeString(html.UnescapeString(text))))
			}
		}
	}
	return nodes
}

func (p *parser) parseControl(kind fragment) control {
	header, key, ok := p.controlHeader(kind.text, kind.at)
	c := control{kind: kind.text, header: header, key: key}
	if !ok {
		return c
	}
	if key != nil {
		c.prelude = p.islandPrelude(false)
	}
	c.body = p.block()
	if kind.text != "if" {
		return c
	}
	end := p.i
	p.goSpace()
	if !p.keyword("else") {
		p.i = end
		return c
	}
	p.goSpace()
	if p.depth == maxDepth {
		p.error(p.i, limitError, "markup nesting exceeds %d levels", maxDepth)
		p.i = len(p.src)
		return c
	}
	if p.word("if") {
		p.depth++
		other := p.parseControl(p.name())
		p.depth--
		c.other = &other
	} else if p.take("{") {
		c.other = &control{kind: "else", body: p.block()}
	} else {
		p.error(p.i, syntaxError, "expected if or { after else")
	}
	return c
}

func (p *parser) controlAt(at int) bool {
	if at == len(p.src) || !letter(p.src[at]) && p.src[at] != '_' {
		return false
	}
	for i := at - 1; i >= 0 && p.src[i] != '\n'; i-- {
		if p.src[i] != ' ' && p.src[i] != '\t' {
			return false
		}
	}
	if p.island && p.stateDeclarationAt(at) {
		return true
	}
	if p.head(at, "if") || p.head(at, "for") || p.awaitAt(at, "await") || p.awaitAt(at, "live") || p.isWordAt(at, "island") ||
		(p.isWordAt(at, "signal") && p.followedByParen(at+len("signal"))) {
		return true
	}
	end := at
	for end < len(p.src) && nameChar(p.src[end]) && p.src[end] != ':' {
		end++
	}
	rhs, ok := strings.CutPrefix(strings.TrimLeft(p.src[end:], " \t"), ":=")
	rhs = strings.TrimLeft(rhs, " \t")
	return ok && strings.HasPrefix(rhs, "signal") &&
		p.followedByParen(len(p.src)-len(rhs)+len("signal"))
}

func (p *parser) parseAwait(kind fragment) awaitNode {
	live := kind.text == "live"
	switch {
	case p.island && live:
		p.span(kind, awaitError, "live is not supported in island components; put the island in a live block of a server component")
	case p.island:
		p.span(kind, awaitError, "await is not supported in island components; await the value in a server component and pass it as a prop")
	case p.inLive && live:
		p.span(kind, awaitError, "a live block cannot be in another one; put one after the other, or load both values in one source")
	case p.inLive:
		p.span(kind, awaitError, "await cannot be in a live block, which waits for its data; put the live block in the await block")
	}
	a := awaitNode{keyword: kind}
	p.horizontalSpace()
	nameStart := p.i
	for !p.eof() && p.src[p.i] != ' ' && p.src[p.i] != '\t' && p.src[p.i] != ':' && p.src[p.i] != '\n' && p.src[p.i] != '\r' {
		p.i++
	}
	a.name = fragment{p.src[nameStart:p.i], nameStart}
	p.horizontalSpace()
	if !p.take(":=") {
		p.error(p.i, syntaxError, "expected := after %s binding %s", kind.text, a.name.text)
		return a
	}
	expr, ok := p.awaitExpr(kind)
	a.expr = expr
	if !ok {
		return a
	}
	if live {
		outer := p.inLive
		p.inLive = true
		start := p.i
		a.body = p.block()
		p.inLive = outer
		if len(p.forms) > 0 {
			state := regexp.MustCompile(`\b(?:` + strings.Join(p.forms, "|") + `)\.(?:Fields|Values|Error|Submitted)\b`)
			if at := state.FindStringIndex(withoutCalc(p.src[start:p.i], start, a.body)); at != nil {
				p.span(fragment{p.src[start+at[0] : start+at[1]], start + at[0]}, awaitError, "what people have sent is not there when a live block updates, so errors would disappear at once; put the fields and errors of the form outside the live block")
			}
		}
		for _, word := range []string{"pending", "failed"} {
			end := p.i
			if kw, ok := p.takeClause(word); ok {
				// Not text with a value, as in: pending {count}
				if rest := strings.TrimLeft(p.src[p.i:], " \t\r"); rest != "" && rest[0] != '\n' && rest[0] != '<' {
					p.i = end
					continue
				}
				p.span(kw, awaitError, "a live block has no %s part, since its value is there when the page is sent; for a slow one, put the live block in an await block", word)
				_ = p.block()
			}
		}
		return a
	}
	a.body = p.block()
	if _, ok := p.takeClause("pending"); ok {
		a.pending = p.block()
	}
	if _, ok := p.takeClause("failed"); ok {
		a.failed = p.block()
		if kw, ok := p.takeClause("pending"); ok {
			p.span(kw, syntaxError, "pending must appear before failed")
			_ = p.block()
		}
	}
	return a
}

func (p *parser) takeClause(word string) (fragment, bool) {
	saved := p.i
	p.goSpace()
	if !p.word(word) {
		p.i = saved
		return fragment{}, false
	}
	kw := p.name()
	p.goSpace()
	if !p.take("{") {
		p.i = saved
		return fragment{}, false
	}
	return kw, true
}

// awaitAt reports whether an await or live block starts at an offset, so not text
// that starts with this word.
func (p *parser) awaitAt(at int, word string) bool {
	end := at + len(word)
	if !strings.HasPrefix(p.src[at:], word) || end >= len(p.src) || (p.src[end] != ' ' && p.src[end] != '\t') {
		return false
	}
	rest := strings.TrimLeft(p.src[end:], " \t")
	i := 0
	for i < len(rest) && rest[i] != ' ' && rest[i] != '\t' && rest[i] != ':' && rest[i] != '\n' && rest[i] != '\r' {
		i++
	}
	if i == 0 || !token.IsIdentifier(rest[:i]) {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(rest[i:], " \t"), ":=")
}

func (p *parser) stateDeclarationAt(at int) bool {
	for _, keyword := range []string{"state", "computed"} {
		if !p.head(at, keyword) {
			continue
		}
		rest := strings.TrimLeft(p.src[at+len(keyword):], " \t")
		i := 0
		for i < len(rest) && nameChar(rest[i]) {
			i++
		}
		return strings.HasPrefix(strings.TrimLeft(rest[i:], " \t"), "=")
	}
	return false
}

func (p *parser) head(at int, word string) bool {
	end := at + len(word)
	return strings.HasPrefix(p.src[at:], word) && end < len(p.src) &&
		(space(p.src[end]) || p.src[end] == '(' || p.src[end] == '{')
}

func (p *parser) followedByParen(at int) bool {
	return strings.HasPrefix(strings.TrimLeft(p.src[at:], " \t"), "(")
}

func (p *parser) eof() bool          { return p.i >= len(p.src) }
func (p *parser) has(s string) bool  { return strings.HasPrefix(p.src[p.i:], s) }
func (p *parser) word(s string) bool { return p.isWordAt(p.i, s) }
func (p *parser) isWordAt(at int, s string) bool {
	end := at + len(s)
	return strings.HasPrefix(p.src[at:], s) && (end == len(p.src) || !nameChar(p.src[end]))
}
func (p *parser) take(s string) bool {
	if !p.has(s) {
		return false
	}
	p.i += len(s)
	return true
}
func (p *parser) keyword(s string) bool { return p.word(s) && p.take(s) }
func (p *parser) horizontalSpace() {
	for !p.eof() && (p.src[p.i] == ' ' || p.src[p.i] == '\t') {
		p.i++
	}
}
func (p *parser) skipSpace() {
	for !p.eof() && space(p.src[p.i]) {
		p.i++
	}
}
func (p *parser) name() fragment {
	start := p.i
	for !p.eof() && nameChar(p.src[p.i]) {
		p.i++
	}
	return fragment{p.src[start:p.i], start}
}

// tagName reads the name after < or </, which may be a component of an imported
// package, as in <ui.Card>.
func (p *parser) tagName() fragment {
	name := p.name()
	if token.IsIdentifier(strings.TrimPrefix(name.text, "server:")) && p.i+1 < len(p.src) &&
		p.src[p.i] == '.' && letter(p.src[p.i+1]) {
		p.i++
		p.name()
		name.text = p.src[name.at:p.i]
	}
	return name
}

// componentTag reports whether a tag calls a component instead of naming an
// HTML element.
func componentTag(name string) bool { return upperStart(name) || strings.Contains(name, ".") }

func nameChar(c byte) bool {
	return letter(c) || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == ':'
}
func letter(c byte) bool       { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func upperStart(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }
func space(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f'
}

func (p *parser) skipTo(chars string) {
	if next := strings.IndexAny(p.src[p.i:], chars); next >= 0 {
		p.i += next
	} else {
		p.i = len(p.src)
	}
}

func (p *parser) goSpace() {
	for {
		p.skipSpace()
		switch {
		case p.take("//"):
			i := strings.IndexByte(p.src[p.i:], '\n')
			if i < 0 {
				p.i = len(p.src)
				return
			}
			p.i += i + 1
		case p.take("/*"):
			p.skipComment("*/")
		default:
			return
		}
	}
}

func (p *parser) skipComment(close string) bool {
	i := strings.Index(p.src[p.i:], close)
	if i < 0 {
		p.error(p.i, syntaxError, "unclosed comment, expected %s", close)
		p.i = len(p.src)
		return false
	}
	p.i += i + len(close)
	return true
}

func (p *parser) templateComment() {
	if p.skipComment("*/") {
		p.skipSpace()
		if !p.take("}") {
			p.error(p.i, syntaxError, "expected } after template comment")
		}
	}
}

func (p *parser) htmlComment() string {
	start := p.i
	p.i += len("<!--")
	if !p.skipComment("-->") {
		return ""
	}
	body := p.src[start+4 : p.i-3]
	if p.island && (strings.HasPrefix(body, "w:") || strings.HasPrefix(body, "/w:")) {
		p.span(fragment{body, start + 4}, islandError, "choose a different comment prefix; w: and /w: are reserved for island markers")
	}
	if strings.HasPrefix(body, ">") || strings.HasPrefix(body, "->") ||
		strings.Contains(body, "--") || strings.HasSuffix(body, "-") {
		p.error(start, syntaxError, "invalid HTML comment")
	}
	return p.src[start:p.i]
}

// normalizeText joins the lines of a text. Space at the start and end of a line is
// layout of the source, but not space beside a tag or an expression in the line.
func normalizeText(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var text strings.Builder
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.Trim(line, " \t\r") == "" {
			continue
		}
		if i > 0 {
			line = strings.TrimLeft(line, " \t\r")
		}
		if i < len(lines)-1 {
			line = strings.TrimRight(line, " \t\r")
		}
		if text.Len() > 0 {
			text.WriteByte(' ')
		}
		text.WriteString(line)
	}
	return text.String()
}
