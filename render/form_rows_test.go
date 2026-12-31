package render

import (
	"errors"
	"strings"
	"testing"
)

func TestRowButtons(t *testing.T) {
	spec := &FormRowsSpec{Name: "a&b", ID: "f-Lines", Min: 1, Max: 3}
	add := func(count, focus int) string {
		var b strings.Builder
		if err := AddRowButton(&b, NewFormRows(spec, count, focus, "")); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	remove := func(count int) string {
		var b strings.Builder
		if err := RemoveRowButton(&b, NewFormRows(spec, count, -1, "").Row(1)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	const added, removed = ` name="_weft_row" value="add:a&amp;b" formnovalidate`, ` name="_weft_row" value="remove:a&amp;b:1" formnovalidate`
	for _, tc := range [][2]string{
		{add(2, -1), added},
		{add(2, 1), added},
		{add(2, 2), added + " autofocus"},
		{add(3, -1), added + " disabled"},
		{remove(2), removed},
		{remove(1), removed + " disabled"},
	} {
		if tc[0] != tc[1] {
			t.Errorf("got %s, want %s", tc[0], tc[1])
		}
	}

	var b strings.Builder
	if AddRowButton(&b, FormRows{}) != nil || RemoveRowButton(&b, FormRow{}) != nil || b.String() != " disabled disabled" {
		t.Errorf("without a form: %q", b.String())
	}
}

func TestRowFields(t *testing.T) {
	list := NewFormRows(&FormRowsSpec{Name: "lines", ID: "f-Lines", Max: 9}, 3, 2, "Too few.")
	for i, focus := range []string{"", "", " autofocus"} {
		name := NewFormField(&FormFieldSpec{Name: "name", ID: "f-Lines-Name", Type: "text"}, []string{"x"}, "Bad.")
		qty := NewFormField(&FormFieldSpec{Name: "qty", ID: "f-Lines-Qty", Type: "text"}, nil, "")
		list.Row(i, &name, &qty)
		var b strings.Builder
		if err := FormControl(&b, "input", name); err != nil {
			t.Fatal(err)
		}
		n := string(rune('0' + i))
		want := ` name="lines.` + n + `.name" id="f-Lines-Name-` + n + `" type="text" value="x" aria-invalid="true" aria-describedby="f-Lines-Name-` + n + `-error"` + focus
		if b.String() != want {
			t.Errorf("got %s, want %s", &b, want)
		}
		b.Reset()
		if err := FormControl(&b, "input", qty); err != nil || strings.Contains(b.String(), "autofocus") {
			t.Errorf("only the first field gets the focus: %s", &b)
		}
	}
	if list.Error() != "Too few." || list.ErrorID() != "f-Lines-error" {
		t.Errorf("list: %q %q", list.Error(), list.ErrorID())
	}
}

type testRows struct {
	FormRows
	Rows []testRow
}

type testRow struct{ FormRow }

func TestBlankRows(t *testing.T) {
	spec := FormRowsSpec{Name: "a&b", ID: "f-Lines", Min: 1, Max: 3, Blank: func(l FormRows) any {
		return []testRow{{l.Row(RowIndex)}}
	}}
	change := func(f func(*FormRowsSpec)) *FormRowsSpec { s := spec; f(&s); return &s }
	for _, test := range []struct {
		name string
		list any
		want bool
	}{
		{"list", testRows{FormRows: NewFormRows(&spec, 3, -1, "")}, true},
		{"no state", testRows{}, false},
		{"error", testRows{FormRows: NewFormRows(&spec, 3, -1, "Bad.")}, false},
		{"fixed number", testRows{FormRows: NewFormRows(change(func(s *FormRowsSpec) { s.Min = 3 }), 3, -1, "")}, false},
		{"no blank row", testRows{FormRows: NewFormRows(change(func(s *FormRowsSpec) { s.Blank = nil }), 3, -1, "")}, false},
		{"another type", struct{ Rows []testRow }{}, false},
	} {
		rows, ok := BlankRows(test.list, []testRow(nil))
		if ok != test.want || ok != (len(rows) == 1) {
			t.Errorf("%s: %v %v", test.name, rows, ok)
		}
	}
	if _, ok := BlankRows(testRows{FormRows: NewFormRows(&spec, 3, -1, "")}, []int(nil)); ok {
		t.Error("a blank row of another type")
	}

	// The button of the blank row is enabled: a row that is added can go again.
	var b strings.Builder
	list := testRows{FormRows: NewFormRows(&spec, 1, -1, "")}
	rows, _ := BlankRows(list, list.Rows)
	if err := errors.Join(OpenBlankRow(&b, list), RemoveRowButton(&b, rows[0])); err != nil {
		t.Fatal(err)
	}
	if want := `<template data-weft-rows="a&amp;b" data-min="1" data-max="3"> name="_weft_row" value="remove:a&amp;b:2000000010" formnovalidate`; b.String() != want {
		t.Errorf("got %s, want %s", &b, want)
	}
	if RowNumber(true, 0) != RowIndex || RowNumber(false, 4) != 4 || RowNumber(true, "a") != "a" {
		t.Error("row numbers")
	}
}
