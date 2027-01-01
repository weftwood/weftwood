package compiler

import (
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Copy is code in which some parts are copied from a .weft file.
type Copy struct {
	Text  string
	parts []clientMapping // in order
}

// Source returns the offset in the .weft file of the byte at an offset of Text.
// It reports false for code that is not from there.
func (c *Copy) Source(at int) (int, bool) {
	i, found := slices.BinarySearchFunc(c.parts, at, func(m clientMapping, at int) int { return m.generated - at })
	if !found {
		i--
	}
	if i < 0 || at >= c.parts[i].generated+len(c.parts[i].source.text) {
		return 0, false
	}
	return c.parts[i].source.at + at - c.parts[i].generated, true
}

// Names tells what the names in a .weft file refer to. Go declares and uses them
// as the generated code does, but does nothing else, so its types can be wrong in
// islands, where the compiler converts numbers. Its copied parts are exact, which
// those of the generated code are not.
type Names struct {
	Path    string
	Go      Copy
	Scope   string   // prefix of the names that a route file keeps to itself; see File
	Router  []string // names that a route file must use
	Props   []int    // offsets of the props that the router sets
	Forms   []Form   // types whose fields are those of an HTML form or of the address
	Made    []Made   // names that the compiler makes from those of a shared form
	Islands []Island
	Failed  *Diagnostic // the first error of a file with syntax errors, which has nothing else here
}

// Form is a struct whose fields are those of an HTML form, of its rows or of the
// address, where they have a name of their own. The
// structs of Copies have the same field names.
type Form struct {
	Type   string
	Copies []string
}

// Made is a name in the generated code of a shared form, such as InvoiceFormState or
// InvoiceFormLinesRow. It starts with the name of the form, and can have that of a
// field with rows in it.
type Made struct {
	Name, Form string
	Rows       string // the field, or ""
}

// PackageNames are the names of the .weft files of one Go package.
type PackageNames struct {
	Dir   string
	Files []Names
	Table []byte // the generated route table
}

// Island is what the TypeScript of an island can see.
type Island struct {
	Name     Name
	Declared []Name // props, states, server functions and the items of rows
	Code     []Name // scripts and event handlers
	Shader   Name

	component component
}

// ReadNames reads the names of the package that dir belongs to.
func ReadNames(dir string, read func(path string) ([]byte, error)) (*PackageNames, error) {
	root, err := owningRoutes(dir)
	if err != nil {
		return nil, err
	}
	if root != "" {
		return readRouteNames(filepath.Clean(root), read)
	}
	dir = filepath.Clean(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := &PackageNames{Dir: dir}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".weft") || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		p := newParser(path, src)
		program := p.parse()
		var forms []routeAction
		if !p.failed() {
			forms = p.planSharedForms(program)
		}
		imports, extra := p.writeSharedForms(forms)
		names := p.names(program, imports, extra)
		if names.Failed == nil {
			for _, a := range forms {
				names.Forms = append(names.Forms, a.names(sharedFormNames(a, compilerPrefix(p.src)).base)...)
				for _, name := range append(a.generated(), a.bindName(), a.bindingName()) {
					names.Made = append(names.Made, Made{Name: name, Form: a.form})
				}
				for _, f := range a.fields {
					if f.kind == "rows" {
						names.Made = append(names.Made, Made{a.rowsType(f), a.form, f.name}, Made{a.rowType(f), a.form, f.name})
					}
				}
			}
		}
		result.Files = append(result.Files, names)
	}
	return result, nil
}

func readRouteNames(root string, read func(string) ([]byte, error)) (*PackageNames, error) {
	tree, diags, err := readRouteTree(root)
	if err != nil {
		return nil, err
	}
	if len(diags) != 0 {
		return nil, errors.New(diags[0].String())
	}
	pkg, err := routePackage(root, tree)
	if err != nil {
		return nil, err
	}
	result := &PackageNames{Dir: root}
	parsed := make(map[*routeSource]*parsedRoute)
	for _, src := range tree.sources {
		data, err := read(src.path)
		if err != nil {
			return nil, err
		}
		parsed[src] = parseRoute(src, pkg, data)
	}
	planPrivateNames(root, pkg, tree, parsed, read)
	for _, src := range tree.sources {
		route := parsed[src]
		if route.failed() {
			result.Files = append(result.Files, Names{Path: src.path, Failed: route.parser.firstError()})
			continue
		}
		imports, extra := route.adapter(src)
		names := route.names(route.program, imports, extra)
		names.Scope, names.Router = src.prefix(), route.scoped(src)
		if route.component != nil {
			for _, param := range route.component.params {
				names.Props = append(names.Props, param.name.at)
			}
		}
		if src.query {
			names.Forms = append(names.Forms, Form{Type: "Query"})
		}
		for _, action := range src.actions {
			if action.shared == "" {
				names.Forms = append(names.Forms, action.names(action.form)...)
			}
		}
		at, err := scopedNames([]byte(names.Go.Text), src.scopes(route), route.literalTypes(src, root))
		if err != nil {
			return nil, err
		}
		names.Go = names.Go.insert(at)
		result.Files = append(result.Files, names)
	}
	result.Table, err = routeTable(pkg, tree)
	return result, err
}

// names returns the form and its rows. base starts the names of its handles.
func (a routeAction) names(base string) []Form {
	forms := []Form{{a.form, []string{a.fieldsType, base + "FieldSet"}}}
	for _, f := range a.fields {
		if f.kind == "rows" {
			forms = append(forms, Form{f.row, []string{a.rowType(f), base + f.name + "RowFieldSet"}})
		}
	}
	return forms
}

// insert puts each text at its offset. They are in order.
func (c *Copy) insert(texts []fragment) Copy {
	var out nameWriter
	from, parts := 0, c.parts
	upTo := func(end int) {
		for from < end {
			for len(parts) > 0 && parts[0].generated+len(parts[0].source.text) <= from {
				parts = parts[1:]
			}
			switch {
			case len(parts) == 0 || parts[0].generated >= end:
				out.WriteString(c.Text[from:end])
				from = end
			case parts[0].generated > from:
				out.WriteString(c.Text[from:parts[0].generated])
				from = parts[0].generated
			default:
				m := parts[0]
				skip := from - m.generated
				stop := min(end, m.generated+len(m.source.text))
				out.copy(fragment{c.Text[from:stop], m.source.at + skip})
				from = stop
			}
		}
	}
	for _, f := range texts {
		upTo(f.at)
		out.WriteString(f.text)
	}
	upTo(len(c.Text))
	return out.result()
}

type nameWriter struct {
	strings.Builder
	parts  []clientMapping
	prefix string
	island bool
	head   bool // {head} shows the prop of the root layout
}

func (w *nameWriter) result() Copy { return Copy{w.String(), w.parts} }

func (w *nameWriter) add(parts ...string) {
	for _, s := range parts {
		w.WriteString(s)
	}
}

func (w *nameWriter) copy(f fragment) {
	if f.text != "" {
		w.parts = append(w.parts, clientMapping{w.Len(), f})
		w.WriteString(f.text)
	}
}

func (p *parser) names(program program, imports, extra string) Names {
	result := Names{Path: p.file.Name(), Failed: p.firstError()}
	if result.Failed != nil {
		return result
	}
	w := &nameWriter{prefix: compilerPrefix(p.src)}
	w.copy(program.header)
	w.add("\nimport ", w.prefix, "IO \"io\"\nimport ", w.prefix, "Render ", strconv.Quote(renderImport),
		"\nimport ", w.prefix, "Late ", strconv.Quote(routeImport), "\n", imports)
	for _, f := range program.goCode {
		w.copy(f)
		w.add("\n")
	}
	for _, c := range program.components {
		w.component(c)
		if c.island != nil && len(c.params) == 1 {
			result.Islands = append(result.Islands, newIsland(c))
		}
	}
	w.add("func ", w.prefix, "Sort[T any](items T, _ bool) T { return items }\n", extra)
	result.Go = w.result()
	return result
}

func (w *nameWriter) component(c component) {
	name, props := c.name.text, w.prefix+"Props"
	w.island, w.head = c.island != nil, c.head
	if w.island {
		if len(c.params) != 1 {
			return // an error
		}
		if typ := c.params[0].typ.text; typ != name+"Props" {
			w.add("type ", name, "Props = ", typ, "\n")
		}
		w.add("func ")
		w.copy(c.name)
		w.add("(", w.prefix, "W ", w.prefix, "IO.Writer, ")
		w.copy(c.params[0].name)
		w.add(" ")
		w.copy(c.params[0].typ)
		w.add(", ", w.prefix, "C ", w.prefix, "Render.Children, ", w.prefix, "O ...", w.prefix, "Render.IslandOptions) error {\n")
		w.states(c.island)
	} else {
		w.add("type ", name, "Props struct {\n")
		for _, param := range c.params {
			w.copy(param.name)
			w.add(" ")
			w.copy(param.typ)
			w.add("\n")
		}
		w.add("}\nfunc ")
		w.copy(c.name)
		w.add("(", w.prefix, "W ", w.prefix, "IO.Writer, ", props, " ", name, "Props, ", w.prefix, "C ", w.prefix, "Render.Children) error {\n")
		for _, param := range c.params {
			w.add(param.name.text, " := ", props, ".", param.name.text, "\n_ = ", param.name.text, "\n")
		}
	}
	w.nodes(c.body)
	w.add("for {}\n}\n")
	w.island = false
}

func (w *nameWriter) states(decl *islandDecl) {
	if decl == nil {
		return
	}
	for _, state := range decl.states {
		w.before("", state.init)
		w.copy(state.name)
		w.add(" := (")
		w.expr("", state.init)
		w.add(")\n_ = ", state.name.text, "\n")
	}
	for _, server := range decl.servers {
		w.add("{\n") // Go code does not see it
		w.copy(server.name)
		w.add(" := (")
		w.copy(server.fn)
		w.add(")\n_ = ", server.name.text, "\n}\n")
	}
}

func (w *nameWriter) use(f fragment) {
	w.before("", f)
	w.add("_ = (")
	w.expr("", f)
	w.add(")\n")
}

func (w *nameWriter) nodes(nodes []node) {
	for _, n := range nodes {
		switch n := n.(type) {
		case interpolation:
			switch {
			case n.text == "children":
			case n.text == "head" && w.head:
				w.add("_ = ", w.prefix, "Render.Children(")
				w.copy(n.fragment)
				w.add(")\n")
			default:
				w.use(n.fragment)
			}
		case element:
			w.element(n)
		case control:
			w.control(n)
		case awaitNode:
			value := w.prefix + "Await"
			w.add("{\n", value, " := (")
			w.copy(n.expr)
			w.add(")\n{\n")
			w.copy(n.name)
			if n.name.text == "_" {
				w.add(" = ")
			} else {
				w.add(" := ")
			}
			if n.live() {
				w.add(w.prefix, "Late.LiveValue(", value, ")\n")
			} else {
				w.add(w.prefix, "Late.AwaitValue(", value, ")\n")
			}
			for i, body := range [][]node{n.body, n.pending, n.failed} {
				if i > 0 {
					w.add("{\n")
				}
				w.nodes(body)
				w.add("}\n")
			}
			w.add("}\n")
		}
	}
}

func (w *nameWriter) element(el element) {
	if !el.call {
		for _, a := range el.attrs {
			if a.dynamic && !strings.HasPrefix(a.name.text, "on:") {
				w.use(a.value)
			}
		}
		w.nodes(el.body)
		return
	}
	for _, name := range []fragment{el.name, el.close} {
		if name.text != "" {
			w.add("_ = ")
			w.copy(name)
			w.add("\n")
		}
	}
	for _, a := range el.attrs {
		if a.dynamic {
			w.before("", a.value)
		}
	}
	w.add("_ = ", el.name.text, "Props{\n")
	for _, a := range el.attrs {
		w.copy(a.name)
		w.add(": ")
		switch {
		case a.dynamic:
			w.expr("", a.value)
		case a.bare:
			w.add("true")
		default:
			w.add(strconv.Quote(a.value.text))
		}
		w.add(",\n")
	}
	w.add("}\n{\n")
	w.nodes(el.body)
	w.add("}\n")
}

func (w *nameWriter) control(c control) {
	w.before(c.kind, c.header)
	w.add(c.kind, " ")
	w.expr(c.kind, c.header)
	w.add(" {\n")
	if c.key != nil {
		w.use(*c.key)
	}
	w.states(c.prelude)
	w.nodes(c.body)
	w.add("}")
	if c.other != nil {
		w.add(" else {\n")
		if c.other.kind == "else" {
			w.nodes(c.other.body)
		} else {
			w.control(*c.other)
		}
		w.add("}")
	}
	w.add("\n")
}

// sorted is a call such as sortBy(items, enabled, item, item.Name, "a", "b"),
// which declares item.
type sorted struct {
	call, items, enabled, item, key fragment
}

func (w *nameWriter) sorts(kind string, f fragment) []sorted {
	if !w.island || !strings.Contains(f.text, "sortBy") {
		return nil
	}
	const wrap = "package p\nvar _ = ("
	prefix, suffix := wrap, ")"
	if kind != "" {
		prefix, suffix = controlPrefix+kind+" ", " {}}"
	}
	tree, err := goparser.ParseFile(token.NewFileSet(), "", prefix+f.text+suffix, goparser.SkipObjectResolution)
	if err != nil {
		return nil // half-written: the places in the tree can be outside the text
	}
	part := func(n ast.Node) fragment {
		start, end := int(n.Pos()-tree.FileStart)-len(prefix), int(n.End()-tree.FileStart)-len(prefix)
		return fragment{f.text[start:end], f.at + start}
	}
	var result []sorted
	ast.Inspect(tree, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 5 {
			return true
		}
		name, _ := call.Fun.(*ast.Ident)
		item, _ := call.Args[2].(*ast.Ident)
		if name == nil || name.Name != "sortBy" || item == nil {
			return true
		}
		result = append(result, sorted{part(call), part(call.Args[0]), part(call.Args[1]), part(item), part(call.Args[3])})
		return false
	})
	return result
}

// before writes the loops that stand for the calls of sortBy in an expression.
func (w *nameWriter) before(kind string, f fragment) {
	for _, s := range w.sorts(kind, f) {
		w.before("", s.items)
		w.before("", s.enabled)
		w.add("for _, ")
		w.copy(s.item)
		w.add(" := range (")
		w.expr("", s.items)
		w.add(") {\n_ = (")
		w.copy(s.key)
		w.add(")\n}\n")
	}
}

// expr writes an expression or the header of an if or for.
func (w *nameWriter) expr(kind string, f fragment) {
	at := f.at
	upTo := func(end int) { w.copy(fragment{f.text[at-f.at : end-f.at], at}) }
	for _, s := range w.sorts(kind, f) {
		upTo(s.call.at)
		w.add(w.prefix, "Sort(")
		w.expr("", s.items)
		w.add(", ")
		w.expr("", s.enabled)
		w.add(")")
		at = s.call.at + len(s.call.text)
	}
	upTo(f.at + len(f.text))
}

func newIsland(c component) Island {
	i := Island{Name: Name(c.name.named()), component: c}
	if c.island.glsl != nil {
		i.Shader = c.island.glsl.named()
	}
	i.script(-1, func(f fragment, declared bool) {
		if declared {
			i.Declared = append(i.Declared, f.named())
		} else {
			i.Code = append(i.Code, f.named())
		}
	})
	return i
}

func (f fragment) named() Name { return Name{f.text, f.at} }

// Script returns TypeScript that declares names in the scopes of the island's
// browser module, around its scripts and event handlers. If without is not
// negative, it leaves out the declaration at that offset. For one in a row it
// returns the row alone, so that no other declaration takes its place.
func (i *Island) Script(without int) Copy { return i.script(without, nil) }

func (i *Island) script(without int, each func(f fragment, declared bool)) Copy {
	w := &nameWriter{}
	found := false
	var row *Copy
	declare := func(f fragment) {
		if each != nil {
			each(f, true)
		}
		if f.at == without {
			found = true
		} else {
			w.add("let ")
			w.copy(f)
			w.add(";\n")
		}
	}
	code := func(before string, f fragment, after string) {
		if each != nil {
			each(f, false)
		}
		w.add(before)
		w.copy(f)
		w.add(after)
	}
	prelude := func(decl *islandDecl) {
		if decl == nil {
			return
		}
		for _, state := range decl.states {
			declare(state.name)
		}
		for _, server := range decl.servers {
			declare(server.name)
		}
		if decl.script != nil {
			script, end := *decl.script, 0
			for { // imports belong to the module
				start := skipJSSpace(script.text, end)
				length := importLength(script.text[start:])
				if length == 0 {
					break
				}
				end = start + length
			}
			code("", fragment{script.text[end:], script.at + end}, "\n;")
		}
	}
	var walk func([]node)
	walk = func(nodes []node) {
		for _, n := range nodes {
			switch n := n.(type) {
			case element:
				for _, a := range n.attrs {
					if a.dynamic && strings.HasPrefix(a.name.text, "on:") {
						code("(", a.value, "\n);\n")
					}
				}
				walk(n.body)
			case control:
				start, parts, before := w.Len(), len(w.parts), found
				if n.key != nil {
					w.add("(() => {\n")
					if item, ok := rowItem(n.header); ok {
						declare(item)
					}
					prelude(n.prelude)
				}
				walk(n.body)
				if n.key != nil {
					w.add("});\n")
					if found && !before && row == nil {
						row = &Copy{w.String()[start:], slices.Clone(w.parts[parts:])}
						for i := range row.parts {
							row.parts[i].generated -= start
						}
					}
				}
				if n.other != nil {
					walk([]node{*n.other})
				}
			}
		}
	}
	w.add("(() => {\n")
	declare(i.component.params[0].name)
	prelude(i.component.island)
	walk(i.component.body)
	w.add("});\n")
	if row != nil {
		return *row
	}
	return w.result()
}

// ScriptText is the script of the island itself, with its imports.
func (i *Island) ScriptText() string {
	if i.component.island.script == nil {
		return ""
	}
	return i.component.island.script.text
}

// rowItem returns the item in the header _, item := range items.
func rowItem(header fragment) (fragment, bool) {
	loop, ok := parseControlStmt("for", " "+header.text+" ").(*ast.RangeStmt)
	if !ok {
		return fragment{}, false
	}
	item, ok := loop.Value.(*ast.Ident)
	if !ok {
		return fragment{}, false
	}
	return fragment{item.Name, header.at + int(item.Pos()) - 1 - len(controlPrefix) - len("for ")}, true
}

var scriptImport = regexp.MustCompile(`(?:\bfrom|\bimport)\s*\(?\s*(?:"([^"\n]*)"|'([^'\n]*)')`)

// ScriptImports returns what a script or a TypeScript file seems to import. It
// can find too much, such as an import in a comment, but not too little.
func ScriptImports(code string) []string {
	var paths []string
	for _, m := range scriptImport.FindAllStringSubmatch(code, -1) {
		paths = append(paths, m[1]+m[2])
	}
	return paths
}

// UniformUses returns the offsets at which the shader uses the uniform with a
// name. It reports false if it cannot tell them from other uses of the name.
func (i *Island) UniformUses(name string) ([]int, bool) {
	p := newParser("", nil)
	tokens := p.tokenizeGLSL(fragment{i.Shader.Text, i.Shader.At})
	var found []int
	uniform := false // it is one of the shader's uniforms
	statement := 0   // the first token of this one
	for n, t := range tokens {
		if strings.ContainsAny(t.frag.text, ";{}") && t.kind == glslPunct {
			statement = n + 1
		}
		if t.kind != glslIdent || t.frag.text != name || n > 0 && tokens[n-1].frag.text == "." {
			continue
		}
		if tokens[statement].frag.text == "uniform" {
			uniform = true
		} else if n > 0 && glslDeclares(tokens[statement:n]) {
			return nil, false // another variable
		}
		found = append(found, t.frag.at)
	}
	for _, line := range glslDirectives(i.Shader.Text) {
		if slices.Contains(glslWord.FindAllString(line, -1), name) {
			return nil, false
		}
	}
	if !uniform {
		return nil, true
	}
	return found, true
}

// CanBeUniform reports whether the island's shader leaves a name free.
func (i *Island) CanBeUniform(name string) error {
	switch {
	case slices.Contains(glslWord.FindAllString(i.Shader.Text, -1), name):
		return fmt.Errorf("the shader already uses the name %s", name)
	case glslReserved[name] || shaderBuiltins[name] || strings.HasPrefix(name, "gl_") || strings.Contains(name, "__"):
		return fmt.Errorf("%s has a meaning in GLSL, and the shader uses this state", name)
	case glslWord.FindString(name) != name:
		return fmt.Errorf("%s is not a valid name in GLSL, and the shader uses this state", name)
	}
	return nil
}

// Words of GLSL ES 3.00, those that it reserves, its functions, and what Weftwood
// declares.
var glslReserved = words("attribute const uniform varying layout centroid flat smooth break continue do for while switch case default if else in out inout float int void bool true false invariant discard return " +
	"mat2 mat3 mat4 mat2x2 mat2x3 mat2x4 mat3x2 mat3x3 mat3x4 mat4x2 mat4x3 mat4x4 vec2 vec3 vec4 ivec2 ivec3 ivec4 bvec2 bvec3 bvec4 uint uvec2 uvec3 uvec4 lowp mediump highp precision struct " +
	"sampler2D sampler3D samplerCube sampler2DShadow samplerCubeShadow sampler2DArray sampler2DArrayShadow isampler2D isampler3D isamplerCube isampler2DArray usampler2D usampler3D usamplerCube usampler2DArray " +
	"coherent volatile restrict readonly writeonly resource atomic_uint noperspective patch sample subroutine common partition active asm class union enum typedef template this goto inline noinline public static extern external interface long short double half fixed unsigned superp input output " +
	"hvec2 hvec3 hvec4 dvec2 dvec3 dvec4 fvec2 fvec3 fvec4 sampler3DRect filter image1D image2D image3D imageCube sampler1D sampler2DRect sizeof cast namespace using " +
	"radians degrees sin cos tan asin acos atan sinh cosh tanh asinh acosh atanh pow exp log exp2 log2 sqrt inversesqrt abs sign floor trunc round roundEven ceil fract mod modf min max clamp mix step smoothstep isnan isinf floatBitsToInt floatBitsToUint intBitsToFloat uintBitsToFloat " +
	"packSnorm2x16 unpackSnorm2x16 packUnorm2x16 unpackUnorm2x16 packHalf2x16 unpackHalf2x16 length distance dot cross normalize faceforward reflect refract matrixCompMult outerProduct transpose determinant inverse " +
	"lessThan lessThanEqual greaterThan greaterThanEqual equal notEqual any all not textureSize texture textureProj textureLod textureOffset texelFetch texelFetchOffset textureProjOffset textureLodOffset textureProjLod textureProjLodOffset textureGrad textureGradOffset textureProjGrad textureProjGradOffset dFdx dFdy fwidth " +
	"main color")

var glslWord = regexp.MustCompile(`[A-Za-z_]\w*`)

// glslDirectives returns the lines that start with #, with their continuations.
func glslDirectives(src string) []string {
	var result []string
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\\\n", " ")
	for line := range strings.Lines(src) {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			result = append(result, line)
		}
	}
	return result
}

// glslDeclares reports whether a name after these tokens of its statement is
// perhaps a declaration: after a type, or after a comma in a list of variables.
func glslDeclares(before []glslToken) bool {
	last := before
	if len(last) == 0 {
		return false
	}
	expression := words("return else case do discard")
	t := last[len(last)-1]
	if t.kind == glslIdent && !expression[t.frag.text] || t.frag.text == "]" && len(last) > 2 && last[0].kind == glslIdent && last[1].frag.text == "[" {
		return true
	}
	if t.frag.text != "," {
		return false
	}
	depth := 0
	for _, t := range before {
		switch t.frag.text {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		}
	}
	// for (int a = 0, b = 1; ...) declares in parentheses.
	loop := len(before) > 1 && before[0].frag.text == "for"
	if loop {
		depth, before = depth-1, before[2:]
	}
	return depth <= 0 && len(before) > 1 && before[0].kind == glslIdent && !expression[before[0].frag.text] &&
		(before[1].kind == glslIdent || before[1].frag.text == "[")
}
