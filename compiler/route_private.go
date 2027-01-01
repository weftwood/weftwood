package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// All route files are one Go package. A name that two or more of them declare is
// private to each of them: its generated Go name has a prefix, as that of Page has.
// Any other name is as Go has it, so that one file can use what another declares.

const privateNameError = "WEFT0038"

// routeNames are the private names of the route files of one package.
type routeNames struct {
	dir     string // the routes directory, as messages name it
	owners  map[string][]*routeSource
	sources []goSource // the Go code of the route files
}

// privatePrefix is not the prefix of the names that the router uses. A helper can be
// called Prepare, as the generated code is.
func (s *routeSource) privatePrefix() string { return s.prefix() + "_" }

// goName returns the name that a declaration of the file has in the generated code.
func (s *routeSource) goName(name string) string {
	if s.private[name] {
		return s.privatePrefix() + name
	}
	return name
}

// scopes returns the prefix of each name that the file keeps to itself.
func (s *routeSource) scopes(route *parsedRoute) map[string]string {
	prefixes := make(map[string]string)
	for _, name := range route.scoped(s) {
		prefixes[name] = s.prefix()
	}
	for name := range s.private {
		prefixes[name] = s.privatePrefix()
	}
	return prefixes
}

var scopedName = regexp.MustCompile(`\bweftRoute[0-9a-f]{16}_?`)

// SourceNames replaces the names in a text about generated code, such as an error of
// the Go compiler, with those in the .weft files.
func SourceNames(text string) string { return scopedName.ReplaceAllString(text, "") }

// planPrivateNames finds the private names of all route files of a package and sets
// them in their sources. routes has the parsed file of each source. The result has the
// errors in the Go files next to them.
func planPrivateNames(root, pkg string, tree routeTree, routes map[*routeSource]*parsedRoute, read func(string) ([]byte, error)) []Diagnostic {
	names := &routeNames{dir: filepath.Base(root), owners: make(map[string][]*routeSource)}
	declared := make(map[*routeSource]map[string]bool)
	for _, src := range tree.sources {
		src.names = names
		route := routes[src]
		if route == nil {
			continue
		}
		file := route.file
		if file == nil { // it has errors, but the others still need to know its names
			file, _ = goparser.ParseFile(token.NewFileSet(), src.path, route.draft, 0)
		}
		declared[src] = route.declares(src, file)
		for name := range declared[src] {
			names.owners[name] = append(names.owners[name], src)
		}
		names.sources = append(names.sources, goSource{src.path, route.masked})
	}
	maps.DeleteFunc(names.owners, func(_ string, owners []*routeSource) bool { return len(owners) < 2 })
	if len(names.owners) == 0 {
		return nil
	}

	// What the other files of the package declare belongs to all of them.
	for _, name := range tableNames(tree) {
		delete(names.owners, name)
	}
	files := packageFiles(root, pkg, read)
	taken := make(map[string]bool)
	for _, file := range files {
		for name := range file.Scope.Objects {
			taken[name] = true
			delete(names.owners, name)
		}
	}
	for _, src := range tree.sources {
		if route := routes[src]; route != nil && route.file != nil {
			names.embedded(src, route)
		}
	}
	// A call of a component also names its props, so others cannot call it without them.
	for _, src := range tree.sources {
		if routes[src] == nil {
			continue
		}
		for _, c := range routes[src].program.components {
			name := c.name.text
			if slices.Contains(names.owners[name+"Props"], src) && declared[src][name] && !taken[name] && !slices.Contains(names.owners[name], src) {
				names.owners[name] = append(names.owners[name], src)
			}
		}
	}
	for name, owners := range names.owners {
		for _, src := range owners {
			if src.private == nil {
				src.private = make(map[string]bool)
			}
			src.private[name] = true
		}
	}

	var diags []Diagnostic
	for _, file := range files {
		if importsAll(file.File) {
			continue
		}
		for _, id := range file.Unresolved {
			if names.missing(id.Name) {
				pos := file.fs.PositionFor(id.Pos(), false)
				diags = append(diags, Diagnostic{File: pos.Filename, Line: pos.Line, Column: pos.Column,
					Code: privateNameError, Severity: "error", Message: names.explain(id.Name)})
			}
		}
	}
	return diags
}

// declares returns the names of a file in the scope of the package, without those that
// the router uses, which are always its own.
func (f *parsedRoute) declares(src *routeSource, file *ast.File) map[string]bool {
	names := make(map[string]bool)
	if file != nil {
		for _, id := range topLevel(file) {
			names[id.Name] = true
		}
	}
	for _, c := range f.program.components {
		names[c.name.text] = true
		names[c.name.text+"Props"] = true
	}
	for _, name := range f.scoped(src) {
		delete(names, name)
	}
	return names
}

// topLevel returns the names that the declarations of a file give the package.
func topLevel(file *ast.File) []*ast.Ident {
	var ids []*ast.Ident
	add := func(names ...*ast.Ident) {
		for _, id := range names {
			if id != nil && id.Name != "_" {
				ids = append(ids, id)
			}
		}
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil && decl.Name.Name != "init" {
				add(decl.Name)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					add(spec.Name)
				case *ast.ValueSpec:
					add(spec.Names...)
				}
			}
		}
	}
	return ids
}

// tableNames returns what the generated route table declares for the whole package.
func tableNames(tree routeTree) []string {
	names := []string{"Routes", "Path", "weftPaths"}
	for _, page := range tree.pages {
		if page.query {
			names = append(names, pathMethod(page.node.segments)+"Query")
		}
		if len(page.actions) != 0 {
			names = append(names, "Action", "weftActions")
		}
	}
	return names
}

type packageFile struct {
	*ast.File
	fs *token.FileSet
}

// packageFiles reads the Go files of the package, also its tests and those for other
// systems: a name must not be private on one system only.
func packageFiles(root, pkg string, read func(string) ([]byte, error)) []packageFile {
	entries, _ := os.ReadDir(root)
	var files []packageFile
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_weft.go") ||
			strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		path := filepath.Join(root, name)
		src, err := read(path)
		if err != nil {
			continue // Go reports it
		}
		fs := token.NewFileSet()
		if file, _ := goparser.ParseFile(fs, path, src, 0); file != nil && file.Name != nil && file.Name.Name == pkg {
			files = append(files, packageFile{file, fs})
		}
	}
	return files
}

func importsAll(file *ast.File) bool {
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool { return spec.Name != nil && spec.Name.Name == "." })
}

// embedded reports the types that a struct of the file embeds. They cannot be private:
// a prefix would also change the name of the field, and with it the JSON.
func (n *routeNames) embedded(src *routeSource, route *parsedRoute) {
	ast.Inspect(route.file, func(node ast.Node) bool {
		s, ok := node.(*ast.StructType)
		if !ok {
			return true
		}
		for _, field := range s.Fields.List {
			if len(field.Names) != 0 {
				continue
			}
			id := embeddedName(field.Type)
			if id == nil || id.Obj == nil || id.Obj != route.file.Scope.Lookup(id.Name) || !slices.Contains(n.owners[id.Name], src) {
				continue
			}
			others := slices.DeleteFunc(slices.Clone(n.owners[id.Name]), func(other *routeSource) bool { return other == src })
			route.error(int(id.Pos()-route.file.FileStart), privateNameError,
				"%[1]s is embedded here, which gives the field its name, so it cannot be private to this file; %[2]s also declares %[1]s: give one of them another name", id.Name, n.files(others))
			delete(n.owners, id.Name)
		}
		return true
	})
}

func embeddedName(typ ast.Expr) *ast.Ident {
	for {
		switch t := typ.(type) {
		case *ast.Ident:
			return t
		case *ast.StarExpr:
			typ = t.X
		case *ast.ParenExpr:
			typ = t.X
		case *ast.IndexExpr:
			typ = t.X
		case *ast.IndexListExpr:
			typ = t.X
		default:
			return nil
		}
	}
}

// missing reports whether a name that a file does not declare is private to others.
func (n *routeNames) missing(name string) bool {
	return len(n.owners[name]) != 0 && types.Universe.Lookup(name) == nil
}

func (n *routeNames) files(list []*routeSource) string {
	var paths []string
	for _, src := range list {
		paths = append(paths, n.dir+"/"+src.rel)
	}
	slices.Sort(paths)
	if last := len(paths) - 1; last > 0 {
		return strings.Join(paths[:last], ", ") + " and " + paths[last]
	}
	return strings.Join(paths, "")
}

func (n *routeNames) explain(name string) string {
	why, owners := "they all declare it", n.owners[name]
	switch len(owners) {
	case 1: // see planPrivateNames
		why = "another route file also declares " + name + "Props"
	case 2:
		why = "both declare it"
	}
	return name + " is private to " + n.files(owners) + ", because " + why +
		"; to share it, declare it once, in one of them or in a .go file of the routes directory"
}

// checkPrivate reports where a file uses a name that is private to others.
func (f *parsedRoute) checkPrivate(src *routeSource) {
	if src.names == nil || len(src.names.owners) == 0 || f.failed() || importsAll(f.file) {
		return
	}
	code := f.names(f.program, "", "").Go // also has the markup
	file, err := goparser.ParseFile(token.NewFileSet(), "", code.Text, 0)
	if err != nil {
		return
	}
	for _, id := range file.Unresolved {
		if at, ok := code.Source(int(id.Pos() - file.FileStart)); ok && src.names.missing(id.Name) {
			f.span(fragment{id.Name, at}, privateNameError, "%s", src.names.explain(id.Name))
		}
	}
}

// literalTypes returns what the type checker needs to know the types of the literals
// in a route file: the other files of the package and the packages of the module.
func (p *parser) literalTypes(src *routeSource, root string) literalTypes {
	return func(fs *token.FileSet) ([]*ast.File, types.Importer) {
		siblings := func(p *parser, pkg string) []goSource { return readPackageDir(p, pkg, root, false) }
		if p.refs.imp == nil {
			p.wirePackage(siblings)
		}
		sources := siblings(p, p.packageName)
		if src.names != nil {
			sources = append(sources, src.names.sources...)
		}
		var files []*ast.File
		for _, source := range sources {
			if source.name == src.path {
				continue
			}
			if f, _ := goparser.ParseFile(fs, source.name, source.src, goparser.SkipObjectResolution); f != nil && f.Name != nil && f.Name.Name == p.packageName {
				files = append(files, f)
			}
		}
		return files, p.refs.imp
	}
}
