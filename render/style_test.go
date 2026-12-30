package render

import (
	"strings"
	"testing"
)

func TestStyleValue(t *testing.T) {
	type percent float32
	type color string
	var b strings.Builder
	for _, write := range []func() error{
		func() error { return StyleValue(&b, 78) },
		func() error { return StyleValue(&b, uint8(3)) },
		func() error { return StyleValue(&b, -0.5) },
		func() error { return StyleValue(&b, percent(78.1)) },
		func() error { return StyleValue(&b, color(`"<`)) },
	} {
		if err := write(); err != nil {
			t.Fatal(err)
		}
		b.WriteByte(' ')
	}
	if want := "78 3 -0.5 78.1 &#34;&lt; "; b.String() != want {
		t.Errorf("got %s, want %s", &b, want)
	}
}
