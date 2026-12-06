package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/scanner"
	"go/token"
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
	return fragment{p.src[start:end], start}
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
	p.rejectSignal(raw)
	_, err := goparser.ParseExprFrom(token.NewFileSet(), "", raw.text,
		goparser.AllErrors|goparser.SkipObjectResolution)
	if err != nil {
		p.goErrors(raw.at, err)
		return raw
	}
	return p.goFragment(raw)
}

func (p *parser) controlHeader(kind string, keywordAt int) (fragment, bool) {
	start := p.i
	next := p.goScanner(start)
	depth := 0
	for {
		t := next()
		if t.kind == token.LBRACE && depth == 0 {
			p.i = t.at + 1
			raw := fragment{p.src[start:t.at], start}
			p.rejectSignal(raw)
			const prefix = "package p\nfunc f(){"
			tree, err := goparser.ParseFile(token.NewFileSet(), "", prefix+kind+raw.text+"{}}",
				goparser.AllErrors|goparser.SkipObjectResolution)
			if err != nil {
				p.goErrors(start-len(prefix)-len(kind), err)
				return raw, true
			}
			stmts := tree.Decls[0].(*ast.FuncDecl).Body.List
			if kind == "for" {
				isRange := false
				if len(stmts) == 1 {
					_, isRange = stmts[0].(*ast.RangeStmt)
				}
				if !isRange {
					p.error(keywordAt, goSyntaxError, "expected a Go for ... range header")
				}
			} else if len(stmts) != 1 {
				p.error(keywordAt, goSyntaxError, "expected a single Go if header")
			} else if _, ok := stmts[0].(*ast.IfStmt); !ok {
				p.error(keywordAt, goSyntaxError, "expected a Go if header")
			}
			return p.goFragment(raw), true
		}
		switch t.kind {
		case token.RBRACE:
			if depth > 0 {
				depth--
				continue
			}
			fallthrough
		case token.EOF:
			p.i = t.at
			p.error(keywordAt, goSyntaxError, "expected { after %s header", kind)
			return fragment{}, false
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK:
			depth--
		}
	}
}
