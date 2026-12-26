package render

import (
	"fmt"
	"html"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// IslandOptions configures activation for a compiler-generated island.
type IslandOptions struct {
	On     Activation
	Module string
}

// WireState projects a compiler-validated DTO to plain JSON values. This keeps
// byte slices as arrays, nil slices as empty arrays, and user methods out of
// serialization. It also enforces the value limits of the browser wire format.
func WireState(value any) (any, error) {
	return projectWire(reflect.ValueOf(value))
}

const maxWireInteger = 1<<53 - 1

func projectWire(v reflect.Value) (any, error) {
	switch v.Kind() {
	case reflect.String:
		if !utf8.ValidString(v.String()) {
			return nil, fmt.Errorf("weftwood: wire string is not valid UTF-8")
		}
		return v.String(), nil
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := v.Int()
		if n >= -maxWireInteger && n <= maxWireInteger {
			return n, nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := v.Uint()
		if n <= maxWireInteger {
			return n, nil
		}
	case reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("weftwood: wire float must be finite")
		}
		return f, nil
	case reflect.Struct:
		obj := make(map[string]any, v.NumField())
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if !field.IsExported() || field.Anonymous {
				return nil, fmt.Errorf("weftwood: wire field %s must be exported and explicitly named", field.Name)
			}
			key, ok := WireKey(field.Name, string(field.Tag))
			if _, duplicate := obj[key]; !ok || duplicate {
				return nil, fmt.Errorf("weftwood: invalid or duplicate JSON key on wire field %s", field.Name)
			}
			val, err := projectWire(v.Field(i))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", field.Name, err)
			}
			obj[key] = val
		}
		return obj, nil
	case reflect.Slice:
		arr := make([]any, v.Len())
		for i := range arr {
			val, err := projectWire(v.Index(i))
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			arr[i] = val
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("weftwood: unsupported wire value %s", v.Kind())
	}
	return nil, fmt.Errorf("weftwood: wire integer exceeds ±(2^53-1)")
}

// WireKey returns the public wire name of a Go struct field.
func WireKey(field, tag string) (string, bool) {
	name, tagged := reflect.StructTag(tag).Lookup("json")
	if !tagged {
		name = field
	}
	if name == "" {
		return "", false
	}
	for i, c := range name {
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return "", false
	}
	return name, true
}

// GeneratedIslandAttrs writes compiler-generated island markers. An optional
// configuration sets the activation mode and a trusted manifest module URL.
func GeneratedIslandAttrs(w io.Writer, name string, state any, children Children, config []IslandOptions) error {
	if children != nil {
		return fmt.Errorf("weftwood: island %s does not accept children", name)
	}
	var options IslandOptions
	switch len(config) {
	case 0:
	case 1:
		options = config[0]
	default:
		return fmt.Errorf("weftwood: expected at most one island configuration")
	}
	return IslandAttrs(w, name, options.On, state, options.Module)
}

var islandEscape = strings.NewReplacer("\r", "&#13;", "\x00", "\uFFFD")

// IslandValue writes a shared scalar, preserving CR through the HTML parser
// and replacing NUL in both HTML and DOM writes.
func IslandValue[T string | bool | int64 | float64](w io.Writer, value T) error {
	switch value := any(value).(type) {
	case string:
		_, err := io.WriteString(w, islandEscape.Replace(html.EscapeString(value)))
		return err
	case bool:
		_, err := io.WriteString(w, strconv.FormatBool(value))
		return err
	case int64:
		_, err := io.WriteString(w, strconv.FormatInt(value, 10))
		return err
	case float64:
		_, err := io.WriteString(w, formatJSFloat(value))
		return err
	}
	panic("unreachable island value type")
}

// formatJSFloat formats a finite f as JavaScript's String(f) does.
func formatJSFloat(f float64) string {
	if f == 0 {
		return "0" // -0 too
	}
	if abs := math.Abs(f); abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	// Go pads the exponent to two digits.
	return strings.Replace(strconv.FormatFloat(f, 'e', -1, 64), "e-0", "e-", 1)
}

var inputLineBreaks = strings.NewReplacer("\r", "", "\n", "")

// IslandInputValue writes the canonical value of a single-line text input.
func IslandInputValue[T string | bool | int64 | float64](w io.Writer, value T) error {
	if text, ok := any(value).(string); ok {
		return IslandValue(w, inputLineBreaks.Replace(text))
	}
	return IslandValue(w, value)
}

// IslandKey returns the DOM identity used by both the SSR and browser list.
func IslandKey[T string | int64](value T) string {
	switch value := any(value).(type) {
	case string:
		return strings.ReplaceAll(value, "\x00", "\uFFFD")
	case int64:
		return strconv.FormatInt(value, 10)
	}
	panic("unreachable island key type")
}

// UniqueIslandKey rejects duplicate keys after conversion to DOM identity.
func UniqueIslandKey(seen map[string]struct{}, key string) error {
	if _, ok := seen[key]; ok {
		return fmt.Errorf("weftwood: duplicate list key %q", key)
	}
	seen[key] = struct{}{}
	return nil
}

// SortIslandBy stably sorts a copy by the supplied string order when enabled.
// Keys absent from the order follow the listed keys.
func SortIslandBy[S ~[]T, T any](items S, enabled bool, key func(T) string, order ...string) S {
	if !enabled {
		return items
	}
	rank := func(item T) int {
		index := slices.Index(order, key(item))
		if index < 0 {
			return len(order)
		}
		return index
	}
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b T) int { return rank(a) - rank(b) })
	return out
}

type expressionFault string

func (err expressionFault) Error() string { return "weftwood: " + string(err) }

// CatchIslandExpression turns a shared expression's arithmetic fault into a
// render error. An unrelated panic keeps its original behavior.
func CatchIslandExpression(err *error) {
	switch value := recover().(type) {
	case nil:
	case expressionFault:
		*err = value
	default:
		panic(value)
	}
}

// IntegerOp evaluates exact signed arithmetic in the browser-safe integer
// range. Division truncates toward zero and remainder has the dividend's sign.
func IntegerOp(op string, a, b int64) int64 {
	var result int64
	switch op {
	case "+":
		result = a + b
	case "-":
		result = a - b
	case "*":
		if b != 0 && (a > maxWireInteger/absWire(b) || a < -maxWireInteger/absWire(b)) {
			panic(expressionFault("integer exceeds ±(2^53-1)"))
		}
		result = a * b
	case "/", "%":
		if b == 0 {
			panic(expressionFault("integer division by zero"))
		}
		if op == "/" {
			return a / b
		}
		return a % b
	}
	if result < -maxWireInteger || result > maxWireInteger {
		panic(expressionFault("integer exceeds ±(2^53-1)"))
	}
	return result
}

func absWire(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// FloatNeg negates a float64 at run time so -0.0 retains its sign bit.
func FloatNeg(a float64) float64 { return -a }

// FloatOp evaluates float64 arithmetic with the browser's result. A call keeps
// Go from folding constants exactly, and the conversions from fusing two
// operations into one. Like the browser, it fails if the result is not finite.
func FloatOp(op string, a, b float64) float64 {
	var result float64
	switch op {
	case "+":
		result = float64(a + b)
	case "-":
		result = float64(a - b)
	case "*":
		result = float64(a * b)
	case "/":
		result = float64(a / b)
	}
	if math.IsNaN(result) || math.IsInf(result, 0) {
		panic(expressionFault("float result is not finite, as after a division by zero"))
	}
	return result
}
