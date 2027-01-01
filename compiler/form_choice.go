package compiler

import (
	"go/ast"
	goparser "go/parser"
	"maps"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/render"
)

// choiceVar is a variable of the markup whose form this file declares.
type choiceVar struct {
	fields []formField // of a form, or of one row
	rows   []formField // of the rows, if the variable is their list
	form   bool
	list   bool // by the name of its type, the rows of a form, perhaps of another file
}

// choicePlanner checks <input type="radio" weft:field={...}> and its like.
type choicePlanner struct{ *parser }

// planChoices reports fields that cannot have the type of input that the markup gives
// them, as far as this file declares their form. For others, the page reports the same
// when it is rendered. It also marks the loops whose rows could be lost.
func (p *parser) planChoices(program program, actions []routeAction) {
	c := choicePlanner{p}
	for _, comp := range program.components {
		if comp.island != nil {
			continue
		}
		vars, names := make(map[string]choiceVar), []string(nil)
		for _, param := range comp.params {
			names = append(names, param.name.text)
			if strings.HasSuffix(param.typ.text, "Rows") {
				vars[param.name.text] = choiceVar{list: true}
			}
			for _, a := range actions {
				if a.shared != "" {
					continue // another package has its fields
				}
				if param.typ.text == a.state {
					vars[param.name.text] = choiceVar{fields: a.fields, form: true}
				}
				for _, f := range a.fields {
					switch {
					case f.kind != "rows":
					case param.typ.text == a.rowType(f):
						vars[param.name.text] = choiceVar{fields: f.cells}
					case param.typ.text == a.rowsType(f):
						vars[param.name.text] = choiceVar{rows: f.cells, list: true}
					}
				}
			}
		}
		c.nodes(comp.body, vars, names)
	}
}

func (c choicePlanner) nodes(nodes []node, vars map[string]choiceVar, names []string) {
	for i, n := range nodes {
		switch n := n.(type) {
		case element:
			if typ := n.fieldType(); typ != "" {
				value := n.attr(formFieldAttr).value
				if f := findField(value, vars); f != nil {
					inputType, _ := f.control()
					spec := render.FormFieldSpec{Type: inputType, Multiple: f.kind == "list" || f.kind == "files", Secret: f.secret}
					if problem := spec.ControlProblem(typ); problem != "" {
						c.span(n.attr("type").name, formControlError, "%s cannot have type=%q: %s", value.text, typ, problem)
					}
				}
			}
			c.nodes(n.body, vars, names)
		case awaitNode:
			inner := maps.Clone(vars)
			delete(inner, n.name.text)
			c.nodes(n.body, inner, append(slices.Clip(names), n.name.text))
			c.nodes(n.pending, vars, names)
			c.nodes(n.failed, vars, names)
		case control:
			c.control(&n, vars, names)
			nodes[i] = n
		}
	}
}

func (c choicePlanner) control(n *control, vars map[string]choiceVar, names []string) {
	header := parseHeader(*n)
	inner := maps.Clone(vars)
	for _, name := range defined(header) {
		delete(inner, name)
	}
	names = append(slices.Clip(names), defined(header)...)
	if loop := readRowsLoop(*n, header, names); loop != nil {
		if cells := findRows(loop.list, vars); cells != nil {
			inner[loop.row.text] = choiceVar{fields: cells}
		}
		c.rows(n, loop, inner, isFormList(loop.list, vars))
	}
	c.nodes(n.body, inner, names)
	if n.other != nil {
		c.control(n.other, inner, names)
	}
}

// rows reports a loop whose rows have only choices. If a component writes a part of
// them, the page checks that instead.
func (c choicePlanner) rows(n *control, loop *rowsLoop, vars map[string]choiceVar, formList bool) {
	var choice *attribute
	sent, unknown := false, false
	nodesHave(n.body, func(n node) bool {
		el, ok := n.(element)
		switch {
		case !ok:
			text, is := n.(interpolation)
			unknown = unknown || is && text.text == "children"
		case el.call:
			// Another component can only write fields of the row if it gets them.
			unknown = unknown || slices.ContainsFunc(el.attrs, func(a attribute) bool {
				expr, err := goparser.ParseExpr(a.value.text)
				return a.dynamic && (err != nil || !free(expr, loop.row.text))
			})
		case el.attr(formFieldAttr) != nil:
			if typ := el.fieldType(); typ == "radio" || typ == "checkbox" {
				if choice == nil {
					choice = el.attr("type")
				}
				break
			}
			f := findField(el.attr(formFieldAttr).value, vars)
			sent = sent || f == nil || f.kind != "bool" && !(f.kind == "list" && el.name.text == "select")
		case el.attr("name") != nil && el.name.text != "button":
			sent = true // as far as anyone can know
		}
		return false
	})
	switch {
	case choice != nil && !sent && !unknown:
		c.span(choice.name, formControlError, "this row has only radio buttons and checkboxes; %s", render.LostRow)
	case choice != nil || unknown && formList:
		n.choices = loop
	}
}

// findField returns the field that an expression such as form.Fields.Email or
// row.Name is, or nil.
func findField(expr fragment, vars map[string]choiceVar) *formField {
	e, err := goparser.ParseExpr(expr.text)
	if err != nil {
		return nil
	}
	root, names := chain(e)
	if root == nil {
		return nil
	}
	v := vars[root.Name]
	if v.form {
		if len(names) != 2 || names[0] != "Fields" {
			return nil
		}
		names = names[1:]
	}
	if len(names) != 1 {
		return nil
	}
	return fieldNamed(v.fields, names[0])
}

// findRows returns the fields of the rows of a list such as form.Fields.Lines.
func findRows(list fragment, vars map[string]choiceVar) []formField {
	if e, err := goparser.ParseExpr(list.text); err == nil {
		if id, ok := e.(*ast.Ident); ok {
			return vars[id.Name].rows
		}
	}
	if f := findField(list, vars); f != nil {
		return f.cells
	}
	return nil
}

// isFormList reports whether a list looks like that of a form, and not like the data of
// a table.
func isFormList(list fragment, vars map[string]choiceVar) bool {
	e, err := goparser.ParseExpr(list.text)
	if err != nil {
		return false
	}
	root, names := chain(e)
	return root != nil && (len(names) == 2 && names[0] == "Fields" || len(names) == 0 && vars[root.Name].list)
}

func fieldNamed(fields []formField, name string) *formField {
	if i := slices.IndexFunc(fields, func(f formField) bool { return f.name == name }); i >= 0 {
		return &fields[i]
	}
	return nil
}
