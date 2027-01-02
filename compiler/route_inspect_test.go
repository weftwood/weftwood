package compiler

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		entries = append(entries, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(entries)
	return entries
}

func TestInspectRoutesNoRoutes(t *testing.T) {
	routes, diags, err := InspectRoutes(t.TempDir())
	if err != nil || routes != nil || diags != nil {
		t.Fatalf("got %v, %v, %v; want nil, nil, nil", routes, diags, err)
	}
}

func TestInspectRoutesMissingDir(t *testing.T) {
	routes, diags, err := InspectRoutes(filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got err %v; want os.ErrNotExist", err)
	}
	if routes != nil || diags != nil {
		t.Fatalf("got routes %v, diags %v; want nil, nil", routes, diags)
	}
}

func TestInspectRoutesNotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	routes, diags, err := InspectRoutes(file)
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("got err %v; want it to mention \"is not a directory\"", err)
	}
	if routes != nil || diags != nil {
		t.Fatalf("got routes %v, diags %v; want nil, nil", routes, diags)
	}
}

func TestInspectRoutes(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "weft.json"), []byte(`{"routes":"web"}`))
	routeFile(t, dir, "web/layout.weft", "package web\ncomponent Layout() { <main>{children}</main> }\n")
	routeFile(t, dir, "web/page.weft", "package web\ncomponent Page() { <p>Page</p> }\n")
	routeFile(t, dir, "web/(auth)/layout.weft", `package web
import "net/http"

type Data struct{}

func load(r *http.Request, p Params) (Data, error) { return Data{}, nil }

component Layout() { <main>{children}</main> }
`)
	routeFile(t, dir, "web/(auth)/notes/[id]/page.weft", `package web
import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct{}
type Query struct{ Page int }
type Form struct{ Note string }
type DeleteForm struct{ Confirm bool `+"`"+`required:"true"`+"`"+` }

func load(r *http.Request, p Params, q Query) (Data, error) { return Data{}, nil }
func action(r *http.Request, p Params, f Form, e *route.FormErrors) error { return nil }
func actionDelete(r *http.Request, p Params, f DeleteForm, e *route.FormErrors) error { return nil }

component Page(params Params, query Query, form FormState, deleteForm DeleteFormState) {
	<form method="post" action={form.URL}>
		<input weft:field={form.Fields.Note}>
		<p>{form.Error}</p>
	</form>
	<form action={deleteForm.URL} method="post"><input weft:field={deleteForm.Fields.Confirm}></form>
}
`)
	routeFile(t, dir, "web/files/[...rest]/route.weft", `package web
import "net/http"

func GET(w http.ResponseWriter, r *http.Request, p Params) error { return nil }
func POST(w http.ResponseWriter, r *http.Request, p Params) error { return nil }
`)

	before := dirEntries(t, dir)
	routes, diags, err := InspectRoutes(dir)
	if err != nil || len(diags) != 0 {
		t.Fatalf("got %v, %v, %v; want no error and no diagnostics", routes, diags, err)
	}
	if after := dirEntries(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("InspectRoutes changed the directory:\nbefore %v\nafter %v", before, after)
	}

	want := []RouteInfo{
		{
			Path: "/", Pattern: "/{$}", Kind: "page", File: "page.weft",
			Methods: []string{"GET", "HEAD"},
			Layouts: []RouteLayout{{File: "layout.weft"}},
		},
		{
			Path: "/files/[...rest]", Pattern: "/files/{rest...}", Kind: "route", File: "files/[...rest]/route.weft",
			Methods: []string{"GET", "HEAD", "POST"}, Params: []string{"rest"},
			Layouts: []RouteLayout{{File: "layout.weft"}},
		},
		{
			Path: "/notes/[id]", Pattern: "/notes/{id}", Kind: "page", File: "(auth)/notes/[id]/page.weft",
			Methods: []string{"GET", "HEAD", "POST"},
			Actions: []string{"default", "delete"},
			Params:  []string{"id"},
			Query:   true, Load: true,
			Layouts: []RouteLayout{{File: "layout.weft"}, {File: "(auth)/layout.weft", Load: true}},
		},
	}
	if !reflect.DeepEqual(routes, want) {
		got, _ := marshalJSON(routes)
		expected, _ := marshalJSON(want)
		t.Fatalf("routes differ\ngot  %s\nwant %s", got, expected)
	}
}

func marshalJSON(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", " ")
	return string(data), err
}

func TestInspectRoutesBrokenFile(t *testing.T) {
	dir := t.TempDir()
	routeFile(t, dir, "app/page.weft", "package app\ncomponent Wrong() { <p>Wrong</p> }\n")
	routes, diags, err := InspectRoutes(dir)
	if err != nil {
		t.Fatal(err)
	}
	if routes != nil {
		t.Errorf("got routes %v from a broken route tree; want nil", routes)
	}
	if len(diags) == 0 {
		t.Fatal("got no diagnostics from a broken route file")
	}
	if !slices.ContainsFunc(diags, func(d Diagnostic) bool { return d.Code == routeComponentError }) {
		t.Errorf("got diagnostics %v; want a %s", diags, routeComponentError)
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeGoFile)); !os.IsNotExist(err) {
		t.Fatalf("InspectRoutes generated a file: %v", err)
	}
}
