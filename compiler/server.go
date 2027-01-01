package compiler

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const serverDirective = "//weft:server"

func hasDirective(decl *ast.FuncDecl, directive string) bool {
	return decl.Doc != nil && slices.ContainsFunc(decl.Doc.List, func(c *ast.Comment) bool {
		return strings.TrimSpace(c.Text) == directive
	})
}

// serverDecl is a declaration in an island such as
//
//	server find = guides.Search
type serverDecl struct{ name, fn fragment }

// serverFunc is a Go function that islands call over HTTP.
type serverFunc struct {
	serverCall
	name   fragment // in the island
	expr   fragment // in Go
	params []string // names in TypeScript
	wires  []*wireType
	result *wireType // nil without one
}

// serverCall is what the route table needs to know of a server function.
type serverCall struct {
	id   string // in requests
	path string // of its package, or "" for the package of the route files
	fn   string
}

func (p *parser) serverFuncs(decls []serverDecl, pkg *types.Package, imp *wireImporter) []serverFunc {
	var funcs []serverFunc
	for _, decl := range decls {
		if f, ok := p.serverFunc(decl, pkg, imp); ok {
			funcs = append(funcs, f)
		}
	}
	return funcs
}

func (p *parser) serverFunc(decl serverDecl, pkg *types.Package, imp *wireImporter) (serverFunc, bool) {
	f := serverFunc{name: decl.name, expr: decl.fn}
	fail := func(format string, args ...any) (serverFunc, bool) {
		p.span(decl.fn, serverError, format, args...)
		return f, false
	}
	expr, _ := goparser.ParseExpr(decl.fn.text)
	var obj types.Object
	short := ""
	switch expr := expr.(type) {
	case *ast.Ident:
		obj, f.fn, short = pkg.Scope().Lookup(expr.Name), expr.Name, expr.Name
		if p.private[short] { // the route table and other pages have a function of their own for it
			f.fn = p.islandPrefix + short
		}
		if p.lineName == "" { // not a route file, so not in the package of the route table
			switch {
			case p.packageName == "main":
				return fail("a server function needs file-based routes, which cannot import package main; move the island to a package such as components")
			case obj != nil && !obj.Exported():
				return fail("export %s, so that the route table can use it", expr.Name)
			}
			dir, err := filepath.Abs(filepath.Dir(p.file.Name()))
			if err != nil {
				return fail("%v", err)
			}
			rel, err := filepath.Rel(imp.root, dir)
			if err != nil || imp.module == "" {
				return fail("a server function needs a Go module")
			}
			f.path = path.Join(imp.module, filepath.ToSlash(rel))
		}
	case *ast.SelectorExpr:
		if name, ok := expr.X.(*ast.Ident); ok && expr.Sel.IsExported() {
			if from := imp.importedAs(imp.specs, name.Name); from != nil {
				obj, f.fn, f.path = from.Scope().Lookup(expr.Sel.Name), expr.Sel.Name, from.Path()
				short = f.fn
			}
		}
	}
	if f.fn == "" {
		return fail("name a Go function of this module, such as guides.Search")
	}
	fn, _ := obj.(*types.Func)
	source, ok := imp.servers[fn]
	if fn == nil || !ok {
		// The body of another package's function is not checked, so its
		// declaration is only known with the directive.
		if file := p.otherRoute(f); file != "" {
			return fail("%s is in %s, and a route file keeps its functions to itself; move it to this file or to a .go file in the routes directory", f.fn, file)
		}
		return fail("%s is not a function with the comment %s before it", decl.fn.text, serverDirective)
	}

	sig := fn.Signature()
	params := routeTypes(source.decl.Type.Params, source.imports)
	results := routeTypes(source.decl.Type.Results, source.imports)
	if sig.TypeParams().Len() > 0 || sig.Variadic() || len(params) == 0 || params[0] != "net/http.Request*" ||
		len(results) == 0 || len(results) > 2 || results[len(results)-1] != "error" {
		return fail("declare func %s(r *http.Request, ...) error, or with a result before the error; it cannot be generic or variadic", short)
	}
	for i := 1; i < sig.Params().Len(); i++ {
		wire := p.checkWire(sig.Params().At(i).Type(), imp.fs, decl.fn, make(map[types.Type]*wireType))
		if wire == nil {
			return f, false
		}
		f.wires = append(f.wires, wire)
		name := sig.Params().At(i).Name()
		if name == "" || name == "_" {
			name = "arg"
		}
		unique := name
		for n := 1; reservedJS[unique] || unique == "options" || slices.Contains(f.params, unique); n++ {
			unique = name + strconv.Itoa(n)
		}
		f.params = append(f.params, unique)
	}
	if len(results) == 2 {
		if f.result = p.checkWire(sig.Results().At(0).Type(), imp.fs, decl.fn, make(map[types.Type]*wireType)); f.result == nil {
			return f, false
		}
	}
	digest := sha256.Sum256([]byte(f.path + "." + f.fn))
	f.id = fmt.Sprintf("%s-%x", short, digest[:4])
	return f, true
}

// otherRoute returns the route file that declares f for its own islands, or "".
func (p *parser) otherRoute(f serverFunc) string {
	if p.lineName == "" || f.path != "" {
		return ""
	}
	read := p.read
	if read == nil {
		read = os.ReadFile
	}
	rel := filepath.FromSlash(p.lineName)
	root := strings.TrimSuffix(filepath.Clean(p.file.Name()), string(filepath.Separator)+rel)
	found := ""
	_ = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(file) != ".weft" || file == filepath.Clean(p.file.Name()) {
			return nil
		}
		src, err := read(file)
		if err != nil || !bytes.Contains(src, []byte(serverDirective)) {
			return nil
		}
		other := newParser(file, src)
		other.parse()
		parsed, _ := goparser.ParseFile(token.NewFileSet(), "", other.masked, goparser.ParseComments|goparser.SkipObjectResolution)
		if parsed == nil {
			return nil
		}
		for _, d := range parsed.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == f.fn && hasDirective(fn, serverDirective) {
				if name, err := filepath.Rel(filepath.Dir(root), file); err == nil {
					found = filepath.ToSlash(name)
				}
				return fs.SkipAll
			}
		}
		return nil
	})
	return found
}

func (g *clientGenerator) servers(funcs []serverFunc) {
	for _, f := range funcs {
		g.emit("  const ")
		g.copy(f.name)
		g.emit(" = (")
		for i, name := range f.params {
			g.emit("%s: %s, ", name, f.wires[i].typeScript())
		}
		result := "void"
		if f.result != nil {
			result = f.result.typeScript()
		}
		g.emit("options?: %[1]sServer.CallOptions) => %[1]sServer.call<%[2]s>(%[3]q, [%[4]s], options);\n",
			g.prefix, result, f.id, strings.Join(f.params, ", "))
	}
}

// serverCalls returns the server functions of each island in a file.
func serverCalls(program program) map[string][]serverCall {
	calls := make(map[string][]serverCall)
	for _, c := range program.components {
		if c.island != nil && c.island.plan != nil {
			for _, f := range c.island.plan.servers {
				calls[c.name.text] = append(calls[c.name.text], f.serverCall)
			}
		}
	}
	return calls
}

func sortCalls(calls []serverCall) []serverCall {
	slices.SortFunc(calls, func(a, b serverCall) int { return cmp.Compare(a.id, b.id) })
	return slices.Compact(calls)
}

// callImports lists the packages of server functions, for the route table.
func (t routeTree) callImports() []string {
	var paths []string
	for _, src := range t.sources {
		for _, call := range src.calls {
			if call.path != "" {
				paths = append(paths, call.path)
			}
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// writeCalls writes the server functions that a page can need: those of the page,
// its layouts and its status components.
func (t routeTree) writeCalls(out *strings.Builder, sources []*routeSource) {
	var calls []serverCall
	for _, src := range sources {
		if src != nil {
			calls = append(calls, src.calls...)
		}
	}
	if len(calls) == 0 {
		return
	}
	imports := t.callImports()
	out.WriteString("Calls: map[string]weftRouting.Call{\n")
	for _, call := range sortCalls(calls) {
		pkg := ""
		if call.path != "" {
			pkg = fmt.Sprintf("weftCalls%d.", slices.Index(imports, call.path))
		}
		fmt.Fprintf(out, "%q: weftRouting.ServerFunc(%s%s),\n", call.id, pkg, call.fn)
	}
	out.WriteString("},\n")
}
