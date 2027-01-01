package render

import (
	"strings"
	"testing"
)

func TestFormChoices(t *testing.T) {
	text := &FormFieldSpec{Name: "a&b", ID: "f-A", Type: "email", MinLength: "2", Pattern: "x", Required: true}
	number := &FormFieldSpec{Name: "n", ID: "f-N", Type: "number", Min: "1", Step: "any"}
	date := &FormFieldSpec{Name: "d", ID: "f-D", Type: "date"}
	list := &FormFieldSpec{Name: "l", ID: "f-L", Multiple: true, Required: true}
	secret := &FormFieldSpec{Name: "s", ID: "f-S", Type: "password", Secret: true}
	yes := &FormFieldSpec{Name: "b", ID: "f-B", Type: "checkbox", Required: true}
	file := &FormFieldSpec{Name: "f", ID: "f-F", Type: "file"}
	type kind string
	radio := func(f FormField, value string) func(*strings.Builder) error {
		return func(b *strings.Builder) error { return FormRadio(b, f, value) }
	}
	box := func(f FormField, value string) func(*strings.Builder) error {
		return func(b *strings.Builder) error { return FormCheckbox(b, f, value) }
	}
	hidden := func(f FormField) func(*strings.Builder) error {
		return func(b *strings.Builder) error { return FormHidden(b, f) }
	}
	const odd = `"ä" & <b> 'x'`
	const escaped = `&#34;ä&#34; &amp; &lt;b&gt; &#39;x&#39;`
	for _, tc := range []struct {
		name  string
		write func(*strings.Builder) error
		want  string
	}{
		{"radio", radio(NewFormField(text, nil, ""), "day"), ` name="a&amp;b" type="radio" value="day" required`},
		{"initial", radio(InitialFormField(text, "day"), "day"), ` name="a&amp;b" type="radio" value="day" required checked`},
		{"submitted", radio(NewFormField(text, []string{"day"}, "Bad."), "day"), ` name="a&amp;b" type="radio" value="day" aria-invalid="true" aria-describedby="f-A-error" required checked`},
		{"another", radio(NewFormField(text, []string{"week"}, ""), "day"), ` name="a&amp;b" type="radio" value="day" required`},
		{"odd", radio(NewFormField(text, []string{odd}, ""), odd), ` name="a&amp;b" type="radio" value="` + escaped + `" required checked`},
		{"no preference", radio(NewFormField(number, nil, ""), ""), ` name="n" type="radio" value="" checked`},
		{"no preference, chosen", radio(NewFormField(number, []string{""}, ""), ""), ` name="n" type="radio" value="" checked`},
		{"no preference, another", radio(InitialFormField(number, "2"), ""), ` name="n" type="radio" value=""`},
		{"int", func(b *strings.Builder) error { return FormRadio(b, InitialFormField(number, "2"), 2) }, ` name="n" type="radio" value="2" checked`},
		{"uint", func(b *strings.Builder) error { return FormRadio(b, InitialFormField(number, "2"), uint8(2)) }, ` name="n" type="radio" value="2" checked`},
		{"float", func(b *strings.Builder) error { return FormRadio(b, InitialFormField(number, "2.5"), 2.50) }, ` name="n" type="radio" value="2.5" checked`},
		{"type", func(b *strings.Builder) error { return FormRadio(b, InitialFormField(text, "x"), kind("x")) }, ` name="a&amp;b" type="radio" value="x" required checked`},
		{"date", radio(InitialFormField(date, "2027-01-01"), "2027-01-01"), ` name="d" type="radio" value="2027-01-01" checked`},
		{"secret", radio(NewFormField(secret, []string{"x"}, ""), "x"), ` name="s" type="radio" value="x"`},
		{"secret, empty", radio(NewFormField(secret, nil, ""), ""), ` name="s" type="radio" value=""`},
		{"checkbox", box(NewFormField(list, []string{"a", odd}, "Bad."), odd), ` name="l" type="checkbox" value="` + escaped + `" aria-invalid="true" aria-describedby="f-L-error" checked`},
		{"checkbox, not chosen", box(NewFormField(list, []string{"a"}, ""), "b"), ` name="l" type="checkbox" value="b"`},
		{"checkbox, empty", box(NewFormField(list, nil, ""), ""), ` name="l" type="checkbox" value=""`},
		{"hidden", hidden(NewFormField(text, []string{odd}, "Bad.")), ` name="a&amp;b" id="f-A" type="hidden" value="` + escaped + `"`},
		{"hidden number", hidden(InitialFormField(number, "0")), ` name="n" id="f-N" type="hidden" value="0"`},
		{"hidden true", hidden(NewFormField(yes, []string{""}, "")), ` name="b" id="f-B" type="hidden" value="on"`},
		{"hidden false", hidden(NewFormField(yes, nil, "")), ` name="b" id="f-B" type="hidden" value="on" disabled`},
		{"no form, radio", radio(FormField{}, "a"), ` type="radio" value="a"`},
		{"no form, hidden", hidden(FormField{}), ` type="hidden"`},
	} {
		var b strings.Builder
		if err := tc.write(&b); err != nil || b.String() != tc.want {
			t.Errorf("%s: %v\n got %s\nwant %s", tc.name, err, &b, tc.want)
		}
	}

	for _, tc := range []struct {
		name  string
		write func(*strings.Builder) error
		want  string
	}{
		{"radio for a bool", radio(FormField{spec: yes}, "true"), `for the field "b": a bool is true as soon as`},
		{"radio for a list", radio(FormField{spec: list}, "a"), `use type="checkbox"`},
		{"radio for a file", radio(FormField{spec: file}, "a"), "a file field"},
		{"checkbox for a bool", box(FormField{spec: yes}, "a"), "has no type and no value"},
		{"checkbox for a text", box(FormField{spec: text}, "a"), "needs a []string field"},
		{"checkbox for a file", box(FormField{spec: file}, "a"), "a file field"},
		{"hidden list", hidden(FormField{spec: list}), "name={field.Name()}"},
		{"hidden secret", hidden(FormField{spec: secret}), "always be empty"},
		{"hidden file", hidden(FormField{spec: file}), "a file field"},
	} {
		var b strings.Builder
		if err := tc.write(&b); err == nil || !strings.Contains(err.Error(), tc.want) || b.Len() != 0 {
			t.Errorf("%s: %v %s", tc.name, err, &b)
		}
	}
}

// Whatever is first in the struct and not hidden gets the focus, also if the hidden
// field comes later in the markup.
func TestRowFocus(t *testing.T) {
	list := NewFormRows(&FormRowsSpec{Name: "lines", ID: "f-Lines", Max: 9}, 1, 0, "")
	type cells struct{ id, size, name FormField }
	row := func(index int) cells {
		c := cells{
			NewFormField(&FormFieldSpec{Name: "id", ID: "f-ID"}, nil, ""),
			NewFormField(&FormFieldSpec{Name: "size", ID: "f-Size"}, []string{"m"}, ""),
			NewFormField(&FormFieldSpec{Name: "name", ID: "f-Name"}, nil, ""),
		}
		list.Row(index, &c.id, &c.size, &c.name)
		return c
	}
	parts := map[string]func(*strings.Builder, cells) error{
		"id":   func(b *strings.Builder, c cells) error { return FormHidden(b, c.id) },
		"s":    func(b *strings.Builder, c cells) error { return FormRadio(b, c.size, "s") },
		"m":    func(b *strings.Builder, c cells) error { return FormRadio(b, c.size, "m") },
		"name": func(b *strings.Builder, c cells) error { return FormControl(b, "input", c.name) },
		"mark": func(_ *strings.Builder, c cells) error { HideRowFields(c.id, 1); return nil },
	}
	for _, tc := range []struct{ order, want string }{
		{"id s m name", "s"},
		{"name id s m", "s"},
		{"name s m id", ""}, // too late, as nothing said so before the row
		{"mark name s m id", "s"},
		{"mark name m s id", "m"},
		{"s m id name", "name"},
		{"mark id name id", ""},
	} {
		c := row(0)
		for range 2 { // the same if it is written again
			got := ""
			for part := range strings.FieldsSeq(tc.order) {
				var b strings.Builder
				if err := parts[part](&b, c); err != nil {
					t.Fatal(err)
				}
				if n := strings.Count(b.String(), "autofocus"); n > 0 {
					got += strings.Repeat(part, n)
				}
			}
			if got != tc.want {
				t.Errorf("%s: %q has the focus, want %q", tc.order, got, tc.want)
			}
		}
	}
	c := row(1)
	HideRowFields(c.id)
	var b strings.Builder
	if err := FormRadio(&b, c.size, "s"); err != nil || strings.Contains(b.String(), "autofocus") {
		t.Errorf("another row has the focus: %s", &b)
	}
	if got := c.name.Name(); got != "lines.1.name" {
		t.Errorf("name %q", got)
	}
	if got := (FormField{}).Name() + NewFormField(&FormFieldSpec{Name: "a.b"}, nil, "").Name(); got != "a.b" {
		t.Errorf("name %q", got)
	}
}

type choiceRow struct {
	FormRow
	Size, Tags, Name, Done FormField
}

func TestCheckRows(t *testing.T) {
	list := NewFormRows(&FormRowsSpec{Name: "lines", Max: 9}, 1, -1, "")
	var b strings.Builder
	for _, tc := range []struct {
		name string
		lost bool
		do   func(r choiceRow) error
	}{
		{"nothing", false, func(r choiceRow) error { return nil }},
		{"radio", true, func(r choiceRow) error { return FormRadio(&b, r.Size, "s") }},
		{"checkbox", true, func(r choiceRow) error { return FormCheckbox(&b, r.Tags, "s") }},
		{"radio and bool", true, func(r choiceRow) error { _ = FormControl(&b, "input", r.Done); return FormRadio(&b, r.Size, "s") }},
		{"radio and hidden bool", true, func(r choiceRow) error { _ = FormHidden(&b, r.Done); return FormRadio(&b, r.Size, "s") }},
		{"radio and list", true, func(r choiceRow) error { _ = FormControl(&b, "select", r.Tags); return FormRadio(&b, r.Size, "s") }},
		{"radio and text", false, func(r choiceRow) error { _ = FormControl(&b, "input", r.Name); return FormRadio(&b, r.Size, "s") }},
		{"radio and hidden", false, func(r choiceRow) error { _ = FormRadio(&b, r.Size, "s"); return FormHidden(&b, r.Name) }},
		{"radio and a name", false, func(r choiceRow) error { _ = r.Name.Name(); return FormRadio(&b, r.Size, "s") }},
	} {
		rows := []choiceRow{{
			Size: FormField{spec: &FormFieldSpec{Name: "size"}}, Tags: FormField{spec: &FormFieldSpec{Name: "tags", Multiple: true}},
			Name: FormField{spec: &FormFieldSpec{Name: "name"}}, Done: FormField{spec: &FormFieldSpec{Name: "done", Type: "checkbox"}},
		}}
		rows[0].FormRow = list.Row(0, &rows[0].Size, &rows[0].Tags, &rows[0].Name, &rows[0].Done)
		if err := tc.do(rows[0]); err != nil {
			t.Fatal(err)
		}
		if err := CheckRows(rows); (err != nil) != tc.lost || tc.lost && !strings.Contains(err.Error(), `a row of "lines" has only`) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	for _, other := range []any{nil, 3, []int{1}, []choiceRow(nil), []choiceRow{{}}, map[string]int{}} {
		if err := CheckRows(other); err != nil {
			t.Errorf("%v: %v", other, err)
		}
	}
}
