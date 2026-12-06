package render

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSafeURL(t *testing.T) {
	src, err := os.ReadFile("testdata/safe-url.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]string
	if err := json.Unmarshal(src, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tt := range cases {
		input, want := tt[0], tt[1]
		t.Run(input, func(t *testing.T) {
			if got := SafeURL(input); got != want {
				t.Errorf("SafeURL(%q) = %q, want %q", input, got, want)
			}
		})
	}
}
