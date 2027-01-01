package compiler

import (
	"bytes"
	"cmp"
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
//
// A file with islands also has other declarations, so its own code counts only
// if one of the used names leads to an island there. If all of those have
// weft:load, the entry gets a function that imports the code later.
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
	live      bool
	rows      bool
	calc      []calcCode   // of the files with weft:calc that pages use
	styles    []string     // the CSS variables that pages set
	unpaused  []Diagnostic // warnings of the live blocks, if nothing pauses them
	pausable  bool
}

type islandPackage struct {
	name  string
	decls map[string][]*islandFile // a type includes the files with its methods
	inits []*islandFile            // run without being named
}

type islandFile struct {
	path       string // .weft or .go source
	client     string // generated module, if the file declares islands
	islands    []string
	prefix     string // of the names that a route file's islands have in the browser
	hasAwait   bool
	hasLive    bool
	hasRows    bool
	calc       calcCode
	hasCurrent bool
	styles     []string
	pause      livePause
	calls      map[string][]serverCall // by island
	pkg        *islandPackage
	syntax     *ast.File
	uses       []islandUse
	linked     bool
	later      map[*ast.Ident]bool // names of islands in calls with weft:load
	renders    map[string]bool     // declarations that lead to an island of this file: true without weft:load
	scopes     []*islandPackage
	imports    map[string]*islandPackage
	code       map[string]*declCode // by the name of a declaration
}

type islandUse struct {
	file *islandFile
	load islandLoad
}

// islandLoad says when a page needs the code of a file's islands.
type islandLoad int

const (
	loadNever islandLoad = iota
	loadLater
	loadNow
)

// islandModules are the client modules of a route's islands.
type islandModules struct {
	now      []string
	later    []*islandFile
	ownLater bool // later includes the route file itself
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
	file := &islandFile{path: src.path, hasAwait: out.hasAwait, hasLive: out.hasLive, hasRows: out.hasRows, calc: out.calc, hasCurrent: out.hasCurrent, styles: out.styles, pause: out.pause, prefix: src.privatePrefix(), calls: make(map[string][]serverCall)}
	for _, name := range out.islands {
		file.islands = append(file.islands, src.goName(name))
	}
	for name, calls := range out.calls {
		file.calls[src.goName(name)] = calls
	}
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
	file.hasAwait = file.hasAwait || usesRoute(syntax, "Await")
	file.hasLive = file.hasLive || usesRoute(syntax, "LiveBlock")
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
			file.hasAwait, file.hasLive, file.hasRows, file.hasCurrent = out.hasAwait, out.hasLive, out.hasRows, out.hasCurrent
			file.styles, file.calls = out.styles, out.calls
			file.pause = out.pause
			file.calc = out.calc
			if out.Client != nil {
				file.client = filepath.Join(dir, strings.TrimSuffix(name, ".weft")) + "_weft.client.ts"
				file.islands = out.islands
			}
		} else {
			file.pause.control = bytes.Contains(src, []byte("data-weft-pause"))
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
	dir, ok := moduleDir(g.moduleDir, g.module, path)
	if !ok {
		return nil, nil
	}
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
	defer func() { file.scopes, file.imports = scopes, imports }()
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
		file.use(pkg.inits, "init", nil)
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
			file.use(pkg.decls[name.Name], name.Name, name)
		}
	}
	// Types declared here can have methods in another file.
	for name, obj := range file.syntax.Scope.Objects {
		if obj.Kind == ast.Typ {
			file.use(file.pkg.decls[name], name, nil)
		}
	}
	ast.Inspect(file.syntax, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if name, ok := sel.X.(*ast.Ident); ok && name.Obj == nil && imports[name.Name] != nil {
				file.use(imports[name.Name].decls[sel.Sel.Name], sel.Sel.Name, sel.Sel)
			}
		}
		return true
	})
	return nil
}

// use adds the files that declare name. ident is where file has the name.
func (file *islandFile) use(decls []*islandFile, name string, ident *ast.Ident) {
	file.find()
	for _, decl := range decls {
		load := decl.load(name)
		if load == loadNow && file.later[ident] {
			load = loadLater
		}
		file.uses = append(file.uses, islandUse{decl, load})
	}
}

// load says when the islands that name leads to in its file load.
func (file *islandFile) load(name string) islandLoad {
	file.find()
	switch now, ok := file.renders[name]; {
	case now:
		return loadNow
	case ok:
		return loadLater
	}
	return loadNever
}

// find fills later and renders.
func (file *islandFile) find() {
	if file.renders != nil {
		return
	}
	file.later, file.renders = make(map[*ast.Ident]bool), make(map[string]bool)
	ast.Inspect(file.syntax, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && loadsLater(call) {
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				file.later[fun] = true
			case *ast.SelectorExpr:
				file.later[fun.Sel] = true
			}
		}
		return true
	})
	if len(file.islands) == 0 {
		return
	}
	type user struct {
		name string
		now  bool
	}
	users := make(map[string][]user) // by a name that they use
	initial := false                 // a variable leads to an island, maybe to register it
	for _, decl := range file.syntax.Decls {
		for _, d := range declared(decl) {
			ast.Inspect(d.node, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && file.declares(id) {
					users[id.Name] = append(users[id.Name], user{d.name, !file.later[id]})
				}
				return true
			})
		}
	}
	var visit func(name string, now bool)
	visit = func(name string, now bool) {
		if old, ok := file.renders[name]; ok && (old || !now) {
			return
		}
		file.renders[name] = now
		if obj := file.syntax.Scope.Objects[name]; name == "_" || obj != nil && obj.Kind == ast.Var {
			initial = true
		}
		for _, u := range users[name] {
			visit(u.name, now && u.now)
		}
	}
	for _, name := range file.islands {
		visit(name, true)
	}
	// Go runs the values of variables if anything uses the package.
	if initial {
		for name := range file.syntax.Scope.Objects {
			file.renders[name] = true
		}
	}
}

// declares reports whether id is the name of a declaration of the file.
func (file *islandFile) declares(id *ast.Ident) bool {
	return id.Obj != nil && id.Obj == file.syntax.Scope.Objects[id.Name]
}

type declaration struct {
	name string
	node ast.Node // without the name itself
}

// declared returns what decl declares. A method belongs to its type.
func declared(decl ast.Decl) []declaration {
	var out []declaration
	switch decl := decl.(type) {
	case *ast.FuncDecl:
		name := decl.Name.Name
		if decl.Recv != nil {
			name = receiverName(decl.Recv)
		}
		out = append(out, declaration{name, decl.Type})
		if decl.Body != nil {
			out = append(out, declaration{name, decl.Body})
		}
	case *ast.GenDecl:
		for _, spec := range decl.Specs {
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				out = append(out, declaration{spec.Name.Name, spec.Type})
			case *ast.ValueSpec:
				for _, name := range spec.Names {
					if spec.Type != nil {
						out = append(out, declaration{name.Name, spec.Type})
					}
					for _, value := range spec.Values {
						out = append(out, declaration{name.Name, value})
					}
				}
			}
		}
	}
	return out
}

// loadsLater reports whether a call has the options that weft:load generates.
func loadsLater(call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	options, ok := call.Args[len(call.Args)-1].(*ast.CompositeLit)
	if !ok || len(options.Elts) != 1 || selected(options.Type) != "IslandOptions" {
		return false
	}
	on, ok := options.Elts[0].(*ast.KeyValueExpr)
	if !ok {
		return false
	}
	mode := selected(on.Value)
	for _, name := range loadModes {
		if mode == name {
			return true
		}
	}
	return false
}

func selected(expr ast.Expr) string {
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	return ""
}

// ownLater reports whether every use of a route file's own islands has weft:load.
func (file *islandFile) ownLater() bool {
	file.find()
	later := false
	for id := range file.later {
		later = later || slices.Contains(file.islands, id.Name) && file.declares(id)
	}
	for name, now := range file.renders {
		if now && !slices.Contains(file.islands, name) {
			return false
		}
	}
	return later
}

// pause takes note of a file that a route needs, for warnPause.
func (g *islandGraph) pause(file *islandFile) {
	if file.pause.warning != nil {
		g.unpaused = append(g.unpaused, *file.pause.warning)
	}
	// Components of another module are not read, so they could have the control.
	g.pausable = g.pausable || file.pause.control ||
		slices.ContainsFunc(file.pause.from, func(pkg string) bool { return file.imports[pkg] == nil })
}

// warnPause warns once if the app has live blocks and no control to pause them.
func (g *islandGraph) warnPause(report func(Diagnostic)) {
	if !g.pausable && len(g.unpaused) > 0 {
		report(slices.MinFunc(g.unpaused, func(a, b Diagnostic) int { return cmp.Compare(a.File, b.File) }))
	}
}

// modules returns the client modules that src needs.
func (g *islandGraph) modules(src *routeSource) (islandModules, error) {
	start := g.sources[src]
	load := map[*islandFile]islandLoad{start: loadNow}
	if start.ownLater() {
		load[start] = loadLater
	}
	var files []*islandFile
	queue := []*islandFile{start}
	reach := func(uses []islandUse) {
		for _, use := range uses {
			load[use.file] = max(load[use.file], use.load)
			queue = append(queue, use.file)
		}
	}
	for _, file := range g.packages[g.root].inits {
		reach([]islandUse{{file, file.load("init")}})
	}
	seen := make(map[*islandFile]bool)
	for ; len(queue) > 0; queue = queue[1:] {
		file := queue[0]
		if seen[file] {
			continue
		}
		seen[file] = true
		if file.hasAwait {
			g.late, src.late = true, true
		}
		if file.hasLive {
			g.live, src.live = true, true
		}
		if file.hasRows {
			g.rows, src.rows = true, true
		}
		if file.calc.code != "" {
			g.calc, src.calc = append(g.calc, file.calc), true
		}
		if file.hasCurrent {
			src.current = true
		}
		if len(file.styles) != 0 {
			g.styles, src.style = append(g.styles, file.styles...), true
		}
		if file.client != "" {
			files = append(files, file)
		}
		if err := g.link(file); err != nil {
			return islandModules{}, err
		}
		g.pause(file)
		reach(file.uses)
	}
	src.calls = reachableCalls(start, src.prefix(), seen)
	var modules islandModules
	for _, file := range files {
		if load[file] != loadNever && file.prefix == "" {
			for _, name := range file.islands {
				if !slices.Contains(g.named[name], file.path) {
					g.named[name] = append(g.named[name], file.path)
				}
			}
		}
		switch load[file] {
		case loadLater:
			modules.later = append(modules.later, file)
			modules.ownLater = modules.ownLater || file == start
		case loadNow:
			if file != start {
				modules.now = append(modules.now, file.client)
			}
		}
	}
	slices.Sort(modules.now)
	slices.SortFunc(modules.later, func(a, b *islandFile) int { return strings.Compare(a.client, b.client) })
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

// importIslands adds modules to the client module of a route file. They go after
// its code, so that its source map stays correct.
func importIslands(src *routeSource, client []byte, modules islandModules) ([]byte, error) {
	if len(modules.now)+len(modules.later) == 0 {
		return client, nil
	}
	dir, err := filepath.Abs(filepath.Dir(src.clientFile()))
	if err != nil {
		return nil, err
	}
	relative := func(module string) (string, error) {
		rel, err := filepath.Rel(dir, module)
		if err != nil {
			return "", err
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "../") {
			rel = "./" + rel
		}
		return rel, nil
	}
	var imports bytes.Buffer
	for _, module := range modules.now {
		rel, err := relative(module)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&imports, "import %q;\n", rel)
	}
	if len(modules.later) != 0 {
		imports.WriteString("import { lazy as __weftLazy } from \"@weftwood/runtime\";\n")
	}
	for _, file := range modules.later {
		rel, err := relative(file.client)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&imports, "__weftLazy(() => import(%q)", rel)
		for _, name := range file.islands {
			fmt.Fprintf(&imports, ", %q", file.prefix+strings.TrimPrefix(name, file.prefix))
		}
		imports.WriteString(");\n")
	}
	if client == nil {
		return append([]byte(routeHeader), imports.Bytes()...), nil
	}
	end := bytes.LastIndex(client, []byte("//# sourceMappingURL="))
	return slices.Concat(client[:end], imports.Bytes(), client[end:]), nil
}

// moduleDir returns the directory of a package in the module at root.
func moduleDir(root, module, path string) (string, bool) {
	rel, ok := strings.CutPrefix(path+"/", module+"/")
	return filepath.Join(root, filepath.FromSlash(rel)), ok && module != ""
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

// usesRoute reports whether a file has a call of a function of package route.
func usesRoute(file *ast.File, function string) bool {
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
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == function {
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
