package compiler

import (
	"cmp"
	"fmt"
	"os"
	"slices"
)

// RouteLayout describes one enclosing layout of a route.
type RouteLayout struct {
	File string `json:"file"`           // relative slash path under the routes root, e.g. "layout.weft"
	Load bool   `json:"load,omitempty"` // true when the layout declares a load function, which runs first
}

// RouteInfo describes one page or route.weft endpoint in an app.
type RouteInfo struct {
	Path    string        `json:"path"`              // URL path, e.g. "/", "/notes/[id]", "/files/[...rest]"
	Pattern string        `json:"pattern"`           // net/http ServeMux pattern, e.g. "/{$}", "/notes/{id}"
	Kind    string        `json:"kind"`              // "page" or "route"
	File    string        `json:"file"`              // relative slash path under the routes root, e.g. "notes/[id]/page.weft"
	Methods []string      `json:"methods"`           // HTTP methods handled by this endpoint
	Actions []string      `json:"actions,omitempty"` // sorted action names ("default" for the unnamed action)
	Params  []string      `json:"params,omitempty"`  // parameter names in URL order, e.g. ["id"]
	Query   bool          `json:"query,omitempty"`   // true when the page declares a Query
	Load    bool          `json:"load,omitempty"`    // true when the page declares a load function
	Layouts []RouteLayout `json:"layouts,omitempty"` // outer-to-inner enclosing layouts
}

// InspectRoutes reads and parses the file routes of dir without writing any
// generated files. If dir has no routes directory, it returns nil, nil, nil.
// Returned routes are sorted by Path.
func InspectRoutes(dir string) ([]RouteInfo, []Diagnostic, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", dir)
	}
	root, err := configuredRoutes(dir)
	if err != nil {
		return nil, nil, err
	}
	if root == "" {
		return nil, nil, nil
	}
	tree, diags, err := readRouteTree(root)
	if err != nil {
		return nil, nil, err
	}
	if len(diags) != 0 {
		return nil, diags, nil
	}
	pkg, err := routePackage(root, tree)
	if err != nil {
		return nil, nil, err
	}
	if pkg == "main" || pkg == "_" {
		return nil, []Diagnostic{routeDiagnostic(root, routeComponentError, "routes must use an importable Go package name")}, nil
	}
	parsed := make(map[*routeSource]*parsedRoute)
	var all []Diagnostic
	for _, src := range tree.sources {
		data, err := os.ReadFile(src.path)
		if err != nil {
			return nil, nil, err
		}
		route := parseRoute(src, pkg, data)
		parsed[src] = route
		all = append(all, route.diagnostics...)
	}
	if len(all) != 0 {
		return nil, all, nil
	}
	var routes []RouteInfo
	for _, src := range tree.pages {
		info := RouteInfo{
			Path:    routePath(src.node.segments),
			Pattern: routePattern(src.node.segments),
			Kind:    string(src.kind),
			File:    src.rel,
		}
		for _, s := range src.node.segments {
			if s.param != "" {
				info.Params = append(info.Params, s.param)
			}
		}
		for node := src.node; node != nil; node = node.parent {
			if layout := node.files[layoutRoute]; layout != nil {
				info.Layouts = append(info.Layouts, RouteLayout{File: layout.rel, Load: parsed[layout].load})
			}
		}
		slices.Reverse(info.Layouts)
		switch src.kind {
		case pageRoute:
			info.Query = src.query
			info.Load = parsed[src].load
			info.Methods = []string{"GET", "HEAD"}
			if len(src.actions) > 0 {
				info.Methods = append(info.Methods, "POST")
			}
			for _, a := range src.actions {
				name := a.selector
				if name == "" {
					name = "default"
				}
				info.Actions = append(info.Actions, name)
			}
			slices.Sort(info.Actions)
		case handlerRoute:
			info.Methods = slices.Clone(src.methods)
			// The router answers HEAD with GET.
			if i := slices.Index(info.Methods, "GET"); i >= 0 && !slices.Contains(info.Methods, "HEAD") {
				info.Methods = slices.Insert(info.Methods, i+1, "HEAD")
			}
		}
		routes = append(routes, info)
	}
	slices.SortFunc(routes, func(a, b RouteInfo) int { return cmp.Compare(a.Path, b.Path) })
	return routes, nil, nil
}
