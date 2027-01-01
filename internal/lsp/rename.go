package lsp

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/compiler"
)

// target is what a name refers to.
type target struct {
	name  string
	obj   types.Object
	pkg   *goPackage // nil outside the module
	file  *goFile    // with its declaration, if that is not generated
	at    int        // of the declaration
	id    *ast.Ident // the same
	keys  map[token.Pos]bool
	props map[token.Pos]bool // the type of a component's props, if it has to follow
	// island is what declares a name that scripts can see.
	island *compiler.Island
}

// use is a place in a file that people edit.
type use struct {
	file      *goFile
	at        int
	props     bool // the name with Props after it
	shorthand bool // { name } in TypeScript, short for { name: name }
}

// uses are all places with a target. unsure says why there may be others.
type uses struct {
	list   []use
	unsure error
	units  []unitKey // that were checked
}

func (m *module) place(f *goFile, at int) string {
	path := f.path
	if rel, err := filepath.Rel(m.root, path); err == nil {
		path = filepath.ToSlash(rel)
	}
	line, _ := f.lines().lineColumn(at)
	return fmt.Sprintf("%s:%d", path, line)
}

// open returns the file at a path and its package.
func (m *module) open(path string) (*goPackage, *goFile, error) {
	if strings.HasSuffix(path, "_weft.go") {
		return nil, nil, errors.New("this file is generated; use the .weft file")
	}
	for _, p := range m.packages {
		for _, f := range p.files {
			if f.path != path || f.table {
				continue
			}
			if f.err != nil {
				return nil, nil, f.err
			}
			return p, f, nil
		}
		if p.err != nil && (path == p.dir || strings.HasPrefix(path, p.dir+string(filepath.Separator))) {
			return nil, nil, p.err
		}
	}
	return nil, nil, errors.New("this file is not part of a package")
}

// kind returns the unit that checks a file.
func (p *goPackage) kind(f *goFile) string {
	switch {
	case f.tagged:
		return unitTags + f.path
	case f.test && strings.HasSuffix(f.syntax.Name.Name, "_test"):
		return unitOuter
	case f.test:
		return unitTest
	}
	return unitFull
}

func (f *goFile) scoped(name string) []*ast.Ident {
	ids := f.named(name)
	if f.names != nil && f.names.Scope != "" {
		ids = slices.Concat(ids, f.named(f.names.Scope+name), f.named(f.names.Scope+"_"+name))
	}
	return ids
}

func (u *unit) object(id *ast.Ident) types.Object {
	if obj := u.info.Uses[id]; obj != nil {
		return obj // also for an embedded field, which is a use of its type
	}
	return u.info.Defs[id]
}

// find returns what the name at offset refers to, or nil if there is no name.
func (m *module) find(path string, offset int) (*target, error) {
	p, f, err := m.open(path)
	if err != nil {
		return nil, err
	}
	start, end := f.lines().word(offset)
	if start == end {
		return nil, nil
	}
	name := f.src[start:end]
	if f.names != nil {
		at, inScript, err := m.declared(f, name, start)
		if err != nil {
			return nil, err
		}
		if inScript && at < 0 {
			return nil, errors.New("in the scripts of an island, only its props, state, computed values, server functions and row items can be followed")
		}
		if inScript {
			start = at
		}
	}
	if f.tagged && contextFor(f) == nil {
		return nil, fmt.Errorf("%s has build constraints that weft lsp cannot meet", filepath.Base(path))
	}
	var id *ast.Ident
	m.need([]*goPackage{p})
	u := m.unit(p, p.kind(f))
	for _, other := range f.scoped(name) {
		if at, ok := m.source(f, other); ok && at == start && (id == nil || u.info.Defs[other] != nil) {
			id = other
		}
	}
	if id == nil || id == f.syntax.Name {
		return nil, nil
	}
	obj := u.object(id)
	if obj == nil {
		if _, ok := u.info.Defs[id]; !ok {
			return nil, fmt.Errorf("%s cannot be followed, because Go does not know it here", name)
		}
	}
	return m.target(name, obj, id)
}

// target describes an object, or the variable of a type switch, which has none.
func (m *module) target(name string, obj types.Object, id *ast.Ident) (*target, error) {
	t := &target{name: name, obj: obj, keys: make(map[token.Pos]bool)}
	pos := id.Pos()
	if obj != nil {
		pos = obj.Pos()
		if obj.Pkg() == nil || m.packages[obj.Pkg().Path()] == nil {
			return t, nil
		}
	}
	if to := m.canonical(pos); to != pos {
		pos, obj = to, nil
	}
	t.keys[pos] = true
	t.pkg, t.file = m.fileAt(pos)
	if t.file == nil {
		return t, nil
	}
	for _, id := range slices.Concat(t.file.scoped(name), t.file.named(name+"Props")) {
		if id.Pos() == pos {
			t.id = id
		}
	}
	if t.id == nil {
		return t, nil
	}
	at, ok := m.source(t.file, t.id)
	if !ok {
		t.id = nil // generated
		return t, nil
	}
	t.at = at
	if obj == nil {
		t.obj = m.unit(t.pkg, t.pkg.kind(t.file)).info.Defs[t.id]
	}
	if names := t.file.names; names != nil {
		for i := range names.Islands {
			for _, d := range names.Islands[i].Declared {
				if d.At == at {
					t.island = &names.Islands[i]
				}
			}
		}
	}
	if obj != nil && componentProps(obj) != nil {
		props := propsOf(obj).Pos()
		_, file := m.fileAt(props)
		_, isFunc := obj.(*types.Func)
		written := false
		for _, id := range file.scoped(name + "Props") {
			if _, ok := m.source(file, id); ok && id.Pos() == props {
				written = true
			}
		}
		// An island can take a type that has this name, but does not need it.
		if !written || !isFunc {
			t.props = map[token.Pos]bool{props: true}
		}
	}
	return t, nil
}

func (m *module) fileAt(pos token.Pos) (*goPackage, *goFile) {
	for _, p := range m.packages {
		for _, f := range p.files {
			if f.syntax != nil && f.syntax.FileStart <= pos && pos <= f.syntax.FileEnd {
				return p, f
			}
		}
	}
	return nil, nil
}

// canonical returns the declaration that a position stands for. A prop is a
// field and a variable, and a field of a form is also one of its state.
func (m *module) canonical(pos token.Pos) token.Pos {
	_, f := m.fileAt(pos)
	if f == nil || f.names == nil {
		return pos
	}
	if f.links == nil {
		f.links = links(f)
	}
	if to, ok := f.links[pos]; ok {
		return to
	}
	return pos
}

func links(f *goFile) map[token.Pos]token.Pos {
	result := make(map[token.Pos]token.Pos)
	structs := make(map[string]map[string]token.Pos)
	for _, d := range f.syntax.Decls {
		gen, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			spec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			if s, ok := spec.Type.(*ast.StructType); ok {
				fields := make(map[string]token.Pos)
				for _, field := range s.Fields.List {
					for _, name := range field.Names {
						fields[name.Name] = name.Pos()
					}
				}
				structs[f.short(spec.Name.Name)] = fields
			}
		}
	}
	for _, form := range f.names.Forms {
		for _, generated := range form.Copies {
			for name, pos := range structs[generated] {
				if to, ok := structs[form.Type][name]; ok {
					result[pos] = to
				}
			}
		}
	}
	for _, d := range f.syntax.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			assign, ok := stmt.(*ast.AssignStmt)
			if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
				continue
			}
			local, _ := assign.Lhs[0].(*ast.Ident)
			field, _ := assign.Rhs[0].(*ast.SelectorExpr)
			if local == nil || field == nil {
				continue
			}
			base, _ := field.X.(*ast.Ident)
			if base != nil && strings.HasPrefix(base.Name, "__weft") && strings.HasSuffix(base.Name, "Props") {
				if to, ok := structs[f.short(fn.Name.Name)+"Props"][field.Sel.Name]; ok {
					result[local.Pos()] = to
				}
			}
		}
	}
	return result
}

func (t *target) is(m *module, obj types.Object) bool {
	return obj != nil && (obj == t.obj || t.pkg != nil && t.keys[m.canonical(obj.Pos())])
}

// uses finds every use of a target.
func (m *module) uses(t *target) uses {
	var result uses
	add := func(u use) {
		if !slices.ContainsFunc(result.list, func(old use) bool { return old.file == u.file && old.at == u.at }) {
			result.list = append(result.list, u)
		}
	}
	unsure := func(format string, args ...any) {
		if result.unsure == nil {
			result.unsure = fmt.Errorf(format, args...)
		}
	}
	packages := slices.Collect(maps.Values(m.packages))
	if t.pkg != nil {
		packages = []*goPackage{t.pkg}
		if !t.local() && t.obj.Exported() {
			packages = closure(t.pkg)
		}
	}
	slices.SortFunc(packages, func(a, b *goPackage) int { return strings.Compare(a.path, b.path) })
	mentions := func(f *goFile) bool {
		return hasWord(f.src, t.name) || t.props != nil && hasWord(f.src, t.name+"Props")
	}
	var needed []*goPackage
	kinds := make(map[*goPackage][]string)
	for _, p := range packages {
		add := func(kind string) {
			if !slices.Contains(kinds[p], kind) {
				kinds[p] = append(kinds[p], kind)
			}
		}
		if t.field() != nil && t.obj.Exported() {
			add(unitFull) // it can convert between types with the same fields
		}
		for _, f := range p.files {
			if f.table || !mentions(f) || t.local() && f != t.file {
				continue
			}
			switch {
			case f.err != nil: // see unread
			case f.generated:
				if t.pkg != nil && len(f.scoped(t.name)) != 0 {
					add(p.kind(f))
				}
			case f.tagged && contextFor(f) == nil:
				if len(f.named(t.name)) != 0 {
					unsure("%s has build constraints that weft lsp cannot meet, and it uses the name %s", m.place(f, 0), t.name)
				}
			default:
				add(p.kind(f))
			}
		}
		if len(kinds[p]) != 0 {
			needed = append(needed, p)
		}
	}
	if t.pkg != nil && !t.local() {
		if err := m.unread(packages, mentions); err != nil {
			unsure("%v", err)
		}
	}
	m.need(needed)
	for _, p := range needed {
		if slices.Contains(kinds[p], unitTest) { // it has the other files too
			kinds[p] = slices.DeleteFunc(kinds[p], func(kind string) bool { return kind == unitFull })
		}
		for _, kind := range kinds[p] {
			u := m.unit(p, kind)
			result.units = append(result.units, unitKey{p.path, kind})
			for _, f := range u.files {
				if f.table || !mentions(f) || t.local() && f != t.file {
					continue
				}
				for i, ids := range [][]*ast.Ident{f.scoped(t.name), f.scoped(t.name + "Props")} {
					for _, id := range ids {
						at, ok := m.source(f, id)
						if !ok || id == f.syntax.Name {
							continue
						}
						if i == 1 {
							if obj := u.object(id); obj != nil && t.props[obj.Pos()] {
								add(use{file: f, at: at, props: true})
							}
							continue
						}
						def, isDef := u.info.Defs[id]
						obj := u.info.Uses[id]
						switch {
						case t.is(m, obj) || t.is(m, def) || isDef && def == nil && t.keys[id.Pos()]:
							add(use{file: f, at: at})
							if v, ok := def.(*types.Var); ok && v.Embedded() {
								unsure("%s is embedded in a struct at %s, which gives the field its name", t.name, m.place(f, at))
							}
							if f.generated {
								unsure("%s uses %s, and it is a generated file", m.place(f, at), t.name)
							}
						case obj == nil && !isDef:
							unsure("Go cannot tell what %s refers to at %s", t.name, m.place(f, at))
						}
					}
				}
			}
		}
	}
	if t.island != nil {
		for i, d := range t.island.Declared {
			if d.At != t.at {
				continue
			}
			list, err := scriptUses(t.island, d)
			if err != nil {
				unsure("%s: %v", m.place(t.file, t.at), err)
			}
			for _, u := range list {
				u.file = t.file
				add(u)
			}
			if i > 0 && t.island.Shader.Text != "" {
				list, ok := t.island.UniformUses(d.Text)
				if !ok {
					unsure("the shader uses the name %s for something else too, or in a macro; rename that first", d.Text)
				}
				for _, at := range list {
					add(use{file: t.file, at: at})
				}
			}
		}
	}
	if t.field() != nil && t.obj.Exported() && t.file != nil && t.id != nil && !tagged(t.file, t.id) {
		list, err := m.wireUses(t, packages)
		if err != nil {
			unsure("%v", err)
		}
		for _, u := range list {
			add(u)
		}
	}
	if t.field() != nil && t.obj.Exported() && t.file != nil && t.id != nil && tag(t.file, t.id).Get("db") == "" {
		if where := m.queried(t, result.units); where != "" {
			unsure("the query at %s finds the column of %s by its name; give the field a tag such as `db:\"column\"` first", where, t.name)
		}
	}
	if t.pkg != nil && !t.local() && t.obj.Exported() {
		if err := m.usedElsewhere(t, packages); err != nil {
			unsure("%v", err)
		}
	}
	slices.SortFunc(result.list, func(a, b use) int {
		if a.file != b.file {
			return strings.Compare(a.file.path, b.file.path)
		}
		return a.at - b.at
	})
	return result
}

// unread looks for files with errors that may use a name of these packages. What
// they import is not known, so the packages may lack theirs.
func (m *module) unread(packages []*goPackage, mentions func(*goFile) bool) error {
	may := func(p *goPackage, f *goFile) bool {
		return mentions(f) && (slices.Contains(packages, p) ||
			slices.ContainsFunc(packages, func(p *goPackage) bool { return strings.Contains(f.src, strconv.Quote(p.path)) }))
	}
	for _, p := range m.packages {
		for _, f := range p.files {
			if f.err != nil && !f.table && may(p, f) {
				return f.err
			}
		}
		if p.err == nil {
			continue
		}
		err := filepath.WalkDir(p.dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, ".weft") {
				return err
			}
			src, err := m.current(path)
			if err == nil && may(p, &goFile{path: path, src: string(src)}) {
				err = p.err
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// local reports whether only one file can use the target.
func (t *target) local() bool {
	return t.pkg != nil && t.file != nil && (t.obj == nil || t.obj.Parent() != nil && t.obj.Parent() != t.obj.Pkg().Scope())
}

func (t *target) field() *types.Var {
	if v, ok := t.obj.(*types.Var); ok && v.IsField() {
		return v
	}
	return nil
}

// structField returns the declaration of a field.
func structField(f *goFile, id *ast.Ident) *ast.Field {
	var found *ast.Field
	ast.Inspect(f.syntax, func(n ast.Node) bool {
		if field, ok := n.(*ast.Field); ok && slices.Contains(field.Names, id) {
			found = field
		}
		return n != nil && n.Pos() <= id.Pos() && id.Pos() < n.End()
	})
	return found
}

func tag(f *goFile, id *ast.Ident) reflect.StructTag {
	field := structField(f, id)
	if field == nil || field.Tag == nil {
		return ""
	}
	text, _ := strconv.Unquote(field.Tag.Value)
	return reflect.StructTag(text)
}

// tagged reports whether a field has a JSON name of its own.
func tagged(f *goFile, id *ast.Ident) bool {
	name, _, _ := strings.Cut(tag(f, id).Get("json"), ",")
	return name != ""
}

// wireUses finds where scripts use a field without a JSON name. They know it by
// its Go name, but often without a type. Only props.Name is certain.
func (m *module) wireUses(t *target, packages []*goPackage) ([]use, error) {
	var list []use
	for _, p := range packages {
		if !slices.ContainsFunc(p.files, func(f *goFile) bool { return f.names != nil && len(f.names.Islands) != 0 }) {
			continue
		}
		u := m.unit(p, unitFull)
		for _, f := range u.files {
			if f.names == nil {
				continue
			}
			for n := range f.names.Islands {
				i := &f.names.Islands[n]
				reached, direct := false, false
				for n, d := range i.Declared {
					for _, id := range f.scoped(d.Text) {
						at, ok := m.source(f, id)
						if obj := u.info.Defs[id]; ok && at == d.At && obj != nil && t.in(m, obj.Type(), make(map[types.Type]bool)) {
							reached = true
							if s, ok := obj.Type().Underlying().(*types.Struct); ok && n == 0 {
								for v := range s.Fields() {
									direct = direct || t.is(m, v)
								}
							}
						}
					}
				}
				if !reached {
					continue
				}
				known := make(map[int]bool)
				if direct {
					props, err := scriptUses(i, i.Declared[0])
					if err != nil {
						return nil, err
					}
					member := regexp.MustCompile(`^\s*(?:\?\.|!?\.)\s*(` + regexp.QuoteMeta(t.name) + `)(?:[^\w$]|$)`)
					for _, p := range props {
						after := p.at + len(i.Declared[0].Text)
						if m := member.FindStringSubmatchIndex(f.src[after:]); m != nil {
							known[after+m[2]] = true
							list = append(list, use{file: f, at: after + m[2]})
						}
					}
				}
				explain := func(where string) error {
					return fmt.Errorf("the browser knows the field %[1]s by its Go name, and the code at %[2]s may use it; give the field the tag `json:%[1]q` to keep that name there, then rename it", t.name, where)
				}
				for _, code := range i.Code {
					for _, at := range words(code.Text, t.name) {
						if !known[code.At+at] {
							return list, explain(m.place(f, code.At+at))
						}
					}
				}
				script := i.ScriptText()
				if path, err := m.importsWord(filepath.Dir(f.path), script, t.name, make(map[string]bool)); err != nil {
					return list, err
				} else if path != "" {
					return list, explain(path)
				}
			}
		}
	}
	return list, nil
}

// queried returns a place where the query package fills a struct with the target.
// It would look for another column, but only when it runs.
func (m *module) queried(t *target, units []unitKey) string {
	var filled func(types.Type) bool
	filled = func(typ types.Type) bool {
		s, ok := typ.Underlying().(*types.Struct)
		if !ok {
			return false
		}
		for f := range s.Fields() {
			if t.is(m, f) || f.Embedded() && filled(f.Type()) { // a pointer is a column
				return true
			}
		}
		return false
	}
	var found []string
	for _, key := range units {
		u := m.unit(m.packages[key.path], key.kind)
		for id, instance := range u.info.Instances {
			obj, row := u.info.Uses[id], instance.TypeArgs.At(0)
			if p, ok := row.(*types.Pointer); ok {
				row = p.Elem()
			}
			if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != "github.com/weftwood/weftwood/query" || !filled(row) {
				continue
			}
			for _, f := range u.files {
				if f.syntax.FileStart <= id.Pos() && id.Pos() < f.syntax.FileEnd {
					if at, ok := m.source(f, id); ok {
						found = append(found, m.place(f, at))
					}
				}
			}
		}
	}
	if len(found) == 0 {
		return ""
	}
	return slices.Min(found)
}

// in reports whether values of a type hold the target, which is a field.
func (t *target) in(m *module, typ types.Type, seen map[types.Type]bool) bool {
	if seen[typ] {
		return false
	}
	seen[typ] = true
	switch typ := typ.Underlying().(type) {
	case *types.Struct:
		for f := range typ.Fields() {
			if t.is(m, f) || t.in(m, f.Type(), seen) {
				return true
			}
		}
	case *types.Slice:
		return t.in(m, typ.Elem(), seen)
	case *types.Array:
		return t.in(m, typ.Elem(), seen)
	case *types.Pointer:
		return t.in(m, typ.Elem(), seen)
	case *types.Map:
		return t.in(m, typ.Elem(), seen)
	case *types.Signature:
		for _, vars := range []*types.Tuple{typ.Params(), typ.Results()} {
			for v := range vars.Variables() {
				// The request of a server function is not part of its data.
				if !strings.HasSuffix(v.Type().String(), "net/http.Request") && t.in(m, v.Type(), seen) {
					return true
				}
			}
		}
	}
	return false
}

// importsWord looks for a word in the files of the app that a script imports.
func (m *module) importsWord(dir, code, word string, seen map[string]bool) (string, error) {
	for _, name := range compiler.ScriptImports(code) {
		if !strings.HasPrefix(name, ".") {
			continue // an npm package, which does not know the app's names
		}
		base := filepath.Join(dir, filepath.FromSlash(name))
		var path string
		var src []byte
		for _, end := range []string{"", ".ts", ".tsx", ".js", ".mjs", ".jsx", "/index.ts", "/index.js"} {
			if data, err := readDisk(base + filepath.FromSlash(end)); err == nil {
				path, src = base+filepath.FromSlash(end), data
				break
			}
		}
		if path == "" {
			return "", fmt.Errorf("the import %q cannot be read, so its uses of %s are not known", name, word)
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		f := &goFile{path: path, src: string(src)}
		if at := words(f.src, word); len(at) != 0 {
			return m.place(f, at[0]), nil
		}
		if where, err := m.importsWord(filepath.Dir(path), f.src, word, seen); where != "" || err != nil {
			return where, err
		}
	}
	return "", nil
}

// words returns the offsets of a whole word.
func words(src, word string) []int {
	var found []int
	for at := 0; ; {
		i := strings.Index(src[at:], word)
		if i < 0 {
			return found
		}
		i += at
		at = i + len(word)
		if (i == 0 || !wordByte(src[i-1])) && (at == len(src) || !wordByte(src[at])) {
			found = append(found, i)
		}
	}
}

func hasWord(src, word string) bool { return len(words(src, word)) != 0 }

// usedElsewhere looks for a name in the other modules of this repository. They
// have their own types, so the names in them cannot be followed.
func (m *module) usedElsewhere(t *target, packages []*goPackage) error {
	for _, dir := range m.others {
		var found error
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			name := entry.Name()
			if entry.IsDir() && path != dir && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			if err != nil || found != nil || strings.HasSuffix(name, "_weft.go") || !strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, ".weft") {
				return err
			}
			src, err := m.current(path)
			f := &goFile{path: path, src: string(src)}
			at := words(f.src, t.name)
			if err == nil && len(at) != 0 && slices.ContainsFunc(packages, func(p *goPackage) bool {
				return strings.Contains(f.src, strconv.Quote(p.path))
			}) {
				found = fmt.Errorf("%s may use %s, and it belongs to another Go module", m.place(f, at[0]), t.name)
			}
			return err
		})
		if err == nil {
			err = found
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// refusal says why a target cannot have another name, whatever the name.
func (m *module) refusal(t *target) error {
	name := t.name
	if t.pkg == nil {
		switch {
		case t.obj.Pkg() == nil:
			return fmt.Errorf("%s is part of Go", name)
		case !strings.Contains(strings.Split(t.obj.Pkg().Path(), "/")[0], "."):
			return fmt.Errorf("%s belongs to Go's standard library (%s)", name, t.obj.Pkg().Path())
		}
		return fmt.Errorf("%s belongs to another module (%s)", name, t.obj.Pkg().Path())
	}
	if t.file != nil && t.file.names != nil {
		names := t.file.names
		if t.id == nil && slices.Contains(names.Router, name) || t.id != nil && !t.local() && t.field() == nil && slices.Contains(names.Router, name) ||
			t.id != nil && slices.Contains(names.Props, t.at) {
			return fmt.Errorf("the router knows %s by its name, so it must keep it", name)
		}
		if err := t.madeFrom(); err != nil {
			return err
		}
	}
	if t.id == nil || t.file == nil {
		if component, ok := strings.CutSuffix(name, "Props"); ok && t.file != nil && t.file.names != nil {
			return fmt.Errorf("%s is generated for the component %s; rename the component instead", name, component)
		}
		return fmt.Errorf("%s is generated, from the names of the files and directories of the routes", name)
	}
	if t.file.generated {
		return fmt.Errorf("%s is declared in a generated file, %s", name, m.place(t.file, t.at))
	}
	switch obj := t.obj.(type) {
	case *types.PkgName:
		return fmt.Errorf("%s is the name of a package, which weft lsp does not rename", name)
	case *types.TypeName:
		if component, ok := strings.CutSuffix(name, "Props"); ok && !t.local() {
			if v, ok := obj.Pkg().Scope().Lookup(strings.TrimSuffix(obj.Name(), "Props")).(*types.Var); ok && componentProps(v) != nil {
				return fmt.Errorf("<%s> finds its props by the name %s; rename %[1]s instead", component, name)
			}
		}
	case *types.Func:
		if obj.Signature().Recv() != nil {
			return fmt.Errorf("%s is a method. Interfaces find methods by their name, so weft lsp does not rename them", name)
		}
		if name == "main" || name == "init" {
			return fmt.Errorf("Go runs the function %s because of its name", name)
		}
	}
	if v := t.field(); v != nil {
		if v.Embedded() {
			return fmt.Errorf("%s is an embedded field, which has the name of its type", name)
		}
		if t.formField() && tag(t.file, t.id).Get("name") == "" {
			return fmt.Errorf("%[1]s also names the field %[2]q in the browser; give it the tag `name:%[2]q` to keep that name there, then rename it", name, strings.ToLower(name))
		}
	}
	return nil
}

// madeFrom refuses the name of a shared form, and those that the compiler makes from it.
func (t *target) madeFrom() error {
	if t.local() || t.field() != nil && t.id != nil {
		return nil
	}
	for _, made := range t.file.names.Made {
		switch {
		case t.id == nil && made.Name == t.name && made.Rows != "":
			return fmt.Errorf("%s is generated for the rows in %s of the form %s", t.name, made.Rows, made.Form)
		case t.id == nil && made.Name == t.name:
			return fmt.Errorf("%s is generated for the form %s", t.name, made.Form)
		case t.id != nil && made.Form == t.name:
			return fmt.Errorf("%s also gives generated code its names, such as %s, so weft lsp does not rename it; replace %[1]s in every file instead, also at the start of longer names", t.name, made.Name)
		}
	}
	if t.id == nil && len(t.file.names.Made) != 0 && !strings.HasSuffix(t.name, "Props") {
		return fmt.Errorf("%s is generated for a shared form", t.name)
	}
	return nil
}

// madeOfRows refuses to rename a field with rows if the types that the compiler
// names after it are in use.
func (m *module) madeOfRows(t *target) error {
	if t.field() == nil || t.id == nil || t.file.names == nil {
		return nil
	}
	for _, made := range t.file.names.Made {
		if made.Rows != t.name || !t.file.declaresIn(made.Form, t.id) {
			continue
		}
		for _, p := range closure(t.pkg) {
			for _, f := range p.files {
				if at := words(f.src, made.Name); len(at) != 0 {
					return fmt.Errorf("%s is generated from the name %s, and %s uses it; use another name there first", made.Name, t.name, m.place(f, at[0]))
				}
			}
		}
	}
	return nil
}

// declaresIn reports whether a name is in the declaration of a type.
func (f *goFile) declaresIn(typ string, name *ast.Ident) bool {
	return slices.ContainsFunc(f.scoped(typ), func(id *ast.Ident) bool {
		spec := typeSpec(f, id)
		return spec != nil && spec.Pos() <= name.Pos() && name.Pos() < spec.End()
	})
}

func (t *target) formField() bool {
	if t.file.names == nil {
		return false
	}
	for _, form := range t.file.names.Forms {
		if t.file.declaresIn(form.Type, t.id) {
			return true
		}
	}
	return false
}

func typeSpec(f *goFile, name *ast.Ident) *ast.TypeSpec {
	for _, d := range f.syntax.Decls {
		if gen, ok := d.(*ast.GenDecl); ok {
			for _, spec := range gen.Specs {
				if spec, ok := spec.(*ast.TypeSpec); ok && spec.Name == name {
					return spec
				}
			}
		}
	}
	return nil
}

// rename returns the edits that give the name at offset another one. It checks
// the result: each use must then refer to the same declaration, and nothing else
// may, and there must be no new errors.
func (m *module) rename(path string, offset int, name string) (map[string][]edit, error) {
	t, err := m.find(path, offset)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errors.New("there is no name here that can be renamed")
	}
	if err := m.refusal(t); err != nil {
		return nil, err
	}
	switch {
	case token.IsKeyword(name):
		return nil, fmt.Errorf("%s is a keyword of Go", name)
	case !token.IsIdentifier(name) || name == "_":
		return nil, fmt.Errorf("%q is not a valid name; use letters, digits and _, and do not start with a digit", name)
	case t.component() && (name[0] < 'A' || name[0] > 'Z'):
		return nil, fmt.Errorf("the name of a component starts with an uppercase letter from A to Z, and %s does not", name)
	case strings.HasPrefix(name, "weft") && strings.HasPrefix(name[4:], "Route"), strings.HasPrefix(name, "__weft"):
		return nil, fmt.Errorf("names such as %s are kept for generated code", name)
	}
	if name == t.name {
		return nil, nil
	}
	if err := m.madeOfRows(t); err != nil {
		return nil, err
	}
	found := m.uses(t)
	if found.unsure != nil {
		return nil, found.unsure
	}
	dirs := make(map[string]bool)
	edits := make(map[string][]edit)
	for _, u := range found.list {
		e := edit{u.at, u.at + len(t.name), name}
		if u.props {
			e.end, e.text = e.end+len("Props"), name+"Props"
		} else if u.shorthand {
			e.text = t.name + ": " + name
		}
		edits[u.file.path] = append(edits[u.file.path], e)
		if u.file.names != nil {
			dirs[filepath.Dir(u.file.path)] = true
		}
	}
	for _, i := range uniformsOf(t) {
		if err := i.CanBeUniform(name); err != nil {
			return nil, err
		}
	}
	if err := m.verify(t, name, found, edits, dirs); err != nil {
		return nil, err
	}
	return edits, nil
}

func (t *target) component() bool {
	return t.obj != nil && componentProps(t.obj) != nil
}

func uniformsOf(t *target) []*compiler.Island {
	if t.island != nil && t.island.Shader.Text != "" {
		if list, _ := t.island.UniformUses(t.name); len(list) != 0 {
			return []*compiler.Island{t.island}
		}
	}
	return nil
}

func compileErrors(pkg *compiler.Package) []compiler.Diagnostic {
	list := slices.Clone(pkg.Diagnostics)
	for _, f := range pkg.Files {
		list = append(list, f.Diagnostics...)
	}
	return slices.DeleteFunc(list, func(d compiler.Diagnostic) bool { return d.Severity != "error" })
}

type edit struct {
	start, end int
	text       string
}

func apply(src string, edits []edit) string {
	var out strings.Builder
	at := 0
	for _, e := range edits {
		out.WriteString(src[at:e.start] + e.text)
		at = e.end
	}
	return out.String() + src[at:]
}

func (m *module) verify(t *target, name string, before uses, edits map[string][]edit, dirs map[string]bool) error {
	texts := make(map[string]string)
	type place struct {
		path string
		at   int
	}
	want := make(map[place]bool)
	declared := 0
	for path, list := range edits {
		shift := 0
		for _, e := range list {
			at := e.start + shift + strings.LastIndex(e.text, name)
			want[place{path, at}] = true
			if path == t.file.path && e.start == t.at {
				declared = at
			}
			shift += len(e.text) - (e.end - e.start)
		}
	}
	for _, u := range before.list {
		if texts[u.file.path] == "" {
			texts[u.file.path] = apply(u.file.src, edits[u.file.path])
		}
	}
	after, done, err := m.edited(texts, t.file.path)
	defer done()
	if err != nil {
		return err
	}
	taken := func(path string, at int) error {
		return fmt.Errorf("%s cannot be renamed to %s: that name already has another meaning at %s", t.name, name, m.place(&goFile{path: path, src: texts[path]}, at))
	}
	for dir := range dirs {
		pkg, err := after.compile(dir)
		if err != nil {
			return err
		}
		if len(compileErrors(pkg)) == 0 {
			continue
		}
		old, err := m.compile(dir)
		if err != nil {
			return err
		}
		for _, d := range compileErrors(old) {
			if edits[d.File] != nil {
				return fmt.Errorf("%s:%d has an error; fix it first: %s", filepath.Base(d.File), d.Line, d.Message)
			}
		}
		message := func(d compiler.Diagnostic) string { return d.Message }
		if d := added(compileErrors(old), compileErrors(pkg), message, t.name, name); d != nil {
			return fmt.Errorf("%s cannot be renamed to %s: %s:%d would have an error: %s", t.name, name, filepath.Base(d.File), d.Line, d.Message)
		}
	}
	compare := func(units []unitKey) error {
		for _, key := range units {
			p, q := m.packages[key.path], after.packages[key.path]
			if p == nil || q == nil {
				return fmt.Errorf("the package %s changed", key.path)
			}
			m.need([]*goPackage{p})
			old, now := m.unit(p, key.kind), after.unit(q, key.kind)
			if e := added(old.errors, now.errors, func(e types.Error) string { return e.Msg }, t.name, name); e != nil {
				return fmt.Errorf("%s cannot be renamed to %s: %s would have an error: %s", t.name, name, after.where(key.path, e.Pos), e.Msg)
			}
		}
		return nil
	}
	if err := compare(before.units); err != nil {
		return err
	}
	renamed, err := after.find(t.file.path, declared)
	if err != nil {
		return err
	}
	if renamed == nil || renamed.id == nil || renamed.at != declared {
		return taken(t.file.path, declared)
	}
	got := after.uses(renamed)
	if err := compare(got.units); err != nil {
		return err
	}
	if got.unsure != nil {
		return got.unsure
	}
	for _, u := range got.list {
		if !want[place{u.file.path, u.at}] {
			return taken(u.file.path, u.at)
		}
		delete(want, place{u.file.path, u.at})
	}
	for p := range want {
		return taken(p.path, p.at)
	}
	return nil
}

// where names the place of an error, or the package if it is in generated code.
func (m *module) where(pkg string, pos token.Pos) string {
	_, f := m.fileAt(pos)
	if f == nil || f.table {
		return pkg
	}
	at := int(pos - f.syntax.FileStart)
	if f.names != nil {
		start, ok := f.names.Go.Source(at)
		for ; !ok && at < len(f.code); at++ { // the code before a copied part
			start, ok = f.names.Go.Source(at + 1)
		}
		if !ok {
			return m.place(f, len(f.src))
		}
		at = start
	}
	return m.place(f, at)
}

// added returns an error that was not there before, whatever it calls the name.
// Islands can have some in the code for names, as the compiler converts numbers.
func added[E any](before, after []E, message func(E) string, from, to string) *E {
	word := regexp.MustCompile(`\b(` + regexp.QuoteMeta(from) + `|` + regexp.QuoteMeta(to) + `)(Props)?\b`)
	count := make(map[string]int)
	for _, e := range before {
		count[word.ReplaceAllString(message(e), "")]++
	}
	for i, e := range after {
		msg := word.ReplaceAllString(message(e), "")
		if count[msg]--; count[msg] < 0 {
			return &after[i]
		}
	}
	return nil
}
