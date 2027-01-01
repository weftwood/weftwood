package lsp

import (
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/weftwood/weftwood/compiler"
)

// object is the Go object whose name is at offset, or nil.
func (c *checked) object(path string, offset int) types.Object {
	start, end := c.texts[path].word(offset)
	id := c.idents[path][start]
	if id == nil || start == end {
		return nil
	}
	if obj := c.info.Uses[id]; obj != nil {
		return obj
	}
	return c.info.Defs[id]
}

func (c *checked) component(path string, offset int) *compiler.Component {
	f := c.file(path)
	if f == nil {
		return nil
	}
	var last *compiler.Component
	for i := range f.Components {
		if f.Components[i].Name.At <= offset {
			last = &f.Components[i]
		}
	}
	return last
}

// state finds the state or computed value of an island named at offset. A row's
// state can have the same name as another row's, so the nearest one before wins.
func (c *checked) state(path string, offset int) *compiler.State {
	t := c.texts[path]
	start, end := t.word(offset)
	island := c.component(path, offset)
	if island == nil || !island.Island || start > 0 && t.src[start-1] == '.' {
		return nil
	}
	var found *compiler.State
	for i, s := range island.States {
		if s.Name.Text == t.src[start:end] && (found == nil || s.Name.At <= offset) {
			found = &island.States[i]
		}
	}
	return found
}

func (c *checked) hover(path string, offset int) string {
	if s := c.state(path, offset); s != nil {
		kind := "state"
		if s.Computed {
			kind = "computed"
		} else if s.Server {
			kind = "server"
		}
		return kind + " " + s.Name.Text + " = " + s.Init.Text
	}
	obj := c.object(path, offset)
	if obj == nil {
		return ""
	}
	if props := componentProps(obj); props != nil {
		return c.signature(obj, props)
	}
	return c.describe(obj)
}

func (c *checked) signature(obj types.Object, props *types.Struct) string {
	var params []string
	for f := range props.Fields() {
		params = append(params, f.Name()+" "+c.clean(types.TypeString(f.Type(), c.qualify)))
	}
	return "component " + c.clean(obj.Name()) + "(" + strings.Join(params, ", ") + ")"
}

// componentProps returns the props of a component, or nil. An app can also name
// another package's component: var Card = ui.Card and type CardProps = ui.CardProps.
func componentProps(obj types.Object) *types.Struct {
	if obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() || !obj.Exported() && !strings.HasPrefix(obj.Name(), "weftRoute") {
		return nil
	}
	switch obj.(type) {
	case *types.Func, *types.Var:
	default:
		return nil
	}
	sig, ok := obj.Type().(*types.Signature)
	if !ok || sig.Params().Len() < 3 {
		return nil
	}
	named := propsOf(obj)
	if named == nil || !types.Identical(named.Type(), sig.Params().At(1).Type()) {
		return nil
	}
	props, _ := named.Type().Underlying().(*types.Struct)
	return props
}

// propsOf returns the type with the name of a component's props, or nil.
func propsOf(obj types.Object) types.Object {
	scope := obj.Pkg().Scope()
	if named := scope.Lookup(obj.Name() + "Props"); named != nil {
		return named
	}
	// An island can be private to its file while the type is for all files.
	return scope.Lookup(compiler.SourceNames(obj.Name()) + "Props")
}

var goroot = sync.OnceValue(func() string {
	out, err := goCommand("", "env", "GOROOT").Output()
	if err != nil {
		return runtime.GOROOT()
	}
	return strings.TrimSpace(string(out))
})

func (c *checked) definition(path string, offset int, read func(string) ([]byte, error)) *location {
	at := func(path string, t *text, start, length int) *location {
		return &location{uriOf(path), t.span(start, start+length)}
	}
	t := c.texts[path]
	if s := c.state(path, offset); s != nil {
		return at(path, t, s.Name.At, len(s.Name.Text))
	}
	obj := c.object(path, offset)
	if obj == nil {
		// A function in the script of an island.
		start, end := t.word(offset)
		if island := c.component(path, offset); island != nil && island.Script.Text != "" && start < end {
			declared := regexp.MustCompile(`\b(?:const|let|var|function\*?|class)\s+(` + regexp.QuoteMeta(t.src[start:end]) + `)\b`)
			if m := declared.FindStringSubmatchIndex(island.Script.Text); m != nil {
				return at(path, t, island.Script.At+m[2], end-start)
			}
		}
		return nil
	}
	if field := c.props[obj]; field != nil {
		obj = field
	}
	if pkg, ok := obj.(*types.PkgName); ok {
		obj = firstObject(pkg.Imported())
		if obj == nil {
			return nil
		}
	}
	if !obj.Pos().IsValid() {
		return nil
	}
	name := c.clean(obj.Name())
	if target, start, exact := c.place(obj.Pos()); exact {
		return at(target, c.texts[target], start, len(name))
	}
	pos := c.fset.Position(obj.Pos())
	if rest, ok := strings.CutPrefix(filepath.ToSlash(pos.Filename), "$GOROOT/"); ok {
		pos.Filename = filepath.Join(goroot(), rest)
	}
	if strings.HasSuffix(pos.Filename, ".weft") {
		return c.importedDefinition(obj, filepath.Base(pos.Filename), read)
	}
	if !filepath.IsAbs(pos.Filename) {
		return nil
	}
	src, err := read(pos.Filename)
	if err != nil {
		return nil
	}
	// Other packages give the line. Look for the name in it.
	target := newText(string(src))
	start, end := target.line(pos.Line - 1)
	if m := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).FindStringIndex(target.src[start:end]); m != nil {
		start += m[0]
	}
	return at(pos.Filename, target, start, min(len(name), end-start))
}

// importedDefinition finds a name that another package declares in a .weft file.
// Compiled packages do not keep its line.
func (c *checked) importedDefinition(obj types.Object, file string, read func(string) ([]byte, error)) *location {
	dir := c.exports.dirs[obj.Pkg().Path()]
	path := filepath.Join(dir, file)
	src, err := read(path)
	if dir == "" || err != nil {
		return nil
	}
	t, name := newText(string(src)), obj.Name()
	at := func(start int) *location {
		return &location{uriOf(path), t.span(start, start+len(name))}
	}
	field, _ := obj.(*types.Var)
	for _, d := range compiler.Components(path, src) {
		if d.Name.Text == name && (field == nil || !field.IsField()) {
			return at(d.Name.At)
		}
		if field == nil || !field.IsField() {
			continue
		}
		props, ok := obj.Pkg().Scope().Lookup(d.Name.Text + "Props").(*types.TypeName)
		if !ok {
			continue
		}
		if s, ok := props.Type().Underlying().(*types.Struct); ok && slices.Contains(slices.Collect(s.Fields()), field) {
			for _, param := range d.Params {
				if param.Name.Text == name {
					return at(param.Name.At)
				}
			}
		}
	}
	declared := regexp.MustCompile(`(?m)^(?:\s*|(?:type|var|const|func)\s+|func\s*\([^)]*\)\s*)(` + regexp.QuoteMeta(name) + `)\b`)
	if m := declared.FindStringSubmatchIndex(t.src); m != nil {
		return at(m[2])
	}
	return nil
}

// firstObject stands for an imported package: its first component or name.
func firstObject(pkg *types.Package) types.Object {
	for _, name := range pkg.Scope().Names() {
		if obj := pkg.Scope().Lookup(name); obj.Exported() && obj.Pos().IsValid() {
			return obj
		}
	}
	return nil
}

func (c *checked) symbols(path string) []symbol {
	t, result := c.texts[path], []symbol{}
	f := c.file(path)
	if f == nil {
		return result
	}
	for i, d := range f.Components {
		end := len(t.src)
		if i+1 < len(f.Components) {
			end = f.Components[i+1].Name.At
		}
		end = max(d.Name.At+len(d.Name.Text), strings.LastIndexByte(t.src[:end], '}')+1)
		s := symbol{Name: d.Name.Text, Kind: symbolClass, Detail: "component",
			Range: t.span(d.Name.At, end), SelectionRange: t.span(d.Name.At, d.Name.At+len(d.Name.Text))}
		if d.Island {
			s.Detail = "island component"
		}
		child := func(n compiler.Name, detail string, kind int) {
			r := t.span(n.At, n.At+len(n.Text))
			s.Children = append(s.Children, symbol{Name: n.Text, Detail: detail, Kind: kind, Range: r, SelectionRange: r})
		}
		for _, p := range d.Params {
			child(p.Name, p.Type.Text, symbolProperty)
		}
		for _, st := range d.States {
			child(st.Name, st.Init.Text, symbolVariable)
		}
		result = append(result, s)
	}
	return result
}

type tagContext struct {
	name string // as written so far
	at   int    // offset of the name
	attr bool   // the cursor is where an attribute name goes
	used []string
}

// tagAt finds the open tag that offset is in, outside quotes and expressions.
func tagAt(src string, offset int) (tagContext, bool) {
	for open := strings.LastIndexByte(src[:offset], '<'); open >= 0 && offset-open < 1<<14; open = strings.LastIndexByte(src[:open], '<') {
		i := open + 1
		for i < offset && (wordByte(src[i]) || src[i] == '.' || src[i] == ':' || src[i] == '-') {
			i++
		}
		tag := tagContext{name: strings.TrimPrefix(src[open+1:i], "server:"), at: i}
		tag.at -= len(tag.name)
		if i == offset {
			return tag, true
		}
		if tag.name == "" {
			continue
		}
		depth, quote, word := 0, byte(0), i
		closed := false
		for ; i < offset && !closed; i++ {
			switch b := src[i]; {
			case quote != 0:
				if b == quote {
					quote = 0
					word = i + 1
				}
			case b == '"' || b == '\'' || b == '`' && depth > 0:
				quote = b
			case b == '{':
				depth++
			case b == '}':
				depth--
				word = i + 1
				closed = depth < 0
			case depth > 0:
			case b == '>':
				closed = true
			case b == '=':
				tag.used = append(tag.used, strings.TrimSpace(src[word:i]))
			case b == ' ' || b == '\t' || b == '\n' || b == '\r':
				if name := strings.TrimSpace(src[word:i]); name != "" {
					tag.used = append(tag.used, name)
				}
				word = i + 1
			}
		}
		if closed {
			continue
		}
		tag.attr = depth == 0 && quote == 0 && strings.IndexByte(src[word:offset], '=') < 0
		return tag, tag.attr
	}
	return tagContext{}, false
}

func (c *checked) fileScope(path string) *types.Scope {
	f := c.file(path)
	if f == nil || c.types == nil {
		return nil
	}
	for _, g := range c.files {
		if c.fset.PositionFor(g.Package, false).Filename == f.GoPath {
			return c.types.Scope().Innermost(g.Name.End())
		}
	}
	return nil
}

// tagCompletions lists components after < and props inside a component's tag.
func (c *checked) tagCompletions(path string, tag tagContext, offset int, replace textRange) []completionItem {
	items := []completionItem{}
	if tag.attr && strings.EqualFold(tag.name, "a") {
		comp := c.component(path, offset)
		if (comp == nil || !comp.Island) &&
			!slices.ContainsFunc(tag.used, func(u string) bool {
				return strings.EqualFold(u, "weft:current") || strings.EqualFold(u, "aria-current")
			}) {
			items = append(items,
				completionItem{Label: "weft:current", Kind: completeProperty,
					Detail: `aria-current="page" on the current page`, Edit: &textEdit{replace, "weft:current"}},
				completionItem{Label: `weft:current="section"`, Kind: completeProperty,
					Detail: `aria-current="page" on this path, "true" on pages below it`, Edit: &textEdit{replace, `weft:current="section"`}},
			)
		}
		return items
	}
	scope := c.fileScope(path)
	if scope == nil {
		return items
	}
	qualifier, name, qualified := strings.Cut(tag.name, ".")
	lookup := func() types.Object {
		if !qualified {
			obj := c.types.Scope().Lookup(qualifier)
			if f := c.file(path); obj == nil && f != nil {
				if obj = c.types.Scope().Lookup(f.Scope + qualifier); obj == nil {
					obj = c.types.Scope().Lookup(f.Scope + "_" + qualifier)
				}
			}
			return obj
		}
		if pkg, ok := scope.Lookup(qualifier).(*types.PkgName); ok {
			return pkg.Imported().Scope().Lookup(name)
		}
		return nil
	}
	if tag.attr {
		obj := lookup()
		if obj == nil {
			return items
		}
		if props := componentProps(obj); props != nil {
			for f := range props.Fields() {
				if !f.Exported() && f.Pkg() != c.types || slices.Contains(tag.used, f.Name()) {
					continue
				}
				insert := f.Name() + "={$0}"
				if basic, ok := f.Type().Underlying().(*types.Basic); ok && basic.Info()&types.IsString != 0 {
					insert = f.Name() + `="$0"`
				}
				items = append(items, completionItem{Label: f.Name(), Kind: completeProperty, Format: 2,
					Detail: c.clean(types.TypeString(f.Type(), c.qualify)), Edit: &textEdit{replace, insert}})
			}
		}
		return items
	}
	private := "" // prefix of the components that only this file has
	if f := c.file(path); f.Scope != "" {
		private = f.Scope + "_"
	}
	add := func(s *types.Scope, prefix string) {
		for _, n := range s.Names() {
			obj := s.Lookup(n)
			private := private != "" && strings.HasPrefix(n, private)
			if props := componentProps(obj); props != nil && (obj.Exported() || private) {
				label := prefix + c.sourceName(path, n)
				items = append(items, completionItem{Label: label, Kind: completeClass,
					Detail: c.signature(obj, props), Edit: &textEdit{replace, label}})
			}
		}
	}
	add(c.types.Scope(), "")
	for _, n := range scope.Names() {
		if pkg, ok := scope.Lookup(n).(*types.PkgName); ok && !strings.HasPrefix(n, "__weft") {
			add(pkg.Imported().Scope(), n+".")
		}
	}
	return items
}

func (c *checked) qualify(p *types.Package) string {
	if p == c.types {
		return ""
	}
	return p.Name()
}

const placeholder = "weftCompletion"

// repair makes the text around an unfinished name compile. It returns the text
// and, for a member, the offset where the expression before the dot ends.
func repair(src string, start, end int) (text string, dot int) {
	if start > 0 && src[start-1] == '.' {
		return src[:start-1] + src[end:], start - 1
	}
	return src[:start] + placeholder + src[end:], -1
}

// members completes the expression that ends at offset end.
func (c *checked) members(path string, end int) []completionItem {
	var best ast.Expr
	for _, f := range c.files {
		if c.fset.PositionFor(f.Package, false).Filename != c.file(path).GoPath {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr, *ast.TypeAssertExpr:
				expr := n.(ast.Expr)
				last := expr.End() - 1
				if id := lastIdent(expr); id != nil {
					last = id.Pos()
				}
				target, at, ok := c.place(last)
				if ok && target == path && endOfWord(c.texts[path], at) == end && (best == nil || expr.End()-expr.Pos() > best.End()-best.Pos()) {
					best = expr
				}
			}
			return true
		})
	}
	if best == nil {
		return nil
	}
	if id, ok := best.(*ast.Ident); ok {
		if pkg, ok := c.info.Uses[id].(*types.PkgName); ok {
			var items []completionItem
			for _, name := range pkg.Imported().Scope().Names() {
				if obj := pkg.Imported().Scope().Lookup(name); obj.Exported() {
					items = append(items, c.item(obj))
				}
			}
			return items
		}
	}
	return c.fieldsAndMethods(c.info.TypeOf(best))
}

func lastIdent(e ast.Expr) *ast.Ident {
	switch e := e.(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	}
	return nil
}

func endOfWord(t *text, at int) int {
	if at < len(t.src) && !wordByte(t.src[at]) {
		return at + 1
	}
	_, end := t.word(at)
	return end
}

func (c *checked) fieldsAndMethods(typ types.Type) []completionItem {
	if typ == nil || typ == types.Typ[types.Invalid] {
		return nil
	}
	var items []completionItem
	seen := make(map[string]bool)
	add := func(obj types.Object) {
		if !seen[obj.Name()] && (obj.Exported() || obj.Pkg() == c.types) {
			seen[obj.Name()] = true
			items = append(items, c.item(obj))
		}
	}
	visited := make(map[types.Type]bool)
	var fields func(types.Type)
	fields = func(t types.Type) {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		s, ok := t.Underlying().(*types.Struct)
		if !ok || visited[t] {
			return
		}
		visited[t] = true
		for f := range s.Fields() {
			add(f)
		}
		for f := range s.Fields() {
			if f.Embedded() {
				fields(f.Type())
			}
		}
	}
	fields(typ)
	if _, ok := typ.Underlying().(*types.Pointer); !ok && !types.IsInterface(typ) {
		typ = types.NewPointer(typ)
	}
	set := types.NewMethodSet(typ)
	for m := range set.Methods() {
		add(m.Obj())
	}
	return items
}

// names completes a plain name with everything in scope at the placeholder.
func (c *checked) names(path string, at int) []completionItem {
	id := c.idents[path][at]
	if id == nil {
		return nil
	}
	var items []completionItem
	seen := make(map[string]bool)
	for scope := c.types.Scope().Innermost(id.Pos()); scope != nil; scope = scope.Parent() {
		for _, name := range scope.Names() {
			obj := scope.Lookup(name)
			local := scope != c.types.Scope() && scope != types.Universe && scope.Parent() != c.types.Scope()
			label := c.sourceName(path, name)
			if seen[label] || strings.HasPrefix(label, "__weft") || strings.HasPrefix(label, "weftRoute") ||
				name == "weftPaths" || name == "weftActions" || name == placeholder || local && obj.Pos() > id.Pos() {
				continue
			}
			seen[label] = true
			items = append(items, c.item(obj))
		}
	}
	return items
}

func (c *checked) item(obj types.Object) completionItem {
	item := completionItem{Label: c.clean(obj.Name()), Detail: c.describe(obj), Kind: completeVariable}
	switch obj := obj.(type) {
	case *types.Func:
		item.Kind = completeFunction
		if obj.Signature().Recv() != nil {
			item.Kind = completeMethod
		}
	case *types.Builtin:
		item.Kind = completeFunction
	case *types.Var:
		if obj.IsField() {
			item.Kind = completeField
		}
	case *types.TypeName:
		item.Kind = completeClass
		if types.IsInterface(obj.Type()) {
			item.Kind = completeInterface
		}
	case *types.PkgName:
		item.Kind = completeModule
	case *types.Const:
		item.Kind = completeConstant
	}
	return item
}

func readDisk(path string) ([]byte, error) { return os.ReadFile(path) }
