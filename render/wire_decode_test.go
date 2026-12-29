package render

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type loudName string

func (*loudName) UnmarshalJSON([]byte) error { return errors.New("called") }

type decoded struct {
	Name  loudName `json:"name"`
	Bytes []byte
	Rows  []struct{ N int64 }
	F     float64
	U     uint16
	OK    bool
}

func TestDecodeWire(t *testing.T) {
	in := decoded{"é\u2028<", []byte{0, 255}, []struct{ N int64 }{{-maxWireInteger}, {maxWireInteger}}, 1e-7, 65535, true}
	data, err := EncodeWire([]decoded{in})
	if err != nil {
		t.Fatal(err)
	}
	var out decoded
	if err := DecodeWire(data, []reflect.Value{reflect.ValueOf(&out).Elem()}); err != nil || !reflect.DeepEqual(in, out) {
		t.Errorf("%s gives %+v, %v", data, out, err)
	}

	for data, want := range map[string]string{
		`["a"]`:        "want an object",
		`[null]`:       "want an object",
		`[{}]`:         " is missing",
		`null`:         "not a JSON array",
		`[1] 2`:        "data after",
		`{"name":"x"}`: "not a JSON array",
		`[{"name":"x"`: "not a JSON array",
		``:             "not a JSON array",
		`[{"name":"x","Bytes":"AA==","Rows":[],"F":1,"U":1,"OK":true}]`:                   "Bytes: want an array",
		`[{"name":"x","Bytes":[256],"Rows":[],"F":1,"U":1,"OK":true}]`:                    "Bytes: [0]: want an integer that fits uint8",
		`[{"name":"x","Bytes":null,"Rows":[],"F":1,"U":1,"OK":true}]`:                     "Bytes: want an array",
		`[{"name":"x","Bytes":[],"Rows":[{"N":1.5}],"F":1,"U":1,"OK":true}]`:              "Rows: [0]: N: want an integer",
		`[{"name":"x","Bytes":[],"Rows":[{"N":9007199254740992}],"F":1,"U":1,"OK":true}]`: "N: want an integer",
		`[{"name":"x","Bytes":[],"Rows":[],"F":null,"U":1,"OK":true}]`:                    "F: want a finite number",
		`[{"name":"x","Bytes":[],"Rows":[],"F":1e999,"U":1,"OK":true}]`:                   "F: want a finite number",
		`[{"name":"x","Bytes":[],"Rows":[],"F":1,"U":-1,"OK":true}]`:                      "U: want an integer",
		`[{"name":"x","Bytes":[],"Rows":[],"F":1,"U":1,"OK":0}]`:                          "OK: want a boolean",
		`[{"name":1,"Bytes":[],"Rows":[],"F":1,"U":1,"OK":true}]`:                         "name: want a string",
		`[{"name":"x","Bytes":[],"Rows":[],"F":1,"U":1,"OK":true,"More":1}]`:              "unknown fields",
	} {
		var out decoded
		if err := DecodeWire([]byte(data), []reflect.Value{reflect.ValueOf(&out).Elem()}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", data, err, want)
		}
	}
}
