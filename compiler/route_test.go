package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	basicRoute   = "package app\ncomponent Page() { <p>Page</p> }\n"
	basicHandler = "package app\nimport \"net/http\"\nfunc GET(w http.ResponseWriter, r *http.Request, p Params) error { return nil }\n"
)

func routeFile(t *testing.T, root, rel, contents string) string {
	t.Helper()
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, name, []byte(contents))
	return name
}

func TestRouteTree(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"page.weft", "(site)/about/page.weft", "notes/new/page.weft", "notes/[user_id]/page.weft",
		"notes/[user_id]/docs/[...slug]/(public)/page.weft", "_private/[bad-arg]/page.weft",
		".hidden/page.weft", "node_modules/page.weft",
	} {
		routeFile(t, root, rel, basicRoute)
	}
	tree, diags, err := readRouteTree(root)
	if err != nil || len(diags) > 0 {
		t.Fatalf("read routes: %v, %v", err, diags)
	}
	want := map[string][2]string{
		"page.weft":                 {"/{$}", "Root"},
		"(site)/about/page.weft":    {"/about", "About"},
		"notes/new/page.weft":       {"/notes/new", "NotesNew"},
		"notes/[user_id]/page.weft": {"/notes/{user_id}", "NotesByUserID"},
		"notes/[user_id]/docs/[...slug]/(public)/page.weft": {"/notes/{user_id}/docs/{slug...}", "NotesByUserIDDocsBySlugParts"},
	}
	got := make(map[string][2]string)
	for _, src := range tree.pages {
		got[src.rel] = [2]string{routePattern(src.node.segments), pathMethod(src.node.segments)}
		if strings.Contains(src.rel, "[user_id]") && src.node.segments[1].field != "UserID" {
			t.Errorf("unexpected parameter field: %+v", src.node.segments[1])
		}
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRouteDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, code, file, text string
		line                   int
		files                  map[string]string
	}{
		{"invalid segment", routeSegmentError, "[bad-id]", "invalid parameter", 1, map[string]string{"[bad-id]/page.weft": basicRoute}},
		{"invalid group", routeSegmentError, "(bad group)", "invalid route group", 1, map[string]string{"(bad group)/page.weft": basicRoute}},
		{"not terminal", routeSegmentError, "extra", "final URL segment", 1, map[string]string{"[...slug]/extra/page.weft": basicRoute}},
		{"duplicate param", routeParamError, "[id]", "twice", 1, map[string]string{"[id]/child/[id]/page.weft": basicRoute}},
		{"duplicate field", routeParamError, "[i_d]", "both generate field ID", 1, map[string]string{"[id]/child/[i_d]/page.weft": basicRoute}},
		{"bracket Go", routeGoError, "helper.go", "Go import paths", 1, map[string]string{"docs/[id]/helper.go": "package app"}},
		{"group Go", routeGoError, "helper.go", "Go import paths", 1, map[string]string{"(group)/nested/helper.go": "package app"}},
		{"unexpected component", routeComponentError, "page.weft", "declare component Page", 1, map[string]string{"page.weft": "package app\ncomponent Content() { <p>Content</p> }\n"}},
		{"stray component file", routeComponentError, "card.weft", "such as components", 1, map[string]string{"page.weft": basicRoute, "card.weft": "package app\ncomponent Card() { <p>x</p> }\n"}},
		{"bad loader", routeLoaderError, "page.weft", "func load(r *http.Request, p Params) (Data, error)", 4,
			map[string]string{"page.weft": "package app\nimport \"net/http\"\ntype Data struct{}\nfunc load(r http.Request, p Params) Data { return Data{} }\ncomponent Page() { <p>Page</p> }\n"}},
		{"bad loader import", routeLoaderError, "page.weft", "func load(", 4,
			map[string]string{"page.weft": "package app\nimport http \"net/url\"\ntype Data struct{}\nfunc load(r *http.Request, p Params) (Data, error) { return Data{}, nil }\ncomponent Page() { <p>Page</p> }\n"}},
		{"duplicate url", routeConflictError, "page.weft", "duplicate route", 1, map[string]string{"(group)/same/page.weft": basicRoute, "same/page.weft": basicRoute}},
		{"same wildcard", routeConflictError, "page.weft", "conflicts with", 1, map[string]string{"[id]/page.weft": basicRoute, "[name]/page.weft": basicRoute}},
		{"ambiguous overlap", routeConflictError, "page.weft", "conflicts with", 1, map[string]string{"[x]/fixed/page.weft": basicRoute, "fixed/[y]/page.weft": basicRoute}},
		{"page and route", routeConflictError, "route.weft", "duplicate route /same", 1, map[string]string{"same/page.weft": basicRoute, "same/route.weft": basicHandler}},
		{"ambiguous route", routeConflictError, "route.weft", "conflicts with", 1, map[string]string{"[id]/page.weft": basicRoute, "[name]/route.weft": basicHandler}},
		{"route without functions", routeComponentError, "route.weft", "func GET(w http.ResponseWriter, r *http.Request, p Params) error", 1, map[string]string{"route.weft": "package app\nfunc Get() {}\n"}},
		{"bad handler", routeLoaderError, "route.weft", "expected func POST(w http.ResponseWriter, r *http.Request, p Params) error", 3,
			map[string]string{"route.weft": "package app\nimport \"net/http\"\nfunc POST(w http.ResponseWriter, r *http.Request) {}\n"}},
		{"route with loader", routeLoaderError, "route.weft", "has no page that uses load", 4,
			map[string]string{"route.weft": basicHandler + "func load() {}\n"}},
		{"route with island", routeComponentError, "route.weft", "move Counter to a package", 4,
			map[string]string{"route.weft": basicHandler + "island component Counter() { <p>x</p> }\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tc.files {
				routeFile(t, dir, "app/"+name, contents)
			}
			var stderr bytes.Buffer
			if status := RunGen([]string{"-json", dir}, &stderr); status != 1 {
				t.Fatalf("gen status %d: %s", status, &stderr)
			}
			var d Diagnostic
			if err := json.NewDecoder(&stderr).Decode(&d); err != nil {
				t.Fatal(err)
			}
			if d.Code != tc.code || !strings.HasSuffix(d.File, tc.file) || d.Line != tc.line || !strings.Contains(d.Message, tc.text) {
				t.Fatalf("got %+v", d)
			}
			if _, err := os.Stat(filepath.Join(dir, "app", routeGoFile)); !os.IsNotExist(err) {
				t.Fatalf("generated routes from invalid input: %v", err)
			}
		})
	}
}

func TestGeneratedRoutes(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "weft.json", `{"routes":"views"}`)
	routeFile(t, dir, "views/shared.go", "package app\nconst Prefix = \"shared \"")
	routeFile(t, dir, "views/layout.weft", `package app
import "github.com/weftwood/weftwood/render"
component Layout(head render.Children) {
	<html lang="en"><head>{head}</head><body id="root">{children}</body></html>
}
`)
	routeFile(t, dir, "views/layouts/[user_id]/layout.weft", `package app
import "net/http"
type Data struct{ Title string }
func load(r *http.Request, p Params) (Data, error) {
	return Data{Title: Prefix + p.UserID}, nil
}
component Layout(data Data, params Params) {
	<section data-user={params.UserID}><b>{data.Title}</b>{children}</section>
}
`)
	routeFile(t, dir, "views/layouts/[user_id]/not-found.weft", `package app
component NotFound(params Params) { <h1>Missing {params.UserID}</h1> }
`)
	routeFile(t, dir, "views/layouts/[user_id]/error.weft", `package app
component Error(params Params) { <h1>Error for {params.UserID}</h1> }
`)
	routeFile(t, dir, "views/(public)/layouts/[user_id]/static/page.weft", basicRoute)
	routeFile(t, dir, "views/layouts/[user_id]/items/[id]/layout.weft", `package app
component Layout(params Params) { <article data-item={params.ID}>{children}</article> }
`)
	routeFile(t, dir, "views/layouts/[user_id]/items/[id]/page.weft", `package app

import (
	h "net/http"
	"github.com/weftwood/weftwood/route"
)

type Data struct{ Layout, Params string; Divisor int }
func load(r *h.Request, p Params) (Data, error) {
	switch p.ID {
	case "missing":
		return Data{}, route.NotFound()
	case "old":
		return Data{}, route.Redirect(Path.Root(), h.StatusSeeOther)
	case "bad":
		return Data{Divisor: 0}, nil
	}
	local := func(Params string) string { return Params }
	return Data{Layout: local(p.UserID), Params: r.PathValue("id"), Divisor: 1}, nil
}
func metadata(p Params, data Data) route.Metadata {
	return route.Metadata{Title: "<" + p.ID + ">", Meta: map[string]string{"description": data.Layout}}
}
component Page(data Data, params Params) {
	<p>{data.Layout}|{data.Params}|{params.ID}|{10 / data.Divisor}</p>
}
`)
	routeFile(t, dir, "views/page.weft", basicRoute)
	// Parameters named after Go keywords and predeclared identifiers must
	// still produce compilable path builders.
	routeFile(t, dir, "views/kw/[type]/[...string]/page.weft", basicRoute)
	routeFile(t, dir, "views/docs/[...rest]/page.weft", `package app
import "strings"
component Page(params Params) { <p>{strings.Join(params.Rest, "|")}</p> }
`)
	var stderr bytes.Buffer
	run := func(dir string, args ...string) {
		t.Helper()
		stderr.Reset()
		if status := RunGen(append(args, dir), &stderr); status != 0 {
			t.Fatalf("gen status %d: %s", status, &stderr)
		}
	}
	run(dir)
	run(dir, "-check")
	run(filepath.Join(dir, "views"), "-check")
	run(filepath.Join(dir, "views", "docs", "[...rest]"), "-check")

	if matches, err := filepath.Glob(filepath.Join(dir, "views", "route_*_weft.go")); err != nil || len(matches) != 10 {
		t.Fatalf("generated Go files at routes root: %v, %v", matches, err)
	}
	copyDir := t.TempDir()
	if err := os.CopyFS(copyDir, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	run(copyDir, "-check")

	routeFile(t, dir, "views/http_test.go", `package app
import (
	"net/http/httptest"
	"strings"
	"testing"
	"github.com/weftwood/weftwood/route"
)

func TestGenerated(t *testing.T) {
	const user = "a b/%☃"
	const dynamic = "/layouts/a%20b%2F%25%E2%98%83/items/"
	wantLink := dynamic + "%2E%2E"
	if p := Path.LayoutsByUserIDItemsByID(user, ".."); p != wantLink {
		t.Fatalf("path %q, want %q", p, wantLink)
	}
	if p := Path.DocsByRestParts("a b", "a/b", "%", "☃", ".", ".."); p != "/docs/a%20b/a%2Fb/%25/%E2%98%83/%2E/%2E%2E" {
		t.Fatal(p)
	}
	if Path.DocsByRestParts() != "" || Path.DocsByRestParts("a", "") != "" || Path.LayoutsByUserIDItemsByID("", "x") != "" {
		t.Fatal("empty link segment accepted")
	}
	for _, tc := range []struct {
		path string
		status int
		want []string
		reject string
	}{
		{wantLink, 200, []string{"<body id=", "<section data-user=", "<b>shared a b/%☃</b>", "<article data-item=", "<p>a b/%☃|..|..|10</p>", "<title>&lt;..&gt;</title>"}, ""},
		{dynamic+"missing", 404, []string{"<h1>Missing a b/%☃</h1>", "data-user"}, "data-item"},
		{dynamic+"bad", 500, []string{"<h1>Error for a b/%☃</h1>", "data-user"}, "data-item"},
		{dynamic+"old", 303, nil, "data-item"},
		{Path.DocsByRestParts("a/b", "%", ".."), 200, []string{"<p>a/b|%|..</p>"}, ""},
	} {
		w := httptest.NewRecorder()
		Routes(route.Options{}).ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != tc.status { t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body) }
		for _, want := range tc.want { if !strings.Contains(w.Body.String(), want) { t.Errorf("missing %q in %s", want, w.Body) } }
		if tc.reject != "" && strings.Contains(w.Body.String(), tc.reject) { t.Errorf("unexpected %q in %s", tc.reject, w.Body) }
	}
}
`)
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Fatalf("generated package: %v\n%s", err, out)
	}

	views := filepath.Join(dir, "views")
	nested := filepath.Join(views, "docs", "[...rest]")
	if err := os.Rename(nested, filepath.Join(views, "docs", "[...slug]")); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(views, "docs", "[...slug]", "page.weft")
	write(t, renamed, bytes.ReplaceAll(read(t, renamed), []byte("params.Rest"), []byte("params.Slug")))
	stderr.Reset()
	if status := RunGen([]string{"-check", dir}, &stderr); status != 1 || !strings.Contains(stderr.String(), "orphaned route output") {
		t.Fatalf("expected stale and orphaned routes: %s", &stderr)
	}
	run(dir)
	run(dir, "-check")
	entries, err := os.ReadDir(filepath.Dir(renamed))
	if err != nil || len(entries) != 1 {
		t.Fatalf("bracket dir should contain no Go: %v, %v", entries, err)
	}
	if out, err := goCommand(t, dir, "test", "./..."); err == nil || !strings.Contains(out, "Path.DocsByRestParts undefined") {
		t.Fatalf("the old typed link should fail compilation: %v\n%s", err, out)
	}
}

func TestGeneratedHandlers(t *testing.T) {
	dir := tempModule(t)
	routeFile(t, dir, "app/keys.go", `package app
import "github.com/weftwood/weftwood/route"
var user = route.NewKey[string]()
`)
	routeFile(t, dir, "app/(private)/layout.weft", `package app
import (
	"net/http"
	"github.com/weftwood/weftwood/route"
)
type Data struct{}
func load(r *http.Request, _ Params) (Data, error) {
	name := r.Header.Get("User")
	if name == "" {
		return Data{}, route.Redirect(Path.Root(), http.StatusSeeOther)
	}
	user.Set(r, name)
	return Data{}, nil
}
component Layout() { <main>{children}</main> }
`)
	routeFile(t, dir, "app/(private)/not-found.weft", "package app\ncomponent NotFound() { <h1>No such file</h1> }\n")
	routeFile(t, dir, "app/page.weft", `package app
component Page() { <a href={Path.FilesByIDReportCsv("a b")} download>Report</a> }
`)
	// Data and helpers with common names stay apart from those of other files.
	routeFile(t, dir, "app/(private)/files/[id]/report.csv/route.weft", `package app
import (
	"encoding/csv"
	"net/http"
	"github.com/weftwood/weftwood/route"
)
type Data struct{ Rows [][]string }
func GET(w http.ResponseWriter, r *http.Request, p Params) error {
	if p.ID == "none" {
		return route.NotFound()
	}
	name, _ := user.Get(r)
	data := Data{Rows: [][]string{{"id", "user"}, {p.ID, name}}}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	return csv.NewWriter(w).WriteAll(data.Rows)
}
`)
	routeFile(t, dir, "app/hooks/[...rest]/route.weft", `package app
import (
	"net/http"
	"strings"
	"github.com/weftwood/weftwood/route"
)
type Data struct{ Name string }
func POST(w http.ResponseWriter, r *http.Request, params Params) error {
	var data Data
	if err := route.ReadJSON(r, &data); err != nil {
		return err
	}
	return route.JSON(w, http.StatusCreated, map[string]string{"POST": data.Name + strings.Join(params.Rest, "|")})
}
func DELETE(w http.ResponseWriter, _ *http.Request, _ Params) error { return nil }
func PUT(w http.ResponseWriter, _ *http.Request, _ Params) error {
	return Fragment(w, FragmentProps{name: "<x>"}, nil)
}
component Fragment(name string) { <b>{name}</b> }
`)
	routeFile(t, dir, "app/http_test.go", `package app
import (
	"net/http/httptest"
	"strings"
	"testing"
	"github.com/weftwood/weftwood/route"
)

func TestGenerated(t *testing.T) {
	report := Path.FilesByIDReportCsv("a b")
	if report != "/files/a%20b/report.csv" { t.Fatal(report) }
	for _, tc := range []struct{ method, path, user, accept, body string; status int; want string }{
		{"GET", report, "Ada", "", "", 200, "id,user\na b,Ada\n"},
		{"GET", report, "", "", "", 303, ""},
		{"GET", Path.FilesByIDReportCsv("none"), "Ada", "text/html", "", 404, "<h1>No such file</h1>"},
		{"GET", Path.FilesByIDReportCsv("none"), "Ada", "", "", 404, "Not Found"},
		{"POST", report, "Ada", "", "", 405, ""},
		{"POST", Path.HooksByRestParts("x", "y/z"), "", "", "{\"name\":\"n\"}", 201, "{\"POST\":\"nx|y/z\"}"},
		{"DELETE", "/hooks/x", "", "", "", 204, ""},
		{"PUT", "/hooks/x", "", "", "", 200, "<b>&lt;x&gt;</b>"},
		{"GET", "/hooks/x", "", "", "", 405, ""},
		{"GET", "/", "", "", "", 200, "href=\"" + report + "\""},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("User", tc.user)
		r.Header.Set("Accept", tc.accept)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		Routes(route.Options{}).ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s %s: %d %q, want %d %q", tc.method, tc.path, w.Code, w.Body, tc.status, tc.want)
		}
	}
}
`)
	var stderr bytes.Buffer
	for _, args := range [][]string{{dir}, {"-check", dir}} {
		if status := RunGen(args, &stderr); status != 0 {
			t.Fatalf("gen %v: %s", args, &stderr)
		}
	}
	if out, err := goCommand(t, dir, "test", "./..."); err != nil {
		t.Fatalf("generated package: %v\n%s", err, out)
	}
	if out, err := goCommand(t, dir, "vet", "./..."); err != nil {
		t.Errorf("vet: %v\n%s", err, out)
	}

	// The size of the pages does not list files without a page, but a public
	// file must not take their URL.
	tree, _, err := readRouteTree(filepath.Join(dir, "app"))
	if err != nil || len(tree.routePages()) != 1 || tree.routePages()[0].Path != "/" {
		t.Errorf("pages %v, %v", tree.routePages(), err)
	}
}

func TestTypedLinkNames(t *testing.T) {
	segments := func(parts ...string) []routeSegment {
		var out []routeSegment
		for _, part := range parts {
			var d *Diagnostic
			out, d = extendRoute(out, part, part)
			if d != nil {
				t.Fatal(d)
			}
		}
		return out
	}
	for _, c := range []struct {
		parts []string
		want  string
	}{
		{nil, "Root"},
		{[]string{"sign-in"}, "SignIn"},
		{[]string{"api_v2", "users"}, "APIV2Users"},
		{[]string{"2fa"}, "X2fa"},
		{[]string{"notes", "[id]"}, "NotesByID"},
		{[]string{"users", "[user_id]", "posts", "[post_id]"}, "UsersByUserIDPostsByPostID"},
		{[]string{"docs", "[...slug]"}, "DocsBySlugParts"},
	} {
		if got := pathMethod(segments(c.parts...)); got != c.want {
			t.Errorf("pathMethod(%v) = %q, want %q", c.parts, got, c.want)
		}
	}

	// Readable names can collide; generation must report it, not emit
	// duplicate methods.
	for _, pair := range [][2][]string{
		{{"notes", "[...id]"}, {"notes", "[id_parts]"}},
		{{"sign-in"}, {"sign_in"}},
		{{"root"}, nil},
	} {
		pages := []*routeSource{
			{path: "a/page.weft", node: &routeNode{segments: segments(pair[0]...)}},
			{path: "b/page.weft", node: &routeNode{segments: segments(pair[1]...)}},
		}
		diags := checkRouteConflicts(pages)
		if len(diags) != 1 || !strings.Contains(diags[0].Message, "typed link Path.") {
			t.Errorf("%v vs %v: diagnostics %v, want one typed-link collision", pair[0], pair[1], diags)
		}
	}
}

func TestPathArgName(t *testing.T) {
	for param, want := range map[string]string{
		"id": "id", "slug": "slug", "user_id": "userID", "post_url": "postURL",
		"type": "typeArg", "string": "stringArg", "len": "lenArg", "tail": "tailArg",
	} {
		if got := pathArgName(param); got != want {
			t.Errorf("pathArgName(%q) = %q, want %q", param, got, want)
		}
	}
}
