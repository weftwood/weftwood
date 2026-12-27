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

// computeSkeletonHash hashes the structural skeleton of a compiled .weft file:
//  1. The generated Go token stream (post-scopeRoute for routes) with
//     WriteStatic string literals blanked and line-directive numbers normalized.
//  2. The parsed markup structure and (for islands) binding plan, marker IDs,
//     attribute names, and static input types, excluding pure text and
//     ordinary static attribute values.
func computeSkeletonHash(goSrc []byte, prefix string, prog program) [32]byte {
	h := sha256.New()
	hashBlankedGo(h, goSrc, prefix)
	hashSep(h, "markup")
	hashProgramStructure(h, prog)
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

func hashProgramStructure(h hash.Hash, prog program) {
	hashInt(h, len(prog.components))
	for _, c := range prog.components {
		hashStr(h, c.name.text)
		hashBool(h, c.head)
		hashBool(h, c.island != nil)
		if c.island != nil && c.island.plan != nil {
			hashIslandPlan(h, c.island.plan)
		} else {
			hashNodes(h, c.body)
		}
	}
}

func hashNodes(h hash.Hash, nodes []node) {
	for _, n := range nodes {
		switch n := n.(type) {
		case literal:
			// Pure text, HTML comments, and whitespace are excluded from the
			// structural fingerprint. Any change that alters WriteStatic slot
			// boundaries is caught by the blanked Go token stream.
		case interpolation:
			hashSep(h, "interp")
			hashStr(h, n.text)
		case element:
			hashSep(h, "el")
			hashBool(h, n.call)
			hashBool(h, n.server)
			hashStr(h, n.name.text)
			hashBool(h, n.void)
			hashBool(h, n.svg)
			hashBool(h, n.selfClosing)
			hashInt(h, len(n.attrs))
			for _, a := range n.attrs {
				hashStr(h, a.name.text)
				hashBool(h, a.bare)
				hashBool(h, a.dynamic)
				if n.call && !a.bare && !a.dynamic {
					hashStr(h, a.value.text)
				}
				if !n.call && n.name.text == "input" && a.name.text == "type" && !a.dynamic {
					hashStr(h, strings.ToLower(a.value.text))
				}
			}
			hashNodes(h, n.body)
		case control:
			hashSep(h, "ctrl")
			hashStr(h, n.kind)
			hashStr(h, n.header.text)
			hashNodes(h, n.body)
			hashBool(h, n.other != nil)
			if n.other != nil {
				hashNodes(h, []node{*n.other})
			}
		case awaitNode:
			hashSep(h, "await")
			hashStr(h, n.name.text)
			hashStr(h, n.expr.text)
			hashSep(h, "body")
			hashNodes(h, n.body)
			hashSep(h, "pending")
			hashNodes(h, n.pending)
			hashSep(h, "failed")
			hashNodes(h, n.failed)
		}
	}
}

func hashIslandPlan(h hash.Hash, plan *islandPlan) {
	hashSep(h, "island")
	hashBool(h, plan.propsAlias)
	hashIslandStates(h, plan.states)
	hashIslandElement(h, plan.root)
}

func hashIslandStates(h hash.Hash, states []islandState) {
	hashInt(h, len(states))
	for _, st := range states {
		hashStr(h, st.name.text)
		hashStr(h, st.goID)
		hashBool(h, st.computed)
		hashStr(h, st.init.goCode)
		hashStr(h, st.init.jsCode)
	}
}

func hashIslandElement(h hash.Hash, el islandElement) {
	hashSep(h, "iel")
	hashStr(h, el.tag)
	hashInt(h, el.id)
	hashBool(h, el.void)
	hashBool(h, el.selfClosing)
	hashInt(h, len(el.attrs))
	for _, a := range el.attrs {
		hashStr(h, a.name.text)
		hashBool(h, a.bare)
		hashBool(h, a.dynamic)
		hashStr(h, a.event)
		hashStr(h, a.mode)
		if el.tag == "input" && a.name.text == "type" && !a.dynamic {
			hashStr(h, strings.ToLower(a.attribute.value.text))
		}
		hashBool(h, a.value != nil)
		if a.value != nil {
			hashStr(h, a.value.goCode)
			hashStr(h, a.value.jsCode)
		}
	}
	hashBool(h, el.list != nil)
	if el.list != nil {
		hashSep(h, "ilist")
		hashInt(h, el.list.id)
		hashStr(h, el.list.item)
		hashStr(h, el.list.goID)
		hashStr(h, el.list.items.goCode)
		hashStr(h, el.list.items.jsCode)
		hashStr(h, el.list.key.goCode)
		hashStr(h, el.list.key.jsCode)
		hashIslandStates(h, el.list.states)
		hashIslandElement(h, el.list.row)
		hashIslandNodes(h, el.list.rest)
	}
	hashIslandNodes(h, el.body)
}

func hashIslandNodes(h hash.Hash, nodes []islandNode) {
	for _, n := range nodes {
		switch n := n.(type) {
		case literal:
			// Static text/comments excluded; slot boundaries covered by blanked Go.
		case islandElement:
			hashIslandElement(h, n)
		case islandText:
			hashSep(h, "itext")
			hashInt(h, n.id)
			hashStr(h, n.value.goCode)
			hashStr(h, n.value.jsCode)
		case islandBranch:
			hashSep(h, "ibranch")
			hashInt(h, n.id)
			hashBool(h, n.adoptOnly)
			hashStr(h, n.header.text)
			hashBool(h, n.condition != nil)
			if n.condition != nil {
				hashStr(h, n.condition.goCode)
				hashStr(h, n.condition.jsCode)
			}
			hashSep(h, "yes")
			hashIslandNodes(h, n.yes)
			hashSep(h, "no")
			hashIslandNodes(h, n.no)
		case islandOpaque:
			hashSep(h, "iopaque")
			hashInt(h, n.id)
			hashNodes(h, []node{n.node})
		}
	}
}

func hashSep(h hash.Hash, tag string) {
	h.Write([]byte{0xff})
	hashStr(h, tag)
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

func hashBool(h hash.Hash, v bool) {
	if v {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
}
