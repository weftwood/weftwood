package render

import (
	"encoding/json"
	"testing"
)

type wireWithMarshaler struct {
	Values []byte `json:"values"`
	Empty  []bool `json:"empty"`
}

func (wireWithMarshaler) MarshalJSON() ([]byte, error) {
	return []byte(`{"unexpected":"custom marshaler output"}`), nil
}

func TestWireProjection(t *testing.T) {
	state, err := WireState(wireWithMarshaler{Values: []byte{0, 255}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(state)
	if err != nil || string(got) != `{"empty":[],"values":[0,255]}` {
		t.Fatalf("WireState = %s, %v", got, err)
	}
	for _, invalid := range []any{
		struct{ private string }{"private"},
		struct {
			Field string `json:"-"`
		}{"omitted"},
		struct {
			First  int `json:"same"`
			Second int `json:"same"`
		}{},
	} {
		if _, err := WireState(invalid); err == nil {
			t.Errorf("accepted a field outside the wire contract: %T", invalid)
		}
	}
}
