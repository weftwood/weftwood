package lsp

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const choiceProject = `
-- app/page.weft --
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	«ID»   int #name:"id"#
	Size string
	Name string
}

type Form struct {
	Ticket string
	Lines  []Line
}

type Data struct{ Sizes []string }

func load(_ *http.Request, _ Params) (Data, error) { return Data{}, nil }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState) {
	<form method="post" action={form.URL}>
		<label><input type="radio" weft:field={form.Fields.Ticket} value="day"> Day</label>
		for i, row := range form.Fields.Lines.Rows {
			<fieldset>
				<legend>{i + 1}</legend>
				<input type="hidden" weft:field={row.«ID»}>
				for _, size := range data.Sizes {
					<label><input type="radio" weft:field={row.Size} value={size}> {size}</label>
				}
				<button weft:remove={row}>Remove {i + 1}</button>
			</fieldset>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`

func TestChoicesInEditor(t *testing.T) {
	newProject(t, strings.ReplaceAll(choiceProject, "#", "`")).check("Number")

	plain := strings.NewReplacer("«", "", "»", "", "#", "`").Replace(choiceProject)
	for _, test := range []struct{ old, new, want string }{
		{"{row.ID}", "{row.IDs}", "32:42: GO: row.IDs undefined"},
		{"{row.Size}", "{row.Sizes}", "34:49: GO: row.Sizes undefined"},
		{"range form.Fields.Lines.Rows", "range form.Fields.Linez.Rows", "29:35: GO: form.Fields.Linez undefined"},
		{"value={size}", "value={sise}", "34:62: GO: undefined: sise"},
		{"value={size}", "value={data.Sizes}", "cannot be shown as text; convert it to a string"},
		{`value="day"`, "", "WEFT0025: a radio button with weft:field={...} needs a value"},
	} {
		p := newProject(t, strings.Replace(plain, test.old, test.new, 1))
		var out, errs bytes.Buffer
		Check([]string{p.root}, &out, &errs)
		if got := out.String() + errs.String(); strings.Count(got, "page.weft:") != 1 || !strings.Contains(got, test.want) {
			t.Errorf("%s: got %s", test.new, got)
		}
	}

	p := newProject(t, plain)
	page := filepath.Join(p.root, "app/page.weft")
	src := p.files[page]
	p.open(page, src)
	waitForGo(p.client, page, src, "{row.I|D}")
	if got := p.hover(page, src, "{row.I|D}"); got != "field ID render.FormField" {
		t.Errorf("hover on a hidden field: %q", got)
	}
	if got := p.hover(page, src, "value={si|ze}"); got != "var size string" {
		t.Errorf("hover on a value: %q", got)
	}
	for _, test := range []struct{ old, new, want string }{
		{"{row.ID}", "{row.|}", "ID"},
		{"{form.Fields.Ticket}", "{form.Fields.|}", "Ticket"},
		{"value={size}", "value={data.|}", "Sizes"},
		{"{i + 1}</legend>", "{row.ID.|}</legend>", "Name"},
	} {
		if got := p.complete(page, strings.Replace(src, test.old, test.new, 1)); !slices.Contains(got, test.want) {
			t.Errorf("%s: %v", test.new, got)
		}
	}
}
