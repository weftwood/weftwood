package render

import (
	"io"
	"slices"
)

// FormFieldSpec is the fixed set of HTML metadata emitted by a generated form.
type FormFieldSpec struct {
	Name, ID, Type             string
	MinLength, MaxLength       string
	Min, Max, Step, Pattern    string
	Accept                     string
	Required, Multiple, Secret bool
}

// FormField is a typed control value for weft:field={...} in server markup.
type FormField struct {
	spec    *FormFieldSpec
	values  []string
	initial string
	message string
	cell    *formCell // set in a row
}

// NewFormField binds submitted values and an error to a generated field.
func NewFormField(spec *FormFieldSpec, values []string, message string) FormField {
	if spec.Secret || spec.Type == "file" {
		values = nil
	}
	return FormField{spec: spec, values: values, message: message}
}

// InitialFormField binds a scalar initial value to a generated field.
func InitialFormField(spec *FormFieldSpec, value string) FormField {
	if spec.Secret || spec.Type == "file" {
		value = ""
	}
	return FormField{spec: spec, initial: value}
}

// ID identifies the control for its label.
func (f FormField) ID() string {
	if f.spec == nil {
		return ""
	}
	if f.cell != nil {
		return f.cell.id
	}
	return f.spec.ID
}

// Name returns the name that the field has in the form, also in a row. It is for
// controls without weft:field, such as several hidden ones for a []string.
func (f FormField) Name() string {
	if f.cell != nil {
		f.cell.row.sent = true // perhaps, and only the app knows
		return f.cell.name
	}
	if f.spec == nil {
		return ""
	}
	return f.spec.Name
}

// ErrorID identifies the error message referenced by aria-describedby.
func (f FormField) ErrorID() string { return f.ID() + "-error" }

// Error returns the field's validation message.
func (f FormField) Error() string { return f.message }

// Value returns the first raw submitted value, or the initial value.
func (f FormField) Value() string {
	if len(f.values) > 0 {
		return f.values[0]
	}
	return f.initial
}

// HasValue reports whether an option was submitted or initially selected.
func (f FormField) HasValue(value string) bool {
	if f.spec == nil || f.spec.Secret || f.spec.Type == "file" {
		return false
	}
	if len(f.values) > 0 {
		return slices.Contains(f.values, value)
	}
	return f.initial != "" && f.initial == value
}

// FormControl writes allowlisted attributes for a generated form control.
func FormControl(w io.Writer, tag string, field FormField) error {
	s := field.spec
	if s == nil {
		return nil
	}
	attrs := make([]formAttribute, 0, 13)
	add := func(name, value string) {
		if value != "" {
			attrs = append(attrs, formAttribute{name, value})
		}
	}
	add("name", field.name())
	add("id", field.ID())
	if tag == "input" {
		add("type", s.Type)
		switch s.Type {
		case "checkbox":
			add("value", "on")
		case "file":
			add("accept", s.Accept)
		default:
			add("value", field.Value())
		}
		add("min", s.Min)
		add("max", s.Max)
		add("step", s.Step)
		add("pattern", s.Pattern)
	}
	if tag != "select" {
		add("minlength", s.MinLength)
		add("maxlength", s.MaxLength)
	}
	if field.message != "" {
		add("aria-invalid", "true")
		add("aria-describedby", field.ErrorID())
	}
	if err := writeFormAttributes(w, attrs); err != nil {
		return err
	}
	focus := false
	if c := field.cell; c != nil {
		focus = c.takesFocus()
		// Browsers send nothing for an empty checkbox or a list without a choice.
		if s.Type != "checkbox" && s.Type != "file" && !(tag == "select" && s.Multiple) {
			c.row.sent = true
		}
	}
	for _, attr := range []struct {
		active bool
		name   string
	}{
		{s.Required, " required"},
		{tag == "input" && s.Type == "checkbox" && (len(field.values) != 0 || field.initial != ""), " checked"},
		{(tag == "select" || (tag == "input" && s.Type == "file")) && s.Multiple, " multiple"},
		{focus, " autofocus"},
	} {
		if attr.active {
			if _, err := io.WriteString(w, attr.name); err != nil {
				return err
			}
		}
	}
	return nil
}

// name is Name for the controls of this package.
func (f FormField) name() string {
	if f.cell != nil {
		return f.cell.name
	}
	return f.spec.Name
}

type formAttribute struct{ name, value string }

func writeFormAttributes(w io.Writer, attrs []formAttribute) error {
	for _, attr := range attrs {
		if _, err := io.WriteString(w, " "+attr.name+"=\""); err != nil {
			return err
		}
		if err := Text(w, attr.value); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "\""); err != nil {
			return err
		}
	}
	return nil
}

// FormTextarea finishes a textarea opening tag and writes its escaped value.
// HTML consumes the first newline after the opening tag.
func FormTextarea(w io.Writer, field FormField) error {
	if err := FormControl(w, "textarea", field); err != nil {
		return err
	}
	if _, err := io.WriteString(w, ">\n"); err != nil {
		return err
	}
	if err := Text(w, field.Value()); err != nil {
		return err
	}
	_, err := io.WriteString(w, "</textarea>")
	return err
}
