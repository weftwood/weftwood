package render

import (
	"io"
	"reflect"
	"strconv"
)

// Children renders a component's child markup to the supplied writer.
type Children func(io.Writer) error

// WriteChildren renders children when a caller supplied them.
func WriteChildren(w io.Writer, children Children) error {
	if children == nil {
		return nil
	}
	return children(w)
}

type textValue interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

// Value writes a string or a decimal integer with HTML escaping.
// The type constraint also admits named types with those underlying types.
func Value[T textValue](w io.Writer, value T) error {
	switch value := any(value).(type) {
	case string:
		return Text(w, value)
	case int:
		return writeInt(w, int64(value))
	}
	return writeValue(w, reflect.ValueOf(value))
}

// StyleValue writes the value of a CSS variable or of an SVG attribute, which can also be
// a float.
func StyleValue[T textValue | ~float32 | ~float64](w io.Writer, value T) error {
	switch value := any(value).(type) {
	case string:
		return Text(w, value)
	case int:
		return writeInt(w, int64(value))
	}
	return writeValue(w, reflect.ValueOf(value))
}

func writeValue(w io.Writer, v reflect.Value) error {
	switch v.Kind() {
	case reflect.String:
		return Text(w, v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return writeInt(w, v.Int())
	case reflect.Float32, reflect.Float64:
		return Text(w, strconv.FormatFloat(v.Float(), 'g', -1, v.Type().Bits()))
	default:
		return Text(w, strconv.FormatUint(v.Uint(), 10))
	}
}

// URL writes a sanitized, HTML-escaped string to a quoted URL attribute.
func URL[T ~string](w io.Writer, value T) error {
	return Text(w, SafeURL(string(value)))
}

// ImageURL is URL for the src of an <img>. See SafeImageURL.
func ImageURL[T ~string](w io.Writer, value T) error {
	return Text(w, SafeImageURL(string(value)))
}

// NoChildren returns an empty child callback.
func NoChildren() Children { return nil }
