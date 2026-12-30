package compiler

import (
	"fmt"
	"go/ast"
	"net/http"
	"slices"
	"strings"
)

// handlerMethods are the functions that a route.weft file can have.
var handlerMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// parseHandlers finds the functions of a route.weft file, which answer requests
// without a page.
func parseHandlers(p *parser, src *routeSource, file *ast.File, pos func(ast.Node) int, program program) {
	src.methods = nil
	declared := false
	for _, method := range handlerMethods {
		if file.Scope.Lookup(method) == nil {
			continue
		}
		declared = true
		if validateRouteFunc(p, file, pos, method,
			"func "+method+"(w http.ResponseWriter, r *http.Request, p Params) error",
			[]string{"net/http.ResponseWriter", "net/http.Request*", "Params"}, []string{"error"}) {
			src.methods = append(src.methods, method)
		}
	}
	for _, name := range []string{"load", "metadata"} {
		if obj := file.Scope.Lookup(name); obj != nil {
			p.error(pos(obj.Decl.(ast.Node)), routeLoaderError,
				"route.weft has no page that uses %s; do the work in GET, or give the function another name", name)
		}
	}
	if !declared {
		p.error(program.header.at, routeComponentError,
			"route.weft must declare a function such as func GET(w http.ResponseWriter, r *http.Request, p Params) error; the names can be %s",
			strings.Join(handlerMethods, ", "))
	}
	if i := slices.IndexFunc(program.components, func(c component) bool { return c.island != nil }); i >= 0 {
		p.span(program.components[i].name, routeComponentError, "route.weft has no page that could load an island; move %s to a package outside the routes directory", program.components[i].name.text)
	}
}

// handlerAdapter writes the functions that the route table refers to.
func handlerAdapter(p *parser, src *routeSource) (imports, body string) {
	var b strings.Builder
	prefix := compilerPrefix(p.src)
	imports = fmt.Sprintf("import %sHTTP %q\n", prefix, "net/http")
	if slices.ContainsFunc(src.node.segments, func(s routeSegment) bool { return s.multi }) {
		imports += fmt.Sprintf("import %sRoute %q\n", prefix, routeImport)
	}
	writeRouteParamsType(&b, src)
	for _, method := range src.methods {
		fmt.Fprintf(&b, "func %[2]sHandle%[3]s(w %[1]sHTTP.ResponseWriter, r *%[1]sHTTP.Request) error {\nparams := ",
			prefix, src.prefix(), method)
		writeRouteParams(&b, src, prefix)
		fmt.Fprintf(&b, "return %s(w, r, params)\n}\n", method)
	}
	return imports, b.String()
}
