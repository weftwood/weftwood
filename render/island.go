package render

import (
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// IslandOptions configures activation for a compiler-generated island.
type IslandOptions struct {
	On     Activation
	Module string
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

// IslandValue writes a shared scalar, preserving CR through the HTML parser
// and replacing NUL in both HTML and DOM writes.
func IslandValue[T string | bool | int64 | float64](w io.Writer, value T) error {
	switch value := any(value).(type) {
	case string:
		return escape(w, value, &islandEscapes)
	case bool:
		_, err := io.WriteString(w, strconv.FormatBool(value))
		return err
	case int64:
		return writeInt(w, value)
	case float64:
		_, err := io.WriteString(w, formatJSFloat(value))
		return err
	}
	panic("unreachable island value type")
}

// CalcValue writes the result of weft:calc as the browser does. For a number that
// browsers do not have, both leave the output empty.
func CalcValue[T ~string | ~bool | ~int | ~int64 | ~float64](w io.Writer, value T) error {
	switch v := reflect.ValueOf(value); v.Kind() {
	case reflect.String:
		return IslandValue(w, v.String())
	case reflect.Bool:
		return IslandValue(w, v.Bool())
	case reflect.Float64:
		if f := v.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return IslandValue(w, f)
		}
	default:
		if n := v.Int(); n >= -maxWireInteger && n <= maxWireInteger {
			return IslandValue(w, n)
		}
	}
	return nil
}

// CalcArgs writes the values of the page that the function of weft:calc gets. Like the
// props of an island, they must be what browsers can have.
func CalcArgs(w io.Writer, args ...any) error {
	b := wireJSON("[")
	for i, arg := range args {
		if i > 0 {
			b = append(b, ',')
		}
		var err error
		if b, err = appendWire(b, reflect.ValueOf(arg)); err != nil {
			return fmt.Errorf("weft:calc: %w", err)
		}
	}
	if _, err := io.WriteString(w, ` data-weft-args="`); err != nil {
		return err
	}
	if err := Text(w, string(append(b, ']'))); err != nil {
		return err
	}
	_, err := io.WriteString(w, `"`)
	return err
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

var textareaLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// IslandTextarea writes the text of a textarea with the line breaks that a
// browser reports for it. HTML drops the first newline after the opening tag.
func IslandTextarea[T string | bool | int64 | float64](w io.Writer, value T) error {
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	if text, ok := any(value).(string); ok {
		return IslandValue(w, textareaLineBreaks.Replace(text))
	}
	return IslandValue(w, value)
}

type choiceValue interface {
	textValue | ~bool | ~float64
}

// Choice returns the text of value={...} on a select, which Option compares.
func Choice[T choiceValue](value T) string {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return strings.ReplaceAll(v.String(), "\x00", "\uFFFD")
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Float64:
		return formatJSFloat(v.Float())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	default:
		return strconv.FormatUint(v.Uint(), 10)
	}
}

// Option writes the value attribute of an option, and selected if the option is
// the choice of its select.
func Option[T choiceValue](w io.Writer, value T, choice string) error {
	text := Choice(value)
	if _, err := io.WriteString(w, ` value="`); err != nil {
		return err
	}
	if err := escape(w, text, &islandEscapes); err != nil {
		return err
	}
	end := `"`
	if text == choice {
		end = `" selected`
	}
	_, err := io.WriteString(w, end)
	return err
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
