package compiler

import (
	"strings"
)

type islandShader struct {
	canvas   int // binding ID of the canvas, or 0 for the root
	source   string
	baseLine int
	uniforms []shaderUniform
}

type shaderUniform struct {
	name  string
	isInt bool // true for GLSL int or bool (uniform1i), false for float (uniform1f)
}

var shaderBuiltins = words("u_resolution u_ratio u_time u_pointer u_motion")
var shaderPrecisions = words("highp mediump lowp")

type glslTokenKind uint8

const (
	glslIdent glslTokenKind = iota + 1
	glslPunct
	glslOther
)

type glslToken struct {
	kind glslTokenKind
	frag fragment
}

// shaderCanvas returns the source offset of the island's only canvas. The
// canvas must always exist, so it cannot be inside an if or for.
func (p *parser) shaderCanvas(island fragment, root element) int {
	const conditional = "the if or for"
	at := -1
	var walk func(n node, inside string)
	walk = func(n node, inside string) {
		switch n := n.(type) {
		case element:
			if !n.call && n.name.text == "canvas" {
				switch {
				case inside != "":
					p.span(n.name, islandError, "move the shader's <canvas> out of %s, so that it is always there", inside)
				case at >= 0:
					p.span(n.name, islandError, "an island with <script lang=\"glsl\"> can have only one <canvas>")
				}
				if at < 0 {
					at = n.name.at
				}
			}
			if n.call { // it may leave out its children
				inside = "<" + n.name.text + ">"
			}
			for _, child := range n.body {
				walk(child, inside)
			}
		case control:
			for _, child := range n.body {
				walk(child, conditional)
			}
			if n.other != nil {
				walk(*n.other, conditional)
			}
		case awaitNode:
			for _, child := range n.body {
				walk(child, conditional)
			}
			for _, child := range n.pending {
				walk(child, conditional)
			}
			for _, child := range n.failed {
				walk(child, conditional)
			}
		}
	}
	walk(root, "")
	if at < 0 {
		p.span(island, islandError, "an island with <script lang=\"glsl\"> needs a <canvas> to draw on")
	}
	return at
}

func (p *parser) parseShader(glsl fragment, states []islandState) *islandShader {
	tokens := p.tokenizeGLSL(glsl)

	stateByName := make(map[string]islandState, len(states))
	available := make([]string, 0, len(states))
	for _, st := range states {
		stateByName[st.name.text] = st
		available = append(available, st.name.text)
	}

	var uniforms []shaderUniform
	seenUniforms := make(map[string]bool)

	for i := 0; i < len(tokens); i++ {
		if tokens[i].kind != glslIdent || tokens[i].frag.text != "uniform" {
			continue
		}
		i++
		for i < len(tokens) && tokens[i].kind == glslIdent && shaderPrecisions[tokens[i].frag.text] {
			i++
		}
		if i >= len(tokens) || tokens[i].kind != glslIdent {
			i = skipToSemi(tokens, i)
			continue
		}
		typeTok := tokens[i]
		i++

		if typeTok.frag.text == "struct" {
			if i < len(tokens) && tokens[i].kind == glslIdent {
				i++
			}
			if i < len(tokens) && tokens[i].frag.text == "{" {
				i = skipBalanced(tokens, i, "{", "}")
			}
			if i < len(tokens) && tokens[i].frag.text == ";" {
				p.span(typeTok.frag, shaderError, "struct uniforms are not supported; use float, int, or bool")
				continue
			}
		} else if i < len(tokens) && tokens[i].frag.text == "{" {
			p.span(typeTok.frag, shaderError, "uniform block %s is not supported; use float, int, or bool", typeTok.frag.text)
			i = skipBalanced(tokens, i, "{", "}")
			i = skipToSemi(tokens, i)
			continue
		}

		typeArray := false
		for i < len(tokens) && tokens[i].frag.text == "[" {
			typeArray = true
			i = skipBalanced(tokens, i, "[", "]")
		}

		for i < len(tokens) {
			if tokens[i].frag.text == ";" {
				break
			}
			if tokens[i].kind != glslIdent {
				i = skipToSemi(tokens, i)
				break
			}
			nameTok := tokens[i]
			i++
			isArray := typeArray
			for i < len(tokens) && tokens[i].frag.text == "[" {
				isArray = true
				i = skipBalanced(tokens, i, "[", "]")
			}

			if u, ok := p.validateUniform(typeTok.frag.text, isArray, nameTok.frag, stateByName, available, seenUniforms); ok {
				uniforms = append(uniforms, u)
			}

			// Skip any remaining tokens in this declarator (e.g. an initializer) up to ',' or ';'.
			depth := 0
			for i < len(tokens) {
				t := tokens[i].frag.text
				if depth == 0 && (t == "," || t == ";") {
					break
				}
				switch t {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth > 0 {
						depth--
					}
				}
				i++
			}
			if i < len(tokens) && tokens[i].frag.text == "," {
				i++
				continue
			}
			break
		}
	}

	raw := glsl.text
	startAt := glsl.at
	if strings.HasPrefix(raw, "\r\n") {
		raw = raw[2:]
		startAt += 2
	} else if strings.HasPrefix(raw, "\n") {
		raw = raw[1:]
		startAt++
	}
	source := strings.ReplaceAll(raw, "\r\n", "\n")
	return &islandShader{
		source:   source,
		baseLine: p.position(startAt).Line,
		uniforms: uniforms,
	}
}

func (p *parser) validateUniform(
	glslType string,
	isArray bool,
	name fragment,
	states map[string]islandState,
	available []string,
	seen map[string]bool,
) (shaderUniform, bool) {
	if shaderBuiltins[name.text] {
		p.span(name, shaderError, "uniform %s is built-in and cannot be redeclared", name.text)
		return shaderUniform{}, false
	}
	if seen[name.text] {
		p.span(name, shaderError, "duplicate uniform %s", name.text)
		return shaderUniform{}, false
	}
	seen[name.text] = true
	if isArray {
		p.span(name, shaderError, "uniform %s: array uniforms are not supported", name.text)
		return shaderUniform{}, false
	}
	if glslType != "float" && glslType != "int" && glslType != "bool" {
		p.span(name, shaderError, "uniform %s has unsupported GLSL type %s; use float, int, or bool", name.text, glslType)
		return shaderUniform{}, false
	}
	st, ok := states[name.text]
	if !ok {
		if len(available) == 0 {
			p.span(name, shaderError, "unknown uniform %s; no state or computed declarations are available in this island", name.text)
		} else {
			p.span(name, shaderError, "unknown uniform %s; available names: %s", name.text, strings.Join(available, ", "))
		}
		return shaderUniform{}, false
	}
	switch st.init.typ.kind {
	case wireInt:
		if glslType != "float" && glslType != "int" {
			p.span(name, shaderError, "uniform %s is %s, but %s is an integer; use float or int", name.text, glslType, name.text)
			return shaderUniform{}, false
		}
		return shaderUniform{name: name.text, isInt: glslType == "int"}, true
	case wireFloat:
		if glslType != "float" {
			p.span(name, shaderError, "uniform %s is %s, but %s is a float; use float", name.text, glslType, name.text)
			return shaderUniform{}, false
		}
		return shaderUniform{name: name.text, isInt: false}, true
	case wireBool:
		if glslType != "bool" && glslType != "float" {
			p.span(name, shaderError, "uniform %s is %s, but %s is a boolean; use bool or float", name.text, glslType, name.text)
			return shaderUniform{}, false
		}
		return shaderUniform{name: name.text, isInt: glslType == "bool"}, true
	case wireString:
		p.span(name, shaderError, "uniform %s cannot bind string state %s; only integer, float, and boolean states can be shader uniforms", name.text, name.text)
		return shaderUniform{}, false
	case wireSlice:
		p.span(name, shaderError, "uniform %s cannot bind slice state %s; only integer, float, and boolean states can be shader uniforms", name.text, name.text)
		return shaderUniform{}, false
	case wireStruct:
		p.span(name, shaderError, "uniform %s cannot bind struct state %s; only integer, float, and boolean states can be shader uniforms", name.text, name.text)
		return shaderUniform{}, false
	default:
		p.span(name, shaderError, "uniform %s has unsupported state type", name.text)
		return shaderUniform{}, false
	}
}

func (p *parser) tokenizeGLSL(glsl fragment) []glslToken {
	src := glsl.text
	base := glsl.at
	var tokens []glslToken
	lineStart := true
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '\n' {
			lineStart = true
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' {
			i++
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i = skipGLSLLineComment(src, i+2)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				p.span(fragment{"/*", base + i}, shaderError, "unclosed block comment in GLSL shader")
				return tokens
			}
			if strings.ContainsRune(src[i+2:i+2+end], '\n') {
				// Keep lineStart only if nothing preceded the comment on its first line and nothing follows yet;
				// in GLSL a block comment acts like a space, so a newline inside it starts a new line.
				lineStart = true
			}
			i += 2 + end + 2
			continue
		}
		if c == '#' && lineStart {
			i = p.scanGLSLDirective(src, base, i)
			lineStart = true
			continue
		}
		lineStart = false
		if glslIdentStart(c) {
			start := i
			i++
			for i < len(src) && glslIdentPart(src[i]) {
				i++
			}
			frag := fragment{src[start:i], base + start}
			if frag.text == "gl_FragColor" {
				p.span(frag, shaderError, "gl_FragColor is not available in GLSL ES 3.00; write to color instead")
			}
			tokens = append(tokens, glslToken{kind: glslIdent, frag: frag})
			continue
		}
		switch c {
		case ';', ',', '[', ']', '{', '}', '(', ')', '=':
			tokens = append(tokens, glslToken{kind: glslPunct, frag: fragment{src[i : i+1], base + i}})
		default:
			tokens = append(tokens, glslToken{kind: glslOther, frag: fragment{src[i : i+1], base + i}})
		}
		i++
	}
	return tokens
}

func (p *parser) scanGLSLDirective(src string, base, hashAt int) int {
	i := hashAt + 1
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	dirStart := i
	for i < len(src) && glslIdentPart(src[i]) {
		i++
	}
	dir := src[dirStart:i]
	if dir == "version" {
		p.span(fragment{src[hashAt:i], base + hashAt}, shaderError, "remove #version; Weftwood adds #version 300 es automatically")
	}
	// Scan to end of directive line (respecting backslash continuations and comments),
	// still rejecting gl_FragColor in macros such as #define OUT gl_FragColor.
	for i < len(src) {
		c := src[i]
		if c == '\n' {
			return i + 1
		}
		if c == '\\' {
			if i+1 < len(src) && src[i+1] == '\n' {
				i += 2
				continue
			}
			if i+2 < len(src) && src[i+1] == '\r' && src[i+2] == '\n' {
				i += 3
				continue
			}
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			return skipGLSLLineComment(src, i+2)
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				p.span(fragment{"/*", base + i}, shaderError, "unclosed block comment in GLSL shader")
				return len(src)
			}
			i += 2 + end + 2
			continue
		}
		if glslIdentStart(c) {
			start := i
			i++
			for i < len(src) && glslIdentPart(src[i]) {
				i++
			}
			if dir != "version" && src[start:i] == "gl_FragColor" {
				p.span(fragment{src[start:i], base + start}, shaderError, "gl_FragColor is not available in GLSL ES 3.00; write to color instead")
			}
			continue
		}
		i++
	}
	return i
}

func skipGLSLLineComment(src string, i int) int {
	for i < len(src) {
		if src[i] == '\\' {
			if i+1 < len(src) && src[i+1] == '\n' {
				i += 2
				continue
			}
			if i+2 < len(src) && src[i+1] == '\r' && src[i+2] == '\n' {
				i += 3
				continue
			}
		}
		if src[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

func glslIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func glslIdentPart(c byte) bool {
	return glslIdentStart(c) || (c >= '0' && c <= '9')
}

func skipToSemi(tokens []glslToken, i int) int {
	for i < len(tokens) && tokens[i].frag.text != ";" {
		i++
	}
	return i
}

func skipBalanced(tokens []glslToken, i int, open, close string) int {
	depth := 0
	for i < len(tokens) {
		switch tokens[i].frag.text {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}
