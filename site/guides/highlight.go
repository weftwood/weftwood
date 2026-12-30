package guides

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token is a piece of code. Class is empty for plain code, or one of comment,
// string, keyword, number, name and tag.
type Token struct{ Class, Text string }

type language struct {
	comment  string // starts a comment that runs to the end of the line
	block    bool   // has /* comments */
	quotes   string
	keywords map[string]bool
	markup   bool // has <tags>
	fold     bool // keywords in any case
	words    bool // keywords have spaces around them
}

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

const (
	goWords = "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false " +
		"component island state computed await live key children"
	jsWords = "async await break case catch class const continue default delete do else export extends finally for from function if import in instanceof let new null of return static super switch this throw true false try typeof undefined var void while yield as type interface"
)

var languages = func() map[string]language {
	golang := language{comment: "//", block: true, quotes: "\"`'", keywords: set(goWords), markup: true}
	script := language{comment: "//", block: true, quotes: "\"`'", keywords: set(jsWords)}
	return map[string]language{
		"go": golang, "weft": golang,
		"js": script, "ts": script, "typescript": script,
		"sh":   {comment: "#", quotes: "\"'", keywords: set("weft go npm npx curl git cd export docker"), words: true},
		"json": {quotes: `"`, keywords: set("true false null")},
		"toml": {comment: "#", quotes: "\"'", keywords: set("true false")},
		"css":  {block: true, quotes: "\"'"},
		"lua":  {comment: "--", quotes: "\"'", keywords: set("and break do else elseif end false for function if in local nil not or repeat return then true until while")},
		"html": {markup: true, quotes: `"`},
		"sql": {comment: "--", quotes: "'", fold: true, keywords: set("select from where insert into values update set delete create table index unique primary key references not null default " +
			"and or on order by limit begin commit alter add column text integer bigint timestamptz boolean if exists returning join left group having as is in desc asc now constraint check generated always identity")},
	}
}()

// Highlight splits code into tokens to color.
func Highlight(lang, code string) []Token {
	l, ok := languages[lang]
	if !ok {
		return []Token{{Text: code}}
	}
	var out []Token
	add := func(class, text string) {
		if text == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].Class == class {
			out[n-1].Text += text
			return
		}
		out = append(out, Token{class, text})
	}
	for i := 0; i < len(code); {
		rest := code[i:]
		c := rest[0]
		n, class := 1, ""
		switch {
		case l.comment != "" && strings.HasPrefix(rest, l.comment) && (i == 0 || strings.IndexByte(" \t\n;", code[i-1]) >= 0):
			n, class = until(rest, "\n"), "comment"
		case l.block && strings.HasPrefix(rest, "/*"):
			n, class = min(until(rest, "*/")+2, len(rest)), "comment"
		case l.markup && strings.HasPrefix(rest, "<!--"):
			n, class = min(until(rest, "-->")+3, len(rest)), "comment"
		case strings.IndexByte(l.quotes, c) >= 0:
			if end := quoted(rest); end > 0 {
				n, class = end, "string"
			}
		case l.markup && c == '<' && len(rest) > 1 && (rest[1] == '/' || letter(rest[1:])):
			n = 1
			if rest[1] == '/' {
				n = 2
			}
			n += strings.IndexFunc(rest[n:]+" ", func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-' })
			class = "tag"
		case l.markup && c == '>' && i > 0 && strings.IndexByte(" =->\n", code[i-1]) < 0:
			// Words and numbers in the text of an element are not code.
			n = strings.IndexAny(rest+"\n", "<{\n")
		case c >= '0' && c <= '9':
			n = strings.IndexFunc(rest+" ", func(r rune) bool { return !unicode.IsDigit(r) && r != '.' && r != '_' && !unicode.IsLetter(r) })
			class = "number"
		case letter(rest):
			n = strings.IndexFunc(rest+" ", func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
			word := rest[:n]
			if l.fold {
				word = strings.ToLower(word)
			}
			switch {
			case l.markup && strings.HasPrefix(rest[n:], "="):
				// The name of an attribute, such as type.
			case l.words && (i > 0 && strings.IndexByte(" \t\n;(", code[i-1]) < 0 || strings.IndexAny(rest[n:]+"\n", " \n") != 0):
			case l.keywords[word]:
				class = "keyword"
			case strings.HasPrefix(rest[n:], "("):
				class = "name"
			}
		default:
			_, n = utf8.DecodeRuneInString(rest)
		}
		add(class, rest[:n])
		i += n
	}
	return out
}

func letter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r == '_' || unicode.IsLetter(r)
}

func until(s, end string) int {
	if i := strings.Index(s, end); i >= 0 {
		return i
	}
	return len(s)
}

// quoted returns the length of the string that s starts with, or 0 if it is not
// one, such as the ' in "it's".
func quoted(s string) int {
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\' && s[0] != '`':
			i++
		case s[i] == s[0]:
			return i + 1
		case s[i] == '\n' && s[0] != '`':
			return 0
		}
	}
	return 0
}
