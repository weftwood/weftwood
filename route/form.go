package route

import (
	"cmp"
	"encoding"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	formRequired = "This field is required."
	formInvalid  = "Enter a valid value."
)

// FormProblem says what is wrong with a submitted field.
type FormProblem struct {
	// Rule is the struct tag that the value breaks: "required", "minlength",
	// "maxlength", "pattern", "type", "min", "max", "step", "maxsize", "accept",
	// "maxitems", "minrows" or "maxrows". It is "type" also for a value that does not
	// fit the Go type of the field, "single" for several values where the form has
	// one, and any other text for a rule of your own.
	Rule string

	// Type is the type of the input, such as "email", "number" or "date", for the
	// rules type, min, max and step.
	Type string

	// Limit is the value of a minlength, maxlength, min, max, step, accept, maxitems,
	// minrows or maxrows tag, such as "3", and the number of bytes of a maxsize tag.
	Limit string

	// Message is the text in English.
	Message string
}

// Field identifies a declared field of a particular form. Use the handles
// generated for that form.
type Field struct {
	name *string
	list *string // of a cell: the name of its list
	row  int     // of a cell: its row, from 1
}

// GeneratedFormField declares a unique handle for an HTML field name. It is
// for generated code only. Reuse the declared handle to refer to the field.
func GeneratedFormField(name string) Field { return Field{name: &name} }

// GeneratedFormCell returns the handle of a column in one row of a list. It is
// for generated code only.
func GeneratedFormCell(list, column Field, row int) Field {
	return Field{name: column.name, list: list.name, row: row + 1}
}

// FormErrors collects the first error for each submitted field and a form-wide
// message. The zero value has no declared fields.
type FormErrors struct {
	valid  []Field
	rows   map[*string]int // rows in each list
	fields map[Field]string
	form   string
	r      *http.Request
}

// NewFormErrors binds errors to a form's declared handles. It is for generated
// decoders, which pass a shared, immutable slice of handles.
func NewFormErrors(r *http.Request, fields []Field) FormErrors {
	return FormErrors{valid: fields, r: r}
}

// Report records a problem in the words of Options.FormMessage, like the built-in
// checks do. Validate methods and actions can use it with rules of their own. The
// result tells if the value is fine, which means that p has no Rule.
func (e *FormErrors) Report(field Field, p FormProblem) bool {
	if p.Rule == "" {
		return true
	}
	message := p.Message
	if s := stateFromRequest(e.r); s != nil && s.formMessage != nil {
		message = cmp.Or(s.formMessage(e.r, p), message)
	}
	e.SetField(field, cmp.Or(message, formInvalid)) // without a text, the form would pass
	return false
}

// SetField records the first nonempty message for a declared field. For an
// unrecognized handle, it sets the form-wide message if it is empty.
func (e *FormErrors) SetField(field Field, message string) {
	if message == "" || e.fields[field] != "" {
		return
	}
	known := field.name != nil && slices.Contains(e.valid, Field{name: field.name})
	if field.list != nil {
		known = known && field.row > 0 && field.row <= e.rows[field.list]
	}
	if !known {
		if e.form == "" {
			e.form = message
		}
		return
	}
	if e.fields == nil {
		e.fields = make(map[Field]string)
	}
	e.fields[field] = message
}

// SetForm records a form-wide message.
func (e *FormErrors) SetForm(message string) { e.form = message }

// Field returns the message for a field, if any.
func (e *FormErrors) Field(field Field) string { return e.fields[field] }

// Form returns the form-wide message, if any.
func (e *FormErrors) Form() string { return e.form }

// Any reports whether the submission has any errors.
func (e *FormErrors) Any() bool { return e.form != "" || len(e.fields) != 0 }

// ScalarFormValue returns a single value for generated form decoders. A
// missing or empty optional value is skipped, except for checkbox presence.
func ScalarFormValue(values []string, required, checkbox bool, errs *FormErrors, field Field) (string, bool) {
	switch {
	case len(values) > 1:
		errs.Report(field, FormProblem{Rule: "single", Message: "Submit only one value for this field."})
	case len(values) == 1 && (values[0] != "" || checkbox):
		return values[0], true
	case required:
		errs.Report(field, FormProblem{Rule: "required", Message: formRequired})
	}
	return "", false
}

// CheckFormList applies required to a repeated field.
func CheckFormList(values []string, required bool, errs *FormErrors, field Field) {
	if required && len(values) == 0 {
		errs.Report(field, FormProblem{Rule: "required", Message: formRequired})
	}
}

// CheckFormItems applies maxitems to a repeated field. It is for generated code only.
func CheckFormItems(values []string, maxitems int, errs *FormErrors, field Field) {
	if len(values) > maxitems {
		errs.Report(field, FormProblem{Rule: "maxitems", Limit: strconv.Itoa(maxitems), Message: "Enter at most " + valueCount(maxitems) + "."})
	}
}

func valueCount(n int) string {
	if n == 1 {
		return "1 value"
	}
	return strconv.Itoa(n) + " values"
}

// InvalidFormValue records a conversion error without exposing the input or
// the underlying parser's error message.
func (e *FormErrors) InvalidFormValue(field Field, inputType string) {
	e.Report(field, FormProblem{Rule: "type", Type: inputType, Message: formInvalid})
}

var (
	htmlEmail  = regexp.MustCompile("\\A[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\\z")
	htmlColor  = regexp.MustCompile(`\A#[0-9a-fA-F]{6}\z`)
	htmlTime   = regexp.MustCompile(`\A(?:[0-9]{4}-[0-9]{2}-[0-9]{2})?T?(?:[0-9]{2}:[0-9]{2}(?::[0-9]{2}(?:\.[0-9]{1,3})?)?)?\z`)
	htmlNumber = regexp.MustCompile(`\A-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?\z`)
)

// CheckFormText applies the generated constraints to a nonempty string.
func CheckFormText(value string, minlength, maxlength int, pattern *regexp.Regexp, inputType string) FormProblem {
	if minlength >= 0 || maxlength >= 0 {
		length := formLength(value)
		switch {
		case minlength >= 0 && length < minlength:
			return FormProblem{Rule: "minlength", Limit: strconv.Itoa(minlength), Message: "Enter at least " + characters(minlength) + "."}
		case maxlength >= 0 && length > maxlength:
			return FormProblem{Rule: "maxlength", Limit: strconv.Itoa(maxlength), Message: "Enter at most " + characters(maxlength) + "."}
		}
	}
	if pattern != nil && !pattern.MatchString(value) {
		return FormProblem{Rule: "pattern", Message: "Enter a value in the requested format."}
	}
	wrong := FormProblem{Rule: "type", Type: inputType}
	switch inputType {
	case "color":
		if !htmlColor.MatchString(value) {
			wrong.Message = "Enter a color such as #1e90ff."
			return wrong
		}
	case "email":
		if !htmlEmail.MatchString(value) {
			wrong.Message = "Enter an email address."
			return wrong
		}
	case "url":
		wrong.Message = "Enter an absolute URL."
		u, err := url.Parse(value)
		if err != nil || !u.IsAbs() || strings.ContainsAny(value, " \t\r\n") {
			return wrong
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ftp", "ws", "wss":
			if u.Hostname() == "" {
				return wrong
			}
		}
	}
	return FormProblem{}
}

func characters(n int) string {
	if n == 1 {
		return "1 character"
	}
	return strconv.Itoa(n) + " characters"
}

// formLength counts UTF-16 code units, as HTML minlength and maxlength do.
// Browsers check a textarea's value with LF line breaks and submit CRLF, so a
// submitted CRLF counts once.
func formLength(value string) int {
	n := 0
	for _, r := range value {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n - strings.Count(value, "\r\n")
}

// ParseFormFloat accepts finite decimal numbers in HTML input syntax.
func ParseFormFloat(raw string) (float64, bool) {
	if !htmlNumber.MatchString(raw) {
		return 0, false
	}
	n, err := strconv.ParseFloat(raw, 64)
	return n, err == nil && !math.IsInf(n, 0)
}

// ParseFormInteger returns a base-ten integer in canonical spelling. Number
// controls can also submit integers using decimal or exponent notation.
func ParseFormInteger(raw string) (string, bool) {
	if !htmlNumber.MatchString(raw) {
		return "", false
	}
	if !strings.ContainsAny(raw, ".eE") {
		return raw, true
	}
	// An exponent much larger than the body can only produce zero, overflow,
	// or a non-integer. This representation never expands that exponent.
	mantissa, exponent, hasExponent := strings.Cut(strings.ToLower(raw), "e")
	var shift int64
	if hasExponent {
		n, err := strconv.ParseInt(exponent, 10, 64)
		if err != nil {
			return "0", strings.Trim(mantissa, "0-.") == ""
		}
		shift = n
	}
	negative := strings.HasPrefix(mantissa, "-")
	mantissa = strings.TrimPrefix(mantissa, "-")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return "0", true
	}
	if shift < -int64(len(digits)) || shift > int64(len(fraction))+20 {
		return "", false
	}
	shift -= int64(len(fraction))
	if shift < 0 {
		end := int64(len(digits)) + shift
		if end <= 0 || strings.Trim(digits[end:], "0") != "" {
			return "", false
		}
		digits = digits[:end]
	} else {
		if int64(len(digits))+shift > 20 {
			return "", false
		}
		digits += strings.Repeat("0", int(shift))
	}
	if negative {
		digits = "-" + digits
	}
	return digits, true
}

const formStep = "Enter a value on the required step."

// FormNumberRule holds immutable numeric bounds and a step for a generated field.
type FormNumberRule struct {
	min, max, step             *big.Rat
	minText, maxText, stepText string
}

// NewFormNumberRule parses numeric constraints checked by the generator.
func NewFormNumberRule(min, max, step string) FormNumberRule {
	rule := FormNumberRule{minText: min, maxText: max, stepText: step}
	rule.min, _ = new(big.Rat).SetString(min)
	rule.max, _ = new(big.Rat).SetString(max)
	rule.step, _ = new(big.Rat).SetString(step)
	return rule
}

// Check validates a finite, canonical numeric value without rounding integer
// bounds or using a floating-point remainder for decimal steps.
func (r FormNumberRule) Check(value string) FormProblem {
	n, _ := new(big.Rat).SetString(value)
	switch {
	case r.min != nil && n.Cmp(r.min) < 0:
		return FormProblem{"min", "number", r.minText, "Enter " + r.minText + " or more."}
	case r.max != nil && n.Cmp(r.max) > 0:
		return FormProblem{"max", "number", r.maxText, "Enter " + r.maxText + " or less."}
	case r.step != nil:
		if r.min != nil {
			n.Sub(n, r.min)
		}
		if !n.Quo(n, r.step).IsInt() {
			return FormProblem{"step", "number", r.stepText, formStep}
		}
	}
	return FormProblem{}
}

// formTimes describes the values browsers submit for each type of input.
var formTimes = map[string]struct {
	layout, noun string
	unit         int64 // of a step, in milliseconds
}{
	"date":           {"2006-01-02", "date", 24 * 60 * 60 * 1000},
	"time":           {"15:04", "time", 1000},
	"datetime-local": {"2006-01-02T15:04", "date and time", 1000},
}

// ParseFormTime parses the value of a date, time or datetime-local input. The
// result is in UTC, because the browser sends no time zone. A time has the date
// January 1, year 0.
func ParseFormTime(inputType, raw string) (time.Time, bool) {
	// time.Parse alone also takes values such as 9:05:00 and 09:05:00,5.
	if !htmlTime.MatchString(raw) {
		return time.Time{}, false
	}
	layout := formTimes[inputType].layout
	if strings.Count(raw, ":") == 2 {
		layout += ":05"
	}
	t, err := time.Parse(layout, raw)
	return t, err == nil && (inputType == "time" || t.Year() > 0)
}

// InitialFormTime formats initial data for a date or datetime-local input, as
// the clock shows it in the location of t. The zero time leaves the input empty.
func InitialFormTime(inputType string, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	layout := formTimes[inputType].layout
	if inputType != "date" {
		if t.Nanosecond() >= int(time.Millisecond) {
			layout += ":05.000"
		} else if t.Second() != 0 {
			layout += ":05"
		}
	}
	return t.Format(layout)
}

// FormTimeRule holds the immutable type, bounds and step of a generated date or
// time field.
type FormTimeRule struct {
	inputType string
	min, max  time.Time
	base      time.Time // where steps start
	step      int64     // in milliseconds, or 0

	minText, maxText, stepText string
}

// NewFormTimeRule parses constraints checked by the generator.
func NewFormTimeRule(inputType, min, max, step string) FormTimeRule {
	rule := FormTimeRule{inputType: inputType, base: time.Unix(0, 0), minText: min, maxText: max, stepText: step}
	if inputType == "time" {
		rule.base, _ = ParseFormTime(inputType, "00:00")
	}
	if min != "" {
		rule.min, _ = ParseFormTime(inputType, min)
		rule.base = rule.min
	}
	if max != "" {
		rule.max, _ = ParseFormTime(inputType, max)
	}
	n, _ := strconv.ParseInt(step, 10, 64)
	rule.step = n * formTimes[inputType].unit
	return rule
}

// Parse returns the submitted time, or what is wrong with it.
func (r FormTimeRule) Parse(raw string) (time.Time, FormProblem) {
	t, ok := ParseFormTime(r.inputType, raw)
	noun := formTimes[r.inputType].noun
	switch {
	case !ok:
		return t, FormProblem{"type", r.inputType, "", "Enter a " + noun + "."}
	case !r.min.IsZero() && t.Before(r.min):
		return t, FormProblem{"min", r.inputType, r.minText, "Enter a later " + noun + "."}
	case !r.max.IsZero() && t.After(r.max):
		return t, FormProblem{"max", r.inputType, r.maxText, "Enter an earlier " + noun + "."}
	case r.step != 0 && (t.UnixMilli()-r.base.UnixMilli())%r.step != 0:
		return t, FormProblem{"step", r.inputType, r.stepText, formStep}
	}
	return t, FormProblem{}
}

// ParseFormText decodes a generated field that implements TextUnmarshaler.
func ParseFormText(value encoding.TextUnmarshaler, raw string) bool {
	return value.UnmarshalText([]byte(raw)) == nil
}

// ParseOptionalFormText allocates a concrete text value only when decoded.
func ParseOptionalFormText[T any, P interface {
	*T
	encoding.TextUnmarshaler
}](dst **T, raw string) bool {
	value := new(T)
	if !ParseFormText(P(value), raw) {
		return false
	}
	*dst = value
	return true
}

// InitialFormText uses a text field's optional encoding.TextMarshaler to
// format initial data for the browser.
func InitialFormText(value any) string {
	if value, ok := value.(encoding.TextMarshaler); ok {
		if text, err := value.MarshalText(); err == nil {
			return string(text)
		}
	}
	return ""
}
