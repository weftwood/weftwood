package route

import (
	"encoding"
	"math"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	formRequired   = "This field is required."
	formDuplicate  = "Submit only one value for this field."
	formConversion = "Enter a valid value."
	formTooShort   = "Enter a longer value."
	formTooLong    = "Enter a shorter value."
	formPattern    = "Enter a value in the requested format."
	formEmail      = "Enter an email address."
	formURL        = "Enter an absolute URL."
	formMin        = "Enter a higher value."
	formMax        = "Enter a lower value."
	formStep       = "Enter a value on the required step."
)

// FormErrors collects the first error for each submitted field and a form-wide
// message. Use the field's HTML name when adding a field error.
type FormErrors struct {
	fields map[string]string
	form   string
}

// SetField records a nonempty message for a field without a prior error.
func (e *FormErrors) SetField(name, message string) {
	if message == "" || e.fields[name] != "" {
		return
	}
	if e.fields == nil {
		e.fields = make(map[string]string)
	}
	e.fields[name] = message
}

// SetForm records a form-wide message.
func (e *FormErrors) SetForm(message string) { e.form = message }

// Field returns the message for a field, if any.
func (e *FormErrors) Field(name string) string { return e.fields[name] }

// Form returns the form-wide message, if any.
func (e *FormErrors) Form() string { return e.form }

// Any reports whether the submission has any errors.
func (e *FormErrors) Any() bool { return e.form != "" || len(e.fields) != 0 }

// ScalarFormValue returns a single value for generated form decoders. A
// missing or empty optional value is skipped, except for checkbox presence.
func ScalarFormValue(values []string, required, checkbox bool, errs *FormErrors, name string) (string, bool) {
	switch {
	case len(values) > 1:
		errs.SetField(name, formDuplicate)
	case len(values) == 1 && (values[0] != "" || checkbox):
		return values[0], true
	case required:
		errs.SetField(name, formRequired)
	}
	return "", false
}

// CheckFormList applies required to a repeated field.
func CheckFormList(values []string, required bool, errs *FormErrors, name string) {
	if required && len(values) == 0 {
		errs.SetField(name, formRequired)
	}
}

// InvalidFormValue records a conversion error without exposing the input or
// the underlying parser's error message.
func (e *FormErrors) InvalidFormValue(name string) { e.SetField(name, formConversion) }

var (
	htmlEmail  = regexp.MustCompile("\\A[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\\z")
	htmlNumber = regexp.MustCompile(`\A-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?\z`)
)

// CheckFormText applies the generated constraints to a nonempty string.
func CheckFormText(value string, minlength, maxlength int, pattern *regexp.Regexp, inputType string) string {
	if minlength >= 0 || maxlength >= 0 {
		length := formLength(value)
		switch {
		case minlength >= 0 && length < minlength:
			return formTooShort
		case maxlength >= 0 && length > maxlength:
			return formTooLong
		}
	}
	if pattern != nil && !pattern.MatchString(value) {
		return formPattern
	}
	switch inputType {
	case "email":
		if !htmlEmail.MatchString(value) {
			return formEmail
		}
	case "url":
		u, err := url.Parse(value)
		if err != nil || !u.IsAbs() || strings.ContainsAny(value, " \t\r\n") {
			return formURL
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ftp", "ws", "wss":
			if u.Hostname() == "" {
				return formURL
			}
		}
	}
	return ""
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

// FormNumberRule holds immutable numeric bounds and a step for a generated field.
type FormNumberRule struct {
	min, max, step *big.Rat
}

// NewFormNumberRule parses numeric constraints checked by the generator.
func NewFormNumberRule(min, max, step string) FormNumberRule {
	var rule FormNumberRule
	rule.min, _ = new(big.Rat).SetString(min)
	rule.max, _ = new(big.Rat).SetString(max)
	rule.step, _ = new(big.Rat).SetString(step)
	return rule
}

// Check validates a finite, canonical numeric value without rounding integer
// bounds or using a floating-point remainder for decimal steps.
func (r FormNumberRule) Check(value string) string {
	n, _ := new(big.Rat).SetString(value)
	switch {
	case r.min != nil && n.Cmp(r.min) < 0:
		return formMin
	case r.max != nil && n.Cmp(r.max) > 0:
		return formMax
	case r.step != nil:
		if r.min != nil {
			n.Sub(n, r.min)
		}
		if !n.Quo(n, r.step).IsInt() {
			return formStep
		}
	}
	return ""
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
