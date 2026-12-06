package render

import "testing"

func TestSafeURL(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"/tasks/42?a=1&b=2", "/tasks/42?a=1&b=2"},
		{"./local:detail", "./local:detail"},
		{"//example.test/path", "//example.test/path"},
		{"#heading", "#heading"},
		{"?continue=javascript:example", "?continue=javascript:example"},
		{"  HTTPS://example.test/  ", "HTTPS://example.test/"},
		{"mailto:someone@example.test", "mailto:someone@example.test"},
		{"tel:+123456", "tel:+123456"},
		{"", ""},
		{"javascript:example", "#ZgotmplZ"},
		{"  JaVaScRiPt:example", "#ZgotmplZ"},
		{"java\tscript:example", "#ZgotmplZ"},
		{"java\nscript:example", "#ZgotmplZ"},
		{"\x00javascript:example", "#ZgotmplZ"},
		{"\r\t/path", "#ZgotmplZ"},
		{"vbscript:example", "#ZgotmplZ"},
		{"data:image/png;base64,example", "#ZgotmplZ"},
		{"blob:https://example.test/id", "#ZgotmplZ"},
		{"file:///path", "#ZgotmplZ"},
		{"about:blank", "#ZgotmplZ"},
		{"%6aavascript:example", "#ZgotmplZ"},
	} {
		t.Run(tt.input, func(t *testing.T) {
			if got := SafeURL(tt.input); got != tt.want {
				t.Errorf("SafeURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
