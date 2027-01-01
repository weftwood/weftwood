package compiler

import (
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func generateRoutes(root string, compiled compileCache, check bool, report func(Diagnostic), fail func(error)) (res DevGenResult) {
	tree, diags, err := readRouteTree(root)
	if err != nil {
		fail(err)
		return DevGenResult{}
	}
	for _, d := range diags {
		report(d)
	}
	if len(diags) != 0 {
		return DevGenResult{}
	}
	pkg, err := routePackage(root, tree)
	if err != nil {
		fail(err)
		return DevGenResult{}
	}
	if pkg == "main" || pkg == "_" {
		report(routeDiagnostic(root, routeComponentError, "routes must use an importable Go package name"))
		return DevGenResult{}
	}
	outputs := make(map[string][]byte)
	graph, err := newIslandGraph(root, compiled)
	if err != nil {
		fail(err)
		return DevGenResult{}
	}
	forms := newFormPackages(root, os.ReadFile)
	seen := make(map[string]string)
	bad := false
	parsed := make(map[*routeSource]*parsedRoute)
	var files []DevFile
	for _, src := range tree.sources {
		if prev := seen[src.id]; prev != "" {
			report(routeDiagnostic(src.path, routeConflictError, "generated file name collides with %s", prev))
			bad = true
			continue
		}
		seen[src.id] = src.path
		data, err := os.ReadFile(src.path)
		if err != nil {
			fail(err)
			bad = true
			continue
		}
		parsed[src] = parseRoute(src, pkg, data)
	}
	for _, d := range planPrivateNames(root, pkg, tree, parsed, os.ReadFile) {
		report(d)
		bad = true
	}
	for _, src := range tree.sources {
		if parsed[src] == nil {
			continue
		}
		out, diags := parsed[src].compile(src, root, forms)
		for _, d := range diags {
			report(d)
		}
		if out.Go == nil {
			bad = true
			continue
		}
		outputs[src.goFile(root)] = out.Go
		files = append(files, DevFile{
			Path:         src.path,
			FileID:       out.FileID,
			Literals:     out.Literals,
			SkeletonHash: out.SkeletonHash,
			Route:        true,
		})
		if out.Client != nil {
			outputs[src.clientFile()] = out.Client
		}
		if err := graph.addRoute(src, out); err != nil {
			fail(err)
			bad = true
		}
	}
	for _, d := range checkRouteQueryLinks(tree.pages) {
		report(d)
		bad = true
	}
	if bad {
		return DevGenResult{}
	}
	islands := false
	for _, src := range tree.sources {
		modules, err := graph.modules(src)
		if err != nil {
			fail(err)
			return DevGenResult{}
		}
		path, own := src.clientFile(), outputs[src.clientFile()]
		if modules.ownLater {
			path, own = src.entryFile(), nil
		}
		client, err := importIslands(src, own, modules)
		if err != nil {
			fail(err)
			return DevGenResult{}
		}
		if client != nil {
			outputs[path] = client
			src.entry = src.entryName()
			islands = true
		}
	}
	if diags := graph.conflicts(); len(diags) != 0 {
		for _, d := range diags {
			report(d)
		}
		return DevGenResult{}
	}
	graph.warnPause(report)

	navigation, err := configuredNavigation(root)
	if err != nil {
		fail(err)
		return DevGenResult{}
	}
	goFile, err := routeTable(pkg, tree)
	if err != nil {
		fail(err)
		return DevGenResult{}
	}
	tablePath := filepath.Join(root, routeGoFile)
	outputs[tablePath] = goFile
	if islands {
		outputs[filepath.Join(root, routeJSFile)] = []byte(routeHeader +
			"import { start } from \"@weftwood/runtime\";\nstart();\n")
	}
	if navigation {
		outputs[filepath.Join(root, routeNavJSFile)] = []byte(routeHeader +
			"import { startNav } from \"@weftwood/runtime/nav\";\nstartNav();\n")
	}
	if graph.late {
		outputs[filepath.Join(root, routeLateJSFile)] = []byte(routeHeader +
			"import { startLate } from \"@weftwood/runtime/late\";\nstartLate();\n")
	}
	if graph.live {
		outputs[filepath.Join(root, routeLiveJSFile)] = []byte(routeHeader +
			"import { startLive } from \"@weftwood/runtime/live\";\nstartLive();\n")
	}
	if graph.rows {
		outputs[filepath.Join(root, routeRowsJSFile)] = []byte(routeHeader +
			"import { startRows } from \"@weftwood/runtime/rows\";\nstartRows();\n")
	}
	if len(graph.calc) != 0 {
		outputs[filepath.Join(root, routeCalcJSFile)] = calcModule(graph.calc)
	}
	if len(graph.styles) != 0 {
		slices.Sort(graph.styles)
		names := slices.Compact(graph.styles)
		outputs[filepath.Join(root, routeStyleJSFile)] = fmt.Appendf(nil, routeHeader+
			"import \"@weftwood/runtime/style.css?%s\";\nimport { startStyle } from \"@weftwood/runtime/style\";\nstartStyle([\"%s\"]);\n",
			strings.Join(names, ","), strings.Join(names, `", "`))
	}
	for _, path := range slices.Sorted(maps.Keys(outputs)) {
		if err := checkRouteOutput(path); err != nil {
			fail(err)
			return DevGenResult{}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(outputs)) {
		changed, err := syncGenerated(path, outputs[path], check)
		if err != nil {
			fail(err)
		}
		if changed && path == tablePath {
			res.RouteTableChanged = true
		}
		res.ClientChanged = res.ClientChanged || changed && strings.HasSuffix(path, "_weft.client.ts")
	}
	if pruneRoutes(root, outputs, check, fail) {
		res.ClientChanged = true
	}
	res.Files = files
	res.Pages = tree.routePages()
	return res
}

func checkRouteOutput(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		ok, err := hasHeader(path, routeHeader)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("weft gen: route output %s is already in use", path)
}

func pruneRoutes(root string, outputs map[string][]byte, check bool, fail func(error)) (changed bool) {
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_") ||
				entry.Name() == "vendor" || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		suffix := generatedSuffix(entry.Name())
		if suffix == "" || !entry.Type().IsRegular() || outputs[path] != nil {
			return nil
		}
		removed, err := pruneRouteOutput(path, check)
		changed = changed || removed && suffix == "_weft.client.ts"
		return err
	})
	if err != nil {
		fail(err)
	}
	return changed
}

func pruneRouteOutput(path string, check bool) (bool, error) {
	owned, err := hasHeader(path, routeHeader)
	if !owned || err != nil {
		return false, err
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date (orphaned route output)", path)
	}
	err = os.Remove(path)
	return err == nil, err
}

func routeTable(pkg string, tree routeTree) ([]byte, error) {
	var out strings.Builder
	out.WriteString("// Routes returns the handler for this app's pages.\n")
	out.WriteString("func Routes(opts weftRouting.Options) weftHTTP.Handler {\nreturn weftRouting.New(opts, []weftRouting.Endpoint{\n")
	for _, page := range tree.pages {
		out.WriteString("{\n")
		fmt.Fprintf(&out, "Pattern: %q, ", routePattern(page.node.segments))
		if page.kind == handlerRoute {
			out.WriteString("Handlers: map[string]weftRouting.Handler{\n")
			for _, method := range page.methods {
				fmt.Fprintf(&out, "%q: %sHandle%s,\n", method, page.prefix(), method)
			}
			out.WriteString("},\n")
		} else {
			out.WriteString("Page: ")
			writeRouteStage(&out, page, false)
			out.WriteString(",\n")
		}
		if len(page.actions) != 0 {
			out.WriteString("Actions: map[string]weftRouting.Action{\n")
			for _, action := range page.actions {
				fmt.Fprintf(&out, "%q: %s%sSubmit,\n", action.selector, page.prefix(), action.form)
			}
			out.WriteString("},\n")
			if slices.ContainsFunc(page.actions, func(a routeAction) bool { return a.shared != "" || a.hasFiles() }) {
				out.WriteString("Uploads: map[string][]weftRouting.UploadField{\n")
				for _, action := range page.actions {
					if action.shared != "" { // which can have files
						fmt.Fprintf(&out, "%q: %s%sBinding.Uploads(),\n", action.selector, page.prefix(), action.form)
					} else if action.hasFiles() {
						fmt.Fprintf(&out, "%q: %s%sUploads,\n", action.selector, page.prefix(), action.form)
					}
				}
				out.WriteString("},\n")
			}
			if slices.ContainsFunc(page.actions, func(a routeAction) bool { return a.shared != "" || a.maxFields() != 0 }) {
				out.WriteString("FormFields: map[string]int{\n")
				for _, action := range page.actions {
					if action.shared != "" {
						fmt.Fprintf(&out, "%q: %s%sBinding.MaxFields(),\n", action.selector, page.prefix(), action.form)
					} else if n := action.maxFields(); n != 0 {
						fmt.Fprintf(&out, "%q: %d,\n", action.selector, n)
					}
				}
				out.WriteString("},\n")
			}
		}
		tree.writeRouteContext(&out, page.node, page)
		out.WriteString("},\n")
	}
	out.WriteString("}, weftRouting.Endpoint{\n")
	tree.writeRouteContext(&out, tree.root, nil)
	out.WriteString("})\n}\n")
	out.WriteString("type weftPaths struct{}\n\n// Path builds URLs for the app's pages.\nvar Path weftPaths\n")
	for _, page := range tree.pages {
		writeRoutePath(&out, page.node.segments)
		if page.query {
			writeRouteQueryPath(&out, page)
		}
	}
	if slices.ContainsFunc(tree.pages, func(page *routeSource) bool { return len(page.actions) != 0 }) {
		out.WriteString("type weftActions struct{}\n\n// Action builds URLs for the app's declared page actions.\nvar Action weftActions\n")
		for _, page := range tree.pages {
			if len(page.actions) != 0 {
				writeActionPaths(&out, page)
			}
		}
	}
	var header strings.Builder
	fmt.Fprintf(&header, "%spackage %s\nimport (\nweftHTTP \"net/http\"\nweftRouting \"%s\"\n", routeHeader, pkg, routeImport)
	for i, path := range tree.callImports() {
		// A layout without pages has no endpoint that needs its functions.
		if strings.Contains(out.String(), fmt.Sprintf("(weftCalls%d.", i)) {
			fmt.Fprintf(&header, "weftCalls%d %q\n", i, path)
		}
	}
	return format.Source([]byte(header.String() + ")\n" + out.String()))
}

func writeRouteStage(out *strings.Builder, src *routeSource, withID bool) {
	if src == nil {
		if withID {
			out.WriteString(`weftRouting.Stage{Prepare: weftRouting.PrepareDocument, ID: "default"}`)
			return
		}
		out.WriteString("weftRouting.Stage{Prepare: weftRouting.PrepareDocument}")
		return
	}
	fmt.Fprintf(out, "weftRouting.Stage{Prepare: %sPrepare", src.prefix())
	if src.entry != "" {
		fmt.Fprintf(out, ", Entry: %q", src.entry)
	}
	if withID {
		fmt.Fprintf(out, ", ID: %q", src.id)
	}
	if src.live {
		out.WriteString(", Live: true")
	}
	if src.rows {
		out.WriteString(", Rows: true")
	}
	if src.calc {
		out.WriteString(", Calc: true")
	}
	if src.current {
		out.WriteString(", Current: true")
	}
	if src.style {
		out.WriteString(", Style: true")
	}
	out.WriteString("}")
}

func (t routeTree) writeRouteContext(out *strings.Builder, node *routeNode, page *routeSource) {
	var ancestors []*routeNode
	for n := node; n != nil; n = n.parent {
		ancestors = append(ancestors, n)
	}
	slices.Reverse(ancestors)

	var layouts []*routeSource
	type boundary struct {
		src     *routeSource
		layouts int
	}
	var missing, failure boundary
	for _, ancestor := range ancestors {
		if layout := ancestor.files[layoutRoute]; layout != nil || ancestor.parent == nil {
			layouts = append(layouts, layout)
		}
		if src := ancestor.files[missingRoute]; src != nil {
			missing = boundary{src, len(layouts)}
		}
		if src := ancestor.files[errorRoute]; src != nil {
			failure = boundary{src, len(layouts)}
		}
	}
	out.WriteString("Layouts: []weftRouting.Stage{\n")
	for _, layout := range layouts {
		writeRouteStage(out, layout, true)
		out.WriteString(",\n")
	}
	out.WriteString("},\n")
	for _, status := range []struct {
		field string
		boundary
	}{{"NotFound", missing}, {"Error", failure}} {
		if status.src != nil {
			fmt.Fprintf(out, "%s: weftRouting.Boundary{Stage: ", status.field)
			writeRouteStage(out, status.src, false)
			fmt.Fprintf(out, ", Layouts: %d},\n", status.layouts)
		}
	}
	t.writeCalls(out, append(layouts, page, missing.src, failure.src))
}

// pathMethod names a typed link after its URL: /sign-in becomes SignIn and
// /users/{user_id} becomes UsersByUserID. Readable names are not unique by
// construction, so checkRouteConflicts reports any collision at generate time.
func pathMethod(segments []routeSegment) string {
	if len(segments) == 0 {
		return "Root"
	}
	var name strings.Builder
	for _, segment := range segments {
		if segment.literal != "" {
			name.WriteString(pathWord(segment.literal))
			continue
		}
		name.WriteString("By" + segment.field)
		if segment.multi {
			name.WriteString("Parts")
		}
	}
	return name.String()
}

// pathWord turns a static segment such as sign-in, api_v2 or 2fa into an
// exported identifier fragment: SignIn, APIV2, X2fa.
func pathWord(literal string) string {
	var word strings.Builder
	for part := range strings.FieldsFuncSeq(literal, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == '~'
	}) {
		switch strings.ToLower(part) {
		case "id", "url", "ip", "api":
			word.WriteString(strings.ToUpper(part))
		default:
			word.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	if w := word.String(); w != "" && w[0] >= 'A' && w[0] <= 'Z' {
		return w
	}
	return "X" + word.String()
}

// pathArgName turns a segment parameter such as user_id into the Go argument
// name userID, so editors show meaningful parameter names.
func pathArgName(param string) string {
	words := strings.Split(param, "_")
	for i, word := range words {
		switch {
		case i == 0:
		case word == "id" || word == "url" || word == "ip" || word == "api":
			words[i] = strings.ToUpper(word)
		case word != "":
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	name := strings.Join(words, "")
	// Avoid keywords, predeclared identifiers and the generated locals.
	if token.IsKeyword(name) || types.Universe.Lookup(name) != nil || name == "tail" || name == "weftRouting" {
		name += "Arg"
	}
	return name
}

func writeRoutePath(out *strings.Builder, segments []routeSegment) {
	var args, path []string
	var setup strings.Builder
	for _, segment := range segments {
		if segment.literal != "" {
			path = append(path, fmt.Sprintf("%q", "/"+segment.literal))
			continue
		}
		arg := pathArgName(segment.param)
		if segment.multi {
			args = append(args, arg+" ...string")
			fmt.Fprintf(&setup, "tail := weftRouting.EscapeCatchAll(%s)\nif tail == \"\" { return \"\" }\n", arg)
			path = append(path, `"/" + tail`)
		} else {
			args = append(args, arg+" string")
			fmt.Fprintf(&setup, "if %s == \"\" { return \"\" }\n", arg)
			path = append(path, fmt.Sprintf("\"/\" + weftRouting.EscapeSegment(%s)", arg))
		}
	}
	if len(path) == 0 {
		path = append(path, `"/"`)
	}
	fmt.Fprintf(out, "func (weftPaths) %s(%s) string {\n%sreturn %s\n}\n",
		pathMethod(segments), strings.Join(args, ", "), setup.String(), strings.Join(path, " + "))
}

func writeActionPaths(out *strings.Builder, page *routeSource) {
	var args, pass []string
	for _, segment := range page.node.segments {
		if segment.param == "" {
			continue
		}
		arg := pathArgName(segment.param)
		typ := "string"
		if segment.multi {
			typ = "...string"
			arg += "..."
		}
		args = append(args, pathArgName(segment.param)+" "+typ)
		pass = append(pass, arg)
	}
	name, typ := pathMethod(page.node.segments), page.prefix()+"Actions"
	fmt.Fprintf(out, "type %s struct { path string }\n", typ)
	fmt.Fprintf(out, "func (weftActions) %[1]s(%[2]s) %[3]s { return %[3]s{Path.%[1]s(%[4]s)} }\n",
		name, strings.Join(args, ", "), typ, strings.Join(pass, ", "))
	for _, action := range page.actions {
		fmt.Fprintf(out, "func (a %s) %s() string { return weftRouting.ActionURL(a.path, %q) }\n",
			typ, action.method, action.selector)
	}
}
