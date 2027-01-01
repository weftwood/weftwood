package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	routeImport  = "github.com/weftwood/weftwood/route"
	renderImport = "github.com/weftwood/weftwood/render"
)

// parsedRoute is a parsed route file and what the router finds in it.
type parsedRoute struct {
	*parser
	program    program
	component  *component // nil in route.weft
	load, meta bool
	file       *ast.File
}

// scoped lists the names that the file keeps to itself.
func (f *parsedRoute) scoped(src *routeSource) []string {
	if src.kind == handlerRoute {
		return append([]string{"Params", "Data"}, src.methods...)
	}
	component := src.kind.component()
	names := []string{"Params", "Data", "load", "metadata", component, component + "Props"}
	if src.query {
		names = append(names, "Query")
	}
	for _, action := range src.actions {
		names = append(names, action.function, action.form, action.state, action.fieldsType, action.fieldNames)
		for _, f := range action.fields {
			if f.kind == "rows" {
				names = append(names, f.row, action.rowsType(f), action.rowType(f))
			}
		}
	}
	return names
}

// adapter returns the code that connects a route file to the router.
func (f *parsedRoute) adapter(src *routeSource) (imports, body string) {
	if src.kind == handlerRoute {
		return handlerAdapter(f.parser, src)
	}
	return routeAdapter(f.parser, src, *f.component, f.load, f.meta)
}

// parseRoute reads a route file. After an error, the parser has the diagnostics.
func parseRoute(src *routeSource, pkg string, input []byte) *parsedRoute {
	p := newParser(src.path, input)
	p.lineName = src.rel
	p.fileID = sourceFileID(src.path, src.rel)
	p.islandPrefix = src.prefix() + "_"
	program := p.parse()
	route := &parsedRoute{parser: p, program: program}
	if p.failed() {
		return route
	}
	if p.packageName != pkg {
		p.error(0, routeComponentError, "route files must use package %s, the routes root package", pkg)
		return route
	}

	fs := token.NewFileSet()
	file, err := goparser.ParseFile(fs, src.path, p.masked, goparser.ParseComments)
	if err != nil {
		p.goErrors(0, err)
		return route
	}
	route.file = file
	pos := func(n ast.Node) int { return fs.PositionFor(n.Pos(), false).Offset }
	if obj := file.Scope.Lookup("Params"); obj != nil {
		p.error(pos(obj.Decl.(ast.Node)), routeParamError, "Params is generated for each route file; remove this declaration")
	}

	marked, misplaced := markedTypes(file)
	const elsewhere = "%s goes in a package outside the routes directory, such as components; a form in a route file is for this page only and needs no directive"
	for _, spec := range marked {
		p.error(pos(spec), formSchemaError, elsewhere, formDirective)
	}
	for _, c := range misplaced {
		p.error(pos(c), formSchemaError, elsewhere, formDirective)
	}

	if src.kind == handlerRoute {
		parseHandlers(p, src, file, pos, program)
		return route
	}

	index := slices.IndexFunc(program.components, func(c component) bool { return c.name.text == src.kind.component() })
	var c *component
	if index >= 0 {
		c = &program.components[index]
	}
	src.query = src.kind == pageRoute && takesQuery(file, c)
	loadArgs, loadSig := []string{"net/http.Request*", "Params"}, "func load(r *http.Request, p Params) (Data, error)"
	if src.query {
		loadArgs, loadSig = append(loadArgs, "Query"), "func load(r *http.Request, p Params, q Query) (Data, error)"
	}
	load := validateRouteFunc(p, file, pos, "load", loadSig, loadArgs, []string{"Data", "error"})
	if data := file.Scope.Lookup("Data"); load && (data == nil || data.Kind != ast.Typ) {
		p.error(pos(file.Scope.Lookup("load").Decl.(ast.Node)), routeLoaderError,
			"declare the loader result as type Data in this route file")
	}
	metaArgs := []string{"Params"}
	metaSig := "func metadata(p Params) route.Metadata"
	if load {
		metaArgs = append(metaArgs, "Data")
		metaSig = "func metadata(p Params, data Data) route.Metadata"
	}
	meta := validateRouteFunc(p, file, pos, "metadata", metaSig, metaArgs, []string{routeImport + ".Metadata"})

	if c == nil {
		p.error(program.header.at, routeComponentError, "%s.weft must declare component %s", src.kind, src.kind.component())
		return route
	}
	if c.island != nil {
		p.span(c.name, routeComponentError, "%s must be a server component; call an island inside its markup", c.name.text)
	}
	imports := routeImports(file)
	hasLoad := file.Scope.Lookup("load") != nil
	if src.query && (load || !hasLoad) {
		checkRouteQuery(p, file, c, pos, imports)
	}
	src.actions = planRouteActions(p, src, file, pos, imports)
	for _, prop := range c.params {
		if slices.ContainsFunc(src.actions, func(a routeAction) bool {
			return prop.name.text == a.prop && prop.typ.text == a.state
		}) {
			continue
		}
		switch prop.name.text {
		case "params":
			if prop.typ.text == "Params" {
				continue
			}
		case "data":
			if load && prop.typ.text == "Data" {
				continue
			}
		case "query":
			if src.query && prop.typ.text == "Query" {
				continue
			}
			if src.kind == pageRoute && hasLoad && prop.typ.text == "Query" {
				p.span(prop.name, routeComponentError,
					"load does not take the query of this page; add it as the third argument: func load(r *http.Request, p Params, q Query) (Data, error)")
				continue
			}
		case "head":
			expr, _ := goparser.ParseExpr(prop.typ.text)
			if src.kind == layoutRoute && src.node.parent == nil && routeType(expr, imports) == renderImport+".Children" {
				c.head = true
				continue
			}
		}
		p.span(prop.name, routeComponentError,
			"invalid route prop %q; use params Params, data Data with a loader, query Query in a page, head render.Children in the root layout, or a declared action's form state", prop.name.text)
	}
	route.component, route.load, route.meta = c, load, meta
	return route
}

// compileRoute compiles a route file. Without forms, it does not check that the shared
// forms of the page exist.
func compileRoute(src *routeSource, root, pkg string, input []byte, forms *formPackages) (Output, []Diagnostic) {
	return parseRoute(src, pkg, input).compile(src, root, forms)
}

func (route *parsedRoute) compile(src *routeSource, root string, forms *formPackages) (Output, []Diagnostic) {
	p, program := route.parser, route.program
	p.private = src.private
	route.checkPrivate(src)
	if !p.failed() && forms != nil {
		p.read = forms.read // an editor has files that are not saved
		forms.check(route, src.actions)
	}
	if p.failed() {
		return Output{}, p.diagnostics
	}
	siblings := func(p *parser, pkg string) []goSource { return readPackageDir(p, pkg, root, false) }
	p.planIslands(&program, siblings)
	if p.failed() {
		return Output{}, p.diagnostics
	}
	p.planChoices(program, src.actions)
	if p.failed() {
		return Output{}, p.diagnostics
	}
	generated := ""
	if src.kind != handlerRoute {
		generated = routeParamsType(src)
	}
	calc := p.planCalc(&program, siblings, src.actions, generated)
	if p.failed() {
		return Output{}, p.diagnostics
	}
	client, mapped := p.generateClient(program)
	if p.failed() {
		return Output{}, p.diagnostics
	}

	src.blankRows = planRows(program)

	// Component bodies and embedded Go share the same compiler. Scope the
	// reserved objects in the complete Go file so lexical shadows, fields
	// and qualified names retain ordinary Go semantics.
	goImports, adapter := route.adapter(src)
	output, literals, prefix, err := generateWith(*p, program, goImports, adapter)
	if err == nil {
		output, err = scopeRoute(output, src.scopes(route), p.literalTypes(src, root))
	}
	if err != nil {
		p.error(0, goSyntaxError, "cannot generate route Go: %v", err)
		return Output{}, p.diagnostics
	}
	outermost := ""
	if route.component != nil {
		outermost = route.component.name.text
	}
	p.checkAccessibility(program, outermost)
	output = withRouteHeader(output)
	return Output{
		islands:      islandNames(program),
		mapped:       mapped,
		Go:           output,
		Client:       client,
		hasAwait:     programHas(program, isAwait),
		hasLive:      programHas(program, isLive),
		hasRows:      src.blankRows,
		calc:         calc,
		hasCurrent:   programHas(program, isCurrent),
		styles:       p.styles,
		pause:        p.findPause(program),
		calls:        serverCalls(program),
		FileID:       p.fileID,
		Literals:     literals,
		SkeletonHash: computeSkeletonHash(output, prefix),
	}, p.diagnostics
}

func withRouteHeader(output []byte) []byte {
	return append(append([]byte(nil), routeHeader...), output[len(generatedHeader):]...)
}

func routeImports(file *ast.File) map[string]string {
	imports := make(map[string]string)
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		name := filepath.Base(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = path
	}
	return imports
}

func validateRouteFunc(p *parser, file *ast.File, pos func(ast.Node) int, name, signature string, params, results []string) bool {
	obj := file.Scope.Lookup(name)
	if obj == nil {
		return false
	}
	f, ok := obj.Decl.(*ast.FuncDecl)
	if ok && f.Recv == nil && f.Type.TypeParams == nil {
		imports := routeImports(file)
		if slices.Equal(routeTypes(f.Type.Params, imports), params) && slices.Equal(routeTypes(f.Type.Results, imports), results) {
			return true
		}
	}
	p.error(pos(obj.Decl.(ast.Node)), routeLoaderError, "expected %s", signature)
	return false
}

func routeTypes(fields *ast.FieldList, imports map[string]string) []string {
	var names []string
	if fields != nil {
		for _, field := range fields.List {
			for range max(1, len(field.Names)) {
				names = append(names, routeType(field.Type, imports))
			}
		}
	}
	return names
}

func routeType(expr ast.Expr, imports map[string]string) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		if pkg, ok := expr.X.(*ast.Ident); ok && imports[pkg.Name] != "" {
			return imports[pkg.Name] + "." + expr.Sel.Name
		}
	case *ast.StarExpr:
		return routeType(expr.X, imports) + "*"
	case *ast.ParenExpr:
		return routeType(expr.X, imports)
	}
	return ""
}

func routeAdapter(p *parser, src *routeSource, c component, load, meta bool) (imports, body string) {
	var b strings.Builder
	prefix := compilerPrefix(p.src)
	imports = fmt.Sprintf("import (\n %[1]sHTTP %[2]q\n %[1]sRoute %[3]q\n )\n", prefix, "net/http", routeImport)
	writeRouteParamsType(&b, src)
	fmt.Fprintf(&b, "func %[2]sPrepare(r *%[1]sHTTP.Request, document *%[1]sRoute.Document) (%[1]sRoute.View, error) {\n", prefix, src.prefix())
	hasProp := func(name string) bool {
		return slices.ContainsFunc(c.params, func(param parameter) bool { return param.name.text == name })
	}
	if load || meta || hasProp("params") {
		if len(src.actions) == 0 {
			b.WriteString("params := ")
			writeRouteParams(&b, src, prefix)
		} else {
			fmt.Fprintf(&b, "params := %sParamsFor(r)\n", src.prefix())
		}
	}
	if src.query {
		fmt.Fprintf(&b, "query := %sRoute.ReadQuery[Query](r)\n", prefix)
	}
	if load {
		query := ""
		if src.query {
			query = ", query"
		}
		fmt.Fprintf(&b, "data, err := load(r, params%s)\nif err != nil { return %sRoute.View{}, err }\n", query, prefix)
		if !hasProp("data") && !meta {
			b.WriteString("_ = data\n")
		}
	}
	for _, action := range src.actions {
		if hasProp(action.prop) {
			fmt.Fprintf(&b, "%s := %s%sForPage(r)\n", action.prop, src.prefix(), action.form)
		}
	}
	fmt.Fprintf(&b, "return %[1]sRoute.View{\nRender: func(w %[1]sIO.Writer, children %[1]sRender.Children) error {\n", prefix)
	fmt.Fprintf(&b, "return %[1]s(w, %[1]sProps{\n", c.name.text)
	for _, prop := range c.params {
		value := prop.name.text
		if value == "head" {
			value = "document.Head"
		}
		fmt.Fprintf(&b, "%s: %s,\n", prop.name.text, value)
	}
	b.WriteString("}, children)\n},\n")
	if meta {
		if load {
			b.WriteString("Metadata: metadata(params, data),\n")
		} else {
			b.WriteString("Metadata: metadata(params),\n")
		}
	}
	b.WriteString("}, nil\n}\n")
	if len(src.actions) != 0 {
		imports += writeRouteActions(&b, src, prefix)
	}
	return imports, b.String()
}

func writeRouteParamsType(b *strings.Builder, src *routeSource) {
	fmt.Fprintf(b, "\n//line route_%s_weft.go:1\n%s", src.id, routeParamsType(src))
}

func routeParamsType(src *routeSource) string {
	var b strings.Builder
	b.WriteString("type Params struct {\n")
	for _, segment := range src.node.segments {
		if segment.param != "" {
			typ := "string"
			if segment.multi {
				typ = "[]string"
			}
			fmt.Fprintf(&b, "%s %s\n", segment.field, typ)
		}
	}
	b.WriteString("}\n")
	return b.String()
}

func writeRouteParams(b *strings.Builder, src *routeSource, prefix string) {
	b.WriteString("Params{\n")
	for i, segment := range src.node.segments {
		switch {
		case segment.multi:
			fmt.Fprintf(b, "%s: %sRoute.CatchAll(r, %d),\n", segment.field, prefix, i)
		case segment.param != "":
			fmt.Fprintf(b, "%s: r.PathValue(%q),\n", segment.field, segment.param)
		}
	}
	b.WriteString("}\n")
}

func scopeRoute(src []byte, prefixes map[string]string, literals literalTypes) ([]byte, error) {
	names, err := scopedNames(src, prefixes, literals)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	from := 0
	for _, name := range names {
		out.Write(src[from:name.at])
		out.WriteString(name.text)
		from = name.at
	}
	out.Write(src[from:])
	code, err := format.Source(out.Bytes())
	// gofmt puts the body of a function on lines of its own if a name makes the line too
	// long. Errors in the function would then have other lines than in the .weft file.
	private := slices.ContainsFunc(names, func(name fragment) bool { return strings.HasSuffix(name.text, "_") })
	if err == nil && private && bytes.Count(code, []byte("\n")) != bytes.Count(out.Bytes(), []byte("\n")) {
		return out.Bytes(), nil
	}
	return code, err
}

// literalTypes returns the files and packages that the types of literals can come from.
type literalTypes func(*token.FileSet) ([]*ast.File, types.Importer)

// scopedNames returns the prefixes for the places where a Go file refers to its own
// declarations of names, in order.
func scopedNames(src []byte, prefixes map[string]string, literalTypes literalTypes) ([]fragment, error) {
	fs := token.NewFileSet()
	f, err := goparser.ParseFile(fs, "", src, goparser.ParseComments)
	if err != nil {
		return nil, err
	}
	objects := make(map[*ast.Object]string)
	for name, prefix := range prefixes {
		if obj := f.Scope.Lookup(name); obj != nil {
			objects[obj] = prefix
		}
	}
	// A second declaration in the same file has an object of its own. It must have the
	// same name as the first, so that Go reports it.
	for _, id := range topLevel(f) {
		if prefix := prefixes[id.Name]; strings.HasSuffix(prefix, "_") && id.Obj != nil {
			objects[id.Obj] = prefix
		}
	}

	// The parser resolves unqualified literal keys lexically, even when
	// Go interprets a key as a struct field. Consult the type of literals
	// with ambiguous keys before renaming their identifiers.
	literals := make(map[*ast.Ident]*ast.CompositeLit)
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok {
			for _, item := range lit.Elts {
				if kv, ok := item.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok && objects[id.Obj] != "" {
						literals[id] = lit
					}
				}
			}
		}
		return true
	})
	var info types.Info
	if len(literals) != 0 {
		info.Types = make(map[ast.Expr]types.TypeAndValue)
		cfg := types.Config{Error: func(error) {}}
		files := []*ast.File{f}
		if literalTypes != nil {
			others, imp := literalTypes(fs)
			files, cfg.Importer = append(files, others...), imp
		}
		_, _ = cfg.Check(f.Name.Name, fs, files, &info)
	}
	var found []fragment
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && objects[id.Obj] != "" {
			if lit, ok := literals[id]; ok {
				if typ := info.TypeOf(lit); typ == nil || typ == types.Typ[types.Invalid] { // of another package
					switch lit.Type.(type) {
					case *ast.MapType, *ast.ArrayType:
					default:
						return true
					}
				} else {
					if pointer, ok := typ.Underlying().(*types.Pointer); ok { // {...} in []*T{{...}}
						typ = pointer.Elem()
					}
					if _, field := typ.Underlying().(*types.Struct); field {
						return true
					}
				}
			}
			found = append(found, fragment{objects[id.Obj], fs.PositionFor(id.Pos(), false).Offset})
		}
		return true
	})
	slices.SortFunc(found, func(a, b fragment) int { return a.at - b.at })
	return found, nil
}

func routePackage(root string, tree routeTree) (string, error) {
	// Prefer the package declared by existing Go source. An otherwise empty
	// routes package gets its name from its first route file or directory.
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") &&
			!strings.HasSuffix(name, "_weft.go") && !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, ".") {
			file, err := goparser.ParseFile(token.NewFileSet(), filepath.Join(root, name), nil, goparser.PackageClauseOnly)
			if err != nil {
				return "", err
			}
			return file.Name.Name, nil
		}
	}
	if len(tree.sources) != 0 {
		name := tree.sources[0].path
		file, err := goparser.ParseFile(token.NewFileSet(), name, nil, goparser.PackageClauseOnly)
		if err != nil {
			// compileRoute will give the source-positioned diagnostic.
			return filepath.Base(root), nil
		}
		return file.Name.Name, nil
	}
	return filepath.Base(root), nil
}
