package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"text/tabwriter"

	"github.com/weftwood/weftwood/compiler"
)

func writeRouteFile(t *testing.T, root, rel, contents string) {
	t.Helper()
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// routesApp is a temp app with a root layout without a load function, an
// (auth) layout with a load function, a page with default and named actions,
// and a route.weft handler with GET and POST.
func routesApp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeRouteFile(t, dir, "app/layout.weft", "package app\ncomponent Layout() { <main>{children}</main> }\n")
	writeRouteFile(t, dir, "app/page.weft", "package app\ncomponent Page() { <p>Page</p> }\n")
	writeRouteFile(t, dir, "app/(auth)/layout.weft", `package app
import "net/http"

type Data struct{}

func load(r *http.Request, p Params) (Data, error) { return Data{}, nil }

component Layout() { <main>{children}</main> }
`)
	writeRouteFile(t, dir, "app/(auth)/notes/[id]/page.weft", `package app
import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct{}
type Form struct{ Note string }
type DeleteForm struct{ Confirm bool `+"`"+`required:"true"`+"`"+` }

func load(r *http.Request, p Params) (Data, error) { return Data{}, nil }
func action(r *http.Request, p Params, f Form, e *route.FormErrors) error { return nil }
func actionDelete(r *http.Request, p Params, f DeleteForm, e *route.FormErrors) error { return nil }

component Page(params Params, form FormState, deleteForm DeleteFormState) {
	<form method="post" action={form.URL}>
		<input weft:field={form.Fields.Note}>
	</form>
	<form action={deleteForm.URL} method="post"><input weft:field={deleteForm.Fields.Confirm}></form>
}
`)
	writeRouteFile(t, dir, "app/files/[...rest]/route.weft", `package app
import "net/http"

func GET(w http.ResponseWriter, r *http.Request, p Params) error { return nil }
func POST(w http.ResponseWriter, r *http.Request, p Params) error { return nil }
`)
	return dir
}

func wantRoutesTable() string {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	rows := [][5]string{
		{"PATH", "METHODS", "ACTIONS", "LAYOUTS", "FILE"},
		{"/", "GET,HEAD", "-", "layout.weft", "page.weft"},
		{"/files/[...rest]", "GET,HEAD,POST", "-", "layout.weft", "files/[...rest]/route.weft"},
		{"/notes/[id]", "GET,HEAD,POST", "default,delete", "layout.weft -> (auth)/layout.weft(load)", "(auth)/notes/[id]/page.weft"},
	}
	for _, row := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", row[0], row[1], row[2], row[3], row[4])
	}
	if err := w.Flush(); err != nil {
		panic(err)
	}
	return buf.String()
}

func TestRunRoutesTable(t *testing.T) {
	dir := routesApp(t)
	var stdout, stderr bytes.Buffer
	if code := runRoutes([]string{dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d; want 0 (stderr: %s)", code, stderr.String())
	}
	want := wantRoutesTable()
	if stdout.String() != want {
		t.Errorf("table output differs\ngot:\n%s\nwant:\n%s", stdout.String(), want)
	}
	for _, sub := range []string{"(auth)/layout.weft(load)", "default,delete", "GET,HEAD,POST"} {
		if !strings.Contains(stdout.String(), sub) {
			t.Errorf("table output missing %q:\n%s", sub, stdout.String())
		}
	}
}

func TestRunRoutesJSON(t *testing.T) {
	dir := routesApp(t)
	var stdout, stderr bytes.Buffer
	if code := runRoutes([]string{"-json", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d; want 0 (stderr: %s)", code, stderr.String())
	}
	var got []compiler.RouteInfo
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal JSON: %v\n%s", err, stdout.String())
	}
	want := []compiler.RouteInfo{
		{
			Path: "/", Pattern: "/{$}", Kind: "page", File: "page.weft",
			Methods: []string{"GET", "HEAD"},
			Layouts: []compiler.RouteLayout{{File: "layout.weft"}},
		},
		{
			Path: "/files/[...rest]", Pattern: "/files/{rest...}", Kind: "route", File: "files/[...rest]/route.weft",
			Methods: []string{"GET", "HEAD", "POST"}, Params: []string{"rest"},
			Layouts: []compiler.RouteLayout{{File: "layout.weft"}},
		},
		{
			Path: "/notes/[id]", Pattern: "/notes/{id}", Kind: "page", File: "(auth)/notes/[id]/page.weft",
			Methods: []string{"GET", "HEAD", "POST"},
			Actions: []string{"default", "delete"},
			Params:  []string{"id"},
			Load:    true,
			Layouts: []compiler.RouteLayout{{File: "layout.weft"}, {File: "(auth)/layout.weft", Load: true}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("routes differ\ngot  %+v\nwant %+v", got, want)
	}
}

func TestRunRoutesEmptyDir(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := runRoutes([]string{dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("table exit code %d; want 0 (stderr: %s)", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("table output %q; want empty", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runRoutes([]string{"-json", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("json exit code %d; want 0 (stderr: %s)", code, stderr.String())
	}
	if stdout.String() != "[]\n" {
		t.Errorf("json output %q; want \"[]\\n\"", stdout.String())
	}
}

func TestRunRoutesMissingDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, flag := range []string{"", "-json"} {
		var stdout, stderr bytes.Buffer
		args := []string{missing}
		if flag != "" {
			args = []string{flag, missing}
		}
		if code := runRoutes(args, &stdout, &stderr); code != 1 {
			t.Errorf("%q exit code %d; want 1", flag, code)
		}
		if stdout.String() != "" {
			t.Errorf("%q stdout %q; want empty", flag, stdout.String())
		}
		if !strings.HasPrefix(stderr.String(), "weft routes: ") || !strings.Contains(stderr.String(), missing) {
			t.Errorf("%q stderr %q; want it to start with \"weft routes: \" and mention %q", flag, stderr.String(), missing)
		}
	}
}

func TestRunRoutesFileNotDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"", "-json"} {
		var stdout, stderr bytes.Buffer
		args := []string{file}
		if flag != "" {
			args = []string{flag, file}
		}
		if code := runRoutes(args, &stdout, &stderr); code != 1 {
			t.Errorf("%q exit code %d; want 1", flag, code)
		}
		if stdout.String() != "" {
			t.Errorf("%q stdout %q; want empty", flag, stdout.String())
		}
		if !strings.Contains(stderr.String(), "is not a directory") {
			t.Errorf("%q stderr %q; want it to mention \"is not a directory\"", flag, stderr.String())
		}
	}
}

func TestRunRoutesBrokenRoute(t *testing.T) {
	dir := t.TempDir()
	writeRouteFile(t, dir, "app/page.weft", "package app\ncomponent Wrong() { <p>Wrong</p> }\n")
	var stdout, stderr bytes.Buffer
	if code := runRoutes([]string{dir}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code %d; want 1", code)
	}
	if stdout.String() != "" {
		t.Errorf("stdout %q; want empty", stdout.String())
	}
	if strings.TrimSpace(stderr.String()) == "" {
		t.Error("no diagnostic printed to stderr")
	}
}

func TestRunRoutesTooManyArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runRoutes([]string{"a", "b"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code %d; want 2", code)
	}
	if !strings.Contains(stderr.String(), "expected at most one directory") {
		t.Errorf("stderr %q; want it to mention \"expected at most one directory\"", stderr.String())
	}
}

func TestRunRoutesHelp(t *testing.T) {
	for _, arg := range []string{"-h", "-help"} {
		var stdout, stderr bytes.Buffer
		if code := runRoutes([]string{arg}, &stdout, &stderr); code != 0 {
			t.Errorf("%s exit code %d; want 0", arg, code)
		}
		if stderr.String() == "" {
			t.Errorf("%s printed no help to stderr", arg)
		}
	}
}
