package compiler

import (
	"go/ast"
	"go/build"
	goparser "go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	readWeft := p.readWeft
	if readWeft == nil {
		readWeft = os.ReadFile
	}
	var sources []goSource
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		if !entry.Type().IsRegular() || name == filepath.Base(p.file.Name()) ||
			strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		switch {
		case weft && strings.HasSuffix(name, ".weft"):
			src, err := readWeft(path)
			if err != nil {
				p.error(0, wireError, "read wire type declarations: %v", err)
				continue
			}
			sibling := newParser(path, src)
			sibling.parse()
			if sibling.packageName == pkg {
				sources = append(sources, goSource{path, sibling.masked})
			}
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !strings.HasSuffix(name, "_weft.go"):
			ok, err := build.Default.MatchFile(dir, name)
			if err != nil || !ok {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil {
				p.error(0, wireError, "read wire type declarations: %v", err)
				continue
			}
			sources = append(sources, goSource{path, src})
		}
	}
	return sources
}

// Only wire types declared by this package are eligible. We intentionally
// omit imports and ignore unrelated type errors. An unresolved type still
// reaches wire validation as an invalid type if a DTO refers to it.
func (p *parser) wirePackage(siblings packageReader) (*types.Package, *token.FileSet) {
	sources := []goSource{{p.file.Name(), p.masked}}
	if siblings != nil {
		sources = append(sources, siblings(p, p.packageName)...)
	}
	fs := token.NewFileSet()
	var files []*ast.File
	for _, src := range sources {
		f, _ := goparser.ParseFile(fs, src.name, src.src, goparser.SkipObjectResolution)
		if f == nil || f.Name == nil || f.Name.Name != p.packageName {
			continue
		}
		f.Imports = nil
		var decls []ast.Decl
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				if d.Tok != token.IMPORT {
					decls = append(decls, d)
				}
			case *ast.FuncDecl:
				decls = append(decls, d)
			}
		}
		f.Decls = decls
		files = append(files, f)
	}
	cfg := types.Config{IgnoreFuncBodies: true, Error: func(error) {}}
	pkg, _ := cfg.Check(p.packageName, fs, files, nil)
	return pkg, fs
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
	kind   wireKind
	elem   *wireType
	elemGo string
	fields map[string]wireField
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

func (p *parser) propsType(param parameter, pkg *types.Package, fs *token.FileSet) *wireType {
	obj, ok := pkg.Scope().Lookup(param.typ.text).(*types.TypeName)
	if ok && !obj.IsAlias() {
		if named, ok := obj.Type().(*types.Named); ok && named.TypeParams().Len() == 0 {
			if _, ok := named.Underlying().(*types.Struct); ok {
				return p.checkWire(named, fs, param.typ, map[types.Type]*wireType{})
			}
		}
	}
	p.span(param.typ, wireError, "island props must be a named, non-generic struct in this package; declare a public wire DTO")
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
			w = &wireType{kind: wireSlice, elem: elem, elemGo: types.TypeString(base.Elem(), func(*types.Package) string { return "" })}
		}
	case *types.Struct:
		fields := make(map[string]wireField)
		names := make(map[string]bool)
		valid := true
		for index := range base.NumFields() {
			field := base.Field(index)
			fieldAt := at
			pos := fs.PositionFor(field.Pos(), false)
			if pos.Filename == p.file.Name() {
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
			w = &wireType{kind: wireStruct, fields: fields}
		}
		seen[t] = w
		return w
	}
	if w == nil {
		p.span(at, wireError, "type %s is outside the wire subset; use strings, booleans, safe integers, float64, structs, or slices", t)
	} else {
		seen[t] = w
	}
	return w
}
