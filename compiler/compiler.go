// Package compiler translates .weft components into Go and TypeScript.
package compiler

import (
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
)

const (
	syntaxError     = "WEFT0001"
	goSyntaxError   = "WEFT0002"
	tagError        = "WEFT0003"
	voidError       = "WEFT0004"
	nestingError    = "WEFT0005"
	duplicateAttr   = "WEFT0006"
	imgAltWarning   = "WEFT0007"
	unsafeContext   = "WEFT0008"
	clientSyntax    = "WEFT0009"
	componentError  = "WEFT0010"
	limitError      = "WEFT0011"
	wireError       = "WEFT0012"
	exprError       = "WEFT0013"
	islandError     = "WEFT0014"
	scriptError     = "WEFT0015"
	svgError        = "WEFT0016"
	shaderError     = "WEFT0026"
	awaitError      = "WEFT0027"
	jsxAttrWarning  = "WEFT0028"
	serverError     = "WEFT0029"
	nameWarning     = "WEFT0030"
	idWarning       = "WEFT0031"
	ariaWarning     = "WEFT0032"
	keyboardWarning = "WEFT0033"
	pauseWarning    = "WEFT0035"
)

// Diagnostic describes a compiler error or warning. Columns count UTF-8 bytes.
type Diagnostic struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"endLine,omitempty"`
	EndColumn int    `json:"endColumn,omitempty"`
	Code      string `json:"code"`
	Severity  string `json:"severity"`
	Message   string `json:"message"`
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s:%d:%d: %s: %s", d.File, d.Line, d.Column, d.Code, d.Message)
}

// Compile generates Go source for src. Errors prevent generation. Warnings
// are returned alongside generated source. filename names the input .weft file.
func Compile(filename string, src []byte) ([]byte, []Diagnostic) {
	out, diags := compile(filename, src, nil)
	return out.Go, diags
}

// CompileAssets generates Go and optional TypeScript. The filename locates
// sibling package sources for island wire type resolution.
func CompileAssets(filename string, src []byte) (Output, []Diagnostic) {
	return compile(filename, src, readPackage)
}

type packageReader func(*parser, string) []goSource

func compile(filename string, src []byte, siblings packageReader) (Output, []Diagnostic) {
	p := newParser(filename, src)
	if strings.ContainsAny(filepath.Base(filename), "\r\n") || strings.Contains(filepath.Base(filename), "*/") {
		p.error(0, syntaxError, "file name cannot be represented in Go line directives")
		return Output{}, p.diagnostics
	}
	p.fileID = sourceFileID(filename, filepath.Base(filename))
	program := p.parse()
	var forms []routeAction
	if !p.failed() {
		forms = p.planSharedForms(program)
		p.planIslands(&program, siblings)
	}
	if p.failed() {
		return Output{}, p.diagnostics
	}
	p.planChoices(program, forms)
	if p.failed() {
		return Output{}, p.diagnostics
	}
	calc := p.planCalc(&program, siblings, forms, "")
	if p.failed() {
		return Output{}, p.diagnostics
	}
	client, mapped := p.generateClient(program)
	if p.failed() {
		return Output{}, p.diagnostics
	}
	hasRows := planRows(program)
	imports, extra := p.writeSharedForms(forms)
	if len(program.components) == 0 && slices.ContainsFunc(forms, func(a routeAction) bool { return len(a.fields) != 0 }) {
		imports += fmt.Sprintf("import %sRender %q\n", compilerPrefix(p.src), renderImport) // as components have it
	}
	out, literals, prefix, err := generateWith(*p, program, imports, extra)
	if err != nil {
		p.error(0, goSyntaxError, "cannot format generated Go: %v", err)
		return Output{}, p.diagnostics
	}
	p.checkAccessibility(program, "")
	return Output{
		Go:           out,
		Client:       client,
		islands:      islandNames(program),
		hasAwait:     programHas(program, isAwait),
		hasLive:      programHas(program, isLive),
		hasRows:      hasRows,
		calc:         calc,
		hasCurrent:   programHas(program, isCurrent),
		styles:       p.styles,
		pause:        p.findPause(program),
		calls:        serverCalls(program),
		mapped:       mapped,
		FileID:       p.fileID,
		Literals:     literals,
		SkeletonHash: computeSkeletonHash(out, prefix),
	}, p.diagnostics
}

func islandNames(program program) []string {
	var names []string
	for _, c := range program.components {
		if c.island != nil {
			names = append(names, c.name.text)
		}
	}
	return names
}

func newParser(filename string, src []byte) *parser {
	file := token.NewFileSet().AddFile(filename, -1, len(src))
	file.SetLinesForContent(src)
	return &parser{src: string(src), bytes: src, file: file, refs: &references{}}
}

func (p *parser) failed() bool { return p.firstError() != nil }

func (p *parser) firstError() *Diagnostic {
	for i, d := range p.diagnostics {
		if d.Severity == "error" {
			return &p.diagnostics[i]
		}
	}
	return nil
}

// Output holds the artifacts for one .weft source. Client is nil for a server-only file.
type Output struct {
	Go           []byte
	Client       []byte
	FileID       string
	Literals     []string
	SkeletonHash [32]byte
	islands      []string
	hasAwait     bool
	hasLive      bool
	hasRows      bool // rows of a form that the browser adds and removes
	calc         calcCode
	hasCurrent   bool
	styles       []string // CSS variables of style:--name={...}
	pause        livePause
	calls        map[string][]serverCall // by island
	mapped       []clientMapping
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
	head   bool
	params []parameter
	body   []node
	island *islandDecl
}

type parameter struct {
	name fragment
	typ  fragment
}

type node interface{ templateNode() }

type literal string
type interpolation struct{ fragment }
type element struct {
	name, close      fragment
	attrs            []attribute
	body             []node
	void             bool
	svg, selfClosing bool
	call             bool
	server           bool
	calc             calcOutput
	load             fragment // when the code of an island loads: a key of loadModes
}

// attr returns the attribute with a name, or nil.
func (el element) attr(name string) *attribute {
	for i := range el.attrs {
		if el.attrs[i].name.text == name {
			return &el.attrs[i]
		}
	}
	return nil
}

type attribute struct {
	name    fragment
	value   fragment
	dynamic bool
	bare    bool
}
type control struct {
	kind    string
	header  fragment
	body    []node
	other   *control
	key     *fragment
	prelude *islandDecl
	rows    *rowsLoop // set by planRows
	choices *rowsLoop // set by planChoices, for a loop whose rows need a check
}

// awaitNode is an await block, or a live block, which has only a body.
type awaitNode struct {
	keyword fragment
	name    fragment
	expr    fragment
	body    []node
	pending []node
	failed  []node
}

type islandDecl struct {
	states  []stateDecl
	servers []serverDecl
	script  *fragment
	glsl    *fragment
	plan    *islandPlan
}

type stateDecl struct {
	name     fragment
	init     fragment
	computed bool
}

func (literal) templateNode()       {}
func (interpolation) templateNode() {}
func (element) templateNode()       {}
func (control) templateNode()       {}
func (awaitNode) templateNode()     {}

func (a awaitNode) live() bool { return a.keyword.text == "live" }

func isAwait(n node) bool { a, ok := n.(awaitNode); return ok && !a.live() }

func isLive(n node) bool { a, ok := n.(awaitNode); return ok && a.live() }

func isCurrent(n node) bool {
	el, ok := n.(element)
	return ok && !el.call && !el.svg && el.attr(currentAttr) != nil
}

// programHas reports whether a program has a node that is as asked for.
func programHas(prog program, is func(node) bool) bool {
	return slices.ContainsFunc(prog.components, func(c component) bool { return nodesHave(c.body, is) })
}

func nodesHave(nodes []node, is func(node) bool) bool {
	return slices.ContainsFunc(nodes, func(n node) bool {
		if is(n) {
			return true
		}
		switch n := n.(type) {
		case awaitNode:
			return nodesHave(n.body, is) || nodesHave(n.pending, is) || nodesHave(n.failed, is)
		case element:
			return nodesHave(n.body, is)
		case control:
			return nodesHave(n.body, is) || n.other != nil && nodesHave([]node{*n.other}, is)
		}
		return false
	})
}
