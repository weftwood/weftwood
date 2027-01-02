// Package address has the rules for the typed query values of a page. The compiler
// checks the fields with it, and package route reads and writes addresses with it.
package address

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Field is a field of a Query struct.
type Field struct {
	Key     string // in the address
	Default string // or "" for the zero value

	kind     string
	oneOf    []string
	min, max float64
}

// NewField checks the field name of the Go type kind, such as "time.Time".
func NewField(name, kind string, tag reflect.StructTag) (Field, error) {
	f := Field{Key: strings.ToLower(name), kind: kind, min: math.Inf(-1), max: math.Inf(1)}
	if !slices.Contains([]string{"string", "[]string", "bool", "int", "int64", "float64", "time.Time"}, kind) {
		return f, fmt.Errorf("a query value is a string, bool, int, int64, float64, time.Time or []string")
	}
	number := kind == "int" || kind == "int64" || kind == "float64"
	value := ""
	for rest := strings.TrimSpace(string(tag)); rest != ""; rest = strings.TrimSpace(rest) {
		key, quoted, ok := strings.Cut(rest, ":")
		text, err := strconv.QuotedPrefix(quoted)
		if !ok || err != nil {
			return f, fmt.Errorf("invalid struct tag syntax")
		}
		rest = quoted[len(text):]
		text, _ = strconv.Unquote(text)
		switch {
		case key == "name" && text != "" && !strings.ContainsAny(text, " \t\r\n"):
			f.Key = text
		case key == "default" && (number || kind == "string"):
			value = text
		case key == "oneof" && strings.HasSuffix(kind, "string"):
			f.oneOf = strings.Fields(text)
			if len(f.oneOf) == 0 {
				return f, fmt.Errorf("oneof must list at least one value")
			}
		case (key == "min" || key == "max") && number:
			n, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return f, fmt.Errorf("%s must be a number", key)
			}
			if key == "min" {
				f.min = n
			} else {
				f.max = n
			}
		default:
			return f, fmt.Errorf("the tag %s:%q does not work for the type %s; there are name, default (strings and numbers), oneof (strings), and min and max (numbers)", key, text, kind)
		}
	}
	if f.min > f.max {
		return f, fmt.Errorf("min must not be greater than max")
	}
	if f.Default = f.Clean(value); f.Default != value {
		return f, fmt.Errorf("the default %q is not a value that the field can have", value)
	}
	return f, nil
}

// Clean returns the one way to write a value, or "" if the field cannot have it or
// if it is the zero value, which stands for the default.
func (f Field) Clean(text string) string {
	switch f.kind {
	case "bool":
		if text == "true" || text == "on" || text == "1" { // "on" is a checkbox
			return "true"
		}
		return ""
	case "int", "int64":
		bits := 64
		if f.kind == "int" {
			bits = strconv.IntSize
		}
		n, err := strconv.ParseInt(text, 10, bits)
		if err != nil || n == 0 || float64(n) < f.min || float64(n) > f.max {
			return ""
		}
		return strconv.FormatInt(n, 10)
	case "float64":
		n, err := strconv.ParseFloat(text, 64)
		if err != nil || n == 0 || math.IsNaN(n) || math.IsInf(n, 0) || n < f.min || n > f.max {
			return ""
		}
		return strconv.FormatFloat(n, 'g', -1, 64)
	case "time.Time":
		if t, err := time.Parse(time.DateOnly, text); err != nil || t.IsZero() {
			return ""
		}
	default:
		if f.oneOf != nil && !slices.Contains(f.oneOf, text) {
			return ""
		}
	}
	return text
}
