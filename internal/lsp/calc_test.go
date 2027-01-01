package lsp

import (
	"bytes"
	"path/filepath"
	"slices"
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

const calcRowProject = `
-- shop/shop.go --
package shop

type Product struct {
	Cents int
}
-- app/page.weft --
package app

import (
	"net/http"

	"example.com/app/shop"
	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Qty int #name:"qty"#
}

type Form struct {
	Lines []Line
}

type Data struct {
	TaxPercent int
	Products   []shop.Product
}

func load(_ *http.Request, _ Params) (Data, error) { return Data{TaxPercent: 5}, nil }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func First(line Line, percent int) int { return line.Qty * percent }

//weft:shared
func Second(qty, cents int) int { return qty * cents }

component Page(data Data, form FormState) {
	<form method="post" action={form.URL}>
		for _, row := range form.Fields.Lines.Rows {
			<div>
				<output weft:calc={First(row.Values, data.TaxPercent)}></output>
				for _, p := range data.Products {
					<output weft:calc={Second(row.Values.Qty, p.Cents)}></output>
				}
				<button weft:remove={row}>Remove</button>
			</div>
		}
	</form>
}
`

func TestRenameInCalcOfRow(t *testing.T) {
	for _, test := range []struct {
		name, to string
		marks    int
	}{{"TaxPercent", "Tax", 3}, {"Qty", "Count", 3}, {"Cents", "Price", 2}, {"Products", "Goods", 2}, {"row", "line", 4}, {"p", "product", 2}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, markWord(calcRowProject, test.name))
			if len(p.marks) != test.marks {
				t.Fatalf("%d marks, want %d", len(p.marks), test.marks)
			}
			p.check(test.to)
		})
	}
}

func TestCheckCalcOfRow(t *testing.T) {
	src := strings.ReplaceAll(calcRowProject, "#", "`")
	for _, test := range []struct{ old, new, want string }{
		{"", "", ""},
		{"row.Values, ", "row.Valuez, ", "page.weft:37:30: WEFT0037: row.Valuez cannot be used here"},
		{"row.Values.Qty", "row.Values.Qti", "page.weft:39:32: WEFT0037: row.Values.Qti cannot be used here: Line has no field Qti"},
		{"data.TaxPercent)", "data.TaxPercnt)", "page.weft:37:47: WEFT0037: data.TaxPercnt undefined (type Data has no field or method TaxPercnt)"},
		{"p.Cents", "p.Cent", "page.weft:39:50: WEFT0037: p.Cent undefined"},
	} {
		p := newProject(t, strings.Replace(src, test.old, test.new, 1))
		var out, errs bytes.Buffer
		Check([]string{p.root}, &out, &errs)
		got := out.String() + errs.String()
		if n := strings.Count(got, "WEFT") + strings.Count(got, "GO: "); !strings.Contains(got, test.want) || n != min(1, len(test.want)) {
			t.Errorf("%s: got %s", test.new, got)
		}
	}
}

func TestCompleteValuesOfRow(t *testing.T) {
	p := newProject(t, strings.ReplaceAll(calcRowProject, "#", "`"))
	page := filepath.Join(p.root, "app/page.weft")
	src := p.files[page]
	p.open(page, src)
	// An error of Go says that the types are there.
	p.change(page, strings.Replace(src, "TaxPercent: 5", "Missing: 5", 1))
	p.wait(page, func(list []diagnostic) bool {
		return len(list) > 0 && list[0].Source == "go" && strings.Contains(list[0].Message, "Missing")
	})
	p.change(page, src)
	p.wait(page, none)
	for old, test := range map[string][2]string{
		"<button": {"{row.|}<button", "Values"},
		"</div>":  {"{row.Values.|}</div>", "Qty"},
	} {
		if got := p.complete(page, strings.Replace(src, old, test[0], 1)); !slices.Contains(got, test[1]) {
			t.Errorf("%s: no %s in %v", test[0], test[1], got)
		}
	}
}
