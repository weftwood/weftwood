package compiler

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Package is what an editor needs to know about the .weft files of one Go
// package. Nothing is written to disk.
type Package struct {
	Dir   string // of the generated Go files
	Files []File
	// Table is the generated route table of a routes package.
	Table     []byte
	TablePath string
	// Diagnostics belong to the package as a whole, such as route conflicts.
	Diagnostics []Diagnostic
}

// File is one .weft file. Go is nil if the file has errors.
type File struct {
	Path        string
	GoPath      string
	Go          []byte
	Client      []byte // the TypeScript of its islands, if it has any
	ClientPath  string
	Scope       string   // prefix of the names that a route file keeps to itself
	Private     []string // those of them that the router does not know, which have _ after the prefix
	Diagnostics []Diagnostic
	Components  []Component

	mapped []clientMapping
}

// Source returns the offset in the .weft file of code that Client copied from
// it. It reports false for code that the compiler wrote.
func (f *File) Source(client int) (int, bool) {
	for _, m := range f.mapped {
		if at := client - m.generated; at >= 0 && at <= len(m.source.text) {
			return m.source.at + at, true
		}
	}
	return 0, false
}

// Component is a declaration in a .weft file. Offsets count bytes.
type Component struct {
	Name   Name
	Island bool
	Params []Param
	States []State // of an island and its keyed rows
	Script Name    // the TypeScript of an island
}

type Name struct {
	Text string
	At   int
}

type Param struct{ Name, Type Name }

type State struct {
	Name, Init Name
	Computed   bool
	Server     bool // a Go function to call
}

// AnalyzePackage compiles the .weft files of the package that dir belongs to.
// read returns the current text of a .weft or Go file, saved or not.
func AnalyzePackage(dir string, read func(path string) ([]byte, error)) (*Package, error) {
	dir, routes, err := packageDir(dir)
	if err != nil {
		return nil, err
	}
	if routes {
		return analyzeRoutes(dir, read)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := &Package{Dir: dir}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".weft") || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out, diags := compile(path, src, func(p *parser, pkg string) []goSource {
			p.read = read
			return readPackage(p, pkg)
		})
		result.Files = append(result.Files, File{
			Path: path, GoPath: strings.TrimSuffix(path, ".weft") + "_weft.go",
			Go: out.Go, Diagnostics: diags, Components: Components(path, src),
			Client: out.Client, ClientPath: strings.TrimSuffix(path, ".weft") + "_weft.client.ts", mapped: out.mapped,
		})
	}
	return result, nil
}

// PackageDir returns the directory of the package that AnalyzePackage reads for dir.
// All routes of an app are one package.
func PackageDir(dir string) (string, error) {
	dir, _, err := packageDir(dir)
	return dir, err
}

func packageDir(dir string) (pkg string, routes bool, err error) {
	root, err := owningRoutes(dir)
	if err != nil || root == "" {
		return filepath.Clean(dir), false, err
	}
	return filepath.Clean(root), true, nil
}

func analyzeRoutes(root string, read func(string) ([]byte, error)) (*Package, error) {
	tree, diags, err := readRouteTree(root)
	if err != nil {
		return nil, err
	}
	result := &Package{Dir: root, Diagnostics: diags}
	pkg, err := routePackage(root, tree)
	if err != nil {
		return nil, err
	}
	forms := newFormPackages(root, read)
	parsed := make(map[*routeSource]*parsedRoute)
	for _, src := range tree.sources {
		data, err := read(src.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		parsed[src] = parseRoute(src, pkg, data)
	}
	result.Diagnostics = append(result.Diagnostics, planPrivateNames(root, pkg, tree, parsed, read)...)
	for _, src := range tree.sources {
		if parsed[src] == nil {
			continue
		}
		out, diags := parsed[src].compile(src, root, forms)
		result.Files = append(result.Files, File{
			Path: src.path, GoPath: src.goFile(root), Go: out.Go, Scope: src.prefix(),
			Diagnostics: diags, Components: Components(src.path, parsed[src].bytes), Private: slices.Sorted(maps.Keys(src.private)),
			Client: out.Client, ClientPath: src.clientFile(), mapped: out.mapped,
		})
	}
	if len(result.Diagnostics) == 0 {
		result.TablePath = filepath.Join(root, routeGoFile)
		result.Table, err = routeTable(pkg, tree)
	}
	return result, err
}

// Components lists the components of a .weft file, also if it has errors.
func Components(path string, src []byte) []Component {
	p := newParser(path, src)
	var result []Component
	for _, c := range p.parse().components {
		d := Component{Name: Name{c.name.text, c.name.at}, Island: c.island != nil}
		for _, param := range c.params {
			d.Params = append(d.Params, Param{Name{param.name.text, param.name.at}, Name{param.typ.text, param.typ.at}})
		}
		if c.island != nil {
			d.addStates(c.island)
			if c.island.script != nil {
				d.Script = Name{c.island.script.text, c.island.script.at}
			}
			d.addRows(c.body)
		}
		result = append(result, d)
	}
	return result
}

func (c *Component) addStates(decl *islandDecl) {
	for _, s := range decl.states {
		c.States = append(c.States, State{Name{s.name.text, s.name.at}, Name{s.init.text, s.init.at}, s.computed, false})
	}
	for _, s := range decl.servers {
		c.States = append(c.States, State{Name{s.name.text, s.name.at}, Name{s.fn.text, s.fn.at}, false, true})
	}
}

func (c *Component) addRows(nodes []node) {
	for _, n := range nodes {
		switch n := n.(type) {
		case element:
			c.addRows(n.body)
		case control:
			if n.prelude != nil {
				c.addStates(n.prelude)
			}
			c.addRows(n.body)
			if n.other != nil {
				c.addRows([]node{*n.other})
			}
		}
	}
}
