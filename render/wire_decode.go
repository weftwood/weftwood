package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
)

// EncodeWire encodes a value like [WireState].
func EncodeWire(value any) ([]byte, error) {
	out, err := WireState(value)
	if err != nil {
		return nil, err
	}
	return out.(wireJSON), nil
}

// DecodeWire sets values, which must be settable, from a JSON array with one
// element for each. It is the reverse of [EncodeWire], and as strict: every field
// must be there, no others may, and numbers must fit. Methods such as
// UnmarshalJSON are not called.
func DecodeWire(data []byte, values []reflect.Value) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var args []any
	if err := decoder.Decode(&args); err != nil || args == nil { // null gives nil
		return errors.New("the arguments are not a JSON array")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("there is data after the arguments")
	}
	if len(args) != len(values) {
		return fmt.Errorf("got %d arguments, want %d", len(args), len(values))
	}
	for i, arg := range args {
		if err := setWire(values[i], arg); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	return nil
}

func setWire(v reflect.Value, x any) error {
	switch v.Kind() {
	case reflect.String:
		if s, ok := x.(string); ok {
			v.SetString(s)
			return nil
		}
		return errors.New("want a string")
	case reflect.Bool:
		if b, ok := x.(bool); ok {
			v.SetBool(b)
			return nil
		}
		return errors.New("want a boolean")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		number, _ := x.(json.Number)
		n, err := strconv.ParseInt(string(number), 10, 64)
		if err != nil || n < -maxWireInteger || n > maxWireInteger || v.OverflowInt(n) {
			return fmt.Errorf("want an integer that fits %s", v.Kind())
		}
		v.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		number, _ := x.(json.Number)
		n, err := strconv.ParseUint(string(number), 10, 64)
		if err != nil || n > maxWireInteger || v.OverflowUint(n) {
			return fmt.Errorf("want an integer that fits %s", v.Kind())
		}
		v.SetUint(n)
		return nil
	case reflect.Float64:
		number, _ := x.(json.Number)
		f, err := strconv.ParseFloat(string(number), 64)
		if err != nil || math.IsInf(f, 0) {
			return errors.New("want a finite number")
		}
		v.SetFloat(f)
		return nil
	case reflect.Slice:
		items, ok := x.([]any)
		if !ok {
			return errors.New("want an array")
		}
		v.Set(reflect.MakeSlice(v.Type(), len(items), len(items)))
		for i, item := range items {
			if err := setWire(v.Index(i), item); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
		return nil
	case reflect.Struct:
		s := wireStructOf(v.Type())
		if s.err != nil {
			return s.err
		}
		object, ok := x.(map[string]any)
		if !ok {
			return errors.New("want an object")
		}
		for _, field := range s.fields {
			key := field.key[1 : len(field.key)-2]
			item, ok := object[key]
			if !ok {
				return fmt.Errorf("%s is missing", key)
			}
			if err := setWire(v.Field(field.index), item); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		if len(object) != len(s.fields) {
			return errors.New("the object has unknown fields")
		}
		return nil
	}
	return fmt.Errorf("weftwood: unsupported wire value %s", v.Kind())
}
