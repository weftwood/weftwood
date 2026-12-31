package lsp

import (
	"bytes"
	"strings"
	"testing"
)

const calcProject = `
-- pricing/pricing.go --
package pricing

//weft:shared
func «Total»(n int) int { return n }
-- app/page.weft --
package app

import (
	"net/http"

	"example.com/app/pricing"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Qty int
}

type Form struct {
	Lines []Line
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func Count(lines []Line) int { return len(lines) }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		<output weft:calc={pricing.«Total»(Count(form.Values.Lines))}></output>
	</form>
}
`

func TestRenameInCalc(t *testing.T) {
	newProject(t, calcProject).check("Sum")

	own := strings.ReplaceAll(strings.ReplaceAll(calcProject, "«", ""), "»", "")
	own = strings.Replace(own, "func Count(", "func «Count»(", 1)
	own = strings.Replace(own, "(Count(", "(«Count»(", 1)
	newProject(t, own).check("Number")

	field := strings.ReplaceAll(strings.ReplaceAll(calcProject, "«", ""), "»", "")
	field = strings.Replace(field, "	Lines []Line", "	«Lines» []Line `name:\"lines\"`", 1)
	field = strings.Replace(field, "form.Values.Lines", "form.Values.«Lines»", 1)
	newProject(t, field).check("Items")
}

// Each problem in the expression is there once, at its place.
func TestCheckCalc(t *testing.T) {
	src := strings.ReplaceAll(strings.ReplaceAll(calcProject, "«", ""), "»", "")
	for _, test := range []struct{ old, new, want string }{
		{"Values.Lines))", "Values.Linez))", "page.weft:25:42: WEFT0037: Form has no field Linez"},
		{"pricing.Total(Count", "pricing.Totl(Count", "page.weft:25:22: WEFT0037: pricing.Totl is not a function"},
		{"return len(lines)", "return lenn(lines)", "page.weft:21:39: undefined: lenn"},
		{"{pricing.Total(", "{pricing.Total(1 + ", "WEFT0037"},
	} {
		p := newProject(t, strings.Replace(src, test.old, test.new, 1))
		var out, errs bytes.Buffer
		Check([]string{p.root}, &out, &errs)
		if got := out.String() + errs.String(); strings.Count(got, "WEFT")+strings.Count(got, "GO: ") != 1 || !strings.Contains(got, test.want) {
			t.Errorf("%s: got %s", test.new, got)
		}
	}
}
