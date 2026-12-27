package compiler

import (
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// islandComponents finds the components that islands of one file use. Their
// markup becomes part of the island, so that the browser can create and update
// it. Nothing of the component itself is left at run time.
type islandComponents struct {
	p     *parser
	imp   *wireImporter
	files map[string][]*weftFile // by directory
}

// weftFile is a source with what its names refer to.
type weftFile struct {
	p       *parser
	program program
	pkg     *types.Package
	specs   []*ast.ImportSpec
	dir     string // of its package, or "" if its components are its own
}

// find returns the component that a file calls name, such as Badge or ui.Badge,
// and the file that declares it.
func (l *islandComponents) find(from *weftFile, name string) (component, *weftFile, error) {
	files := []*weftFile{from}
	if qualifier, member, ok := strings.Cut(name, "."); ok {
		pkg := l.imp.importedAs(from.specs, qualifier)
		if pkg == nil {
			return component{}, nil, fmt.Errorf("%s is not a package of this Go module", qualifier)
		}
		name = member
		dir, _ := l.imp.dir(pkg.Path())
		files = l.weftFiles(l.p.display(dir), pkg)
	} else if from.dir != "" {
		files = append(files, l.weftFiles(from.dir, from.pkg)...)
	}
	for _, file := range files {
		for _, c := range file.program.components {
			if c.name.text != name {
				continue
			}
			if file.p != l.p && file.p.failed() {
				return c, nil, errors.New(file.p.diagnostics[0].String())
			}
			return c, file, nil
		}
	}
	return component{}, nil, errors.New("it is not declared in a .weft file of its package")
}

// display names a path the way the file of p is named.
func (p *parser) display(path string) string {
	own := filepath.Dir(p.file.Name())
	if absolute, err := filepath.Abs(own); err == nil && filepath.IsAbs(path) {
		if rel, err := filepath.Rel(absolute, path); err == nil {
			return filepath.Join(own, rel)
		}
	}
	return path
}

func (l *islandComponents) weftFiles(dir string, pkg *types.Package) []*weftFile {
	files, ok := l.files[dir]
	if ok {
		return files
	}
	read := l.p.readWeft
	if read == nil {
		read = os.ReadFile
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".weft") || strings.ContainsAny(name[:1], "._") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := read(path)
		if err != nil {
			continue
		}
		p := newParser(path, src)
		file := &weftFile{p: p, program: p.parse(), pkg: pkg, dir: dir}
		if f, _ := goparser.ParseFile(token.NewFileSet(), "", p.masked, goparser.ImportsOnly); f != nil {
			file.specs = f.Imports
		}
		files = append(files, file)
	}
	l.files[dir] = files
	return files
}

// inlining is the state of an islandPlanner inside the markup of a component.
type inlining struct {
	name     string // of the component, for errors
	children func(parent string, recreate bool) []islandNode
	outer    *inlining
}

// inline plans a component call as if its markup were written here.
func (ctx *islandPlanner) inline(n element, parent string, recreate bool) []islandNode {
	fail := func(at fragment, format string, args ...any) []islandNode {
		ctx.parser.span(at, islandError, "<%s> cannot be used in this island: %s", n.name.text, fmt.Sprintf(format, args...))
		return nil
	}
	server := "" // advice for components that only the server can render
	if !recreate {
		server = fmt.Sprintf("; if it never changes, use <server:%s .../>", n.name.text)
	}
	c, file, err := ctx.components.find(ctx.file, n.name.text)
	if err != nil {
		return fail(n.name, "%v%s", err, server)
	}
	if c.island != nil {
		return fail(n.name, "it is an island itself%s", server)
	}
	id := file.p.file.Name() + ":" + c.name.text
	for in := ctx.inlined; in != nil; in = in.outer {
		if in.name == id {
			return fail(n.name, "it contains itself")
		}
	}

	// The component's own file reports to a parser of its own. Its positions
	// mean nothing here, so its first error is shown at the call.
	own := *file.p
	own.diagnostics = nil
	own.refs = ctx.parser.refs
	sub := *ctx
	sub.parser = &own
	sub.pkg, sub.specs = file.pkg, file.specs
	sub.file = file
	sub.scope = make(exprScope)
	sub.mutable = make(map[string]bool)
	sub.canvas = -1
	if sub.callAt == nil {
		sub.callAt = &n.name.at
	}
	for _, a := range n.attrs {
		if !slices.ContainsFunc(c.params, func(param parameter) bool { return param.name.text == a.name.text }) {
			return fail(a.name, "it has no parameter %s", a.name.text)
		}
	}
	for _, param := range c.params {
		name := param.name.text
		typ := ctx.components.imp.resolve(param.typ.text, file.pkg, file.specs)
		want := own.checkWire(typ, ctx.components.imp.fs, param.typ, make(map[types.Type]*wireType))
		if want == nil {
			return fail(n.name, "the type of its parameter %s cannot be sent to the browser%s", name, server)
		}
		var arg *islandExpr
		at := n.name
		if a := n.attr(name); a == nil {
			if arg = zeroExpr(want); arg == nil {
				return fail(n.name, "set its parameter %s", name)
			}
		} else {
			at = a.name
			switch {
			case a.dynamic:
				at = a.value
				if arg = ctx.parse(a.value); arg == nil {
					return nil
				}
				sub.mutable[name] = nameIn(a.value, ctx.mutable)
			case a.bare:
				arg = &islandExpr{goCode: "true", jsCode: "true", typ: boolWire}
			default:
				arg = &islandExpr{goCode: strconv.Quote(a.value.text), jsCode: jsQuote(a.value.text), typ: stringWire}
			}
		}
		if want.kind == wireFloat && arg.untypedInt {
			arg = ctx.asFloat(arg)
		}
		if !sameWire(arg.typ, want) {
			return fail(at, "its parameter %s has the type %s", name, param.typ.text)
		}
		value := *arg
		value.untypedInt = false
		sub.scope[name] = value
	}
	sub.inlined = &inlining{name: id, outer: ctx.inlined, children: func(parent string, recreate bool) []islandNode {
		ctx.nextID = sub.nextID
		out := ctx.nodes(n.body, parent, recreate)
		sub.nextID = ctx.nextID
		return out
	}}
	out := sub.nodes(c.body, parent, recreate)
	ctx.nextID = sub.nextID
	for _, d := range own.diagnostics {
		if d.Severity == "error" {
			return fail(n.name, "%v%s", d, server)
		}
	}
	if ctx.inlined == nil && strings.Contains(n.name.text, ".") && !slices.Contains(*ctx.uses, n.name.text) {
		*ctx.uses = append(*ctx.uses, n.name.text)
	}
	return out
}

func zeroExpr(typ *wireType) *islandExpr {
	switch typ.kind {
	case wireString:
		return &islandExpr{goCode: `""`, jsCode: `""`, typ: typ}
	case wireBool:
		return &islandExpr{goCode: "false", jsCode: "false", typ: typ}
	case wireInt:
		return &islandExpr{goCode: "int64(0)", jsCode: "0", typ: typ}
	case wireFloat:
		return &islandExpr{goCode: "float64(0)", jsCode: "0", typ: typ}
	}
	return nil
}

// sameWire reports whether two types have the same fields in Go and the browser.
func sameWire(a, b *wireType) bool {
	if a.kind != b.kind || len(a.fields) != len(b.fields) {
		return false
	}
	if a.kind == wireSlice {
		return sameWire(a.elem, b.elem)
	}
	for name, field := range a.fields {
		other, ok := b.fields[name]
		if !ok || field.json != other.json || !sameWire(field.typ, other.typ) {
			return false
		}
	}
	return true
}
