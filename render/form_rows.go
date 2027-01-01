package render

import (
	"fmt"
	"io"
	"reflect"
	"strconv"
)

// RowParameter is the form field that a weft:add or weft:remove button sends.
const RowParameter = "_weft_row"

// FormRowsSpec is the fixed part of a list of rows in a generated form.
type FormRowsSpec struct {
	Name, ID string
	Min, Max int
	// Blank returns a slice with one empty row, with the number RowIndex. It is
	// nil if no page needs it.
	Blank func(FormRows) any
}

// RowIndex is the number of the blank row that a page has for the browser, which
// replaces it, and the nine numbers after it, in each copy (client/src/rows.js).
const RowIndex = 2000000010

// FormRows is a list of rows in a form, for weft:add={...}.
type FormRows struct {
	spec    *FormRowsSpec
	count   int
	focus   int
	message string
}

// NewFormRows describes a list with count rows. The browser moves the focus to
// the row with the number focus, to the button that adds a row if focus is
// count, or nowhere if it is -1.
func NewFormRows(spec *FormRowsSpec, count, focus int, message string) FormRows {
	return FormRows{spec, count, focus, message}
}

// Error returns the problem of the list itself, such as too few rows.
func (l FormRows) Error() string { return l.message }

// ErrorID identifies the element with the message of Error.
func (l FormRows) ErrorID() string {
	if l.spec == nil {
		return ""
	}
	return l.spec.ID + "-error"
}

// Row returns the row with the given number, from 0, and gives its fields the
// names and IDs that they have in that row. The first one can get the focus.
func (l FormRows) Row(index int, fields ...*FormField) FormRow {
	number := strconv.Itoa(index)
	state := &rowState{cells: make([]formCell, len(fields)), focus: -1}
	if index == l.focus {
		state.focus = 0
	}
	for i, f := range fields {
		f.cell = &state.cells[i]
		*f.cell = formCell{
			name:  l.spec.Name + "." + number + "." + f.spec.Name,
			id:    f.spec.ID + "-" + number,
			row:   state,
			index: i,
		}
	}
	return FormRow{l, index, state}
}

// FormRow is one row of a form, for weft:remove={...}.
type FormRow struct {
	list  FormRows
	index int
	state *rowState
}

// rowState is what the controls of a row say about it while they are written.
type rowState struct {
	cells  []formCell
	focus  int  // the cell that gets the focus, or -1
	choice bool // it has a radio button, or a checkbox with a value
	sent   bool // it has a control that browsers always send
}

type formCell struct {
	name, id string
	row      *rowState
	index    int
	hidden   bool
	written  bool
	first    *string // the value of the first radio button or checkbox
}

// takesFocus reports whether a control that is written now gets the focus.
func (c *formCell) takesFocus() bool {
	c.written = true
	return c.row.focus == c.index
}

// hide leaves the focus to the next field, as a hidden one cannot have it.
func (c *formCell) hide() {
	c.hidden = true
	if c.row.focus != c.index {
		return
	}
	c.row.focus = -1
	for i, next := range c.row.cells {
		if !next.hidden && !next.written {
			c.row.focus = i
			return
		}
	}
}

// HideRowFields says which fields of a row are hidden before the row is written, so
// that one before them can get the focus. It is for generated code only.
func HideRowFields(fields ...any) {
	for _, field := range fields {
		if f, ok := field.(FormField); ok && f.cell != nil {
			f.cell.hide()
		}
	}
}

var rowType = reflect.TypeFor[row]()

// CheckRows returns an error if browsers send nothing for one of the rows when nothing
// is chosen in it, because the server would then lose the row. It is for generated code
// only, which calls it after the rows are written.
func CheckRows(rows any) error {
	v := reflect.ValueOf(rows)
	if v.Kind() != reflect.Slice || !v.Type().Elem().Implements(rowType) {
		return nil // not the rows of a form
	}
	for i := range v.Len() {
		r, ok := v.Index(i).Addr().Interface().(row)
		if !ok {
			return nil
		}
		if f := r.formRow(); f.state != nil && f.state.choice && !f.state.sent {
			return fmt.Errorf("render: a row of %q has only radio buttons and checkboxes; %s", f.list.spec.Name, LostRow)
		}
	}
	return nil
}

// LostRow says what is wrong with a row that has only choices.
const LostRow = "browsers send nothing for those without a choice, and the row would be lost; " +
	"add a field that is always sent, such as <input type=\"hidden\" weft:field={row.ID}>"

func (l FormRows) formRows() FormRows { return l }
func (r FormRow) formRow() FormRow    { return r }

// rowList is a FormRows, or the type with its rows that a page has.
type rowList interface{ formRows() FormRows }

// row is a FormRow, or the type with its fields that a page has.
type row interface{ formRow() FormRow }

// AddRowButton writes the attributes of a button with weft:add.
func AddRowButton[L rowList](w io.Writer, list L) error {
	l := list.formRows()
	if l.spec == nil {
		return noRowButton(w)
	}
	return rowButton(w, "add:"+l.spec.Name, l.count >= l.spec.Max, l.focus == l.count)
}

// RemoveRowButton writes the attributes of a button with weft:remove.
func RemoveRowButton[R row](w io.Writer, row R) error {
	r := row.formRow()
	if r.list.spec == nil {
		return noRowButton(w)
	}
	return rowButton(w, "remove:"+r.list.spec.Name+":"+strconv.Itoa(r.index), r.list.count <= r.list.spec.Min, false)
}

// CalcRow writes the name of the row whose values an output with weft:calc has.
func CalcRow[R row](w io.Writer, row R) error {
	r, name := row.formRow(), ""
	if r.list.spec != nil {
		name = r.list.spec.Name + "." + strconv.Itoa(r.index)
	}
	if _, err := io.WriteString(w, ` data-weft-row="`); err != nil {
		return err
	}
	if err := Text(w, name); err != nil {
		return err
	}
	_, err := io.WriteString(w, `"`)
	return err
}

// BlankRows returns a blank row in a slice, in place of the rows that a page has.
// There is none if list is not a list of a form, if the number of rows cannot
// change, or if only the server can take away the list's error.
func BlankRows[R any](list any, rows R) (blank R, ok bool) {
	l, ok := list.(rowList)
	if !ok {
		return blank, false
	}
	f := l.formRows()
	if f.spec == nil || f.spec.Blank == nil || f.message != "" || f.spec.Min >= f.spec.Max {
		return blank, false
	}
	f.count, f.focus = RowIndex, RowIndex
	blank, ok = f.spec.Blank(f).(R)
	return blank, ok
}

// RowNumber returns the number of a row in the markup, given its index in the list.
func RowNumber[I any](blank bool, index I) I {
	if n, ok := any(&index).(*int); ok && blank {
		*n = RowIndex
	}
	return index
}

// OpenBlankRow writes the start of the template for the row of BlankRows.
func OpenBlankRow(w io.Writer, list any) error {
	spec := list.(rowList).formRows().spec
	if _, err := io.WriteString(w, `<template data-weft-rows="`); err != nil {
		return err
	}
	if err := Text(w, spec.Name); err != nil {
		return err
	}
	_, err := io.WriteString(w, `" data-min="`+strconv.Itoa(spec.Min)+`" data-max="`+strconv.Itoa(spec.Max)+`">`)
	return err
}

// noRowButton is for a state that no form made, such as in a preview.
func noRowButton(w io.Writer) error {
	_, err := io.WriteString(w, " disabled")
	return err
}

func rowButton(w io.Writer, value string, disabled, focus bool) error {
	if _, err := io.WriteString(w, ` name="`+RowParameter+`" value="`); err != nil {
		return err
	}
	if err := Text(w, value); err != nil {
		return err
	}
	end := `" formnovalidate`
	if disabled {
		end += " disabled"
	}
	if focus {
		end += " autofocus"
	}
	_, err := io.WriteString(w, end)
	return err
}
