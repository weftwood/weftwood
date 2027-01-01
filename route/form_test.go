package route

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFormErrorsFieldHandles(t *testing.T) {
	title := GeneratedFormField("title")
	foreign := GeneratedFormField("title")
	errs := NewFormErrors(nil, []Field{title})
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
			errs := NewFormErrors(nil, []Field{title})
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
	if msg := CheckFormText("😀😀", 3, -1, nil, ""); msg.Rule != "" {
		t.Errorf("two emoji are 4 code units and satisfy minlength 3, got %+v", msg)
	}
	if msg := CheckFormText(strings.Repeat("a\r\n", 1000), -1, 2000, nil, ""); msg.Rule != "" {
		t.Errorf("a textarea of 2000 units with CRLF breaks should satisfy maxlength 2000, got %+v", msg)
	}
	if msg := CheckFormText(strings.Repeat("😀", 1001), -1, 2001, nil, ""); msg.Rule != "maxlength" || msg.Limit != "2001" {
		t.Errorf("1001 emoji are 2002 code units, got %+v", msg)
	}
}

func TestFormTime(t *testing.T) {
	for _, tc := range []struct{ inputType, raw, want string }{
		{"date", "2026-02-28", "2026-02-28T00:00:00Z"},
		{"date", "2026-02-29", ""},
		{"date", "0000-01-01", ""},
		{"date", "2026-2-8", ""},
		{"date", "2026-02-28T10:00", ""},
		{"date", "", ""},
		{"time", "09:05", "0000-01-01T09:05:00Z"},
		{"time", "09:05:07.5", "0000-01-01T09:05:07.5Z"},
		{"time", "9:05", ""},
		{"time", "9:05:07", ""},
		{"time", "09:05:07,5", ""},
		{"time", "24:00", ""},
		{"time", "T09:05", ""},
		{"datetime-local", "2026-12-06T18:30", "2026-12-06T18:30:00Z"},
		{"datetime-local", "2026-12-06T18:30:59.123", "2026-12-06T18:30:59.123Z"},
		{"datetime-local", "2026-12-06 18:30", ""},
		{"datetime-local", "2026-12-06T18:30Z", ""},
		{"datetime-local", "2026-12-06T", ""},
	} {
		got, ok := ParseFormTime(tc.inputType, tc.raw)
		if ok != (tc.want != "") || ok && got.Format(time.RFC3339Nano) != tc.want {
			t.Errorf("%s %q = %v, %t; want %q", tc.inputType, tc.raw, got, ok, tc.want)
		}
	}
}

func TestFormTimeRule(t *testing.T) {
	for _, tc := range []struct{ inputType, min, max, step, raw, want string }{
		{"date", "", "", "", "9999-12-31", ""},
		{"date", "2026-01-05", "2026-01-19", "7", "2026-01-19", ""},
		{"date", "2026-01-05", "2026-01-19", "7", "2026-01-18", formStep},
		{"date", "2026-01-05", "", "", "2026-01-04", "Enter a later date."},
		{"date", "", "2026-01-05", "", "2026-01-06", "Enter an earlier date."},
		{"date", "", "", "2", "1970-01-03", ""},
		{"date", "", "", "2", "1969-12-31", formStep},
		{"date", "", "", "2", "9999-12-31", ""},
		{"time", "00:00", "00:00", "", "00:01", "Enter an earlier time."},
		{"time", "", "", "25000", "06:56:40", ""},
		{"time", "", "", "25000", "06:56", formStep},
		{"time", "08:10", "", "900", "08:25", ""},
		{"datetime-local", "2026-01-05T10:00", "", "", "2026-01-05T09:59:59.999", "Enter a later date and time."},
	} {
		if _, got := NewFormTimeRule(tc.inputType, tc.min, tc.max, tc.step).Parse(tc.raw); got.Message != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestInitialFormTime(t *testing.T) {
	at := time.Date(2026, 7, 1, 23, 30, 0, 0, time.FixedZone("", -5*3600))
	for _, tc := range []struct {
		inputType, want string
		time            time.Time
	}{
		{"date", "", time.Time{}},
		{"date", "2026-07-01", at},
		{"datetime-local", "2026-07-01T23:30", at},
		{"datetime-local", "2026-07-01T23:30:05", at.Add(5 * time.Second)},
		{"datetime-local", "2026-07-01T23:30:00.250", at.Add(250 * time.Millisecond)},
	} {
		got := InitialFormTime(tc.inputType, tc.time)
		if got != tc.want {
			t.Errorf("%s %v = %q, want %q", tc.inputType, tc.time, got, tc.want)
		}
		if _, ok := ParseFormTime(tc.inputType, got); got != "" && !ok {
			t.Errorf("%q cannot be submitted again", got)
		}
	}
}

func TestFormMessage(t *testing.T) {
	title := GeneratedFormField("title")
	for _, tc := range []struct {
		name    string
		problem FormProblem
		message string // of the app
		want    string
	}{
		{"nothing is wrong", FormProblem{Message: "unused"}, "x", ""},
		{"the app's words", FormProblem{Rule: "minlength", Limit: "3", Message: "Too short."}, "Mindestens 3", "Mindestens 3"},
		{"the English text", FormProblem{Rule: "own", Message: "Too short."}, "", "Too short."},
		{"a rule without a text", FormProblem{Rule: "own"}, "", "Enter a valid value."},
	} {
		r, state := withState(httptest.NewRequest("POST", "/", nil))
		var got FormProblem
		state.formMessage = func(_ *http.Request, p FormProblem) string { got = p; return tc.message }
		errs := NewFormErrors(r, []Field{title})
		if ok := errs.Report(title, tc.problem); ok != (tc.want == "") || errs.Field(title) != tc.want {
			t.Errorf("%s: %t, %q", tc.name, ok, errs.Field(title))
		}
		if tc.want != "" && got != tc.problem {
			t.Errorf("%s: the app got %+v", tc.name, got)
		}
	}
	var errs FormErrors // as in a test of a Validate method
	errs.Report(Field{}, FormProblem{Rule: "own", Message: "Wrong."})
	if errs.Form() != "Wrong." {
		t.Error(errs.Form())
	}
	for _, tc := range []struct{ got, want FormProblem }{
		{NewFormNumberRule("1", "", "").Check("0"), FormProblem{"min", "number", "1", "Enter 1 or more."}},
		{NewFormNumberRule("", "9.5", "").Check("10"), FormProblem{"max", "number", "9.5", "Enter 9.5 or less."}},
		{NewFormNumberRule("", "", ".5").Check("0.7"), FormProblem{"step", "number", ".5", formStep}},
		{CheckFormText("", 1, -1, nil, ""), FormProblem{"minlength", "", "1", "Enter at least 1 character."}},
		{CheckFormText("x", -1, -1, nil, "email"), FormProblem{"type", "email", "", "Enter an email address."}},
		{checkFormFile(File{Size: 11}, 10, nil), FormProblem{"maxsize", "", "10", "Choose a smaller file."}},
		{checkFormFile(File{ContentType: "text/plain"}, 0, []string{"image/png", "image/jpeg"}),
			FormProblem{"accept", "", "image/png, image/jpeg", "Choose a file of an accepted type."}},
	} {
		if tc.got != tc.want {
			t.Errorf("got %+v, want %+v", tc.got, tc.want)
		}
	}
}

func TestCheckFormItems(t *testing.T) {
	field := GeneratedFormField("ids")
	for _, tc := range []struct {
		n, limit int
		want     string
	}{
		{0, 2, ""}, {2, 2, ""}, {3, 2, "Enter at most 2 values."}, {2, 1, "Enter at most 1 value."},
	} {
		errs := NewFormErrors(nil, []Field{field})
		CheckFormItems(make([]string, tc.n), tc.limit, &errs, field)
		if got := errs.Field(field); got != tc.want {
			t.Errorf("%d values, at most %d: %q, want %q", tc.n, tc.limit, got, tc.want)
		}
	}
}
