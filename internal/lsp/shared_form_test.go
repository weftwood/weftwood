package lsp

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// sharedForm is an app with a form on two pages. TEXT stands for the component file
// after its struct types.
const sharedForm = `
-- components/invoice_form.weft --
package components

import "github.com/weftwood/weftwood/route"

type Line struct {
	Description string #name:"description"#
}

//weft:form
type InvoiceForm struct {
	Number string #name:"number" required:"true"#
	Lines  []Line #name:"lines" minrows:"1"#
}

func (f InvoiceForm) Validate(errs *route.FormErrors) {
	if f.Number == "x" {
		errs.SetField(InvoiceFormFieldNames().Number, "No.")
	}
	for i, line := range f.Lines {
		if line.Description == "x" {
			errs.SetField(InvoiceFormFieldNames().Lines.Row(i).Description, "No.")
		}
	}
}

component InvoiceFields(Form InvoiceFormState) {
	<input weft:field={Form.Fields.Number} aria-label="Number">
	for _, row := range Form.Fields.Lines.Rows {
		<input weft:field={row.Description} aria-label="Description">
	}
}
-- app/invoices/new/page.weft --
package app

import (
	"net/http"

	ui "example.com/app/components"
	"github.com/weftwood/weftwood/route"
)

type Form = ui.InvoiceForm

func action(_ *http.Request, _ Params, form Form, errs *route.FormErrors) error {
	if form.Number == "taken" {
		errs.SetField(FormFieldNames().Number, "Taken.")
	}
	errs.SetField(FormFieldNames().Lines.Row(0).Description, form.Lines[0].Description)
	return nil
}

component Page(form FormState) {
	<form method="post" action={form.URL}><ui.InvoiceFields Form={form} /></form>
}
-- app/invoices/[id]/page.weft --
package app

import (
	"net/http"

	"example.com/app/components"
	"github.com/weftwood/weftwood/route"
)

type EditForm = components.InvoiceForm

func actionEdit(_ *http.Request, _ Params, form EditForm, errs *route.FormErrors) error {
	errs.SetField(EditFormFieldNames().Number, form.Number)
	return nil
}

component Page(editForm EditFormState) {
	<form method="post" action={editForm.URL}>
		<components.InvoiceFields Form={editForm.WithInitial(EditForm{Number: "7", Lines: []components.Line{{Description: "Bolt"}}})} />
		<p>{editForm.Fields.Number.Value()}</p>
	</form>
}
`

// markWord marks each whole word in the files, but not in tags and texts.
func markWord(files, word string) string {
	var out strings.Builder
	from := 0
	for _, at := range words(files, word) {
		if next := files[at+len(word):]; strings.HasPrefix(next, "\"") || strings.HasPrefix(next, "<") {
			continue
		}
		out.WriteString(files[from:at] + "«" + word + "»")
		from = at + len(word)
	}
	return strings.ReplaceAll(out.String()+files[from:], "#", "`")
}

func TestRenameSharedForm(t *testing.T) {
	for _, test := range []struct {
		name, to string
		marks    int
	}{
		{"Number", "Code", 10}, {"Description", "Text", 7}, {"Lines", "Items", 7}, {"Line", "Item", 3}, {"InvoiceFields", "Inputs", 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, markWord(sharedForm, test.name))
			if len(p.marks) != test.marks {
				t.Fatalf("%d marks, want %d", len(p.marks), test.marks)
			}
			p.check(test.to)
		})
	}
}

func TestRenameSharedFormRefusals(t *testing.T) {
	const form = "InvoiceForm also gives generated code its names, such as InvoiceFormState, so weft lsp does not rename it; replace InvoiceForm in every file instead, also at the start of longer names"
	plain := strings.ReplaceAll(sharedForm, "#", "`")
	for _, test := range []struct{ name, files, at, message string }{
		{"type", plain, "InvoiceForm struct", form},
		{"type in a page", plain, "InvoiceForm\n\nfunc action(", form},
		{"state", plain, "InvoiceFormState) {", "InvoiceFormState is generated for the form InvoiceForm"},
		{"handles", plain, "InvoiceFormFieldNames().Number", "InvoiceFormFieldNames is generated for the form InvoiceForm"},
		{"state in a page", plain, "FormState) {\n\t<form method=\"post\" action={form.URL}><ui", "the router knows FormState by its name, so it must keep it"},
		{"field of the state", plain, "URL}><ui", "URL is generated for a shared form"},
		{"no name tag", strings.Replace(plain, "`name:\"number\" required", "`required", 1), "Number string",
			"Number also names the field \"number\" in the browser; give it the tag `name:\"number\"` to keep that name there, then rename it"},
		{"rows with a generated type in use", plain + "-- rows.go --\npackage app\n\nimport \"example.com/app/components\"\n\nfunc first(rows []components.InvoiceFormLinesRow) {}\n", "Lines  []Line",
			"InvoiceFormLinesRow is generated from the name Lines, and rows.go:5 uses it; use another name there first"},
		{"type of a row", plain + "-- rows.go --\npackage app\n\nimport \"example.com/app/components\"\n\nfunc first(rows []components.InvoiceFormLinesRow) {}\n", "InvoiceFormLinesRow) {}",
			"InvoiceFormLinesRow is generated for the rows in Lines of the form InvoiceForm"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, test.files)
			for path, src := range p.files {
				at := strings.Index(src, test.at)
				if at < 0 {
					continue
				}
				changes, message := p.rename(path, at, "Fresh")
				if message != test.message || changes != nil {
					t.Errorf("got %q\nwant %q\n%v", message, test.message, changes)
				}
				return
			}
			t.Fatal("the place is missing")
		})
	}
}

func TestCheckSharedForm(t *testing.T) {
	check := func(files string) string {
		p := newProject(t, strings.ReplaceAll(files, "#", "`"))
		var out, errs bytes.Buffer
		Check([]string{p.root}, &out, &errs)
		return filepath.ToSlash(strings.ReplaceAll(out.String()+errs.String(), p.root+string(filepath.Separator), ""))
	}
	for _, test := range []struct{ name, files, want string }{
		{"no problem", sharedForm, ""},
		{"wrong field in a page", strings.Replace(sharedForm, "FormFieldNames().Number, \"Taken.\"", "FormFieldNames().Nope, \"Taken.\"", 1), "app/invoices/new/page.weft:14:34: GO: "},
		{"wrong field in the component", strings.Replace(sharedForm, "Form.Fields.Number}", "Form.Fields.Nope}", 1), "components/invoice_form.weft:27:33: GO: "},
		{"not marked", strings.Replace(sharedForm, "//weft:form\n", "", 1), "app/invoices/new/page.weft:10:13: WEFT0024: ui.InvoiceForm is not a shared form"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := check(test.files); test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Errorf("got %s\nwant %s", got, test.want)
			}
		})
	}
}

// The editor sees a component file that is not saved yet.
func TestSharedFormInUnsavedFile(t *testing.T) {
	p := newProject(t, strings.ReplaceAll(strings.Replace(sharedForm, "//weft:form\n", "", 1), "#", "`"))
	form, page := filepath.Join(p.root, "components/invoice_form.weft"), filepath.Join(p.root, "app/invoices/new/page.weft")
	p.open(page, p.files[page])
	p.wait(page, func(list []diagnostic) bool {
		return len(list) == 1 && list[0].Code == "WEFT0024" && list[0].Range.Start.Line == 9
	})
	p.open(form, strings.Replace(p.files[form], "type InvoiceForm", "//weft:form\ntype InvoiceForm", 1))
	p.wait(page, none)
}
