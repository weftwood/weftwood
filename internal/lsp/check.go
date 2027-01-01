package lsp

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/compiler"
)

// checked is a Go package after the compiler and Go's type checker saw it.
type checked struct {
	*compiler.Package
	texts   map[string]*text // .weft path → the text that was checked
	exports *exports

	fset   *token.FileSet
	files  []*ast.File
	types  *types.Package
	info   *types.Info
	errors []types.Error
	// scripts are the TypeScript errors.
	scripts []compiler.Diagnostic
	broken  map[string]bool // .weft files whose Go comes from an earlier version

	idents map[string]map[int]*ast.Ident // .weft path → offset → identifier
	places map[token.Pos]int             // identifier → offset in its .weft file
	lines  map[genLine][]*ast.Ident
	props  map[types.Object]types.Object // local variable of a prop → its field
}

type genLine struct {
	file string
	line int
}

// exports finds the compiled form of imported packages.
type exports struct {
	files  map[string]string                // import path → export data
	failed map[string]string                // import path → why there is none
	causes map[string][]compiler.Diagnostic // import path → errors in its files and those it imports
	dirs   map[string]string                // import path → directory
	local  []string                         // directories of modules that people can edit
	state  string                           // see module.importState
}

func (e *exports) open(path string) (io.ReadCloser, error) {
	if file := e.files[path]; file != "" {
		return os.Open(file)
	}
	if why := e.failed[path]; why != "" {
		return nil, errors.New(why)
	}
	return nil, errors.New("the package has errors or is not installed")
}

// check type-checks a compiled package. good holds the last Go of each .weft
// file that compiled, for files that do not right now.
func check(pkg *compiler.Package, read func(string) ([]byte, error), good map[string][]byte, exp *exports) *checked {
	c := &checked{
		Package: pkg, exports: exp, texts: make(map[string]*text), fset: token.NewFileSet(), broken: make(map[string]bool),
		idents: make(map[string]map[int]*ast.Ident), places: make(map[token.Pos]int), lines: make(map[genLine][]*ast.Ident),
		props: make(map[types.Object]types.Object),
	}
	sources := make(map[string][]byte)
	complete := true
	for _, f := range pkg.Files {
		src, err := read(f.Path)
		if err != nil {
			continue
		}
		c.texts[f.Path] = newText(string(src))
		if f.Go != nil {
			good[f.Path] = f.Go
		} else {
			c.broken[f.Path] = true
		}
		if code := good[f.Path]; code != nil {
			sources[f.GoPath] = code
			complete = complete && (f.Go != nil || samePrivate(code, &f))
		} else {
			complete = false
		}
	}
	if pkg.Table != nil {
		sources[pkg.TablePath] = pkg.Table
	}
	entries, _ := os.ReadDir(pkg.Dir)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_weft.go") {
			continue
		}
		if ok, err := build.Default.MatchFile(pkg.Dir, name); err != nil || !ok {
			continue
		}
		if src, err := os.ReadFile(filepath.Join(pkg.Dir, name)); err == nil {
			sources[filepath.Join(pkg.Dir, name)] = src
		}
	}
	paths := make([]string, 0, len(sources))
	for path := range sources {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		f, err := parser.ParseFile(c.fset, path, sources[path], parser.SkipObjectResolution)
		if f != nil && f.Name != nil {
			c.files = append(c.files, f)
		}
		complete = complete && err == nil
	}
	if len(c.files) == 0 || exp == nil {
		return c
	}
	c.info = &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue), Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object), Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	cfg := types.Config{
		Importer: importer.ForCompiler(c.fset, "gc", exp.open), FakeImportC: true,
		Error: func(err error) {
			var e types.Error
			if errors.As(err, &e) {
				c.errors = append(c.errors, e)
			}
		},
	}
	c.types, _ = cfg.Check(c.files[0].Name.Name, c.fset, c.files, c.info)
	if !complete {
		c.errors = nil // names from the missing file would look undefined
	}
	c.index()
	return c
}

func (c *checked) file(path string) *compiler.File {
	for i := range c.Files {
		if c.Files[i].Path == path {
			return &c.Files[i]
		}
	}
	return nil
}

// index places the identifiers of the generated Go in the .weft files. The
// line comments give exact lines. Columns can be off, because gofmt aligns code
// and route files get longer names, so names are matched within their line.
func (c *checked) index() {
	type key struct {
		file string
		line int
		name string
	}
	groups := make(map[key][]*ast.Ident)
	var keys []key
	for _, f := range c.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if c.generated(n) {
				return false
			}
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			pos := c.fset.Position(id.Pos())
			if c.texts[pos.Filename] == nil {
				return true
			}
			raw := c.fset.PositionFor(id.Pos(), false)
			c.lines[genLine{raw.Filename, raw.Line}] = append(c.lines[genLine{raw.Filename, raw.Line}], id)
			k := key{pos.Filename, pos.Line, c.sourceName(pos.Filename, id.Name)}
			if groups[k] == nil {
				keys = append(keys, k)
			}
			groups[k] = append(groups[k], id)
			return true
		})
	}
	for _, k := range keys {
		t := c.texts[k.file]
		if c.broken[k.file] {
			continue // the text has changed since this Go was generated
		}
		start, end := t.line(k.line - 1)
		var found []int
		for i := start; i < end; {
			a, b := t.word(i)
			if a < i || b == i {
				i++
				continue
			}
			if t.src[a:b] == k.name {
				found = append(found, a)
			}
			i = b
		}
		if len(found) == 0 {
			continue
		}
		ids := groups[k]
		slices.SortStableFunc(ids, func(a, b *ast.Ident) int { return cmp.Compare(a.Pos(), b.Pos()) })
		for i, id := range ids {
			at := t.byteColumn(k.line, c.fset.Position(id.Pos()).Column)
			if !slices.Contains(found, at) {
				if len(found) == len(ids) {
					at = found[i]
				} else {
					at = slices.MinFunc(found, func(a, b int) int { return cmp.Compare(abs(a-at), abs(b-at)) })
				}
			}
			c.places[id.Pos()] = at
			if c.idents[k.file] == nil {
				c.idents[k.file] = make(map[int]*ast.Ident)
			}
			// A generated use, such as _ = name, must not hide the declaration.
			if old := c.idents[k.file][at]; old == nil || c.info.Defs[old] == nil && c.info.Defs[id] != nil {
				c.idents[k.file][at] = id
			}
		}
	}
}

// generated recognizes the statements that declare the props of a component:
// name := __weftProps.name and _ = name. They have no text in the source.
func (c *checked) generated(n ast.Node) bool {
	assign, ok := n.(*ast.AssignStmt)
	if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return false
	}
	name, ok := assign.Lhs[0].(*ast.Ident)
	if !ok {
		return false
	}
	switch value := assign.Rhs[0].(type) {
	case *ast.SelectorExpr:
		base, ok := value.X.(*ast.Ident)
		if !ok || !strings.HasPrefix(base.Name, "__weft") || !strings.HasSuffix(base.Name, "Props") {
			return false
		}
		if local := c.info.Defs[name]; local != nil {
			c.props[local] = c.info.Uses[value.Sel]
		}
		return true
	case *ast.Ident:
		return name.Name == "_" && c.props[c.info.Uses[value]] != nil
	}
	return false
}

func abs(n int) int { return max(n, -n) }

func (c *checked) sourceName(path, name string) string {
	if f := c.file(path); f != nil {
		return ownName(name, f.Scope)
	}
	return name
}

// ownName is what a route file calls a name that it keeps to itself.
func ownName(name, scope string) string {
	if rest, ok := strings.CutPrefix(name, scope); ok && scope != "" {
		return strings.TrimPrefix(rest, "_")
	}
	return name
}

// samePrivate reports whether the Go of a route file has the private names that the
// file has now. With others, it does not fit the Go of the other files.
func samePrivate(code []byte, f *compiler.File) bool {
	if f.Scope == "" {
		return true
	}
	found := make(map[string]bool)
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", -1, len(code)), code, nil, 0)
	for {
		_, tok, name := s.Scan()
		if tok == token.EOF {
			break
		}
		if name, ok := strings.CutPrefix(name, f.Scope+"_"); ok && tok == token.IDENT {
			found[name] = true
		}
	}
	return slices.Equal(slices.Sorted(maps.Keys(found)), f.Private)
}

// place finds pos in a .weft file. It is exact for names, and for other text that
// follows a name on its line. Otherwise only the line is sure.
func (c *checked) place(pos token.Pos) (path string, offset int, exact bool) {
	at := c.fset.Position(pos)
	t := c.texts[at.Filename]
	if t == nil || c.broken[at.Filename] {
		return "", 0, false
	}
	if offset, ok := c.places[pos]; ok {
		return at.Filename, offset, true
	}
	raw := c.fset.PositionFor(pos, false)
	for _, id := range slices.Backward(c.lines[genLine{raw.Filename, raw.Line}]) {
		if id.Pos() > pos {
			continue
		}
		offset, placed := c.places[id.Pos()]
		before := c.fset.Position(id.Pos())
		if placed && before.Line == at.Line && at.Column-before.Column == int(pos-id.Pos()) { // no line comment in between
			name := len(c.sourceName(at.Filename, id.Name))
			return at.Filename, min(offset+name+int(pos-id.End()), len(t.src)), true
		}
		break
	}
	return at.Filename, t.byteColumn(at.Line, at.Column), false
}

func (c *checked) diagnostics() map[string][]diagnostic {
	result := make(map[string][]diagnostic)
	add := func(path string, d diagnostic) {
		if !slices.Contains(result[path], d) {
			result[path] = append(result[path], d)
		}
	}
	convert := func(d compiler.Diagnostic) {
		t := c.texts[d.File]
		if t == nil {
			t = newText("")
		}
		start, end := t.name(t.byteColumn(d.Line, d.Column))
		if d.EndLine != 0 {
			end = max(end, t.byteColumn(d.EndLine, d.EndColumn))
		}
		severity := 1
		if d.Severity == "warning" {
			severity = 2
		}
		code, source := d.Code, "weft"
		if code == goError {
			code, source = "", "go"
		} else if strings.HasPrefix(code, "TS") {
			source = "typescript"
		}
		add(d.File, diagnostic{t.span(start, end), severity, code, source, d.Message})
	}
	for _, f := range c.Files {
		result[f.Path] = []diagnostic{}
		for _, d := range f.Diagnostics {
			convert(d)
		}
	}
	for _, d := range c.Diagnostics {
		// A Go file is not in the next list, so its errors would stay forever.
		if !strings.HasSuffix(d.File, ".go") {
			convert(d)
		}
	}
	for _, d := range c.goErrors() {
		convert(d)
	}
	for _, d := range c.scripts {
		if c.texts[d.File] != nil {
			convert(d)
		}
	}
	return result
}

const goError = "GO"

// goErrors returns the errors of the type checker in .weft files.
func (c *checked) goErrors() []compiler.Diagnostic {
	var result []compiler.Diagnostic
	for _, e := range c.errors {
		path, start, exact := c.place(e.Pos)
		if !exact {
			if arg := c.rendered(e.Pos); arg.IsValid() {
				path, start, _ = c.place(arg)
			}
		}
		if path == "" {
			continue
		}
		t := c.texts[path]
		start, end := t.name(start)
		d := compiler.Diagnostic{File: path, Code: goError, Severity: "error", Message: explain(c.clean(e.Msg))}
		if causes := c.exports.causesOf(d); len(causes) != 0 {
			cause := causes[0]
			if rel, err := filepath.Rel(moduleRoot(c.Dir), cause.File); err == nil {
				cause.File = rel
			}
			cause.Message, _, _ = strings.Cut(cause.Message, "\n")
			d.Message += fmt.Sprintf(": %s:%d:%d: %s", cause.File, cause.Line, cause.Column, cause.Message)
		}
		d.Line, d.Column = t.lineColumn(start)
		d.EndLine, d.EndColumn = t.lineColumn(end)
		if !slices.Contains(result, d) {
			result = append(result, d)
		}
	}
	return result
}

// rendered finds the expression of the .weft file in the generated call that
// contains pos, such as __weftRender.Value(__weftW, (expr)).
func (c *checked) rendered(pos token.Pos) token.Pos {
	arg := token.NoPos
	for _, f := range c.files {
		if pos < f.FileStart || pos > f.FileEnd {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil || pos < n.Pos() || pos > n.End() {
				return n == nil || n == f
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			if fn, ok := call.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := fn.X.(*ast.Ident); ok && strings.HasPrefix(pkg.Name, "__weftRender") {
					if value, ok := call.Args[1].(*ast.ParenExpr); ok {
						arg = value.X.Pos()
					}
				}
			}
			return true
		})
	}
	return arg
}

const brokenImport = "it has errors"

var brokenPath = regexp.MustCompile(`^could not import (\S+): ` + brokenImport)

// causesOf returns the errors behind d, if it is about an import that has some.
func (e *exports) causesOf(d compiler.Diagnostic) []compiler.Diagnostic {
	if m := brokenPath.FindStringSubmatch(d.Message); m != nil {
		return e.causes[m[1]]
	}
	return nil
}

var (
	importError = regexp.MustCompile(`(?s)^could not import (\S+) \((?:# |the package has errors).*$`)
	sources     = regexp.MustCompile(`(?s)^(cannot use .+) as \S*ImageSource value in argument to \w+\.Srcset\b.*$`)
	textValue   = regexp.MustCompile(`^(.+?) does not satisfy (?:\w+\.)?(?:text|form)Value\b.*$`)
)

// explain rewrites errors that are about the generated code.
func explain(msg string) string {
	if m := textValue.FindStringSubmatch(msg); m != nil {
		return m[1] + " cannot be shown as text; convert it to a string or an integer, for example with strconv or fmt.Sprint"
	}
	if m := sources.FindStringSubmatch(msg); m != nil {
		return m[1] + " in srcset={...}, which takes []render.ImageSource"
	}
	if m := importError.FindStringSubmatch(msg); m != nil {
		return "could not import " + m[1] + ": " + brokenImport
	}
	return msg
}

// clean removes the names that only generated code uses.
func (c *checked) clean(s string) string { return compiler.SourceNames(s) }

func (c *checked) describe(obj types.Object) string {
	s := types.ObjectString(obj, func(p *types.Package) string {
		if p == c.types {
			return ""
		}
		return p.Name()
	})
	if name, ok := obj.(*types.PkgName); ok {
		s = fmt.Sprintf("package %s (%q)", name.Name(), name.Imported().Path())
	}
	return c.clean(s)
}
