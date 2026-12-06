package route

import (
	"strings"
	"testing"
)

func TestFormErrorsFieldHandles(t *testing.T) {
	title := GeneratedFormField("title")
	foreign := GeneratedFormField("title")
	errs := NewFormErrors([]Field{title})
	errs.SetField(foreign, "")
	if errs.Any() {
		t.Fatal("empty message created an error")
	}
	errs.SetField(title, "Enter a title.")
	errs.SetField(title, "This must be ignored.")
	if got := errs.Field(title); got != "Enter a title." || errs.Form() != "" || !errs.Any() {
		t.Fatalf("valid field error = %q, form error = %q, any = %t", got, errs.Form(), errs.Any())
	}

	for _, tc := range []struct {
		name  string
		field Field
	}{
		{"foreign handle with the same HTML name", foreign},
		{"unknown HTML name", GeneratedFormField("titel")},
		{"zero handle", Field{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := NewFormErrors([]Field{title})
			errs.SetField(tc.field, "The title is invalid.")
			errs.SetField(tc.field, "This must be ignored.")
			if got := errs.Form(); got != "The title is invalid." || !errs.Any() {
				t.Fatalf("form error = %q, any = %t", got, errs.Any())
			}
			if errs.Field(tc.field) != "" || errs.Field(title) != "" {
				t.Fatal("unrecognized handle created a field error")
			}
			errs.SetForm("Try again later.")
			errs.SetField(tc.field, "The title is invalid.")
			if got := errs.Form(); got != "Try again later." {
				t.Fatalf("existing form error was replaced by %q", got)
			}
		})
	}
}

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
