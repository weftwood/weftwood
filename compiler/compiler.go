// Package compiler translates server-only .weft components into Go source.
package compiler

import (
	"fmt"
	"go/token"
	"path/filepath"
	"strings"
)

const (
	syntaxError    = "WEFT0001"
	goSyntaxError  = "WEFT0002"
	tagError       = "WEFT0003"
	voidError      = "WEFT0004"
	nestingError   = "WEFT0005"
	duplicateAttr  = "WEFT0006"
	imgAltWarning  = "WEFT0007"
	unsafeContext  = "WEFT0008"
	clientSyntax   = "WEFT0009"
	componentError = "WEFT0010"
	limitError     = "WEFT0011"
)

// Diagnostic describes a compiler error or warning. Columns count UTF-8 bytes.
type Diagnostic struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s:%d:%d: %s: %s", d.File, d.Line, d.Column, d.Code, d.Message)
}

// Compile generates Go source for src. Errors prevent generation. Warnings
// are returned alongside generated source. filename names the input .weft file.
func Compile(filename string, src []byte) ([]byte, []Diagnostic) {
	fset := token.NewFileSet()
	file := fset.AddFile(filename, -1, len(src))
	file.SetLinesForContent(src)
	p := parser{src: string(src), bytes: src, file: file}
	if strings.ContainsAny(filepath.Base(filename), "\r\n") || strings.Contains(filepath.Base(filename), "*/") {
		p.error(0, syntaxError, "file name cannot be represented in Go line directives")
		return nil, p.diagnostics
	}
	program := p.parse()
	for _, d := range p.diagnostics {
		if d.Severity == "error" {
			return nil, p.diagnostics
		}
	}
	out, err := generate(p, program)
	if err != nil {
		p.error(0, goSyntaxError, "cannot format generated Go: %v", err)
		return nil, p.diagnostics
	}
	return out, p.diagnostics
}

type fragment struct {
	text string
	at   int
}

type program struct {
	header     fragment
	goCode     []fragment
	components []component
}

type component struct {
	name   fragment
	params []parameter
	body   []node
}

type parameter struct {
	name fragment
	typ  fragment
}

type node interface{ templateNode() }

type literal string
type interpolation struct{ fragment }
type element struct {
	name  fragment
	attrs []attribute
	body  []node
	void  bool
	call  bool
}
type attribute struct {
	name    fragment
	value   fragment
	dynamic bool
	bare    bool
}
type control struct {
	kind   string
	header fragment
	body   []node
	other  *control
}

func (literal) templateNode()       {}
func (interpolation) templateNode() {}
func (element) templateNode()       {}
func (control) templateNode()       {}
