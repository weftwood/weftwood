package compiler

import (
	"fmt"
	"go/ast"
	"reflect"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/internal/address"
)

const querySchemaError = "WEFT0036"

// takesQuery reports whether load has a third argument or, in a page without load,
// whether Page has the prop query Query. Otherwise, a type with the name Query means
// nothing to the router.
func takesQuery(file *ast.File, page *component) bool {
	if obj := file.Scope.Lookup("load"); obj != nil {
		f, ok := obj.Decl.(*ast.FuncDecl)
		return ok && f.Type.Params.NumFields() == 3
	}
	return page != nil && page.queryProp() != nil
}

// queryProp returns the prop query Query.
func (c *component) queryProp() *parameter {
	for i, prop := range c.params {
		if prop.name.text == "query" && prop.typ.text == "Query" {
			return &c.params[i]
		}
	}
	return nil
}

// checkRouteQuery reports mistakes in the type Query of a page.
func checkRouteQuery(p *parser, file *ast.File, page *component, pos func(ast.Node) int, imports map[string]string) {
	var spec *ast.TypeSpec
	if obj := file.Scope.Lookup("Query"); obj != nil {
		spec, _ = obj.Decl.(*ast.TypeSpec)
	}
	if spec == nil {
		const missing = "declare type Query struct in this page file"
		if load := file.Scope.Lookup("load"); load != nil {
			p.error(pos(load.Decl.(ast.Node)), querySchemaError, missing)
		} else {
			p.span(page.queryProp().typ, querySchemaError, missing)
		}
		return
	}
	structure, ok := spec.Type.(*ast.StructType)
	if !ok || spec.Assign.IsValid() || spec.TypeParams != nil {
		p.error(pos(spec), querySchemaError, "Query must be a named, non-generic struct")
		return
	}
	seen := make(map[string]string)
	for _, field := range structure.Fields.List {
		kind := routeType(field.Type, imports)
		if list, ok := field.Type.(*ast.ArrayType); ok && list.Len == nil {
			kind = "[]" + routeType(list.Elt, imports)
		}
		tag, at := "", pos(field)
		if field.Tag != nil {
			tag, _ = strconv.Unquote(field.Tag.Value)
			at = pos(field.Tag)
		}
		if len(field.Names) == 0 {
			p.error(at, querySchemaError, "a Query cannot embed another type")
		}
		for _, name := range field.Names {
			f, err := address.NewField(name.Name, kind, reflect.StructTag(tag))
			switch other := seen[f.Key]; {
			case !name.IsExported():
				p.error(at, querySchemaError, "%s must start with an uppercase letter", name.Name)
			case err != nil:
				p.error(at, querySchemaError, "%s: %v", name.Name, err)
			case other != "":
				p.error(at, querySchemaError, "%s and %s have the same name %q in the address", other, name.Name, f.Key)
			}
			seen[f.Key] = name.Name
		}
	}
}

// checkRouteQueryLinks reports a page such as /invoices/with, whose link has the name
// of the link with the values of /invoices.
func checkRouteQueryLinks(pages []*routeSource) []Diagnostic {
	links := make(map[string]string)
	for _, page := range pages {
		if page.query {
			links[pathMethod(page.node.segments)+"With"] = routePath(page.node.segments)
		}
	}
	var diags []Diagnostic
	for _, page := range pages {
		if method := pathMethod(page.node.segments); links[method] != "" {
			diags = append(diags, routeDiagnostic(page.path, routeConflictError,
				"route %s and the Query of %s would both generate the typed link Path.%s; rename a segment",
				routePath(page.node.segments), links[method], method))
		}
	}
	return diags
}

// writeRouteQueryPath writes the link to a page with a Query.
func writeRouteQueryPath(out *strings.Builder, page *routeSource) {
	name := pathMethod(page.node.segments)
	var args, pass []string
	query := "query"
	for _, segment := range page.node.segments {
		if segment.param == "" {
			continue
		}
		arg := pathArgName(segment.param)
		if arg == query {
			query = "weftQuery"
		}
		if segment.multi {
			args, pass = append(args, arg+" []string"), append(pass, arg+"...")
		} else {
			args, pass = append(args, arg+" string"), append(pass, arg)
		}
	}
	args = append(args, query+" "+name+"Query")
	fmt.Fprintf(out, "\n// %[1]sQuery has the values in the address of %[2]s.\ntype %[1]sQuery = %[3]sQuery\n\n",
		name, routePath(page.node.segments), page.prefix())
	fmt.Fprintf(out, "func (weftPaths) %[1]sWith(%[2]s) string {\nreturn weftRouting.QueryLink(Path.%[1]s(%[3]s), %[4]s)\n}\n",
		name, strings.Join(args, ", "), strings.Join(pass, ", "), query)
}
