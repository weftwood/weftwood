package compiler

import (
	"go/ast"
	"go/token"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type islandPlan struct {
	root       islandElement
	states     []islandState
	servers    []serverFunc
	shader     *islandShader
	propsAlias bool
	props      *wireType
	wire       []string // sorted JSON keys of the props that the browser reads
	wholeWire  bool     // it may read any
	uses       []string // components of other packages in the markup
	std        []string // functions of the standard library in the expressions
}

type islandState struct {
	name     fragment
	goID     string
	init     islandExpr
	computed bool
}

// Values that no state can change have no binding, and an id of 0.
type islandText struct {
	id    int
	value islandExpr
}

type islandElement struct {
	tag         string
	id          int
	void        bool
	selfClosing bool
	attrs       []islandAttr
	body        []islandNode
	list        *islandList
	textBinding bool // the browser updates the text of a textarea
}

// text returns the value of <textarea>{value}</textarea>.
func (el islandElement) text() (islandText, bool) {
	if el.tag != "textarea" || len(el.body) != 1 {
		return islandText{}, false
	}
	text, ok := el.body[0].(islandText)
	return text, ok
}

type islandAttr struct {
	attribute
	value *islandExpr
	fixed bool // the browser never changes it
	event string
	mode  string
}

type islandBranch struct {
	id        int
	condition *islandExpr
	header    fragment
	adoptOnly bool
	yes, no   []islandNode
}

type islandList struct {
	id     int
	item   string
	goID   string
	items  islandExpr
	key    islandExpr
	row    islandElement
	rest   []islandNode // what follows the element in each row
	states []islandState
	script *fragment
}

type islandOpaque struct {
	id   int
	node node
}

type islandNode interface{ islandNode() }

func (literal) islandNode()       {}
func (islandText) islandNode()    {}
func (islandElement) islandNode() {}
func (islandBranch) islandNode()  {}
func (islandOpaque) islandNode()  {}

type islandPlanner struct {
	exprCompiler
	nextID    int
	mutable   map[string]bool
	hasScript bool
	canvas    int // source offset of the canvas a shader draws on, or -1
	canvasID  int // its binding ID, or 0 if it is the root

	components *islandComponents
	file       *weftFile // that declares the markup
	uses       *[]string
	inlined    *inlining // nil in the markup of the island itself
}

func (p *parser) planIslands(program *program, siblings packageReader) {
	if !slices.ContainsFunc(program.components, func(c component) bool { return c.island != nil }) {
		return
	}
	p.emptyLists = emptyLists(program)
	pkg, imp := p.wirePackage(siblings)
	prefix := compilerPrefix(p.src)
	components := &islandComponents{p, imp, make(map[string][]*weftFile)}
	file := &weftFile{p: p, program: *program, pkg: pkg, specs: imp.specs}
	if p.lineName == "" && imp.module != "" { // the components of a route file are its own
		file.dir = filepath.Dir(p.file.Name())
	}
	for i := range program.components {
		c := &program.components[i]
		if c.island == nil {
			continue
		}
		if len(c.params) != 1 {
			p.span(c.name, wireError, "island component requires exactly one named wire struct parameter")
			continue
		}
		param := c.params[0]
		if islandBuiltins[param.name.text] {
			p.span(param.name, islandError, "props name %q is reserved; choose another identifier", param.name.text)
			continue
		}
		for _, name := range []string{"bool", "error", "false", "float64", "int64", "len", "make", "string", "true"} {
			if pkg.Scope().Lookup(name) != nil {
				p.span(c.name, islandError, "package declaration %q shadows a Go builtin used by islands; rename it", name)
			}
		}
		wire := p.propsType(param, pkg, imp)
		if wire == nil {
			continue
		}
		if pkg.Scope().Lookup(c.name.text) != nil {
			p.span(c.name, islandError, "island name conflicts with a package declaration; rename the component")
			continue
		}
		ctx := islandPlanner{
			exprCompiler: exprCompiler{p, prefix, exprScope{param.name.text: {goCode: param.name.text, jsCode: param.name.text, typ: wire}}, pkg, imp.specs, nil, new([]string), false},
			mutable:      make(map[string]bool),
			hasScript:    c.island.script != nil,
			canvas:       -1,
			components:   components,
			file:         file,
		}
		plan := &islandPlan{props: wire, propsAlias: param.typ.text != c.name.text+"Props"}
		if plan.propsAlias && pkg.Scope().Lookup(c.name.text+"Props") != nil {
			p.span(param.typ, wireError, "use %sProps as the wire DTO or rename the conflicting declaration", c.name.text)
			continue
		}
		ctx.uses, ctx.std, p.refs.props = &plan.uses, &plan.std, param.name.text
		plan.states = ctx.states(c.island.states, prefix+"State")
		plan.servers = p.serverFuncs(c.island.servers, pkg, imp)
		names := map[string]bool{param.name.text: true}
		for _, state := range c.island.states {
			names[state.name.text] = true
		}
		for _, server := range c.island.servers {
			if names[server.name.text] || sharedNames[server.name.text] {
				p.span(server.name, islandError, "the name %q is taken; choose another identifier", server.name.text)
			}
			names[server.name.text] = true
		}
		body := meaningful(c.body)
		if len(body) != 1 {
			p.span(c.name, islandError, "give the island exactly one real HTML root element")
			continue
		}
		root, ok := body[0].(element)
		if !ok || root.call {
			p.span(c.name, islandError, "give the island exactly one real HTML root element")
			continue
		}
		if c.island.glsl != nil {
			plan.shader = p.parseShader(*c.island.glsl, plan.states)
			ctx.canvas = p.shaderCanvas(c.name, root)
		}
		plan.root = ctx.element(root, "", false, true)
		if plan.shader != nil {
			plan.shader.canvas = ctx.canvasID
		}
		c.island.plan = plan
	}
}

func (ctx *islandPlanner) states(decls []stateDecl, prefix string) []islandState {
	var states []islandState
	for i, decl := range decls {
		name := decl.name.text
		if _, exists := ctx.scope[name]; exists || sharedNames[name] {
			ctx.parser.span(decl.name, islandError, "state name %q conflicts with a shared name; choose another identifier", name)
			continue
		}
		init, ok := ctx.emptyList(decl)
		if !ok {
			init = ctx.parse(decl.init)
		}
		if init == nil {
			continue
		}
		goID := prefix + strconv.Itoa(i)
		states = append(states, islandState{decl.name, goID, *init, decl.computed})
		ctx.scope[name] = *ctx.ref(goID, name+"()", init.typ)
		ctx.mutable[name] = true
	}
	return states
}

func meaningful(body []node) []node {
	return slices.DeleteFunc(slices.Clone(body), func(n node) bool {
		lit, ok := n.(literal)
		return ok && strings.Trim(string(lit), " \t\r\n\f") == ""
	})
}

func meaningfulNodes(body []islandNode) []islandNode {
	return slices.DeleteFunc(body, func(n islandNode) bool {
		lit, ok := n.(literal)
		return ok && strings.Trim(string(lit), " \t\r\n\f") == ""
	})
}

func (ctx *islandPlanner) id() int {
	ctx.nextID++
	return ctx.nextID
}

func (ctx *islandPlanner) nodes(body []node, parent string, recreate bool) []islandNode {
	var out []islandNode
	for _, n := range body {
		switch n := n.(type) {
		case literal:
			ctx.checkLiteral(n, parent)
			out = append(out, n)
		case element:
			if n.server {
				out = append(out, ctx.opaque(n, n.name, parent, recreate))
			} else if n.call {
				out = append(out, ctx.inline(n, parent, recreate)...)
			} else {
				out = append(out, ctx.element(n, parent, recreate, false))
			}
		case interpolation:
			if ctx.inlined != nil && n.text == "children" {
				out = append(out, ctx.inlined.children(parent, recreate)...)
				continue
			}
			if textContainer(parent) {
				ctx.parser.span(n.fragment, islandError, "interpolate text inside an element instead of directly inside <%s>", parent)
				continue
			}
			fixed := ctx.fixed(n.fragment, recreate)
			v := ctx.tryExpr(n.fragment, fixed)
			if v == nil && fixed && ctx.inlined == nil {
				ctx.checkOpaque(n, parent)
				out = append(out, islandOpaque{0, n})
				continue
			}
			if v == nil {
				v = ctx.parse(n.fragment)
			}
			if scalar(v) {
				text := islandText{value: *v}
				if !fixed {
					text.id = ctx.id()
				}
				out = append(out, text)
			} else if v != nil {
				ctx.parser.span(n.fragment, exprError, "interpolate a string, boolean, integer, or float field")
			}
		case control:
			if n.key != nil {
				ctx.parser.span(*n.key, islandError, "put a keyed range directly inside a parent dedicated to its rows")
				continue
			}
			out = append(out, ctx.control(n, parent, recreate))
		case awaitNode:
			// In an island, already diagnosed during parsing.
			if ctx.inlined != nil {
				ctx.parser.span(n.keyword, islandError, "late sections need the server")
			}
		}
	}
	return out
}

// fixed reports whether a value keeps what the server wrote. The browser needs
// the others, and those in markup that it creates itself.
func (ctx *islandPlanner) fixed(f fragment, recreate bool) bool {
	return !recreate && !nameIn(f, ctx.mutable) && f.text != "children"
}

// tryExpr translates an expression if it can. Markup that only the server writes can
// call anything in Go, so its calls need no translation.
func (ctx *islandPlanner) tryExpr(f fragment, fixed bool) *islandExpr {
	preview := *ctx.parser
	preview.diagnostics = nil
	probe := ctx.exprCompiler
	probe.parser = &preview
	probe.goOnly = fixed
	return probe.parse(f)
}

func (ctx *islandPlanner) control(n control, parent string, recreate bool) islandNode {
	if n.kind != "if" && ctx.inlined != nil {
		ctx.parser.span(n.header, islandError, "a loop needs a key; write it in the island, around the component")
		return literal("")
	}
	if n.kind != "if" {
		return ctx.opaque(n, n.header, parent, recreate)
	}
	adoptOnly := !recreate && !nameIn(n.header, ctx.mutable)
	cond := ctx.tryExpr(n.header, adoptOnly)
	if cond == nil && (!adoptOnly || ctx.inlined != nil) {
		cond = ctx.parse(n.header)
		if cond == nil {
			return literal("")
		}
	}
	if cond != nil && cond.typ.kind != wireBool {
		ctx.parser.span(n.header, exprError, "an island if condition must be boolean")
		return literal("")
	}
	branch := islandBranch{
		id: ctx.id(), condition: cond, header: n.header, adoptOnly: adoptOnly,
		yes: ctx.nodes(n.body, parent, !adoptOnly),
	}
	if n.other != nil {
		if n.other.kind == "else" {
			branch.no = ctx.nodes(n.other.body, parent, !adoptOnly)
		} else {
			branch.no = []islandNode{ctx.control(*n.other, parent, !adoptOnly)}
		}
	}
	if adoptOnly && !bound(branch.yes) && !bound(branch.no) {
		branch.id = 0
	}
	return branch
}

// bound reports whether the browser has something to do in nodes.
func bound(nodes []islandNode) bool {
	return slices.ContainsFunc(nodes, func(n islandNode) bool {
		switch n := n.(type) {
		case islandText:
			return n.id != 0
		case islandElement:
			return n.id != 0 || bound(n.body)
		case islandBranch:
			return n.id != 0
		}
		return false
	})
}

func (ctx *islandPlanner) opaque(n node, at fragment, parent string, recreate bool) islandOpaque {
	if recreate {
		ctx.parser.span(at, islandError, "browser-created branches and rows need shared markup; move Go-only markup outside this range")
		return islandOpaque{}
	}
	ctx.checkOpaque(n, parent)
	return islandOpaque{ctx.id(), n}
}

func (ctx *islandPlanner) checkOpaque(n node, parent string) {
	check := func(f fragment) {
		if f.text == "children" || nameIn(f, ctx.mutable) {
			ctx.parser.span(f, islandError, "Go-only markup cannot reference state or children; use shared markup or move the expression outside the island")
		}
	}
	switch n := n.(type) {
	case literal:
		ctx.checkLiteral(n, parent)
	case interpolation:
		check(n.fragment)
		if textContainer(parent) {
			ctx.parser.span(n.fragment, islandError, "place interpolated text inside a child element of <%s>", parent)
		}
	case element:
		switch {
		case !n.call:
			ctx.checkElement(n, parent, false)
		case !n.server:
			ctx.parser.span(n.name, islandError, "use <server:Component .../> for a fixed server-only component call inside an island")
			return
		case restrictedChildren[parent] != nil:
			ctx.parser.span(n.name, islandError, "put server component calls outside <%s>, which restricts its children", parent)
		}
		for _, a := range n.attrs {
			if a.name.text == currentAttr {
				ctx.parser.span(a.name, islandError, "weft:current is not supported in island components")
			}
			if strings.HasPrefix(a.name.text, "on:") {
				ctx.parser.span(a.name, islandError, "move event bindings out of Go-only markup")
			}
			if a.dynamic {
				check(a.value)
			}
		}
		for _, child := range n.body {
			ctx.checkOpaque(child, n.name.text)
		}
	case control:
		check(n.header)
		if n.key != nil {
			ctx.parser.span(*n.key, islandError, "move keyed ranges out of Go-only markup")
		}
		for _, child := range n.body {
			ctx.checkOpaque(child, parent)
		}
		if n.other != nil {
			ctx.checkOpaque(*n.other, parent)
		}
	case awaitNode:
		// Already diagnosed during parsing.
	}
}

func (ctx *islandPlanner) element(n element, parent string, recreate, root bool) islandElement {
	ctx.checkElement(n, parent, root)
	out := islandElement{tag: n.name.text, void: n.void, selfClosing: n.selfClosing}
	for _, a := range n.attrs {
		if a.name.text == currentAttr {
			ctx.parser.span(a.name, islandError, "weft:current is not supported in island components")
			continue
		}
		attr := islandAttr{attribute: a}
		if strings.HasPrefix(a.name.text, "on:") {
			attr.event = strings.TrimPrefix(a.name.text, "on:")
			if !a.dynamic || !eventName.MatchString(attr.event) || !validEventHandler(a.value.text) {
				ctx.parser.span(a.name, scriptError, "use on:event={handler} with an identifier or arrow function")
			} else if eventIdentifier.MatchString(a.value.text) && !ctx.hasScript {
				ctx.parser.span(a.value, scriptError, "declare the event handler in a TypeScript fence or use an inline arrow")
			}
		} else if a.dynamic {
			attr.mode = bindingMode(out.tag, a.name.text, inputType(n))
			attr.fixed = ctx.fixed(a.value, recreate)
			attr.value = ctx.tryExpr(a.value, attr.fixed)
			if attr.value == nil && (!attr.fixed || ctx.inlined != nil) {
				attr.value = ctx.parse(a.value)
			}
			if attr.value != nil {
				switch {
				case booleanAttrs[a.name.text] && attr.value.typ.kind != wireBool:
					ctx.parser.span(a.value, exprError, "boolean attribute %s requires a boolean", a.name.text)
				case urlAttrs[a.name.text] && attr.value.typ.kind != wireString:
					ctx.parser.span(a.value, exprError, "URL attribute %s requires a string", a.name.text)
				case !scalar(attr.value):
					ctx.parser.span(a.value, exprError, "attribute %s requires a string, boolean, integer, or float", a.name.text)
				}
			}
		}
		out.attrs = append(out.attrs, attr)
		if (attr.event != "" || attr.value != nil && !attr.fixed) && out.id == 0 {
			out.id = ctx.id()
		}
	}
	if n.name.at == ctx.canvas && !root {
		if out.id == 0 {
			out.id = ctx.id()
		}
		ctx.canvasID = out.id
	}
	body := meaningful(n.body)
	if len(body) == 1 {
		if c, ok := body[0].(control); ok && c.key != nil {
			out.list = ctx.list(c, out.tag)
			if out.id == 0 {
				out.id = ctx.id()
			}
			ctx.choice(&out)
			return out
		}
	}
	out.body = ctx.nodes(n.body, out.tag, recreate)
	if text, ok := out.text(); ok && text.id != 0 {
		// A textarea holds no markers. The browser finds the element instead.
		text.id = 0
		out.body[0] = text
		out.textBinding = true
		if out.id == 0 {
			out.id = ctx.id()
		}
	}
	ctx.choice(&out)
	return out
}

// choice makes the browser apply the value of a select, even one that no state
// can change, if the browser can change its options.
func (ctx *islandPlanner) choice(el *islandElement) {
	for i := range el.attrs {
		a := &el.attrs[i]
		if a.mode != "select" || !a.fixed || el.list == nil && !changesOptions(el.body) {
			continue
		}
		if a.value == nil {
			if a.value = ctx.parse(a.attribute.value); a.value == nil {
				return
			}
		}
		a.fixed = false
		if el.id == 0 {
			el.id = ctx.id()
		}
	}
}

func changesOptions(nodes []islandNode) bool {
	return slices.ContainsFunc(nodes, func(n islandNode) bool {
		switch n := n.(type) {
		case islandElement:
			return n.list != nil || changesOptions(n.body) ||
				slices.ContainsFunc(n.attrs, func(a islandAttr) bool { return a.name.text == "value" && a.value != nil && !a.fixed })
		case islandBranch:
			return !n.adoptOnly || changesOptions(n.yes) || changesOptions(n.no)
		}
		return false
	})
}

func (ctx *islandPlanner) list(c control, parent string) *islandList {
	// The Go parser already validated the range header; rebuild it with a
	// single leading space so the expression offset maps back to .weft.
	header := fragment{" " + c.header.text + " ", c.header.at - 1}
	stmt, ok := parseControlStmt("for", header.text).(*ast.RangeStmt)
	if !ok {
		return nil
	}
	index, iOK := stmt.Key.(*ast.Ident)
	item, vOK := stmt.Value.(*ast.Ident)
	if !iOK || !vOK || index.Name != "_" || item.Name == "_" || stmt.Tok != token.DEFINE {
		ctx.parser.span(c.header, islandError, "use for _, item := range items key={item.ID}")
		return nil
	}
	offset := len(controlPrefix) + len("for")
	f := fragment{strings.Repeat(" ", offset) + header.text, header.at - offset}
	items := ctx.parse(subexpr(f, stmt.X))
	if items == nil {
		return nil
	}
	if items.typ.kind != wireSlice {
		ctx.parser.span(c.header, exprError, "keyed ranges require a shared slice")
		return nil
	}
	body := meaningful(c.body)
	var row element
	if len(body) > 0 {
		row, ok = body[0].(element)
	}
	if len(body) == 0 || !ok || row.server {
		ctx.parser.span(c.header, islandError, "start each row of a keyed range with a real HTML element")
		return nil
	}
	if _, shadowed := ctx.scope[item.Name]; shadowed || sharedNames[item.Name] {
		ctx.parser.span(c.header, islandError, "the row item shadows a shared name; choose another identifier")
		return nil
	}
	id := ctx.id()
	goID := ctx.prefix + "Item" + strconv.Itoa(id)
	keyCompiler := ctx.exprCompiler
	keyCompiler.scope = exprScope{item.Name: *ctx.ref(goID, item.Name, items.typ.elem)}
	key := keyCompiler.parse(*c.key)
	if key != nil && key.typ.kind != wireInt && key.typ.kind != wireString {
		ctx.parser.span(*c.key, exprError, "use a string or integer row key")
		key = nil
	}
	if key == nil {
		return nil
	}
	ctx.scope[item.Name] = *ctx.ref(goID, item.Name+"()", items.typ.elem)
	ctx.mutable[item.Name] = true
	plan := &islandList{id: id, item: item.Name, goID: goID, items: *items, key: *key}
	hasScript := ctx.hasScript
	if c.prelude != nil {
		plan.states = ctx.states(c.prelude.states, goID+"State")
		plan.script = c.prelude.script
		ctx.hasScript = hasScript || plan.script != nil
	}
	if row.call {
		nodes := meaningfulNodes(ctx.inline(row, parent, true))
		first, ok := islandElement{}, false
		if len(nodes) > 0 {
			first, ok = nodes[0].(islandElement)
		}
		if ok {
			plan.row, plan.rest = first, nodes[1:]
		} else if !ctx.parser.failed() {
			ctx.parser.span(row.name, islandError, "start each row of a keyed range with a real HTML element, also in <%s>", row.name.text)
		}
	} else {
		plan.row = ctx.element(row, parent, true, false)
	}
	plan.rest = append(plan.rest, ctx.nodes(body[1:], parent, true)...)
	ctx.hasScript = hasScript
	for _, state := range plan.states {
		delete(ctx.scope, state.name.text)
		delete(ctx.mutable, state.name.text)
	}
	delete(ctx.scope, item.Name)
	delete(ctx.mutable, item.Name)
	return plan
}

var eventName = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)
var eventHandler = regexp.MustCompile(`(?s)^(?:[$_a-zA-Z][$_a-zA-Z0-9]*|(?:async\s+)?(?:[$_a-zA-Z][$_a-zA-Z0-9]*|\([^)]*\))\s*=>.+)$`)

var eventIdentifier = regexp.MustCompile(`^[$_a-zA-Z][$_a-zA-Z0-9]*$`)
var islandBuiltins = words("bool error false float64 int64 len make sortBy string true")
var sharedNames = words("false float64 len sortBy true")

func validEventHandler(s string) bool {
	if !eventHandler.MatchString(s) {
		return false
	}
	// A top-level comma would turn an arrow into a comma expression when
	// parenthesized in the generated module. Leave TS syntax to esbuild.
	scan := newParser("", []byte(s)).goScanner(0)
	depth := 0
	for t := scan(); t.kind != token.EOF; t = scan() {
		switch t.kind {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		case token.COMMA:
			if depth == 0 {
				return false
			}
		}
	}
	return true
}

var reservedAttrs = words("data-island data-on data-state data-weft data-module data-k data-w-b")
var unsupportedIslandTags = words("html head body base title meta link template object embed frameset frame param applet image keygen listing isindex nobr noframes noscript script style iframe xmp noembed")
var restrictedChildren = map[string]map[string]bool{
	"table":    words("caption colgroup thead tbody tfoot"),
	"colgroup": words("col"),
	"thead":    words("tr"),
	"tbody":    words("tr"),
	"tfoot":    words("tr"),
	"tr":       words("td th"),
	"select":   words("option optgroup"),
	"optgroup": words("option"),
	"option":   {},
	"textarea": {},
}
var restrictedParents = map[string]map[string]bool{
	"caption":  words("table"),
	"colgroup": words("table"),
	"col":      words("colgroup"),
	"thead":    words("table"),
	"tbody":    words("table"),
	"tfoot":    words("table"),
	"option":   words("select optgroup datalist"),
	"optgroup": words("select"),
	"dt":       words("dl"),
	"dd":       words("dl"),
	"rt":       words("ruby"),
	"rp":       words("ruby"),
}

func textContainer(parent string) bool {
	return restrictedChildren[parent] != nil && parent != "option" && parent != "textarea"
}

func (ctx *islandPlanner) checkLiteral(s literal, parent string) {
	text := string(s)
	comment := strings.HasPrefix(text, "<!--")
	if text == "<!doctype html>" {
		ctx.parser.error(ctx.parser.i, islandError, "put the doctype outside the island")
	}
	if !comment && textContainer(parent) && strings.Trim(html.UnescapeString(text), " \t\r\n\f") != "" {
		ctx.parser.error(ctx.parser.i, islandError, "put text inside an element allowed by <%s>", parent)
	}
}

func (ctx *islandPlanner) checkElement(n element, parent string, root bool) {
	tag := n.name.text
	if n.svg && root {
		ctx.parser.span(n.name, svgError, "put SVG inside an HTML island root")
	}
	if n.svg {
		ctx.checkSVGChildren(n)
	} else if unsupportedIslandTags[tag] {
		ctx.parser.span(n.name, islandError, "use a supported HTML element for island markup instead of <%s>", tag)
	}
	if allowed := restrictedChildren[parent]; allowed != nil && !allowed[tag] {
		ctx.parser.span(n.name, nestingError, "<%s> is not supported directly inside <%s>", tag, parent)
	}
	if allowed := restrictedParents[tag]; !root && allowed != nil && !allowed[parent] {
		ctx.parser.span(n.name, nestingError, "<%s> needs a valid explicit parent", tag)
	}
	typ := inputType(n)
	for _, a := range n.attrs {
		name := a.name.text
		switch {
		case reservedAttrs[name]:
			ctx.parser.span(a.name, islandError, "%s is reserved for compiler markers; choose a different attribute", name)
		case (strings.HasPrefix(name, "on") && !strings.HasPrefix(name, "on:")) || name == "style" || name == "srcdoc" || name == "is":
			ctx.parser.span(a.name, unsafeContext, "attribute %s is unsupported in islands; use on:event or external CSS where applicable", name)
		case a.dynamic && takesSources(tag, name):
			ctx.parser.span(a.name, unsafeContext, "dynamic %q on <%s> is not supported in an island%s", name, tag, srcsetInIsland)
		case a.dynamic && tag == "textarea" && name == "value":
			ctx.parser.span(a.name, islandError, "put the text of a textarea between its tags: <textarea>{text}</textarea>")
		case a.dynamic && name == "selected":
			ctx.parser.span(a.name, islandError, "choose the option with value={...} on the <select>")
		case a.dynamic && tag == "input" && name == "value" && !inputValueTypes[typ]:
			ctx.parser.span(a.name, islandError, "dynamic input value needs a static type other than file and image")
		case a.dynamic && tag == "input" && name == "checked" && typ != "checkbox" && typ != "radio":
			ctx.parser.span(a.name, islandError, "dynamic checked requires a static checkbox or radio type")
		}
	}
	if tag == "textarea" {
		for _, child := range n.body {
			if expr, ok := child.(interpolation); ok && len(n.body) > 1 {
				ctx.parser.span(expr.fragment, islandError, "a textarea in an island takes one value with nothing around it, not even spaces: <textarea>{text}</textarea>")
				break
			}
		}
	}
}

var inputValueTypes = words("text search tel password email url number range date time datetime-local month week color checkbox radio hidden button submit reset")

func inputType(el element) string {
	for _, a := range el.attrs {
		if a.name.text == "type" && !a.dynamic {
			return strings.ToLower(a.value.text)
		}
		if a.name.text == "type" {
			return ""
		}
	}
	return "text"
}

func bindingMode(tag, name, typ string) string {
	switch {
	case tag == "input" && name == "value":
		if inputTextTypes[typ] {
			return "input-text"
		}
		if typ == "number" || typ == "range" {
			return "number"
		}
		return "value"
	case tag == "select" && name == "value":
		return "select"
	case tag == "input" && name == "checked":
		return "checked"
	case booleanAttrs[name]:
		return "boolean"
	case urlAttrs[name]:
		return "url"
	default:
		return "attribute"
	}
}

var inputTextTypes = words("text search tel password email url")
