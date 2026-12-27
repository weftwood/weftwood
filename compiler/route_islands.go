package compiler

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// islandGraph finds the islands that a route file can render, wherever they
// are declared, so that its browser entry loads them. It follows names from
// file to file within the app's Go module: a file needs the files that declare
// the names it uses. That can include an island that a page never renders, but
// it does not miss one.
type islandGraph struct {
	root      string // routes directory, whose files are one Go package
	app       string // directory of the app, as given on the command line
	compiled  compileCache
	moduleDir string // "" outside a module
	module    string
	packages  map[string]*islandPackage // by directory
	sources   map[*routeSource]*islandFile
	named     map[string][]string // files of the used islands outside root
	late      bool
}

type islandPackage struct {
	name  string
	decls map[string][]*islandFile // a type includes the files with its methods
	inits []*islandFile            // run without being named
}

type islandFile struct {
	path     string // .weft or .go source
	client   string // generated module, if the file declares islands
	islands  []string
	hasAwait bool
	calls    []serverCall
	pkg      *islandPackage
	syntax   *ast.File
	uses     []*islandFile
	linked   bool
}

func newIslandGraph(root string, compiled compileCache) (*islandGraph, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	pkg := &islandPackage{decls: make(map[string][]*islandFile)}
	g := &islandGraph{
		root:     absolute,
		app:      filepath.Dir(root),
		compiled: compiled,
		packages: map[string]*islandPackage{absolute: pkg},
		sources:  make(map[*routeSource]*islandFile),
		named:    make(map[string][]string),
	}
	g.moduleDir, g.module = findModule(absolute)
	return g, g.load(absolute, pkg)
}

func (g *islandGraph) addRoute(src *routeSource, out Output) error {
	file := &islandFile{path: src.path, hasAwait: out.hasAwait, calls: out.calls}
	if out.Client != nil {
		client, err := filepath.Abs(src.clientFile())
		if err != nil {
			return err
		}
		file.client = client
	}
	g.sources[src] = file
	return g.packages[g.root].add(file, out.Go)
}

func (p *islandPackage) add(file *islandFile, src []byte) error {
	syntax, err := goparser.ParseFile(token.NewFileSet(), file.path, src, 0)
	if err != nil {
		return err
	}
	p.name = syntax.Name.Name
	file.pkg, file.syntax = p, syntax
	if !file.hasAwait && usesRouteAwait(syntax) {
		file.hasAwait = true
	}
	declare := func(name string) { p.decls[name] = append(p.decls[name], file) }
	for _, decl := range syntax.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			switch {
			case decl.Recv != nil:
				if name := receiverName(decl.Recv); name != "" {
					declare(name)
				}
			case decl.Name.Name == "init":
				p.inits = append(p.inits, file)
			default:
				declare(decl.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					declare(spec.Name.Name)
				case *ast.ValueSpec:
					for _, name := range spec.Names {
						declare(name.Name)
					}
				}
			}
		}
	}
	return nil
}

func receiverName(recv *ast.FieldList) string {
	if len(recv.List) == 0 {
		return ""
	}
	expr := recv.List[0].Type
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		default:
			return ""
		}
	}
}

// load reads the Go files of a package and compiles its components. Errors in
// them are reported where the package itself is generated or built.
func (g *islandGraph) load(dir string, pkg *islandPackage) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
			strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_weft.go") {
			continue
		}
		file := &islandFile{path: g.display(filepath.Join(dir, name))}
		// The .weft files among the routes do not belong to dir's package.
		weft := strings.HasSuffix(name, ".weft") && dir != g.root && !strings.HasPrefix(dir, g.root+string(filepath.Separator))
		if !weft && !strings.HasSuffix(name, ".go") {
			continue
		}
		src, err := os.ReadFile(file.path)
		if err != nil {
			return err
		}
		if weft {
			out, _ := g.compiled.compile(file.path, src)
			if out.Go == nil {
				continue
			}
			src = out.Go
			file.hasAwait, file.calls = out.hasAwait, out.calls
			if out.Client != nil {
				file.client = filepath.Join(dir, strings.TrimSuffix(name, ".weft")) + "_weft.client.ts"
				file.islands = out.islands
			}
		}
		_ = pkg.add(file, src)
	}
	return nil
}

// display returns path the way weft gen names it in diagnostics.
func (g *islandGraph) display(path string) string {
	if rel, err := filepath.Rel(filepath.Dir(g.root), path); err == nil {
		return filepath.Join(g.app, rel)
	}
	return path
}

func (g *islandGraph) importPackage(path string) (*islandPackage, error) {
	rel, ok := strings.CutPrefix(path+"/", g.module+"/")
	if !ok || g.module == "" {
		return nil, nil
	}
	dir := filepath.Join(g.moduleDir, filepath.FromSlash(rel))
	if pkg := g.packages[dir]; pkg != nil {
		return pkg, nil
	}
	pkg := &islandPackage{decls: make(map[string][]*islandFile)}
	g.packages[dir] = pkg
	return pkg, g.load(dir, pkg)
}

// link finds the files that file needs.
func (g *islandGraph) link(file *islandFile) error {
	if file.linked {
		return nil
	}
	file.linked = true
	scopes := []*islandPackage{file.pkg}
	imports := make(map[string]*islandPackage)
	for _, spec := range file.syntax.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		pkg, err := g.importPackage(path)
		if err != nil {
			return err
		}
		if pkg == nil {
			continue
		}
		file.uses = append(file.uses, pkg.inits...)
		switch {
		case spec.Name == nil:
			imports[pkg.name] = pkg
		case spec.Name.Name == ".":
			scopes = append(scopes, pkg)
		default:
			imports[spec.Name.Name] = pkg
		}
	}
	for _, name := range file.syntax.Unresolved {
		for _, pkg := range scopes {
			file.uses = append(file.uses, pkg.decls[name.Name]...)
		}
	}
	// Types declared here can have methods in another file.
	for name, obj := range file.syntax.Scope.Objects {
		if obj.Kind == ast.Typ {
			file.uses = append(file.uses, file.pkg.decls[name]...)
		}
	}
	ast.Inspect(file.syntax, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if name, ok := sel.X.(*ast.Ident); ok && name.Obj == nil && imports[name.Name] != nil {
				file.uses = append(file.uses, imports[name.Name].decls[sel.Sel.Name]...)
			}
		}
		return true
	})
	return nil
}

// modules returns the client modules that src needs in addition to its own.
func (g *islandGraph) modules(src *routeSource) ([]string, error) {
	start := g.sources[src]
	seen := make(map[*islandFile]bool)
	var modules []string
	for queue := append([]*islandFile{start}, g.packages[g.root].inits...); len(queue) > 0; queue = queue[1:] {
		file := queue[0]
		if seen[file] {
			continue
		}
		seen[file] = true
		if file.hasAwait {
			g.late, src.late = true, true
		}
		src.calls = append(src.calls, file.calls...)
		if file != start && file.client != "" {
			modules = append(modules, file.client)
		}
		for _, name := range file.islands {
			if !slices.Contains(g.named[name], file.path) {
				g.named[name] = append(g.named[name], file.path)
			}
		}
		if err := g.link(file); err != nil {
			return nil, err
		}
		queue = append(queue, file.uses...)
	}
	slices.Sort(modules)
	return modules, nil
}

// conflicts reports islands of different packages with the same name, which is
// how the browser finds their code. Names in route files are always distinct.
func (g *islandGraph) conflicts() []Diagnostic {
	var diags []Diagnostic
	for _, name := range slices.Sorted(maps.Keys(g.named)) {
		if files := g.named[name]; len(files) > 1 {
			slices.Sort(files)
			diags = append(diags, routeDiagnostic(files[1], routeConflictError,
				"island %s has the same name as the one in %s; rename one of them", name, files[0]))
		}
	}
	return diags
}

// importIslands adds imports of modules to the client module of a route file.
// They go after its code, so that its source map stays correct.
func importIslands(src *routeSource, client []byte, modules []string) ([]byte, error) {
	if len(modules) == 0 {
		return client, nil
	}
	dir, err := filepath.Abs(filepath.Dir(src.clientFile()))
	if err != nil {
		return nil, err
	}
	var imports bytes.Buffer
	for _, module := range modules {
		rel, err := filepath.Rel(dir, module)
		if err != nil {
			return nil, err
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "../") {
			rel = "./" + rel
		}
		fmt.Fprintf(&imports, "import %q;\n", rel)
	}
	if client == nil {
		return append([]byte(routeHeader), imports.Bytes()...), nil
	}
	end := bytes.LastIndex(client, []byte("//# sourceMappingURL="))
	return slices.Concat(client[:end], imports.Bytes(), client[end:]), nil
}

// findModule returns the directory and path of the Go module around dir.
func findModule(dir string) (root, module string) {
	for {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil {
			return dir, modulePath(data)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ""
		}
		dir = parent
	}
}

func usesRouteAwait(file *ast.File) bool {
	aliases := make(map[string]bool)
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != routeImport {
			continue
		}
		name := "route"
		if spec.Name != nil {
			name = spec.Name.Name
		}
		aliases[name] = true
	}
	if len(aliases) == 0 {
		return false
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Await" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Obj == nil && aliases[id.Name] {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func modulePath(mod []byte) string {
	for line := range strings.Lines(string(mod)) {
		line, _, _ = strings.Cut(line, "//")
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
			if name, err := strconv.Unquote(fields[1]); err == nil {
				return name
			}
			return fields[1]
		}
	}
	return ""
}
