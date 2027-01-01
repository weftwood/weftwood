package compiler

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/route"
)

const (
	routeSegmentError   = "WEFT0017"
	routeConflictError  = "WEFT0018"
	routeComponentError = "WEFT0019"
	routeLoaderError    = "WEFT0020"
	routeGoError        = "WEFT0021"
	routeParamError     = "WEFT0022"

	routeHeader      = generatedHeader + "// weft file routes\n"
	routeGoFile      = "routes_weft.go"
	routeJSFile      = "routes_weft.client.ts"
	routeNavJSFile   = "routes_nav_weft.client.ts"
	routeLateJSFile  = "routes_late_weft.client.ts"
	routeLiveJSFile  = "routes_live_weft.client.ts"
	routeRowsJSFile  = "routes_rows_weft.client.ts"
	routeCalcJSFile  = "routes_calc_weft.client.ts"
	routeStyleJSFile = "routes_style_weft.client.ts"
)

type routeKind string

const (
	pageRoute    routeKind = "page"
	layoutRoute  routeKind = "layout"
	missingRoute routeKind = "not-found"
	errorRoute   routeKind = "error"
	handlerRoute routeKind = "route" // Go functions such as GET, without a page
)

func (kind routeKind) component() string {
	switch kind {
	case pageRoute:
		return "Page"
	case layoutRoute:
		return "Layout"
	case missingRoute:
		return "NotFound"
	default:
		return "Error"
	}
}

type routeSegment struct {
	literal, param, field string
	multi                 bool
}

type routeNode struct {
	parent   *routeNode
	segments []routeSegment
	files    map[routeKind]*routeSource
}

type routeSource struct {
	path, rel, id string
	kind          routeKind
	node          *routeNode
	entry         string
	late          bool // it or something it uses has a late section
	live          bool // or a live block
	calc          bool // or an output with weft:calc
	rows          bool // or a list of rows that the browser changes
	blankRows     bool // the file itself has such a list
	current       bool // or a weft:current link
	style         bool // or sets CSS variables with style:--name={...}
	calls         []serverCall
	actions       []routeAction
	query         bool            // load takes the Query of the page
	methods       []string        // that a route.weft file has functions for
	private       map[string]bool // names that other route files declare too
	names         *routeNames     // nil if the other route files are not known
}

func (s *routeSource) prefix() string { return "weftRoute" + s.id }
func (s *routeSource) goFile(root string) string {
	return filepath.Join(root, "route_"+s.id+"_weft.go")
}
func (s *routeSource) clientFile() string {
	return strings.TrimSuffix(s.path, ".weft") + "_weft.client.ts"
}

// entryFile is the browser entry of a route file whose own islands load later,
// so that their module is not the entry itself.
func (s *routeSource) entryFile() string {
	return strings.TrimSuffix(s.path, ".weft") + "_entry_weft.client.ts"
}
func (s *routeSource) entryName() string { return "weft-route-" + s.id }

type routeTree struct {
	root    *routeNode
	sources []*routeSource
	pages   []*routeSource // everything with a URL: pages and route.weft files
}

var (
	staticSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)
	paramSegment  = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)
	muxConflict   = regexp.MustCompile(`conflicts with pattern "([^"]+)"`)
)

func routeDiagnostic(path, code, message string, args ...any) Diagnostic {
	return Diagnostic{File: path, Line: 1, Column: 1, Code: code, Severity: "error", Message: fmt.Sprintf(message, args...)}
}

// ResolveRoutes resolves the configured direct-child routes package. With no
// explicit setting, an existing app directory enables routes.
func ResolveRoutes(dir, setting, output string) (string, error) {
	name := setting
	if name == "" {
		name = "app"
	}
	if name == output {
		if setting == "" {
			return "", nil
		}
		return "", errors.New("weft.json: routes and output must be different directories")
	}
	if !token.IsIdentifier(name) || name == "main" || strings.HasPrefix(name, "_") || name == "vendor" {
		return "", errors.New("weft.json: routes must name a Go package in a direct child directory")
	}
	root := filepath.Join(dir, name)
	info, err := os.Lstat(root)
	if setting == "" && (errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir()) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("routes root %s must be a directory", root)
	}
	return root, nil
}

func configuredRoutes(dir string) (string, error) {
	var cfg struct {
		Routes string `json:"routes"`
		Output string `json:"output"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "weft.json"))
	if err == nil {
		err = json.Unmarshal(data, &cfg)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", filepath.Join(dir, "weft.json"), err)
	}
	return ResolveRoutes(dir, cfg.Routes, cfg.Output)
}

func configuredNavigation(root string) (bool, error) {
	var cfg struct {
		Navigation bool `json:"navigation"`
	}
	path := filepath.Join(filepath.Dir(root), "weft.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return cfg.Navigation, nil
}

// A direct invocation on a route subdirectory regenerates its owning package.
func owningRoutes(dir string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", nil // The directory walker reports invalid inputs.
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for child := absolute; ; {
		parent := filepath.Dir(child)
		if child == parent {
			return "", nil
		}
		// A project may itself be in a directory called app, as in a container
		// that builds in /app. It is not the routes of whatever contains it.
		for _, name := range []string{"weft.json", "go.mod"} {
			if _, err := os.Stat(filepath.Join(child, name)); err == nil {
				return "", nil
			}
		}
		root, _ := configuredRoutes(parent)
		if root == child {
			rel, err := filepath.Rel(absolute, root)
			if err != nil {
				return "", err
			}
			return filepath.Join(dir, rel), nil
		}
		child = parent
	}
}

func readRouteTree(root string) (routeTree, []Diagnostic, error) {
	tree := routeTree{root: &routeNode{files: make(map[routeKind]*routeSource)}}
	var diags []Diagnostic
	var visit func(string, *routeNode, bool) error
	visit = func(dir string, node *routeNode, invalidGoPath bool) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			path := filepath.Join(dir, name)
			if entry.IsDir() {
				if strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
					continue
				}
				segments, diagnostic := extendRoute(node.segments, name, path)
				if diagnostic != nil {
					diags = append(diags, *diagnostic)
					continue
				}
				child := &routeNode{parent: node, segments: segments, files: make(map[routeKind]*routeSource)}
				if err := visit(path, child, invalidGoPath || strings.ContainsAny(name, "[]()")); err != nil {
					return err
				}
				continue
			}
			if invalidGoPath && strings.HasSuffix(name, ".go") {
				diags = append(diags, routeDiagnostic(path, routeGoError,
					"Go import paths cannot contain brackets or parentheses; move .go files to the routes root package"))
			}
			if !entry.Type().IsRegular() {
				continue
			}
			kind := routeKind(strings.TrimSuffix(name, ".weft"))
			if name != string(kind)+".weft" || kind != pageRoute && kind != handlerRoute && kind != layoutRoute && kind != missingRoute && kind != errorRoute {
				if strings.HasSuffix(name, ".weft") && !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, ".") {
					diags = append(diags, routeDiagnostic(path, routeComponentError,
						"%s is not a page, route, layout, not-found or error file; move its components to a package outside the routes directory, such as components", name))
				}
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			digest := sha256.Sum256([]byte(rel))
			src := &routeSource{path: path, rel: rel, id: fmt.Sprintf("%x", digest[:8]), kind: kind, node: node}
			node.files[kind] = src
			tree.sources = append(tree.sources, src)
			if kind == pageRoute || kind == handlerRoute {
				tree.pages = append(tree.pages, src)
			}
		}
		return nil
	}
	err := visit(root, tree.root, false)
	if err != nil || len(diags) != 0 {
		return tree, diags, err
	}
	diags = checkRouteConflicts(tree.pages)
	return tree, diags, nil
}

func extendRoute(parent []routeSegment, name, path string) ([]routeSegment, *Diagnostic) {
	bad := func(code, message string, args ...any) ([]routeSegment, *Diagnostic) {
		d := routeDiagnostic(path, code, message, args...)
		return nil, &d
	}
	if len(name) >= 2 && name[0] == '(' && name[len(name)-1] == ')' {
		if staticSegment.MatchString(name[1 : len(name)-1]) {
			return parent, nil
		}
		return bad(routeSegmentError, "invalid route group %q", name)
	}
	if len(parent) != 0 && parent[len(parent)-1].multi {
		return bad(routeSegmentError, "catch-all must be the final URL segment")
	}
	var segment routeSegment
	switch {
	case len(name) >= 2 && name[0] == '[' && name[len(name)-1] == ']':
		segment.param, segment.multi = strings.CutPrefix(name[1:len(name)-1], "...")
		if !paramSegment.MatchString(segment.param) {
			return bad(routeSegmentError, "invalid parameter %q; use lower-case ASCII words separated by underscores", segment.param)
		}
		segment.field = routeField(segment.param)
		for _, prev := range parent {
			if prev.param == segment.param {
				return bad(routeParamError, "parameter %q appears twice in this path", segment.param)
			}
			if prev.field == segment.field {
				return bad(routeParamError, "parameters %q and %q both generate field %s", prev.param, segment.param, segment.field)
			}
		}
	case staticSegment.MatchString(name):
		segment.literal = name
	default:
		return bad(routeSegmentError, "invalid route segment %q", name)
	}
	return append(slices.Clone(parent), segment), nil
}

func routeField(name string) string {
	var field strings.Builder
	for word := range strings.SplitSeq(name, "_") {
		switch word {
		case "id", "url", "ip":
			field.WriteString(strings.ToUpper(word))
		default:
			field.WriteString(strings.ToUpper(word[:1]))
			field.WriteString(word[1:])
		}
	}
	return field.String()
}

func routePattern(segments []routeSegment) string {
	if len(segments) == 0 {
		return "/{$}"
	}
	var pattern strings.Builder
	for _, s := range segments {
		pattern.WriteByte('/')
		if s.literal != "" {
			pattern.WriteString(s.literal)
		} else {
			pattern.WriteByte('{')
			pattern.WriteString(s.param)
			if s.multi {
				pattern.WriteString("...")
			}
			pattern.WriteByte('}')
		}
	}
	return pattern.String()
}

func checkRouteConflicts(pages []*routeSource) []Diagnostic {
	mux := http.NewServeMux()
	prev := make(map[string]string)
	var diags []Diagnostic
	links := make(map[string]string)
	for _, page := range pages {
		pattern := routePattern(page.node.segments)
		if old, exists := prev[pattern]; exists {
			diags = append(diags, routeDiagnostic(page.path, routeConflictError, "duplicate route %s (also %s)", pattern, old))
			continue
		}
		method := pathMethod(page.node.segments)
		if old, exists := links[method]; exists {
			diags = append(diags, routeDiagnostic(page.path, routeConflictError,
				"routes %s and %s would both generate the typed link Path.%s; rename a segment or parameter", old, pattern, method))
			continue
		}
		links[method] = pattern
		if problem := registerPattern(mux, pattern); problem != "" {
			match := muxConflict.FindStringSubmatch(problem)
			if len(match) > 1 {
				diags = append(diags, routeDiagnostic(page.path, routeConflictError,
					"route %s conflicts with %s (from %s)", pattern, match[1], prev[match[1]]))
			} else {
				diags = append(diags, routeDiagnostic(page.path, routeConflictError, "%s", problem))
			}
			continue
		}
		prev[pattern] = page.path
	}
	return diags
}

func registerPattern(mux *http.ServeMux, pattern string) (problem string) {
	defer func() {
		if p := recover(); p != nil {
			problem = fmt.Sprint(p)
		}
	}()
	mux.Handle(pattern, http.NotFoundHandler())
	return ""
}

// RoutePage describes the browser code of one page.
type RoutePage struct {
	Path    string   // the URL with parameters as in the folder names: /notes/[id]
	Entries []string // of its layouts and the page itself
	Late    bool     // it can stream late sections
	Live    bool     // it has live blocks
	Rows    bool     // it has rows of a form that the browser adds and removes
	Calc    bool     // it has outputs with weft:calc
	Style   bool     // it has style:--name={...}
}

func (t routeTree) routePages() []RoutePage {
	var pages []RoutePage
	for _, src := range t.pages {
		if src.kind != pageRoute {
			continue
		}
		page := RoutePage{Path: routePath(src.node.segments)}
		add := func(src *routeSource) {
			if src != nil {
				page.Late = page.Late || src.late
				page.Live = page.Live || src.live
				page.Rows = page.Rows || src.rows
				page.Calc = page.Calc || src.calc
				page.Style = page.Style || src.style
				if src.entry != "" {
					page.Entries = append(page.Entries, src.entry)
				}
			}
		}
		add(src)
		for node := src.node; node != nil; node = node.parent {
			add(node.files[layoutRoute])
		}
		slices.Reverse(page.Entries)
		pages = append(pages, page)
	}
	return pages
}

func routePath(segments []routeSegment) string {
	if len(segments) == 0 {
		return "/"
	}
	var path strings.Builder
	for _, s := range segments {
		switch {
		case s.multi:
			path.WriteString("/[..." + s.param + "]")
		case s.param != "":
			path.WriteString("/[" + s.param + "]")
		default:
			path.WriteString("/" + s.literal)
		}
	}
	return path.String()
}

// RouteEntries returns generated browser entries after generation succeeds.
func RouteEntries(root string) (map[string]string, error) {
	entries := make(map[string]string)
	if root == "" {
		return entries, nil
	}
	tree, diags, err := readRouteTree(root)
	if err != nil {
		return nil, err
	}
	if len(diags) != 0 {
		return nil, errors.New(diags[0].String())
	}
	for _, src := range tree.sources {
		for _, file := range []string{src.clientFile(), src.entryFile()} {
			owned, err := hasHeader(file, routeHeader)
			if err != nil {
				return nil, err
			}
			if owned {
				entries[src.entryName()] = file
			}
		}
	}
	if len(entries) != 0 {
		entries[route.StartEntry] = filepath.Join(root, routeJSFile)
	}
	navFile := filepath.Join(root, routeNavJSFile)
	ownedNav, err := hasHeader(navFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedNav {
		entries[route.NavEntry] = navFile
	}
	lateFile := filepath.Join(root, routeLateJSFile)
	ownedLate, err := hasHeader(lateFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedLate {
		entries[route.LateEntry] = lateFile
	}
	liveFile := filepath.Join(root, routeLiveJSFile)
	ownedLive, err := hasHeader(liveFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedLive {
		entries[route.LiveEntry] = liveFile
	}
	rowsFile := filepath.Join(root, routeRowsJSFile)
	ownedRows, err := hasHeader(rowsFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedRows {
		entries[route.RowsEntry] = rowsFile
	}
	calcFile := filepath.Join(root, routeCalcJSFile)
	ownedCalc, err := hasHeader(calcFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedCalc {
		entries[route.CalcEntry] = calcFile
	}
	styleFile := filepath.Join(root, routeStyleJSFile)
	ownedStyle, err := hasHeader(styleFile, routeHeader)
	if err != nil {
		return nil, err
	}
	if ownedStyle {
		entries[route.StyleEntry] = styleFile
	}
	return entries, nil
}

// StaticRoutes maps the URL of each page and route.weft file without parameters to
// its source.
func StaticRoutes(root string) (map[string]string, error) {
	pages := make(map[string]string)
	if root == "" {
		return pages, nil
	}
	tree, _, err := readRouteTree(root)
	if err != nil {
		return nil, err
	}
	for _, page := range tree.pages {
		if pattern := routePattern(page.node.segments); !strings.Contains(pattern, "{") {
			pages[pattern] = page.path
		}
	}
	return pages, nil
}
