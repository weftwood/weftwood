package lsp

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRenameFormRowField(t *testing.T) {
	// With explicit name tag, renaming Line.Name updates Line, row.Name, line.Name, and FormFieldNames().Lines.Row(i).Name.
	p := newProject(t, `
-- app/page.weft --
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	«Name» string `+"`name:\"name\" required:\"true\"`"+`
	Qty  int
}

type Form struct {
	Lines []Line `+"`minrows:\"1\"`"+`
}

func (f Form) Validate(errs *route.FormErrors) {
	for i, line := range f.Lines {
		if line.«Name» == "bad" {
			errs.SetField(FormFieldNames().Lines.Row(i).«Name», "nope")
		}
	}
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		for _, row := range form.Fields.Lines.Rows {
			<input weft:field={row.«Name»}>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
		<button type="submit">Save</button>
	</form>
}
`)
	p.check("Title")
}

func TestRenameFormRowFieldRefusedWithoutNameTag(t *testing.T) {
	p := newProject(t, `
-- app/page.weft --
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name string
}

type Form struct {
	Lines []Line
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		for _, row := range form.Fields.Lines.Rows {
			<input weft:field={row.Name}>
		}
	</form>
}
`)
	page := filepath.Join(p.root, "app/page.weft")
	offset := strings.Index(p.files[page], "Name string")
	_, msg := p.rename(page, offset, "Title")
	if !strings.Contains(msg, `name:"name"`) {
		t.Fatalf("expected rename refusal mentioning name tag, got %q", msg)
	}
}

func TestCompleteFormRowFields(t *testing.T) {
	p := newProject(t, `
-- app/page.weft --
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name string
	Qty  int
	Paid bool
}

type Form struct {
	Lines []Line `+"`minrows:\"1\"`"+`
}

func (f Form) Validate(errs *route.FormErrors) {
	_ = FormFieldNames().Lines.Row(0).Qty
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		for _, row := range form.Fields.Lines.Rows {
			<input weft:field={row.Name}>
		}
	</form>
}
`)
	page := filepath.Join(p.root, "app/page.weft")
	src := p.files[page]
	p.open(page, src)
	// Trigger a Go type error first so we know exports and go/types have finished loading.
	broken := strings.Replace(src, "FormFieldNames().Lines.Row(0).Qty", "FormFieldNames().Lines.Row(0).Missing", 1)
	p.change(page, broken)
	p.wait(page, func(list []diagnostic) bool {
		return len(list) > 0 && list[0].Source == "go" && strings.Contains(list[0].Message, "Missing")
	})
	p.change(page, src)
	p.wait(page, none)

	checkLabels := func(old, replaced string, want ...string) {
		t.Helper()
		got := p.complete(page, strings.Replace(src, old, replaced, 1))
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Fatalf("completion for %q missing %q in %v", replaced, w, got)
			}
		}
	}

	checkLabels("row.Name", "row.|", "Name", "Qty", "Paid")
	checkLabels("FormFieldNames().Lines.Row(0).Qty", "FormFieldNames().Lines.Row(0).|", "Name", "Qty", "Paid")
	checkLabels("FormFieldNames().Lines.Row(0).Qty", "FormFieldNames().Lines.|", "List", "Row")
}
