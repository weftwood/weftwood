package compiler

import (
	"crypto/sha256"
	"encoding/binary"
	"go/scanner"
	"go/token"
	"hash"
	"os"
	"path/filepath"
	"strings"
)

// sourceFileID returns a stable per-source identifier for filename. When
// filename sits inside a Go module, it returns the slash-separated path
// relative to the nearest enclosing go.mod. Otherwise it falls back to
// fallback (or the file basename).
func sourceFileID(filename, fallback string) string {
	if filename != "" {
		if abs, err := filepath.Abs(filename); err == nil {
			for dir := filepath.Dir(abs); ; {
				if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
					if rel, err := filepath.Rel(dir, abs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
						return filepath.ToSlash(rel)
					}
					break
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
		}
	}
	if fallback != "" {
		return filepath.ToSlash(fallback)
	}
	return filepath.Base(filename)
}

type skeletonToken struct {
	kind token.Token
	lit  string
}

// computeSkeletonHash hashes the generated Go of a .weft file without the strings
// of its WriteStatic calls and its line numbers. If two versions of a file have
// the same hash, a program built from one renders the other once it gets those
// strings, however much of the markup they change. Browser code is separate.
func computeSkeletonHash(goSrc []byte, prefix string) [32]byte {
	h := sha256.New()
	hashBlankedGo(h, goSrc, prefix)
	return [32]byte(h.Sum(nil))
}

func hashBlankedGo(h hash.Hash, goSrc []byte, prefix string) {
	var s scanner.Scanner
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(goSrc))
	s.Init(file, goSrc, nil, scanner.ScanComments)

	var tokens []skeletonToken
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			if norm, keep := normalizeDirective(lit); keep {
				tokens = append(tokens, skeletonToken{kind: token.COMMENT, lit: norm})
			}
			continue
		}
		if lit == "" {
			lit = tok.String()
		}
		tokens = append(tokens, skeletonToken{kind: tok, lit: lit})
	}

	renderAlias := prefix + "Render"
	for i := 0; i < len(tokens); i++ {
		if i+11 < len(tokens) &&
			tokens[i].kind == token.IDENT && tokens[i].lit == renderAlias &&
			tokens[i+1].kind == token.PERIOD &&
			tokens[i+2].kind == token.IDENT && tokens[i+2].lit == "WriteStatic" &&
			tokens[i+3].kind == token.LPAREN &&
			tokens[i+4].kind == token.IDENT &&
			tokens[i+5].kind == token.COMMA &&
			tokens[i+6].kind == token.STRING &&
			tokens[i+7].kind == token.COMMA &&
			tokens[i+8].kind == token.INT &&
			tokens[i+9].kind == token.COMMA &&
			tokens[i+10].kind == token.STRING &&
			tokens[i+11].kind == token.RPAREN {
			tokens[i+10].lit = `""`
		}
	}

	for _, t := range tokens {
		hashInt(h, int(t.kind))
		hashStr(h, t.lit)
	}
}

func normalizeDirective(comment string) (string, bool) {
	if strings.HasPrefix(comment, "//go:") {
		return comment, true
	}
	if rest, ok := strings.CutPrefix(comment, "//line "); ok {
		return "//line " + stripLineNumbers(rest), true
	}
	if rest, ok := strings.CutPrefix(comment, "/*line "); ok {
		rest = strings.TrimSuffix(rest, "*/")
		return "/*line " + stripLineNumbers(rest) + "*/", true
	}
	return "", false
}

func stripLineNumbers(s string) string {
	s = strings.TrimRight(s, " \t\r")
	for range 2 {
		i := strings.LastIndexByte(s, ':')
		if i < 0 || i+1 == len(s) {
			break
		}
		digits := s[i+1:]
		allDigits := true
		for j := range len(digits) {
			if digits[j] < '0' || digits[j] > '9' {
				allDigits = false
				break
			}
		}
		if !allDigits {
			break
		}
		s = s[:i]
	}
	return s
}

func hashStr(h hash.Hash, s string) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], uint32(len(s)))
	h.Write(buf[:])
	h.Write([]byte(s))
}

func hashInt(h hash.Hash, v int) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(v))
	h.Write(buf[:])
}
