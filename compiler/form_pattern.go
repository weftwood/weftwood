package compiler

import (
	"fmt"
	"regexp/syntax"
	"strings"
	"unicode"
)

// HTML compiles pattern in Unicode Sets mode. Translate the Go syntax tree
// so character classes, escapes and scoped flags keep their Go meaning.
func formHTMLPattern(pattern string) (string, error) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	writeHTMLPattern(&b, re)
	if b.Len() == 0 {
		return "(?:)", nil
	}
	return b.String(), nil
}

func writeHTMLPattern(b *strings.Builder, re *syntax.Regexp) {
	switch re.Op {
	case syntax.OpNoMatch:
		b.WriteString("(?!)")
	case syntax.OpEmptyMatch:
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if re.Flags&syntax.FoldCase == 0 || unicode.SimpleFold(r) == r {
				writePatternRune(b, r)
				continue
			}
			b.WriteByte('[')
			writePatternRune(b, r)
			for fold := unicode.SimpleFold(r); fold != r; fold = unicode.SimpleFold(fold) {
				writePatternRune(b, fold)
			}
			b.WriteByte(']')
		}
	case syntax.OpCharClass:
		b.WriteByte('[')
		for i := 0; i < len(re.Rune); i += 2 {
			writePatternRune(b, re.Rune[i])
			if re.Rune[i] != re.Rune[i+1] {
				b.WriteByte('-')
				writePatternRune(b, re.Rune[i+1])
			}
		}
		b.WriteByte(']')
	case syntax.OpAnyCharNotNL:
		b.WriteString(`[^\n]`)
	case syntax.OpAnyChar:
		b.WriteString(`[\s\S]`)
	case syntax.OpBeginLine:
		b.WriteString(`(?:^|(?<=\n))`)
	case syntax.OpEndLine:
		b.WriteString(`(?=\n|(?![\s\S]))`)
	case syntax.OpBeginText:
		b.WriteByte('^')
	case syntax.OpEndText:
		b.WriteString(`(?![\s\S])`)
	case syntax.OpWordBoundary:
		b.WriteString(`\b`)
	case syntax.OpNoWordBoundary:
		b.WriteString(`\B`)
	case syntax.OpCapture:
		b.WriteString("(?:")
		writeHTMLPattern(b, re.Sub[0])
		b.WriteByte(')')
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			writeHTMLPattern(b, sub)
		}
	case syntax.OpAlternate:
		b.WriteString("(?:")
		for i, sub := range re.Sub {
			if i > 0 {
				b.WriteByte('|')
			}
			writeHTMLPattern(b, sub)
		}
		b.WriteByte(')')
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		sub := re.Sub[0]
		single := sub.Op == syntax.OpCharClass || (sub.Op == syntax.OpLiteral && len(sub.Rune) == 1)
		if !single {
			b.WriteString("(?:")
		}
		writeHTMLPattern(b, sub)
		if !single {
			b.WriteByte(')')
		}
		switch re.Op {
		case syntax.OpStar:
			b.WriteByte('*')
		case syntax.OpPlus:
			b.WriteByte('+')
		case syntax.OpQuest:
			b.WriteByte('?')
		case syntax.OpRepeat:
			if re.Min == re.Max {
				fmt.Fprintf(b, "{%d}", re.Min)
			} else if re.Max == -1 {
				fmt.Fprintf(b, "{%d,}", re.Min)
			} else {
				fmt.Fprintf(b, "{%d,%d}", re.Min, re.Max)
			}
		}
	}
}

func writePatternRune(b *strings.Builder, r rune) {
	if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ' ' || r == '_' {
		b.WriteRune(r)
	} else {
		fmt.Fprintf(b, `\u{%X}`, r)
	}
}
