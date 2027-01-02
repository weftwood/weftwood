package address

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestNewField(t *testing.T) {
	tag := func(s string) reflect.StructTag { return reflect.StructTag(s) }
	for _, test := range []struct {
		name, kind, tag string
		key, def        string
		oneOf           []string
		min, max        float64 // -Inf and +Inf when unset
	}{
		{name: "plain string", kind: "string"},
		{name: "named", kind: "string", tag: `name:"Sort"`, key: "Sort"},
		{name: "lowercased", kind: "string", tag: `name:"x"`, key: "x"},
		{name: "string oneof", kind: "string", tag: `oneof:"a b"`, oneOf: []string{"a", "b"}},
		{name: "slice oneof", kind: "[]string", tag: `oneof:"a b"`, oneOf: []string{"a", "b"}},
		{name: "string default", kind: "string", tag: `default:"a" oneof:"a"`, def: "a", oneOf: []string{"a"}},
		{name: "bool", kind: "bool"},
		{name: "int", kind: "int"},
		{name: "int64 default", kind: "int64", tag: `default:"3"`, def: "3"},
		{name: "float64", kind: "float64", tag: `min:"-1.5" max:"2.5"`, min: -1.5, max: 2.5},
		{name: "equal bounds", kind: "int", tag: `min:"5" max:"5"`, min: 5, max: 5},
		{name: "time", kind: "time.Time"},
	} {
		if test.min == 0 && test.max == 0 {
			test.min, test.max = math.Inf(-1), math.Inf(1)
		}
		t.Run(test.name, func(t *testing.T) {
			got, err := NewField("Q", test.kind, tag(test.tag))
			if err != nil {
				t.Fatalf("NewField: %v", err)
			}
			if got.Key != test.key && !(test.key == "" && got.Key == "q") {
				t.Errorf("key %q", got.Key)
			}
			if got.Default != test.def {
				t.Errorf("default %q, want %q", got.Default, test.def)
			}
			if !reflect.DeepEqual(got.oneOf, test.oneOf) {
				t.Errorf("oneOf %#v, want %#v", got.oneOf, test.oneOf)
			}
			if got.min != test.min || got.max != test.max {
				t.Errorf("range [%v,%v], want [%v,%v]", got.min, got.max, test.min, test.max)
			}
		})
	}
}

func TestNewFieldMistakes(t *testing.T) {
	for _, test := range []struct{ name, kind, tag, message string }{
		{"bad kind", "int32", ``, "a query value is"},
		{"tag syntax", "int", `default=1`, "invalid struct tag syntax"},
		{"typo", "int", `defualt:"1"`, `the tag defualt:"1" does not work`},
		{"name empty", "string", `name:""`, `the tag name:""`},
		{"name with space", "string", `name:"a b"`, `the tag name:"a b"`},
		{"min NaN", "int", `min:"NaN"`, "min must be a number"},
		{"max NaN", "int", `max:"NaN"`, "max must be a number"},
		{"min Inf", "int", `min:"Inf"`, "min must be a number"},
		{"min -Inf", "int", `min:"-Inf"`, "min must be a number"},
		{"max +Inf", "float64", `max:"+Inf"`, "max must be a number"},
		{"min no number", "int", `min:"one"`, "min must be a number"},
		{"int min above max", "int", `min:"10" max:"5"`, "min must not be greater than max"},
		{"int64 min above max", "int64", `min:"10" max:"5"`, "min must not be greater than max"},
		{"float min above max", "float64", `min:"10.5" max:"5.5"`, "min must not be greater than max"},
		{"empty oneof string", "string", `oneof:""`, "oneof must list at least one value"},
		{"blank oneof string", "string", `oneof:"  \t "`, "oneof must list at least one value"},
		{"empty oneof slice", "[]string", `oneof:""`, "oneof must list at least one value"},
		{"blank oneof slice", "[]string", `oneof:"  \t "`, "oneof must list at least one value"},
		{"default not in oneof", "string", `oneof:"a b" default:"c"`, `the default "c" is not a value`},
		{"default of a bool", "bool", `default:"true"`, "the tag default:\"true\" does not work"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewField("Q", test.kind, reflect.StructTag(test.tag)); err == nil || !strings.Contains(err.Error(), test.message) {
				t.Errorf("got %v, want %q", err, test.message)
			}
		})
	}
}

func TestClean(t *testing.T) {
	for _, test := range []struct {
		kind, tag, text, want string
	}{
		{"string", ``, "a", "a"},
		{"string", ``, "", ""},
		{"string", `oneof:"a b"`, "b", "b"},
		{"string", `oneof:"a b"`, "c", ""},
		{"[]string", `oneof:"a b"`, "a", "a"},
		{"[]string", `oneof:"a b"`, "c", ""},
		{"bool", ``, "true", "true"},
		{"bool", ``, "on", "true"},
		{"bool", ``, "1", "true"},
		{"bool", ``, "false", ""},
		{"bool", ``, "", ""},
		{"int", `min:"2" max:"4"`, "3", "3"},
		{"int", `min:"2" max:"4"`, "1", ""},
		{"int", `min:"2" max:"4"`, "5", ""},
		{"int", ``, "0", ""},
		{"int", `min:"2"`, "-1", ""},
		{"int64", `min:"-5"`, "-5", "-5"},
		{"float64", ``, "2.5", "2.5"},
		{"float64", ``, "NaN", ""},
		{"float64", ``, "Inf", ""},
		{"float64", `max:"1"`, "2", ""},
		{"float64", `min:"-1"`, "-1", "-1"},
		{"time.Time", ``, "2024-01-02", "2024-01-02"},
		{"time.Time", ``, "not a date", ""},
	} {
		t.Run(test.kind+" "+test.tag+" "+test.text, func(t *testing.T) {
			f, err := NewField("Q", test.kind, reflect.StructTag(test.tag))
			if err != nil {
				t.Fatalf("NewField: %v", err)
			}
			if got := f.Clean(test.text); got != test.want {
				t.Errorf("Clean(%q) = %q, want %q", test.text, got, test.want)
			}
		})
	}
}

func TestDefaultCleaned(t *testing.T) {
	f, err := NewField("Q", "int", reflect.StructTag(`default:"-3"`))
	if err != nil || f.Default != "-3" || f.Key != "q" {
		t.Errorf("got %#v, %v", f, err)
	}
	if _, err := NewField("Q", "time.Time", reflect.StructTag(`default:"2024-01-02"`)); err == nil {
		t.Error("a time.Time field should not take a default")
	}
}
