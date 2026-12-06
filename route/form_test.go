package route

import (
	"strings"
	"testing"
)

func TestFormLengthMatchesHTML(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"", 0},
		{"abc", 3},
		{"é", 1},
		{"😀😀", 4},
		{"a\r\nb", 3},
		{"a\nb", 3},
		{"\r", 1},
		{strings.Repeat("a\r\n", 1000), 2000},
	} {
		if got := formLength(tc.value); got != tc.want {
			t.Errorf("formLength(%q) = %d, want %d", tc.value, got, tc.want)
		}
	}
	if msg := CheckFormText("😀😀", 3, -1, nil, ""); msg != "" {
		t.Errorf("two emoji are 4 code units and satisfy minlength 3, got %q", msg)
	}
	if msg := CheckFormText(strings.Repeat("a\r\n", 1000), -1, 2000, nil, ""); msg != "" {
		t.Errorf("a textarea of 2000 units with CRLF breaks should satisfy maxlength 2000, got %q", msg)
	}
	if msg := CheckFormText(strings.Repeat("😀", 1001), -1, 2001, nil, ""); msg != formTooLong {
		t.Errorf("1001 emoji are 2002 code units, got %q", msg)
	}
}
