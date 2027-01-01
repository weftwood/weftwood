package lsp

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/weftwood/weftwood/compiler"
)

// module knows every name in a Go module and what it refers to. It checks the
// module's own packages from their source, also those that other packages import,
// so that a declaration is the same object everywhere. Go files are parsed once,
// so the position of a declaration identifies it.
type module struct {
	root, path string
	read       func(string) ([]byte, error)

	fset     *token.FileSet
	files    map[string]*goFile // by path
	weft     map[string]*weftPackage
	packages map[string]*goPackage // by import path, of this request
	others   []string              // directories of other modules nearby
	exports  *exports
	importer types.Importer
	units    map[unitKey]*unit
	compiled map[string]*compiledPackage // by directory

	round     int  // changes with each load
	temporary bool // shares its files with another module
}

// goFile is a Go file, or the names of a .weft file.
type goFile struct {
	path      string // of the file that people edit
	src       string
	size      int64
	modified  time.Time
	code      string // the Go, which for a .weft file is not src
	names     *compiler.Names
	syntax    *ast.File
	err       error
	generated bool // by a program
	table     bool // the generated route table
	tagged    bool // build constraints leave it out
	test      bool

	idents map[string][]*ast.Ident
	links  map[token.Pos]token.Pos // see canonical
	text   *text
}

type weftPackage struct {
	dirs    map[string]bool // with .weft files of the package
	sources map[string]string
	names   *compiler.PackageNames
	files   []*goFile
	err     error
}

type goPackage struct {
	dir, path string
	files     []*goFile // all of them
	err       error
	users     []*goPackage // that import it, also in tests
}

// unit is a package as Go compiles it: alone, or with its tests.
type unit struct {
	round  int
	files  []*goFile
	deps   []*types.Package
	types  *types.Package
	info   *types.Info
	errors []types.Error
}

type unitKey struct {
	path string
	kind string
}

const (
	unitPlain = "" // without the bodies of functions, for those that import it
	unitFull  = "full"
	unitTest  = "test"  // with the tests in the same package
	unitOuter = "outer" // the tests in package x_test
	unitTags  = "tags " // and a file that has build constraints
)

type compiledPackage struct {
	sources map[string]string
	pkg     *compiler.Package
}

func newModule(root string) *module {
	m := &module{root: root, fset: token.NewFileSet(), files: make(map[string]*goFile), weft: make(map[string]*weftPackage)}
	m.forgetImports()
	return m
}

// forgetImports drops the packages of other modules, and what depends on them.
func (m *module) forgetImports() {
	m.exports = &exports{files: make(map[string]string), failed: make(map[string]string)}
	m.importer = importer.ForCompiler(m.fset, "gc", m.exports.open)
	m.units, m.compiled = make(map[unitKey]*unit), make(map[string]*compiledPackage)
}

// importState changes when the packages of other modules can have changed: with
// go.mod and go.work, and with the files of modules that are not in the cache.
func (m *module) importState() string {
	var state strings.Builder
	for dir := m.root; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"go.mod", "go.sum", "go.work"} {
			if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && (dir == m.root || name == "go.work") {
				state.Write(data)
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, dir := range m.exports.local {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && strings.HasSuffix(entry.Name(), ".go") {
				fmt.Fprintln(&state, dir, entry.Name(), info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return state.String()
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+("[^"]+"|\S+)`)

// load reads what changed. It follows the module's directories, and those with
// the file that a request is about, which can be in a testdata directory.
func (m *module) load(read func(string) ([]byte, error), about string) error {
	data, err := os.ReadFile(filepath.Join(m.root, "go.mod"))
	if err != nil {
		return err
	}
	match := moduleLine.FindSubmatch(data)
	if match == nil {
		return errors.New("go.mod does not name the module")
	}
	m.path = strings.Trim(string(match[1]), `"`)
	if !m.temporary && (len(m.exports.failed) != 0 || m.exports.state != "" && m.exports.state != m.importState()) {
		m.forgetImports()
	}
	m.read, m.packages, m.others = read, make(map[string]*goPackage), nil
	m.round++
	used := make(map[string]bool)
	weftDirs := make(map[string]bool)
	err = filepath.WalkDir(m.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path == m.root {
				return nil
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				m.others = append(m.others, path)
				return filepath.SkipDir
			}
			if strings.HasPrefix(about, path+string(filepath.Separator)) {
				return nil
			}
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules" || name == "vendor" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !entry.Type().IsRegular() {
			return nil
		}
		switch {
		case strings.HasSuffix(name, ".weft"):
			weftDirs[filepath.Dir(path)] = true
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_weft.go"):
			f, err := m.file(path, entry)
			if err != nil {
				return err
			}
			used[path] = true
			p := m.at(filepath.Dir(path))
			p.files = append(p.files, f)
		}
		return nil
	})
	if err != nil {
		return err
	}
	maps.DeleteFunc(m.files, func(path string, f *goFile) bool {
		if !used[path] {
			m.forget(f)
		}
		return !used[path]
	})
	m.others = append(m.others, workspace(m.root)...)
	seen := make(map[string]bool)
	for _, dir := range slices.Sorted(maps.Keys(weftDirs)) {
		w := m.weftNames(dir)
		if w.names != nil {
			dir = w.names.Dir
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		p := m.at(dir)
		p.err = w.err
		p.files = append(p.files, w.files...)
	}
	maps.DeleteFunc(m.weft, func(dir string, w *weftPackage) bool {
		if !seen[dir] {
			for _, f := range w.files {
				m.forget(f)
			}
		}
		return !seen[dir]
	})
	for _, p := range m.packages {
		imported := make(map[*goPackage]bool)
		for _, f := range p.files {
			for _, path := range f.imports() {
				if q := m.packages[path]; q != nil && !imported[q] {
					imported[q] = true
					q.users = append(q.users, p)
				}
			}
		}
	}
	return nil
}

// workspace returns the other modules of a go.work file.
func workspace(root string) []string {
	var dirs []string
	for dir := root; ; dir = filepath.Dir(dir) {
		if data, err := os.ReadFile(filepath.Join(dir, "go.work")); err == nil {
			for line := range strings.Lines(string(data)) {
				line, _, _ = strings.Cut(line, "//")
				line = strings.Trim(strings.TrimPrefix(strings.TrimSpace(line), "use "), " \t\"\r\n")
				path := filepath.Join(dir, filepath.FromSlash(line))
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil && line != "" && path != root {
					dirs = append(dirs, path)
				}
			}
			return dirs
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func (m *module) at(dir string) *goPackage {
	rel, _ := filepath.Rel(m.root, dir)
	name := path.Join(m.path, filepath.ToSlash(rel))
	if m.packages[name] == nil {
		m.packages[name] = &goPackage{dir: dir, path: name}
	}
	return m.packages[name]
}

func (m *module) forget(f *goFile) {
	if f.syntax != nil && !m.temporary {
		if file := m.fset.File(f.syntax.FileStart); file != nil {
			m.fset.RemoveFile(file)
		}
	}
}

// edited returns the module as it is with other texts. Call the function when it
// is no longer used.
func (m *module) edited(texts map[string]string, about string) (*module, func(), error) {
	after := *m
	after.temporary = true
	after.files, after.weft, after.units, after.compiled = maps.Clone(m.files), maps.Clone(m.weft), maps.Clone(m.units), maps.Clone(m.compiled)
	done := func() {
		for path, f := range after.files {
			if f != m.files[path] {
				m.forget(f)
			}
		}
		for dir, w := range after.weft {
			if w != m.weft[dir] {
				for _, f := range w.files {
					m.forget(f)
				}
			}
		}
	}
	err := after.load(func(path string) ([]byte, error) {
		if text, ok := texts[path]; ok {
			return []byte(text), nil
		}
		return m.read(path)
	}, about)
	return &after, done, err
}

// file returns a Go file, from before if it is the same.
func (m *module) file(path string, entry fs.DirEntry) (*goFile, error) {
	info, err := entry.Info()
	if err != nil {
		return nil, err
	}
	old := m.files[path]
	src, open := []byte(nil), false
	if src, open, err = readOpen(m.read, path); err != nil {
		return nil, err
	}
	if !open {
		if old != nil && old.size == info.Size() && old.modified.Equal(info.ModTime()) {
			return old, nil
		}
		if src, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	if old != nil {
		if old.src == string(src) {
			return old, nil
		}
		m.forget(old)
	}
	f := &goFile{path: path, src: string(src), code: string(src), test: strings.HasSuffix(path, "_test.go")}
	if !open {
		f.size, f.modified = info.Size(), info.ModTime()
	}
	ok, err := matches(&build.Default, path, f.src)
	f.tagged = err == nil && !ok
	m.parse(f)
	f.generated = f.syntax != nil && ast.IsGenerated(f.syntax)
	m.files[path] = f
	return f, nil
}

// errNotOpen is the error of a reader that only knows the open files.
var errNotOpen = errors.New("the file is not open")

func readOpen(read func(string) ([]byte, error), path string) ([]byte, bool, error) {
	src, err := read(path)
	if errors.Is(err, errNotOpen) {
		return nil, false, nil
	}
	return src, err == nil, err
}

// current returns the text of a file, open or not.
func (m *module) current(path string) ([]byte, error) {
	if src, open, err := readOpen(m.read, path); open || err != nil {
		return src, err
	}
	return readDisk(path)
}

// text is the same, from what load read.
func (m *module) text(path string) ([]byte, error) {
	if f := m.files[path]; f != nil {
		return []byte(f.src), nil
	}
	for _, w := range m.weft {
		if src := w.sources[path]; src != "" {
			return []byte(src), nil
		}
	}
	return m.current(path)
}

func matches(ctx *build.Context, path, src string) (bool, error) {
	c := *ctx
	c.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(src)), nil }
	return c.MatchFile(filepath.Dir(path), filepath.Base(path))
}

func (m *module) parse(f *goFile) {
	name := f.path
	if f.names != nil {
		name += ".go"
	}
	f.syntax, f.err = parser.ParseFile(m.fset, name, f.code, parser.SkipObjectResolution|parser.ParseComments)
	if f.syntax != nil && f.syntax.Name == nil {
		f.syntax = nil
	}
	if list := (scanner.ErrorList)(nil); errors.As(f.err, &list) {
		f.err = syntaxError(f.path, list[0].Pos.Line, list[0].Msg)
	}
}

func syntaxError(path string, line int, message string) error {
	return fmt.Errorf("%s:%d has an error; fix it first: %s", filepath.Base(path), line, message)
}

// weftNames returns the names of the package of a directory with .weft files.
func (m *module) weftNames(dir string) *weftPackage {
	for _, w := range m.weft {
		if w.dirs[dir] && m.same(w.sources) {
			return w
		}
	}
	w := &weftPackage{sources: make(map[string]string), dirs: map[string]bool{dir: true}}
	w.names, w.err = compiler.ReadNames(dir, func(path string) ([]byte, error) {
		src, err := m.current(path)
		w.sources[path], w.sources[filepath.Dir(path)] = string(src), listing(filepath.Dir(path))
		w.dirs[filepath.Dir(path)] = true
		return src, err
	})
	w.sources[dir], w.sources[filepath.Dir(dir)] = listing(dir), listing(filepath.Dir(dir))
	key := dir
	if w.names != nil {
		key = w.names.Dir
		w.sources[key], w.sources[filepath.Dir(key)] = listing(key), listing(filepath.Dir(key))
		filepath.WalkDir(key, func(path string, entry fs.DirEntry, err error) error {
			// A new directory can be a new page.
			if err == nil && entry.IsDir() && w.names.Table != nil {
				w.sources[path] = listing(path)
			}
			return err
		})
		for i := range w.names.Files {
			names := &w.names.Files[i]
			f := &goFile{path: names.Path, src: w.sources[names.Path], code: names.Go.Text, names: names}
			if d := names.Failed; d != nil {
				f.err = syntaxError(names.Path, d.Line, d.Message)
			} else {
				m.parse(f)
			}
			w.files = append(w.files, f)
		}
		if w.names.Table != nil {
			f := &goFile{path: filepath.Join(key, "routes_weft.go"), code: string(w.names.Table), table: true}
			m.parse(f)
			w.files = append(w.files, f)
		}
	}
	if old := m.weft[key]; old != nil {
		for _, f := range old.files {
			m.forget(f)
		}
	}
	m.weft[key] = w
	return w
}

// same reports whether files and directories are as they were.
func (m *module) same(sources map[string]string) bool {
	for path, old := range sources {
		if strings.HasSuffix(path, ".weft") || strings.HasSuffix(path, ".go") {
			if src, err := m.current(path); err != nil || string(src) != old {
				return false
			}
		} else if listing(path) != old {
			return false
		}
	}
	return true
}

func listing(dir string) string {
	entries, _ := os.ReadDir(dir)
	var names strings.Builder
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasSuffix(name, ".weft") || strings.HasSuffix(name, ".go") {
			names.WriteString(name + "\n")
		} else if name == "weft.json" {
			config, _ := os.ReadFile(filepath.Join(dir, name))
			names.Write(config)
		}
	}
	return names.String()
}

func (f *goFile) imports() []string {
	if f.syntax == nil {
		return nil
	}
	var paths []string
	for _, spec := range f.syntax.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && path != "unsafe" && path != "C" && path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

// named returns the identifiers with a name.
func (f *goFile) named(name string) []*ast.Ident {
	if f.idents == nil {
		f.idents = make(map[string][]*ast.Ident)
		if f.syntax != nil {
			ast.Inspect(f.syntax, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					f.idents[id.Name] = append(f.idents[id.Name], id)
				}
				return true
			})
		}
	}
	return f.idents[name]
}

func (f *goFile) lines() *text {
	if f.text == nil {
		f.text = newText(f.src)
	}
	return f.text
}

// short is the name that the file itself uses.
func (f *goFile) short(name string) string {
	if f.names != nil && f.names.Scope != "" {
		return strings.TrimPrefix(name, f.names.Scope)
	}
	return name
}

// source returns the offset of an identifier in the text of the file, or false if
// only generated code has it.
func (m *module) source(f *goFile, id *ast.Ident) (int, bool) {
	if f.table {
		return 0, false
	}
	at := int(id.Pos() - f.syntax.FileStart)
	name := f.short(id.Name)
	if f.names != nil {
		var ok bool
		if at, ok = f.names.Go.Source(at + len(id.Name) - len(name)); !ok {
			return 0, false
		}
	}
	return at, strings.HasPrefix(f.src[at:], name)
}

// unit checks a package.
func (m *module) unit(p *goPackage, kind string) *unit {
	key := unitKey{p.path, kind}
	old := m.units[key]
	if old != nil && old.round == m.round {
		return old
	}
	files := p.unitFiles(kind)
	m.units[key] = &unit{round: m.round} // an import cycle ends here
	var deps []*types.Package
	imported := make(map[string]*types.Package)
	for _, f := range files {
		for _, path := range f.imports() {
			q := m.packages[path]
			if _, ok := imported[path]; ok || q == nil {
				continue
			}
			kind := unitPlain
			if q == p {
				kind = unitTest // what package x_test imports
			}
			imported[path] = m.unit(q, kind).types
			deps = append(deps, imported[path])
		}
	}
	if old != nil && slices.Equal(old.files, files) && slices.Equal(old.deps, deps) {
		old.round = m.round
		m.units[key] = old
		return old
	}
	u := &unit{round: m.round, files: files, deps: deps}
	if kind != unitPlain {
		u.info = &types.Info{Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object), Instances: make(map[*ast.Ident]types.Instance)}
	}
	var syntax []*ast.File
	for _, f := range files {
		if f.syntax != nil {
			syntax = append(syntax, f.syntax)
		}
	}
	cfg := types.Config{
		IgnoreFuncBodies: kind == unitPlain, FakeImportC: true,
		Importer: importFunc(func(path string) (*types.Package, error) {
			if pkg := imported[path]; pkg != nil {
				return pkg, nil
			}
			if m.packages[path] != nil {
				return nil, errors.New("import cycle")
			}
			return m.importer.Import(path)
		}),
		Error: func(err error) {
			var e types.Error
			if errors.As(err, &e) {
				u.errors = append(u.errors, e)
			}
		},
	}
	u.types, _ = cfg.Check(p.path, m.fset, syntax, u.info)
	m.units[key] = u
	return u
}

type importFunc func(string) (*types.Package, error)

func (f importFunc) Import(path string) (*types.Package, error) { return f(path) }

// packageName is that of the files without a build constraint and test suffix.
func (p *goPackage) packageName() string {
	name := ""
	for _, f := range p.files {
		if f.syntax != nil && !f.tagged && (!f.test || name == "") {
			name = strings.TrimSuffix(f.syntax.Name.Name, "_test")
			if !f.test {
				break
			}
		}
	}
	return name
}

func (p *goPackage) unitFiles(kind string) []*goFile {
	name := p.packageName()
	tagged, hasTags := strings.CutPrefix(kind, unitTags)
	var ctx *build.Context
	if hasTags {
		for _, f := range p.files {
			if f.path == tagged && f.syntax != nil {
				ctx, name = contextFor(f), f.syntax.Name.Name
			}
		}
	}
	outer := kind == unitOuter || hasTags && strings.HasSuffix(name, "_test") && strings.HasSuffix(tagged, "_test.go")
	if kind == unitOuter {
		name += "_test"
	}
	var files []*goFile
	for _, f := range p.files {
		ok := !f.tagged
		if ctx != nil && f.names == nil && !f.table {
			ok, _ = matches(ctx, f.path, f.src)
		}
		if !ok || f.syntax == nil || f.syntax.Name.Name != name || f.test && (kind == unitPlain || kind == unitFull) || !f.test && outer {
			continue
		}
		files = append(files, f)
	}
	return files
}

var systems = []string{"linux", "darwin", "windows", "freebsd", "netbsd", "openbsd", "dragonfly", "solaris", "illumos", "aix", "android", "ios", "js", "wasip1", "plan9"}

// contextFor returns build settings that include a file, or nil.
func contextFor(f *goFile) *build.Context {
	var tags []string
	for line := range strings.Lines(f.src) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if expr, err := constraint.Parse(line); err == nil {
			expr.Eval(func(tag string) bool {
				if !slices.Contains(systems, tag) && tag != "unix" && !strings.HasPrefix(tag, "go1.") {
					tags = append(tags, tag)
				}
				return true
			})
			expr.Eval(func(tag string) bool {
				if !slices.Contains(systems, tag) && tag != "unix" && !strings.HasPrefix(tag, "go1.") {
					tags = append(tags, tag)
				}
				return false
			})
		}
	}
	sets := [][]string{nil, tags}
	for _, tag := range tags {
		sets = append(sets, []string{tag})
	}
	for _, tags := range sets {
		for _, system := range append([]string{build.Default.GOOS}, systems...) {
			for _, arch := range []string{build.Default.GOARCH, "amd64", "arm64", "386", "arm", "wasm"} {
				ctx := build.Default
				ctx.GOOS, ctx.GOARCH, ctx.BuildTags = system, arch, tags
				if ok, err := matches(&ctx, f.path, f.src); ok && err == nil {
					return &ctx
				}
			}
		}
	}
	return nil
}

// need finds the compiled form of the packages outside the module that some of
// its packages import.
func (m *module) need(packages []*goPackage) {
	seen := make(map[*goPackage]bool)
	missing := make(map[string]bool)
	var visit func(*goPackage, bool)
	visit = func(p *goPackage, tests bool) {
		if seen[p] && !tests {
			return
		}
		seen[p] = true
		for _, f := range p.files {
			if !tests && (f.test || f.tagged) {
				continue
			}
			for _, path := range f.imports() {
				if q := m.packages[path]; q != nil {
					visit(q, false)
				} else if m.exports.files[path] == "" && m.exports.failed[path] == "" {
					missing[path] = true
				}
			}
		}
	}
	for _, p := range packages {
		visit(p, true)
	}
	if len(missing) == 0 {
		return
	}
	found := listExports(m.root, overlay{}, slices.Sorted(maps.Keys(missing)))
	maps.Copy(m.exports.files, found.files)
	maps.Copy(m.exports.failed, found.failed)
	m.exports.local = append(m.exports.local, found.local...)
	m.exports.state = m.importState()
	clear(m.units) // a package can now have more types
}

// closure returns the packages that can use what p declares, and p itself.
func closure(p *goPackage) []*goPackage {
	list := []*goPackage{p}
	for i := 0; i < len(list); i++ {
		for _, user := range list[i].users {
			if !slices.Contains(list, user) {
				list = append(list, user)
			}
		}
	}
	return list
}

// compile runs the compiler on the package of dir, or returns what it said before.
func (m *module) compile(dir string) (*compiler.Package, error) {
	if c := m.compiled[dir]; c != nil && m.same(c.sources) {
		return c.pkg, nil
	}
	c := &compiledPackage{sources: make(map[string]string)}
	pkg, err := compiler.AnalyzePackage(dir, func(path string) ([]byte, error) {
		src, err := m.text(path)
		c.sources[path] = string(src)
		return src, err
	})
	if err != nil {
		return nil, err
	}
	c.pkg = pkg
	for _, path := range slices.Collect(maps.Keys(c.sources)) {
		c.sources[filepath.Dir(path)] = listing(filepath.Dir(path))
	}
	m.compiled[dir] = c
	return pkg, nil
}
