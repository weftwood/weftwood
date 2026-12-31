package compiler

import (
	"bytes"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

const formatError = "WEFT0034"

// Format returns src in the one style of weft fmt. It changes nothing but
// layout: it compiles a file that it changed again and compares the results.
// Errors prevent formatting. read returns the current text of other .weft files
// in the package; nil reads the disk.
func Format(filename string, src []byte, read func(path string) ([]byte, error)) ([]byte, []Diagnostic) {
	p := newParser(filename, src)
	p.parse()
	if p.failed() {
		return nil, onlyErrors(p.diagnostics)
	}
	if bytes.Equal(formatSource(filename, src, true), src) {
		return src, nil
	}
	compile := func(src []byte) (Output, []Diagnostic) {
		return compile(filename, src, func(p *parser, pkg string) []goSource {
			p.read = read
			return readPackage(p, pkg)
		})
	}
	before, diags := compile(src)
	if route := routeCompiler(filename); before.Go == nil && route != nil {
		compile = route
		before, diags = compile(src)
	}
	if before.Go == nil {
		return nil, onlyErrors(diags)
	}
	// The scripts are the only code that the formatter does not fully parse. If
	// it is wrong about one, they stay as they are.
	for _, scripts := range []bool{true, false} {
		out := src
		for range 5 { // gofmt sometimes needs a second time
			next := formatSource(filename, out, scripts)
			if bytes.Equal(next, out) {
				return out, nil
			}
			after, _ := compile(next)
			if !sameGo(before.Go, after.Go) || !sameClient(before.Client, after.Client) {
				break
			}
			out = next
		}
	}
	p.error(0, formatError, "formatting would change what this file does, so it stays as it is; please report this bug")
	return nil, onlyErrors(p.diagnostics)
}

func onlyErrors(list []Diagnostic) []Diagnostic {
	return slices.DeleteFunc(list, func(d Diagnostic) bool { return d.Severity != "error" })
}

// routeCompiler returns a function that compiles versions of a route file, or
// nil. Its islands can use types from the root of the routes.
func routeCompiler(filename string) func([]byte) (Output, []Diagnostic) {
	path, err := filepath.Abs(filename)
	if err != nil {
		return nil
	}
	root, err := owningRoutes(filepath.Dir(path))
	if err != nil || root == "" {
		return nil
	}
	tree, _, err := readRouteTree(root)
	i := slices.IndexFunc(tree.sources, func(s *routeSource) bool { return s.path == path })
	if err != nil || i < 0 {
		return nil
	}
	pkg, err := routePackage(root, tree)
	if err != nil {
		return nil
	}
	route := *tree.sources[i]
	route.path = filename // for messages
	return func(src []byte) (Output, []Diagnostic) { return compileRoute(&route, root, pkg, src, nil) }
}

// sameGo compares generated code without its layout and positions.
func sameGo(a, b []byte) bool {
	next := func(src []byte) func() (token.Token, string) {
		var s scanner.Scanner
		s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
		return func() (token.Token, string) {
			for {
				_, kind, text := s.Scan()
				switch {
				case kind == token.SEMICOLON, text == "//", strings.HasPrefix(text, "//line "), strings.HasPrefix(text, "/*line "):
					continue
				case kind == token.COMMENT && text[1] == '*':
					text = strings.Join(strings.Fields(text), " ")
				}
				return kind, text
			}
		}
	}
	nextA, nextB := next(a), next(b)
	for {
		kind, text := nextA()
		if other, otherText := nextB(); kind != other || text != otherText {
			return false
		}
		if kind == token.EOF {
			return true
		}
	}
}

var (
	sourceMapLine = regexp.MustCompile(`(?m)^//# sourceMappingURL=.*\n`)
	shaderCall    = regexp.MustCompile(`(?m)^  __weft_*Shader\.shader\(.*, \d+\);$`)
	shaderIndent  = regexp.MustCompile(`"(?: |\\n|\\t|\\r)+|\\n(?: |\\t|\\r)+`)
	shaderLine    = regexp.MustCompile(`\d+\);$`)
)

// sameClient compares browser modules without their positions, the indentation
// of GLSL, and what is not code in TypeScript.
func sameClient(a, b []byte) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	normal := func(src []byte) string {
		src = sourceMapLine.ReplaceAll(src, nil)
		return shaderCall.ReplaceAllStringFunc(string(src), func(call string) string {
			call = shaderLine.ReplaceAllString(call, "0);")
			return shaderIndent.ReplaceAllStringFunc(call, func(s string) string {
				if s[0] == '"' {
					return `"`
				}
				return `\n`
			})
		})
	}
	textA, textB := normal(a), normal(b)
	if textA == textB {
		return true
	}
	code := func(text string) api.TransformResult {
		return api.Transform(text, api.TransformOptions{
			Loader: api.LoaderTS, MinifyWhitespace: true, LogLevel: api.LogLevelSilent,
			TsconfigRaw: `{"compilerOptions": {"verbatimModuleSyntax": true}}`,
		})
	}
	codeA, codeB := code(textA), code(textB)
	return len(codeA.Errors)+len(codeB.Errors) == 0 && bytes.Equal(codeA.Code, codeB.Code)
}

// formatter walks a file without errors for the second time, as the parser did,
// and writes what it passes.
type formatter struct {
	*parser
	out     []byte
	open    []int // indentation of the lines that the open tags and blocks start on
	line    int   // indentation of the current line
	breaks  int   // line breaks before what comes next
	pre     bool
	scripts bool // move scripts to the indentation around them
}

func formatSource(filename string, src []byte, scripts bool) []byte {
	f := &formatter{parser: newParser(filename, src), scripts: scripts}
	stem := compilerPrefix(f.src) + "Component"
	// gofmt sees functions in the place of components.
	var masked strings.Builder
	var regions, components []string
	var comments []bool // above the components
	for !f.eof() {
		start := f.i
		f.i = f.nextComponent(start)
		region := f.src[start:f.i]
		regions = append(regions, region)
		masked.WriteString(region)
		if f.eof() {
			break
		}
		commented := f.commentAbove(start, f.i)
		if commented {
			// The generated code does not have it as the function's
			// documentation, which gofmt would format too.
			masked.WriteByte('\n')
		}
		fmt.Fprintf(&masked, "func %s%d() {\n};", stem, len(components))
		f.component()
		components = append(components, string(f.out))
		comments = append(comments, commented)
	}
	var out strings.Builder
	code, err := format.Source([]byte(masked.String()))
	if err != nil {
		// Such as an import after a component.
		for i, region := range regions {
			out.WriteString(region)
			if i < len(components) {
				out.WriteString(components[i])
			}
		}
		return []byte(out.String())
	}
	rest := string(code)
	for i, component := range components {
		before, after, _ := strings.Cut(rest, fmt.Sprintf("func %s%d() {\n}", stem, i))
		if comments[i] {
			before = strings.TrimRight(before, "\n") + "\n"
		}
		out.WriteString(before + component)
		rest = after
	}
	out.WriteString(rest)
	return []byte(out.String())
}

// commentAbove reports whether the line above at is the end of a comment.
func (f *formatter) commentAbove(start, at int) bool {
	next := f.goScanner(start)
	var last goToken
	for t := next(); t.kind != token.EOF && t.at < at; t = next() {
		if t.kind != token.SEMICOLON || t.text != "\n" {
			last = t
		}
	}
	if last.kind != token.COMMENT {
		return false
	}
	end, breaks := "\n", 0
	if last.text[1] == '*' {
		end, breaks = "*/", 1
	}
	_, after, _ := strings.Cut(f.src[last.at:at], end)
	return strings.TrimSpace(after) == "" && strings.Count(after, "\n") == breaks
}

// begin writes the line breaks and indentation before a token. One that closes
// the innermost tag or block goes below its start.
func (f *formatter) begin(closes bool) {
	if f.breaks == 0 {
		return
	}
	f.line = f.open[len(f.open)-1]
	if !closes {
		f.line++
	}
	f.out = append(f.out, strings.Repeat("\n", min(f.breaks, 2))+strings.Repeat("\t", f.line)...)
	f.breaks = 0
}

func (f *formatter) put(s string) {
	if s != "" {
		f.begin(false)
		f.out = append(f.out, s...)
	}
}

func (f *formatter) push() { f.open = append(f.open, f.line) }

func (f *formatter) close(s string) {
	f.begin(true)
	f.out = append(f.out, s...)
	f.open = f.open[:len(f.open)-1]
}

func (f *formatter) component() {
	f.out, f.open, f.line, f.breaks = nil, []int{-1}, 0, 0
	f.island = f.take("island")
	if f.island {
		f.put("island")
		f.join(" ")
	}
	f.i += len("component")
	f.put("component")
	f.join(" ")
	f.put(f.name().text)
	f.join("")
	f.i++
	params, _ := f.balanced(token.RPAREN)
	f.put("(")
	if strings.TrimSpace(params.text) != "" {
		f.goCode("func _(", params, ")")
	}
	f.put(")")
	f.join(" ")
	f.block(f.island)
	f.island = false
}

// block formats from { to }.
func (f *formatter) block(prelude bool) {
	f.put("{")
	f.body(prelude)
}

// body formats a block whose { is written.
func (f *formatter) body(prelude bool) {
	f.i++
	f.push()
	if prelude {
		f.prelude()
	}
	f.sequence()
	f.i++
	f.close("}")
}

// join replaces the space before the next token, but keeps comments.
func (f *formatter) join(space string) {
	start := f.i
	f.goSpace()
	if text := f.src[start:f.i]; strings.TrimSpace(text) != "" {
		f.goComments(start)
	} else {
		f.put(space)
	}
}

// goComments writes the space and comments from start to the current position.
func (f *formatter) goComments(start int) {
	end := f.i
	for at := start; at < end; {
		f.i = at
		f.skipSpace()
		if f.i > end {
			f.i = end
		}
		if n := strings.Count(f.src[at:f.i], "\n"); n > 0 {
			f.breaks = n
		} else if f.i > at {
			f.put(" ")
		}
		if at = f.i; at == end {
			break
		}
		if f.has("//") {
			f.skipTo("\n")
			f.put(strings.TrimRight(f.src[at:f.i], " \t\r"))
		} else {
			f.i += 2
			f.skipComment("*/")
			f.keep(at)
		}
		at = f.i
	}
	f.i = end
}

// keep writes the source from start to the current position. Only the
// indentation of its lines follows that of the first.
func (f *formatter) keep(start int) {
	f.begin(false)
	text := f.src[start:f.i]
	lines := strings.Split(text, "\n")
	if len(lines) == 1 || strings.Contains(text, "`") {
		f.put(text)
		return
	}
	from, to := f.indentation(start)
	move := true
	for i, line := range lines {
		if i < len(lines)-1 {
			lines[i] = strings.TrimRight(line, " \t\r")
		}
		move = move && (i == 0 || lines[i] == "" || strings.HasPrefix(lines[i], from))
	}
	for i, line := range lines {
		if move && i > 0 && line != "" {
			lines[i] = to + line[len(from):]
		}
	}
	f.put(strings.Join(lines, "\n"))
}

// indentation returns that of the source line of at, and of the line that the
// formatter is writing.
func (f *formatter) indentation(at int) (from, to string) {
	leading := func(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }
	out := string(f.out[bytes.LastIndexByte(f.out, '\n')+1:])
	return leading(f.src[strings.LastIndexByte(f.src[:at], '\n')+1 : at]), leading(out)
}

func (f *formatter) commentIn(start, end int) bool {
	next := f.goScanner(start)
	for t := next(); t.kind != token.EOF && t.at < end; t = next() {
		if t.kind == token.COMMENT {
			return true
		}
	}
	return false
}

var goName = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)

// goCode writes a piece of Go as gofmt does between before and after. It leaves
// expressions with comments alone.
func (f *formatter) goCode(before string, code fragment, after string) {
	f.begin(false)
	if goName.MatchString(code.text) {
		f.put(code.text)
		return
	}
	if text, ok := f.gofmt(before, code, after); ok {
		f.put(text)
		return
	}
	end := f.i
	f.i = code.at + len(code.text)
	f.keep(code.at)
	f.i = end
}

func (f *formatter) gofmt(before string, code fragment, after string) (string, bool) {
	params := strings.HasPrefix(before, "func")
	comments := f.commentIn(code.at, code.at+len(code.text))
	if comments && !params {
		return "", false
	}
	depth := "\t"
	head, tail := "package p\n\nfunc _() {\n\t"+before, after+"\n}\n"
	if params {
		depth, head, tail = "", "package p\n\n"+before, after+"\n"
	}
	out, err := format.Source([]byte(head + code.text + tail))
	text, ok := strings.CutPrefix(string(out), head)
	text, closed := strings.CutSuffix(text, tail)
	switch {
	case err != nil || !ok || !closed,
		strings.Contains(text, "\n") && !strings.Contains(code.text, "\n"),
		// gofmt drops the parentheses that a literal in a header needs here.
		after == " {\n\t}" && opensBlock(text),
		// It can move a comment out of the type of a parameter.
		comments && !sameGo([]byte(code.text), []byte(text)):
		return "", false
	}
	return indentGo(text, depth, strings.Repeat("\t", f.line)), true
}

// opensBlock reports whether code has a brace outside all parentheses.
func opensBlock(code string) bool {
	next := newParser("", []byte(code)).goScanner(0)
	depth := 0
	for t := next(); t.kind != token.EOF; t = next() {
		switch t.kind {
		case token.LBRACE:
			if depth == 0 {
				return true
			}
		case token.LPAREN, token.LBRACK:
			depth++
		case token.RPAREN, token.RBRACK:
			depth--
		}
	}
	return false
}

// indentGo changes the indentation of all lines but the first and those in raw
// strings.
func indentGo(code, from, to string) string {
	if !strings.Contains(code, "\n") {
		return code
	}
	raw := make(map[int]bool) // offsets of line breaks
	next := newParser("", []byte(code)).goScanner(0)
	for t := next(); t.kind != token.EOF; t = next() {
		if t.kind == token.STRING {
			for i := range len(t.text) {
				raw[t.at+i] = t.text[i] == '\n'
			}
		}
	}
	var out strings.Builder
	at := 0
	for line := range strings.SplitAfterSeq(code, "\n") {
		if at > 0 && !raw[at-1] && line != "\n" {
			out.WriteString(to + strings.TrimPrefix(line, from))
		} else {
			out.WriteString(line)
		}
		at += len(line)
	}
	return out.String()
}

func (f *formatter) prelude() {
	start := f.i
	f.goSpace()
	f.goComments(start)
	for f.word("state") || f.word("computed") || f.word("server") {
		kind := f.name()
		f.horizontalSpace()
		name := f.name()
		f.horizontalSpace()
		f.i++
		start := f.i
		f.skipTo("\n")
		f.put(kind.text + " " + name.text + " =")
		if init := trimmed(fragment{f.src[start:f.i], start}); init.text != "" {
			f.put(" ")
			f.goCode("_ = ", init, "")
		}
		start = f.i
		f.goSpace()
		f.goComments(start)
	}
	for first := true; ; first = false {
		start := f.i
		if !first {
			f.goSpace()
		}
		tag := `<script lang="ts">`
		if !f.has(tag) {
			tag = `<script lang="glsl">`
		}
		if !f.has(tag) {
			f.i = start
			return
		}
		f.goComments(start)
		f.put(tag)
		f.i += len(tag)
		end := f.i + strings.Index(f.src[f.i:], "</script>")
		f.put(f.script(f.src[f.i:end], strings.Contains(tag, "ts")))
		f.put("</script>")
		f.i = end + len("</script>")
	}
}

// script moves the lines of a script to one level below its tag.
func (f *formatter) script(text string, ts bool) string {
	first, _, multiline := strings.Cut(text, "\n")
	if !f.scripts || !multiline || !blank(first) {
		return text
	}
	template, comment := scriptLines(text, ts)
	lines := strings.Split(text, "\n")
	from, found := "", false
	for i, line := range lines {
		code := strings.TrimLeft(line, " \t")
		if template[i] || comment[i] || blank(code) {
			continue
		}
		indentation := line[:len(line)-len(code)]
		if !found {
			from, found = indentation, true
		}
		for !strings.HasPrefix(indentation, from) {
			from = from[:len(from)-1]
		}
	}
	text = moveScript(text, ts, from, strings.Repeat("\t", f.line+1))
	if strings.HasSuffix(text, "\n") && !template[len(lines)-1] {
		text += strings.Repeat("\t", f.line)
	}
	return text
}

// moveScript changes the indentation of a script as a whole. Lines inside
// template literals never move. Lines inside comments must not either, so
// a script that has any stays where it is.
func moveScript(text string, ts bool, from, to string) string {
	template, comment := scriptLines(text, ts)
	lines := strings.Split(text, "\n")
	move := true
	for i, line := range lines {
		switch {
		case i == 0, template[i], blank(line):
		case comment[i]:
			move = move && from == to
		default:
			move = move && strings.HasPrefix(line, from)
		}
	}
	for i, line := range lines {
		if i+1 < len(lines) && !template[i+1] {
			line = strings.TrimRight(line, "\r")
		}
		switch {
		case template[i], comment[i]:
		case blank(line):
			line = ""
		case move && i > 0:
			line = to + line[len(from):]
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func blank(line string) bool { return strings.Trim(line, " \t\r") == "" }

var beforeRegexp = words("return typeof case in of delete void throw new else do instanceof yield await")

// scriptLines reports which lines of a script start inside a template literal
// or string, and which inside a comment.
func scriptLines(text string, ts bool) (template, comment []bool) {
	n := strings.Count(text, "\n") + 1
	template, comment = make([]bool, n), make([]bool, n)
	mark := func(lines []bool, start, end int) {
		line := strings.Count(text[:start], "\n")
		for range strings.Count(text[start:end], "\n") {
			line++
			lines[line] = true
		}
	}
	until := func(at int, stop string) int {
		if i := strings.Index(text[at:], stop); i >= 0 {
			return at + i + len(stop)
		}
		return len(text)
	}
	// quoted returns the end of a literal, or of the part before ${.
	quoted := func(at int, quote byte) (end int, expression bool) {
		class := false
		for ; at < len(text); at++ {
			switch c := text[at]; {
			case c == '\\':
				at++
				if strings.HasPrefix(text[min(at, len(text)):], "\r\n") {
					at++
				}
			case c == '\n' && quote != '`':
				return at, false
			case quote == '/' && (c == '[' || c == ']'):
				class = c == '['
			case c == quote && !class:
				return at + 1, false
			case quote == '`' && c == '$' && strings.HasPrefix(text[at:], "${"):
				return at + 2, true
			}
		}
		return len(text), false
	}
	var nested []int // brace depth outside each open ${
	depth := 0
	value := false // whether a / would divide
	for i := 0; i < len(text); {
		start, c := i, text[i]
		switch {
		case space(c):
			i++
		case strings.HasPrefix(text[i:], "//"):
			i = until(i, "\n")
		case strings.HasPrefix(text[i:], "/*"):
			i = until(i+2, "*/")
			mark(comment, start, i)
		case !ts:
			i++
		case c == '`' || c == '}' && len(nested) > 0 && nested[len(nested)-1] == depth:
			if c == '}' {
				nested = nested[:len(nested)-1]
			}
			i, value = quoted(i+1, '`')
			if value {
				nested = append(nested, depth)
			}
			value = !value
			mark(template, start, i)
		case c == '"' || c == '\'' || c == '/' && !value:
			i, _ = quoted(i+1, c)
			value = true
			mark(template, start, i)
		case nameChar(c) && c != '-' && c != ':' || c == '$' || c >= 0x80:
			for i < len(text) && (nameChar(text[i]) && text[i] != '-' && text[i] != ':' || text[i] == '$' || text[i] >= 0x80) {
				i++
			}
			value = !beforeRegexp[text[start:i]]
		default:
			switch c {
			case '{':
				depth++
			case '}':
				depth--
			}
			value = c == ')' || c == ']' || c == '}'
			i++
		}
	}
	return template, comment
}

func (f *formatter) sequence() {
	for !f.eof() && !f.has("}") && !f.has("</") {
		start := f.i
		switch {
		case f.has("<!--"):
			f.htmlComment()
			f.put(f.src[start:f.i])
		case f.take("<!doctype html>"):
			f.put("<!doctype html>")
		case f.has("<"):
			f.element()
		case f.has("{/*"):
			f.comment()
		case f.has("{"):
			f.expression()
		case f.controlAt(f.i):
			if kind := f.name().text; kind == "await" || kind == "live" {
				f.await(kind)
			} else {
				f.control(kind)
			}
		default:
			for !f.eof() && !strings.ContainsRune("<{}", rune(f.src[f.i])) && !f.controlAt(f.i) {
				f.i++
			}
			f.text(f.src[start:f.i])
		}
	}
}

// text keeps the lines of a text. The compiler joins them with one space, and
// drops the space around a text with a line break.
func (f *formatter) text(s string) {
	if !strings.Contains(s, "\n") || f.pre && strings.TrimSpace(s) != "" {
		f.put(s)
		return
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if i > 0 {
			f.breaks++
			line = strings.TrimLeft(line, " \t")
		}
		if i < len(lines)-1 {
			line = strings.TrimRight(line, " \t\r")
		}
		f.put(line)
	}
}

func (f *formatter) comment() {
	start := f.i
	f.i += len("{/*")
	f.skipComment("*/")
	f.keep(start)
	f.skipSpace()
	f.i++
	f.put("}")
}

// expression formats from { to }.
func (f *formatter) expression() {
	start := f.i
	f.i++
	raw, _ := f.balanced(token.RBRACE)
	if f.commentIn(raw.at, raw.at+len(raw.text)) {
		f.keep(start)
		return
	}
	code := trimmed(raw)
	f.put("{")
	f.push()
	if strings.Contains(f.src[raw.at:code.at], "\n") {
		f.breaks = 1
	}
	f.goCode("_ = ", code, "")
	if strings.Contains(f.src[code.at+len(code.text):f.i], "\n") {
		f.breaks = 1
	}
	f.close("}")
}

func (f *formatter) control(kind string) {
	start := f.i
	f.begin(false)
	header, key, _ := f.controlHeader(kind, start-len(kind))
	if f.commentIn(start, f.i-1) {
		f.put(kind)
		f.keep(start)
	} else {
		f.put(kind + " ")
		f.goCode(kind+" ", header, " {\n\t}")
		if key != nil {
			f.put(" key={")
			f.goCode("_ = ", *key, "")
			f.put("}")
		}
		f.put(" {")
	}
	f.i-- // the brace
	f.body(key != nil)
	if kind != "if" {
		return
	}
	end := f.i
	f.goSpace()
	if !f.word("else") {
		f.i = end
		return
	}
	f.i = end
	f.join(" ")
	f.i += len("else")
	f.put("else")
	f.join(" ")
	if f.take("if") {
		f.control("if")
	} else {
		f.block(false)
	}
}

func (f *formatter) await(kind string) {
	start := f.i
	f.horizontalSpace()
	name := f.i
	f.skipTo(" \t:\r\n")
	binding := f.src[name:f.i]
	f.horizontalSpace()
	f.i += len(":=")
	expr, _ := f.awaitExpr(fragment{kind, start})
	f.begin(false)
	if f.commentIn(start, f.i-1) {
		f.put(kind)
		f.keep(start)
	} else {
		f.put(kind + " " + binding + " := ")
		f.goCode("_ = ", expr, "")
		f.put(" {")
	}
	f.i--
	f.body(false)
	if kind == "live" {
		return // What follows is text that starts with such a word.
	}
	for _, word := range []string{"pending", "failed"} {
		end := f.i
		if _, ok := f.takeClause(word); !ok {
			continue
		}
		f.i = end
		f.join(" ")
		f.i += len(word)
		f.put(word)
		f.join(" ")
		f.block(false)
	}
}

func (f *formatter) element() {
	f.i++
	name := f.tagName().text
	f.put("<" + name)
	line := f.line
	f.push()
	svg := f.svg || name == "svg"
	call := !svg && componentTag(strings.TrimPrefix(name, "server:"))
	tag := name
	if !svg && !call {
		tag = strings.ToLower(name)
	}
	for {
		start := f.i
		f.skipSpace()
		f.breaks = min(1, strings.Count(f.src[start:f.i], "\n"))
		if f.has(">") {
			f.i++
			f.begin(true)
			f.put(">")
			break
		}
		if f.take("/>") {
			if f.breaks == 0 {
				f.put(" ")
			}
			f.close("/>")
			f.line = line
			return
		}
		if f.breaks == 0 {
			f.put(" ")
		}
		f.attribute(svg)
	}
	f.line = line
	html := !svg && !call
	if html && voidTags[tag] {
		f.open = f.open[:len(f.open)-1]
		return
	}

	outerSVG, outerPre := f.svg, f.pre
	f.svg, f.pre = svg, f.pre || html && tag == "pre"
	switch {
	case html && rawTags[tag]:
		start := f.i
		for !f.rawClose(tag) {
			f.i++
		}
		f.put(f.src[start:f.i])
	case !call && (tag == "title" || tag == "textarea" || svg && tag == "desc"):
		for !f.rawClose(tag) {
			switch {
			case f.has("{/*"):
				f.comment()
			case f.has("{"):
				f.expression()
			default:
				start := f.i
				for !strings.ContainsRune("<{", rune(f.src[f.i])) {
					f.i++
				}
				f.put(f.src[start:f.i])
			}
		}
	default:
		f.sequence()
	}
	f.svg, f.pre = outerSVG, outerPre
	f.i += len("</")
	f.close("</" + f.tagName().text + ">")
	f.skipSpace()
	f.i++
}

func (f *formatter) attribute(svg bool) {
	name := f.name().text
	f.put(name)
	end := f.i
	f.skipSpace()
	if !f.take("=") {
		f.i = end
		return
	}
	f.skipSpace()
	f.put("=")
	start := f.i
	switch {
	case !f.has("{"):
		f.i++
		f.skipTo(f.src[start:f.i])
		f.i++
		f.put(f.src[start:f.i])
	case !svg && strings.HasPrefix(strings.ToLower(name), "on:"):
		f.i++
		raw, _ := f.balanced(token.RBRACE)
		code := strings.TrimSpace(raw.text)
		if f.scripts {
			from, to := f.indentation(start)
			code = moveScript(code, true, from, to)
		}
		f.put("{" + code + "}")
	default:
		f.expression()
	}
}
