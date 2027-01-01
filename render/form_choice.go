package render

import (
	"errors"
	"io"
	"reflect"
	"strconv"
)

type formValue interface {
	textValue | ~float32 | ~float64
}

// ControlProblem says why a field cannot have an <input> of a type that the markup
// names, which is "radio", "checkbox" or "hidden", or returns "".
func (s *FormFieldSpec) ControlProblem(inputType string) string {
	const byName = "name={field.Name()}"
	switch {
	case s.Type == "file":
		return "a file field needs weft:field={...} without a type"
	case inputType == "hidden" && s.Multiple:
		return "a hidden field has one value, and a []string can have several; write one <input type=\"hidden\"> for each, with " + byName
	case inputType == "hidden" && s.Secret:
		return "the page never has the value of a secret field, so a hidden one would always be empty; if a script fills it in, use " + byName
	case inputType == "checkbox" && s.Type == "checkbox":
		return "a checkbox for a bool has no type and no value; write <input weft:field={...}>"
	case inputType == "checkbox" && !s.Multiple:
		return "a checkbox with a value needs a []string field; for one choice of several, use type=\"radio\", and for yes or no, a bool field"
	case inputType == "radio" && s.Multiple:
		return "radio buttons have one value, and a []string can have several; use type=\"checkbox\""
	case inputType == "radio" && s.Type == "checkbox":
		return "a bool is true as soon as the browser sends any value, also \"false\"; use a checkbox, or radio buttons with a string field"
	}
	return ""
}

func (f FormField) controlError(inputType string) error {
	if problem := f.spec.ControlProblem(inputType); problem != "" {
		return errors.New("render: <input type=\"" + inputType + "\"> for the field " + strconv.Quote(f.name()) + ": " + problem)
	}
	return nil
}

// FormRadio writes the attributes of a radio button with weft:field.
func FormRadio[T formValue](w io.Writer, field FormField, value T) error {
	return formChoice(w, "radio", field, choiceText(value))
}

// FormCheckbox writes the attributes of a checkbox with weft:field and a value.
func FormCheckbox[T formValue](w io.Writer, field FormField, value T) error {
	return formChoice(w, "checkbox", field, choiceText(value))
}

// choiceText returns a value as the text that a field with it shows.
func choiceText[T formValue](value T) string {
	v := reflect.ValueOf(value)
	switch {
	case v.Kind() == reflect.String:
		return v.String()
	case v.CanInt():
		return strconv.FormatInt(v.Int(), 10)
	case v.CanFloat():
		return strconv.FormatFloat(v.Float(), 'g', -1, v.Type().Bits())
	}
	return strconv.FormatUint(v.Uint(), 10)
}

func formChoice(w io.Writer, inputType string, field FormField, value string) error {
	if field.spec == nil {
		return writeFormAttributes(w, []formAttribute{{"type", inputType}, {"value", value}})
	}
	if err := field.controlError(inputType); err != nil {
		return err
	}
	attrs := []formAttribute{{"name", field.name()}, {"type", inputType}, {"value", value}}
	if field.message != "" {
		attrs = append(attrs, formAttribute{"aria-invalid", "true"}, formAttribute{"aria-describedby", field.ErrorID()})
	}
	if err := writeFormAttributes(w, attrs); err != nil {
		return err
	}
	end := ""
	if inputType == "radio" && field.spec.Required {
		end = " required" // on a checkbox, it would ask for every one
	}
	if inputType == "radio" && !field.spec.Secret && field.Value() == value || inputType == "checkbox" && field.HasValue(value) {
		end += " checked"
	}
	if c := field.cell; c != nil {
		c.row.choice = true
		if c.takesFocus() {
			if c.first == nil {
				c.first = &value
			}
			if *c.first == value {
				end += " autofocus"
			}
		}
	}
	_, err := io.WriteString(w, end)
	return err
}

// FormHidden writes the attributes of a hidden input with weft:field. HTML allows no
// rules and no aria attributes there.
func FormHidden(w io.Writer, field FormField) error {
	if field.spec == nil {
		return writeFormAttributes(w, []formAttribute{{"type", "hidden"}})
	}
	if err := field.controlError("hidden"); err != nil {
		return err
	}
	value, off := field.Value(), false
	if field.spec.Type == "checkbox" {
		// Any value makes a bool true, so the browser must send none for false.
		off = len(field.values) == 0 && field.initial == ""
		value = "on"
	}
	if c := field.cell; c != nil {
		c.hide()
		c.row.sent = c.row.sent || field.spec.Type != "checkbox"
	}
	if err := writeFormAttributes(w, []formAttribute{{"name", field.name()}, {"id", field.ID()}, {"type", "hidden"}, {"value", value}}); err != nil || !off {
		return err
	}
	_, err := io.WriteString(w, " disabled")
	return err
}
