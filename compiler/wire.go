package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	goparser "go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/weftwood/weftwood/render"
)

type goSource struct {
	name string
	src  []byte
}

func readPackage(p *parser, pkg string) []goSource {
	return readPackageDir(p, pkg, filepath.Dir(p.file.Name()), true)
}

func readPackageDir(p *parser, pkg, dir string, weft bool) []goSource {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			p.error(0, wireError, "read wire type declarations: %v", err)
		}
		return nil
	}
	read := p.read
	if read == nil {
		read = os.ReadFile
	}
	var sources []goSource
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		if !entry.Type().IsRegular() || path == filepath.Clean(p.file.Name()) ||
			strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		switch {
		case weft && strings.HasSuffix(name, ".weft"):
			src, err := read(path)
			if err != nil {
				p.error(0, wireError, "read wire type declarations: %v", err)
				continue
			}
			sibling := newParser(path, src)
			sibling.parse()
			if pkg == "" || sibling.packageName == pkg {
				sources = append(sources, goSource{path, sibling.masked})
			}
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !strings.HasSuffix(name, "_weft.go"):
			ok, err := build.Default.MatchFile(dir, name)
			if err != nil || !ok {
				continue
			}
			src, err := read(path)
			if err != nil {
				p.error(0, wireError, "read wire type declarations: %v", err)
				continue
			}
			sources = append(sources, goSource{path, src})
		}
	}
	return sources
}

// wirePackage checks the declarations of this package. Unrelated type errors are
// ignored: a type that cannot be resolved still reaches wire validation as an
// invalid type if a DTO refers to it.
func (p *parser) wirePackage(siblings packageReader) (*types.Package, *wireImporter) {
	own := p.masked
	for _, typ := range p.emptyLists {
		own = fmt.Appendf(slices.Clip(own), "\ntype %s = %s\n", emptyListName(compilerPrefix(p.src), typ), typ.text)
	}
	sources := []goSource{{p.file.Name(), own}}
	imp := &wireImporter{p: p, fs: token.NewFileSet(), packages: make(map[string]*types.Package), funcs: make(map[*types.Func]*ast.FuncDecl), servers: make(map[*types.Func]serverSource)}
	imp.calc = strings.Contains(p.src, calcAttr)
	if siblings != nil {
		sources = append(sources, siblings(p, p.packageName)...)
		if dir, err := filepath.Abs(filepath.Dir(p.file.Name())); err == nil {
			imp.root, imp.module = findModule(dir)
		}
	}
	p.refs.imp, p.refs.own = imp, imp.check(p.packageName, p.packageName, sources)
	return p.refs.own, imp
}

// wireImporter loads the types of other packages in the app's module, so that
// wire types can be shared. Other modules are out of reach: finding their source
// takes the go command.
type wireImporter struct {
	p            *parser
	fs           *token.FileSet
	root, module string // "" without a module
	calc         bool   // the file has weft:calc, which needs more types
	specs        []*ast.ImportSpec
	packages     map[string]*types.Package     // nil while loading, or if it failed
	funcs        map[*types.Func]*ast.FuncDecl // shared ones
	servers      map[*types.Func]serverSource
}

type serverSource struct {
	decl    *ast.FuncDecl
	imports map[string]string // of its file
}

func (imp *wireImporter) Import(path string) (*types.Package, error) {
	if pkg := sharedStd()[path]; pkg != nil {
		return pkg, nil
	}
	dir, ok := imp.dir(path)
	if !ok && imp.calc && path == routeImport {
		return settledTypes(), nil
	}
	if !ok {
		return nil, fmt.Errorf("%s is not in this module", path)
	}
	pkg, seen := imp.packages[path]
	if !seen {
		imp.packages[path] = nil
		sources := readPackageDir(imp.p, "", dir, true)
		if len(sources) > 0 {
			pkg = imp.check(path, "", sources)
			imp.packages[path] = pkg
		}
	}
	if pkg == nil {
		return nil, fmt.Errorf("cannot load %s", path)
	}
	return pkg, nil
}

// settledTypes declares the types of the route package that await and live blocks
// take, for an app in another module.
var settledTypes = sync.OnceValue(func() *types.Package {
	fs := token.NewFileSet()
	f, err := goparser.ParseFile(fs, "", "package route; type Later[T any] struct{ value T }; type Live[T any] struct{ value T }; func (l Live[T]) Value() T", 0)
	if err != nil {
		panic(err)
	}
	cfg := types.Config{IgnoreFuncBodies: true, Error: func(error) {}}
	pkg, _ := cfg.Check(routeImport, fs, []*ast.File{f}, nil)
	return pkg
})

// check type-checks a package. An empty name takes that of the first file, and
// skips what cannot affect a type.
func (imp *wireImporter) check(path, name string, sources []goSource) *types.Package {
	own := name != ""
	var files []*ast.File
	var shared []*ast.FuncDecl
	var servers []serverSource
	for i, src := range sources {
		mode := goparser.SkipObjectResolution
		if bytes.Contains(src.src, []byte(sharedDirective)) || bytes.Contains(src.src, []byte(serverDirective)) {
			mode |= goparser.ParseComments
		}
		f, _ := goparser.ParseFile(imp.fs, src.name, src.src, mode)
		if f == nil || f.Name == nil {
			continue
		}
		if name == "" {
			name = f.Name.Name
		}
		if f.Name.Name != name {
			continue
		}
		if own && i == 0 {
			imp.specs = f.Imports
		}
		used := make(map[string]bool)
		imports := routeImports(f)
		var decls []ast.Decl
		for _, d := range f.Decls {
			gen, ok := d.(*ast.GenDecl)
			fn, _ := d.(*ast.FuncDecl)
			switch {
			case fn != nil && fn.Recv == nil && isShared(fn):
				decls = append(decls, d)
				shared = append(shared, fn)
				usedInFunc(fn, used)
			case fn != nil && fn.Recv == nil && hasDirective(fn, serverDirective):
				decls = append(decls, d)
				servers = append(servers, serverSource{fn, imports})
				usedInFunc(&ast.FuncDecl{Name: fn.Name, Type: fn.Type}, used)
			case ok && gen.Tok == token.IMPORT:
				// Added below.
			case ok && (gen.Tok == token.TYPE || gen.Tok == token.CONST):
				decls = append(decls, d)
				ast.Inspect(d, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok {
							used[id.Name] = true
						}
					}
					return true
				})
			case own:
				decls = append(decls, d)
				if imp.calc && fn != nil {
					usedInFunc(&ast.FuncDecl{Recv: fn.Recv, Name: fn.Name, Type: fn.Type}, used)
				} else if imp.calc && ok {
					ast.Inspect(d, func(n ast.Node) bool {
						if sel, ok := n.(*ast.SelectorExpr); ok {
							if id, ok := sel.X.(*ast.Ident); ok {
								used[id.Name] = true
							}
						}
						return true
					})
				}
			}
		}
		// Loading a package takes time, so leave out those that no type needs.
		f.Imports = imp.neededImports(f.Imports, used)
		f.Decls = nil
		for _, spec := range f.Imports {
			f.Decls = append(f.Decls, &ast.GenDecl{Tok: token.IMPORT, TokPos: spec.Pos(), Specs: []ast.Spec{spec}})
		}
		f.Decls = append(f.Decls, decls...)
		files = append(files, f)
	}
	cfg := types.Config{IgnoreFuncBodies: true, Error: func(error) {}, Importer: imp}
	pkg, _ := cfg.Check(path, imp.fs, files, nil)
	for _, decl := range shared {
		if fn, ok := pkg.Scope().Lookup(decl.Name.Name).(*types.Func); ok {
			imp.funcs[fn] = decl
		}
	}
	for _, server := range servers {
		if fn, ok := pkg.Scope().Lookup(server.decl.Name.Name).(*types.Func); ok {
			imp.servers[fn] = server
		}
	}
	return pkg
}

// usedInFunc adds the package names that a function can refer to: those before a
// dot, except its variables.
func usedInFunc(fn *ast.FuncDecl, used map[string]bool) {
	names, variables := make(map[string]bool), make(map[string]bool)
	ast.Inspect(fn, func(n ast.Node) bool {
		var declared []ast.Expr
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok {
				names[id.Name] = true
			}
		case *ast.Field:
			for _, id := range n.Names {
				declared = append(declared, id)
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				declared = append(declared, id)
			}
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				declared = n.Lhs
			}
		case *ast.RangeStmt:
			declared = []ast.Expr{n.Key, n.Value}
		}
		for _, e := range declared {
			if id, ok := e.(*ast.Ident); ok {
				variables[id.Name] = true
			}
		}
		return true
	})
	for name := range names {
		if !variables[name] {
			used[name] = true
		}
	}
}

// neededImports returns the imports of this module that types can refer to. used
// holds the package names in the types.
func (imp *wireImporter) neededImports(specs []*ast.ImportSpec, used map[string]bool) []*ast.ImportSpec {
	// A name that no import seems to have belongs to a package that is not named
	// after its directory. It could be any of them.
	unknown := maps.Clone(used)
	paths := make([]string, len(specs))
	for i, spec := range specs {
		paths[i], _ = strconv.Unquote(spec.Path.Value)
		if spec.Name != nil {
			delete(unknown, spec.Name.Name)
		} else {
			delete(unknown, path.Base(paths[i]))
		}
	}
	var needed []*ast.ImportSpec
	for i, spec := range specs {
		_, ok := imp.dir(paths[i])
		ok = ok || sharedStd()[paths[i]] != nil || imp.calc && paths[i] == routeImport
		switch {
		case !ok:
		case spec.Name == nil && (used[path.Base(paths[i])] || len(unknown) > 0),
			spec.Name != nil && (used[spec.Name.Name] || spec.Name.Name == "."):
			needed = append(needed, spec)
		}
	}
	return needed
}

// dir returns the directory of a package in this module.
func (imp *wireImporter) dir(path string) (string, bool) {
	return moduleDir(imp.root, imp.module, path)
}

// importedAs returns the package of this module that a file knows by name.
func (imp *wireImporter) importedAs(specs []*ast.ImportSpec, name string) *types.Package {
	for _, spec := range specs {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || spec.Name != nil && spec.Name.Name != name {
			continue
		}
		if pkg, err := imp.Import(path); err == nil && (spec.Name != nil || pkg.Name() == name) {
			return pkg
		}
	}
	return nil
}

// resolve returns the type that a file of pkg with these imports writes as text.
func (imp *wireImporter) resolve(text string, pkg *types.Package, specs []*ast.ImportSpec) types.Type {
	expr, err := goparser.ParseExpr(text)
	if err != nil {
		return types.Typ[types.Invalid]
	}
	return imp.resolveExpr(expr, pkg, specs)
}

func (imp *wireImporter) resolveExpr(expr ast.Expr, pkg *types.Package, specs []*ast.ImportSpec) types.Type {
	var obj types.Object
	switch expr := expr.(type) {
	case *ast.Ident:
		_, obj = pkg.Scope().LookupParent(expr.Name, token.NoPos)
	case *ast.SelectorExpr:
		if name, ok := expr.X.(*ast.Ident); ok && expr.Sel.IsExported() {
			if from := imp.importedAs(specs, name.Name); from != nil {
				obj = from.Scope().Lookup(expr.Sel.Name)
			}
		}
	case *ast.ArrayType:
		if expr.Len == nil {
			return types.NewSlice(imp.resolveExpr(expr.Elt, pkg, specs))
		}
	}
	if obj, ok := obj.(*types.TypeName); ok {
		return obj.Type()
	}
	return types.Typ[types.Invalid]
}

type wireKind int

const (
	wireInvalid wireKind = iota
	wireString
	wireBool
	wireInt
	wireFloat
	wireSlice
	wireStruct
)

type wireType struct {
	kind     wireKind
	elem     *wireType
	elemType types.Type // of a slice
	goType   types.Type // of a struct
	fields   map[string]wireField
}

// typeScript returns the type of a wire value in the browser. It is read-only:
// changing it in place would not update anything.
func (w *wireType) typeScript() string {
	switch w.kind {
	case wireString:
		return "string"
	case wireBool:
		return "boolean"
	case wireSlice:
		return "readonly (" + w.elem.typeScript() + ")[]"
	case wireStruct:
		var fields []string
		for _, f := range w.fields {
			fields = append(fields, "readonly "+jsQuote(f.json)+": "+f.typ.typeScript())
		}
		slices.Sort(fields)
		return "{ " + strings.Join(fields, "; ") + " }"
	}
	return "number"
}

type wireField struct {
	json string
	typ  *wireType
}

var (
	stringWire = &wireType{kind: wireString}
	boolWire   = &wireType{kind: wireBool}
	intWire    = &wireType{kind: wireInt}
	floatWire  = &wireType{kind: wireFloat}
)

func (p *parser) propsType(param parameter, pkg *types.Package, imp *wireImporter) *wireType {
	if named, ok := imp.resolve(param.typ.text, pkg, imp.specs).(*types.Named); ok && named.TypeParams().Len() == 0 {
		if _, ok := named.Underlying().(*types.Struct); ok {
			return p.checkWire(named, imp.fs, param.typ, map[types.Type]*wireType{})
		}
	}
	p.span(param.typ, wireError, "island props must be a named, non-generic struct of this Go module; declare a public wire DTO")
	return nil
}

func (p *parser) checkWire(t types.Type, fs *token.FileSet, at fragment, seen map[types.Type]*wireType) *wireType {
	t = types.Unalias(t)
	if w, ok := seen[t]; ok {
		if w == nil {
			p.span(at, wireError, "recursive wire type %s; use a finite public wire DTO", t)
		}
		return w
	}
	if named, ok := t.(*types.Named); ok && named.TypeParams().Len() != 0 {
		p.span(at, wireError, "generic wire type %s; declare a concrete wire DTO", t)
		return nil
	}
	seen[t] = nil
	var w *wireType
	switch base := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case base.Kind() == types.String:
			w = stringWire
		case base.Kind() == types.Bool:
			w = boolWire
		case base.Info()&types.IsInteger != 0 && base.Kind() != types.Uintptr:
			w = intWire
		case base.Kind() == types.Float64:
			w = floatWire
		case base.Kind() == types.Float32:
			p.span(at, wireError, "type %s is outside the wire subset; use float64 instead of float32", t)
			return nil
		}
	case *types.Slice:
		elem := p.checkWire(base.Elem(), fs, at, seen)
		if elem != nil {
			w = &wireType{kind: wireSlice, elem: elem, elemType: base.Elem()}
		}
	case *types.Struct:
		fields := make(map[string]wireField)
		names := make(map[string]bool)
		valid := true
		for index := range base.NumFields() {
			field := base.Field(index)
			fieldAt := at
			pos := fs.PositionFor(field.Pos(), false)
			if pos.Filename == p.file.Name() && pos.Offset < len(p.src) {
				fieldAt = fragment{field.Name(), pos.Offset}
			}
			// Keep names consistent with projection across build targets.
			jsonName, ok := render.WireKey(field.Name(), base.Tag(index))
			switch {
			case !field.Exported() || field.Embedded():
				p.span(fieldAt, wireError, "wire field %s must be exported and explicitly named; use a public wire DTO", field.Name())
				valid = false
			case !ok || names[jsonName]:
				p.span(fieldAt, wireError, "wire field %s needs a unique JSON key without tag options; use json:\"name\"", field.Name())
				valid = false
			default:
				ft := p.checkWire(field.Type(), fs, fieldAt, seen)
				if ft == nil {
					valid = false
				}
				fields[field.Name()] = wireField{jsonName, ft}
				names[jsonName] = true
			}
		}
		if valid {
			w = &wireType{kind: wireStruct, goType: t, fields: fields}
		}
		seen[t] = w
		return w
	}
	if t == types.Typ[types.Invalid] {
		p.span(at, wireError, "this type is not declared in the app's Go module; use a wire DTO with strings, booleans, safe integers, float64, structs, or slices")
	} else if w == nil {
		p.span(at, wireError, "type %s is outside the wire subset; use strings, booleans, safe integers, float64, structs, or slices", t)
	} else {
		seen[t] = w
	}
	return w
}
