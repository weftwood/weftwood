package render

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// wireJSON is state that WireState has encoded. Like the output of
// json.Marshal, it has no <, > or &.
type wireJSON []byte

// MarshalJSON returns the encoded state.
func (w wireJSON) MarshalJSON() ([]byte, error) { return w, nil }

// WireState encodes a compiler-validated DTO as plain JSON. This keeps byte
// slices as arrays, nil slices as empty arrays, and user methods out of
// serialization. It also enforces the value limits of the browser wire format.
// With keys, sorted, it encodes only those fields.
func WireState(value any, keys ...string) (any, error) {
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Struct {
		return appendWire(nil, v)
	}
	// Start with the size that the last state of this type had.
	s := wireStructOf(v.Type())
	out, err := appendWireStruct(make(wireJSON, 0, max(64, s.size.Load())), v, s, keys)
	if err != nil {
		return nil, err
	}
	s.size.Store(int64(min(len(out)+len(out)/8, 1<<20)))
	return out, nil
}

// NoState is the state of an island whose browser code reads none of its props.
var NoState any = wireJSON(nil)

const maxWireInteger = 1<<53 - 1

// wireStruct is how to encode one struct type.
type wireStruct struct {
	fields []wireField // by key, as json.Marshal orders a map
	err    error
	size   atomic.Int64
}

type wireField struct {
	index     int
	name, key string // key is quoted, with its colon
}

var wireStructs sync.Map // reflect.Type to *wireStruct

func wireStructOf(t reflect.Type) *wireStruct {
	if s, ok := wireStructs.Load(t); ok {
		return s.(*wireStruct)
	}
	s := &wireStruct{}
	seen := map[string]bool{}
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() || field.Anonymous {
			s.err = fmt.Errorf("weftwood: wire field %s must be exported and explicitly named", field.Name)
			break
		}
		key, ok := WireKey(field.Name, string(field.Tag))
		if !ok || seen[key] {
			s.err = fmt.Errorf("weftwood: invalid or duplicate JSON key on wire field %s", field.Name)
			break
		}
		seen[key] = true
		s.fields = append(s.fields, wireField{i, field.Name, `"` + key + `":`})
	}
	slices.SortFunc(s.fields, func(a, b wireField) int {
		return cmp.Compare(a.key[1:len(a.key)-2], b.key[1:len(b.key)-2])
	})
	got, _ := wireStructs.LoadOrStore(t, s)
	return got.(*wireStruct)
}

func appendWire(b wireJSON, v reflect.Value) (wireJSON, error) {
	switch v.Kind() {
	case reflect.String:
		s := v.String()
		if !utf8.ValidString(s) {
			return nil, fmt.Errorf("weftwood: wire string is not valid UTF-8")
		}
		return appendWireString(b, s), nil
	case reflect.Bool:
		return strconv.AppendBool(b, v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n := v.Int(); n >= -maxWireInteger && n <= maxWireInteger {
			return strconv.AppendInt(b, n, 10), nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n := v.Uint(); n <= maxWireInteger {
			return strconv.AppendUint(b, n, 10), nil
		}
	case reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("weftwood: wire float must be finite")
		}
		format := byte('f')
		if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
			format = 'e'
		}
		b = strconv.AppendFloat(b, f, format, -1, 64)
		// Go pads the exponent to two digits: 1e-07.
		if n := len(b); format == 'e' && b[n-3] == '-' && b[n-2] == '0' {
			b = append(b[:n-2], b[n-1])
		}
		return b, nil
	case reflect.Struct:
		return appendWireStruct(b, v, wireStructOf(v.Type()), nil)
	case reflect.Slice:
		b = append(b, '[')
		for i := range v.Len() {
			if i > 0 {
				b = append(b, ',')
			}
			var err error
			if b, err = appendWire(b, v.Index(i)); err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
		}
		return append(b, ']'), nil
	default:
		return nil, fmt.Errorf("weftwood: unsupported wire value %s", v.Kind())
	}
	return nil, fmt.Errorf("weftwood: wire integer exceeds ±(2^53-1)")
}

func appendWireStruct(b wireJSON, v reflect.Value, s *wireStruct, keys []string) (wireJSON, error) {
	if s.err != nil {
		return nil, s.err
	}
	b = append(b, '{')
	start, used := len(b), 0
	for _, field := range s.fields {
		if len(keys) > 0 {
			if used == len(keys) || field.key[1:len(field.key)-2] != keys[used] {
				continue
			}
			used++
		}
		if len(b) > start {
			b = append(b, ',')
		}
		var err error
		if b, err = appendWire(append(b, field.key...), v.Field(field.index)); err != nil {
			return nil, fmt.Errorf("%s: %w", field.name, err)
		}
	}
	if used < len(keys) {
		return nil, fmt.Errorf("weftwood: no wire field %s", keys[used])
	}
	return append(b, '}'), nil
}

const hexDigits = "0123456789abcdef"

// appendWireString appends the valid UTF-8 string s as JSON, escaping what
// json.Marshal escapes.
func appendWireString(b wireJSON, s string) wireJSON {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= ' ' && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' && c != 0xE2 {
			continue
		}
		if c == 0xE2 {
			// U+2028 and U+2029 end a line in old JavaScript.
			if i+2 < len(s) && s[i+1] == 0x80 && s[i+2]&^1 == 0xA8 {
				b = append(append(b, s[start:i]...), `\u202`...)
				b = append(b, hexDigits[s[i+2]&0xF])
				i += 2
				start = i + 1
			}
			continue
		}
		b = append(b, s[start:i]...)
		start = i + 1
		switch c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\b':
			b = append(b, '\\', 'b')
		case '\f':
			b = append(b, '\\', 'f')
		case '\n':
			b = append(b, '\\', 'n')
		case '\r':
			b = append(b, '\\', 'r')
		case '\t':
			b = append(b, '\\', 't')
		default:
			b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF])
		}
	}
	return append(append(b, s[start:]...), '"')
}
