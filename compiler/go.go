package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/scanner"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

type goToken struct {
	kind token.Token
	text string
	at   int
}

func (p *parser) goScanner(start int) func() goToken {
	var sc scanner.Scanner
	f := token.NewFileSet().AddFile("", -1, len(p.src)-start)
	sc.Init(f, p.bytes[start:], nil, scanner.ScanComments)
	return func() goToken {
		pos, kind, text := sc.Scan()
		return goToken{kind, text, start + f.Offset(pos)}
	}
}

func (p *parser) nextComponent(start int) int {
	next := p.goScanner(start)
	depth := 0
	boundary := true
	for {
		t := next()
		switch t.kind {
		case token.EOF:
			return len(p.src)
		case token.COMMENT:
			continue
		case token.IDENT:
			if depth == 0 && boundary && (t.text == "component" || t.text == "island") {
				return t.at
			}
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		}
		boundary = t.kind == token.SEMICOLON
	}
}

// balanced consumes a Go fragment up to its outer closing delimiter. The Go
// scanner handles delimiters inside strings, rune literals, and comments.
func (p *parser) balanced(close token.Token) (fragment, bool) {
	start := p.i
	next := p.goScanner(start)
	depth := 0
	for {
		t := next()
		if t.kind == close && depth == 0 {
			p.i = t.at + 1
			return fragment{p.src[start:t.at], start}, true
		}
		switch t.kind {
		case token.EOF:
			p.i = len(p.src)
			p.error(start-1, goSyntaxError, "expected matching %s", close)
			return fragment{}, false
		case token.LPAREN, token.LBRACE, token.LBRACK:
			depth++
		case token.RPAREN, token.RBRACE, token.RBRACK:
			if depth > 0 {
				depth--
			}
		}
	}
}

func (p *parser) goErrors(base int, err error) {
	if list, ok := err.(scanner.ErrorList); ok {
		for _, item := range list {
			p.error(base+item.Pos.Offset, goSyntaxError, "%s", item.Msg)
		}
	}
}

func (p *parser) params(goParams fragment) []parameter {
	const prefix = "package p\nfunc f("
	fs := token.NewFileSet()
	tree, err := goparser.ParseFile(fs, "", prefix+goParams.text+") {}",
		goparser.AllErrors|goparser.SkipObjectResolution)
	if err != nil {
		p.goErrors(goParams.at-len(prefix), err)
		return nil
	}
	if len(tree.Decls) != 1 {
		p.error(goParams.at, componentError, "expected only a Go parameter list")
		return nil
	}
	offset := func(pos token.Pos) int { return fs.PositionFor(pos, false).Offset - len(prefix) + goParams.at }
	var result []parameter
	seen := make(map[string]bool)
	for _, field := range tree.Decls[0].(*ast.FuncDecl).Type.Params.List {
		_, variadic := field.Type.(*ast.Ellipsis)
		if variadic || len(field.Names) == 0 {
			p.error(offset(field.Pos()), componentError, "props must be named, non-variadic Go parameters")
			continue
		}
		start, end := offset(field.Type.Pos()), offset(field.Type.End())
		for _, name := range field.Names {
			if name.Name == "_" || name.Name == "children" || seen[name.Name] {
				p.error(offset(name.Pos()), componentError, "invalid or duplicate prop %q", name.Name)
			}
			seen[name.Name] = true
			result = append(result, parameter{fragment{name.Name, offset(name.Pos())}, fragment{p.src[start:end], start}})
		}
	}
	return result
}

// goFragment finds the first and last Go tokens to omit leading and trailing
// comments. This leaves interior comments and whitespace available to gofmt.
func (p *parser) goFragment(f fragment) fragment {
	sc := p.goScanner(f.at)
	start, end := -1, f.at
	for {
		t := sc()
		if t.kind == token.EOF || t.at >= f.at+len(f.text) {
			break
		}
		if t.kind == token.COMMENT || (t.kind == token.SEMICOLON && t.text == "\n") {
			continue
		}
		if start < 0 {
			start = t.at
		}
		end = t.at + len(t.text)
		if t.text == "" {
			end = t.at + len(t.kind.String())
		}
		// scanner removes CRs from raw string tokens.
		if t.kind == token.STRING && p.src[t.at] == '`' {
			end = t.at + 2 + strings.IndexByte(p.src[t.at+1:], '`')
		}
	}
	if start < 0 {
		return fragment{"", f.at}
	}
	return fragment{p.src[start:min(end, f.at+len(f.text))], start}
}

func (p *parser) rejectSignal(f fragment) {
	next := p.goScanner(f.at)
	prev := token.ILLEGAL
	for t := next(); t.kind != token.EOF && t.at < f.at+len(f.text); t = next() {
		if t.kind == token.COMMENT {
			continue
		}
		if t.kind == token.IDENT && t.text == "signal" && prev != token.PERIOD {
			n := next()
			for n.kind == token.COMMENT {
				n = next()
			}
			if n.kind == token.LPAREN && n.at < f.at+len(f.text) {
				p.client(t.at)
			}
			t = n
		}
		prev = t.kind
	}
}

func (p *parser) expression() fragment {
	raw, ok := p.balanced(token.RBRACE)
	if !ok {
		return raw
	}
	if !p.island {
		p.rejectSignal(raw)
	}
	_, err := goparser.ParseExprFrom(token.NewFileSet(), "", raw.text,
		goparser.AllErrors|goparser.SkipObjectResolution)
	if err != nil {
		if hint := expressionHint(raw.text); hint != "" {
			p.span(trimmed(raw), goSyntaxError, "%s", hint)
		} else {
			p.goErrors(raw.at, err)
		}
		return raw
	}
	return p.goFragment(raw)
}

func trimmed(f fragment) fragment {
	text := strings.TrimSpace(f.text)
	return fragment{text, f.at + strings.Index(f.text, text)}
}

var (
	jsxCondition = regexp.MustCompile(`(?s)^[^<]*(?:&&|\|\|)\s*\(?\s*</?[A-Za-z>]`)
	jsxMap       = regexp.MustCompile(`\.(?:map|forEach)\s*\(`)
	ternary      = regexp.MustCompile(`(?s)\s\?\s.*\s:\s`)
)

// expressionHint says how to write what JSX and other template languages put
// in an expression that is not valid Go.
func expressionHint(expr string) string {
	expr = strings.TrimSpace(expr)
	switch {
	case jsxMap.MatchString(expr):
		return "repeat markup with a block that starts on its own line: for _, item := range items { <li>{item.Name}</li> }"
	case jsxCondition.MatchString(expr):
		return "show markup conditionally with a block that starts on its own line: if ok { <p>...</p> }"
	case ternary.MatchString(expr):
		return "Go has no ?: operator; use an if block for markup, or a function that returns the value"
	case strings.HasPrefix(expr, "{"):
		return "write a Go expression in one pair of braces: {expr}"
	case strings.HasPrefix(expr, "%"):
		return "template tags are not supported; start a line with if ok { or for _, item := range items {"
	}
	return ""
}

func (p *parser) awaitExpr(keyword fragment) (fragment, bool) {
	start := p.i
	next := p.goScanner(start)
	depth := 0
	for {
		t := next()
		if t.kind == token.LBRACE && depth == 0 {
			p.i = t.at + 1
			raw := fragment{p.src[start:t.at], start}
			if !p.island {
				p.rejectSignal(raw)
			}
			if strings.TrimSpace(raw.text) == "" {
				p.error(t.at, goSyntaxError, "expected expression after :=")
				return raw, true
			}
			_, err := goparser.ParseExprFrom(token.NewFileSet(), "", raw.text,
				goparser.AllErrors|goparser.SkipObjectResolution)
			if err != nil {
				p.goErrors(raw.at, err)
				return raw, true
			}
			return p.goFragment(raw), true
		}
		switch t.kind {
		case token.RBRACE:
			if depth > 0 {
				depth--
				break
			}
			fallthrough
		case token.EOF:
			p.i = t.at
			p.error(keyword.at, goSyntaxError, "expected { after %s expression", keyword.text)
			return fragment{}, false
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK:
			if depth > 0 {
				depth--
			}
		}
	}
}

func (p *parser) controlHeader(kind string, keywordAt int) (fragment, *fragment, bool) {
	start := p.i
	next := p.goScanner(start)
	depth := 0
	var previous, before goToken
	for {
		t := next()
		if t.kind == token.LBRACE && depth == 0 {
			p.i = t.at + 1
			end := t.at
			var key *fragment
			if p.island && kind == "for" && previous.kind == token.ASSIGN && before.text == "key" {
				end = before.at
				value := p.expression()
				key = &value
				p.goSpace()
				if !p.take("{") {
					p.error(p.i, syntaxError, "expected { after list key")
					return fragment{}, nil, false
				}
			}
			raw := fragment{p.src[start:end], start}
			if !p.island {
				p.rejectSignal(raw)
			}
			if stmt := parseControlStmt(kind, raw.text); stmt == nil {
				if key == nil && p.bareLiteral(kind, raw) {
					return raw, nil, true
				}
				_, err := goparser.ParseFile(token.NewFileSet(), "", controlPrefix+kind+raw.text+"{}}",
					goparser.AllErrors|goparser.SkipObjectResolution)
				if err != nil {
					p.goErrors(start-len(controlPrefix)-len(kind), err)
				} else if kind == "for" {
					p.error(keywordAt, goSyntaxError, "expected a Go for ... range header")
				} else {
					p.error(keywordAt, goSyntaxError, "expected a Go if header")
				}
				return raw, key, true
			}
			return p.goFragment(raw), key, true
		}
		switch t.kind {
		case token.RBRACE:
			if depth > 0 {
				depth--
				break
			}
			fallthrough
		case token.EOF:
			p.i = t.at
			p.error(keywordAt, goSyntaxError, "expected { after %s header", kind)
			return fragment{}, nil, false
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK:
			depth--
		}
		if t.kind != token.COMMENT {
			before, previous = previous, t
		}
	}
}

// bareLiteral explains a header such as range []string{"a"} {. As in Go, its
// first brace opens the body unless the literal is in parentheses. It moves
// past the brace that was meant to, so that the body is still checked.
func (p *parser) bareLiteral(kind string, header fragment) bool {
	open := header.at + len(header.text)
	typ := strings.TrimSpace(header.text)
	if strings.HasSuffix(typ, "struct") || strings.HasSuffix(typ, "interface") {
		return false // the brace belongs to the type
	}
	end, body, depth := 0, 0, 0
	for next := p.goScanner(open); body == 0; {
		t := next()
		switch t.kind {
		case token.EOF:
			return false
		case token.SEMICOLON:
			if depth == 0 && t.text == "\n" {
				return false
			}
		case token.LPAREN, token.LBRACK, token.LBRACE:
			if t.kind == token.LBRACE && depth == 0 && end != 0 {
				body = t.at
			}
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
			if depth < 0 {
				return false
			}
			if depth == 0 && end == 0 {
				end = t.at + 1
			}
		}
	}
	var starts []int
	for next, t := p.goScanner(header.at), (goToken{}); ; {
		if t = next(); t.at >= open {
			break
		}
		starts = append(starts, t.at)
	}
	// The literal's type starts at the last token that makes the header valid.
	for _, at := range slices.Backward(starts) {
		if parseControlStmt(kind, p.src[header.at:at]+"("+p.src[at:end]+")"+p.src[end:body]) != nil {
			p.span(fragment{p.src[at:end], at}, goSyntaxError,
				"put the composite literal in this %s header in parentheses: (%s{...})", kind, strings.TrimSpace(p.src[at:open]))
			p.i = body + 1
			return true
		}
	}
	return false
}

const controlPrefix = "package p\nfunc f(){"

func parseControlStmt(kind, header string) ast.Stmt {
	tree, err := goparser.ParseFile(token.NewFileSet(), "", controlPrefix+kind+header+"{}}",
		goparser.AllErrors|goparser.SkipObjectResolution)
	if err != nil || len(tree.Decls) != 1 {
		return nil
	}
	fn, ok := tree.Decls[0].(*ast.FuncDecl)
	if !ok || len(fn.Body.List) != 1 {
		return nil
	}
	stmt := fn.Body.List[0]
	switch stmt.(type) {
	case *ast.RangeStmt:
		if kind == "for" {
			return stmt
		}
	case *ast.IfStmt:
		if kind == "if" {
			return stmt
		}
	}
	return nil
}
