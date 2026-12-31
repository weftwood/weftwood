package route

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

var testRows = render.FormRowsSpec{Name: "lines", ID: "f-Lines", Min: 1, Max: 3}

func TestSubmittedRows(t *testing.T) {
	for _, tc := range []struct {
		query, names string
		focus        int
		problem      string
	}{
		{"lines.0.name=a&lines.1.name=b", "a b", -1, ""},
		{"lines.2.name=c&lines.0.name=a", "a c", -1, ""}, // a gap closes
		{"", "", -1, "Enter at least 1 row."},
		{"lines.0.name=a&lines.3.name=d", "a", -1, "Enter at most 3 rows."},
		{"lines.0.name=a&lines.99999999.name=x", "a", -1, "Enter at most 3 rows."},
		// Not the number of a row, or not of this list.
		{"lines.0.name=a&lines.01.name=x&lines.-1.name=x&lines.+1.name=x&lines.x.name=x&lines.1=x&other.1.name=x&lines.99999999999999999999.name=x", "a", -1, ""},

		{"_weft_row=add:lines&lines.0.name=a", "a new", 1, ""},
		{"_weft_row=add:lines&lines.0.name=a&lines.1.name=b&lines.2.name=c", "a b c", -1, ""},
		{"_weft_row=remove:lines:1&lines.0.name=a&lines.1.name=b&lines.2.name=c", "a c", 1, ""},
		{"_weft_row=remove:lines:2&lines.0.name=a&lines.2.name=c", "a", 0, ""},
		{"_weft_row=remove:lines:0&lines.0.name=a", "a", -1, ""}, // the fewest rows
		{"_weft_row=remove:lines:7&lines.0.name=a&lines.1.name=b", "a b", -1, ""},
		{"_weft_row=remove:lines:01&lines.0.name=a&lines.1.name=b", "a b", -1, ""},
		{"_weft_row=add:other&lines.0.name=a", "a", -1, ""},
		{"_weft_row=x&lines.0.name=a", "a", -1, ""},
	} {
		input, err := url.ParseQuery(tc.query)
		if err != nil {
			t.Fatal(err)
		}
		list := GeneratedFormField("lines")
		errs := NewFormErrors(nil, []Field{list})
		rows, focus := SubmittedRows(input, &testRows, &errs, list)
		var names []string
		for _, row := range rows {
			if row == nil {
				names = append(names, "new")
			} else {
				names = append(names, row.Get("name"))
			}
		}
		if got := strings.Join(names, " "); got != tc.names || focus != tc.focus || errs.Field(list) != tc.problem {
			t.Errorf("%s: rows %q, focus %d, problem %q; want %q, %d, %q", tc.query, got, focus, errs.Field(list), tc.names, tc.focus, tc.problem)
		}
	}

	// The last row of a list that may be empty: the button that adds one gets the focus.
	list := GeneratedFormField("lines")
	errs := NewFormErrors(nil, []Field{list})
	rows, focus := SubmittedRows(url.Values{"lines.0.name": {"a"}, "_weft_row": {"remove:lines:0"}}, &render.FormRowsSpec{Name: "lines", Max: 3}, &errs, list)
	if len(rows) != 0 || focus != 0 || errs.Any() {
		t.Errorf("last row: %v, focus %d", rows, focus)
	}
}

func FuzzSubmittedRows(f *testing.F) {
	f.Add("lines.0.name=a&lines.99999999.name=b&_weft_row=add:lines")
	f.Add("lines.01.name=a&lines.-1.name=b&lines.2.name=c&_weft_row=remove:lines:2")
	f.Fuzz(func(t *testing.T, query string) {
		input, err := url.ParseQuery(query)
		if err != nil {
			return
		}
		list := GeneratedFormField("lines")
		errs := NewFormErrors(nil, []Field{list})
		rows, focus := SubmittedRows(input, &testRows, &errs, list)
		if len(rows) > testRows.Max || focus < -1 || focus > len(rows) || !ChangesRows(input) && focus != -1 {
			t.Fatalf("%d rows, focus %d", len(rows), focus)
		}
	})
}

// An error for a field of a row belongs to that row only, and one for a row that
// is not in the form is not lost.
func TestRowFieldErrors(t *testing.T) {
	list, name := GeneratedFormField("lines"), GeneratedFormField("name")
	newErrs := func() FormErrors {
		errs := NewFormErrors(nil, []Field{list, name})
		SubmittedRows(url.Values{"lines.0.name": {"a"}, "lines.1.name": {"b"}}, &testRows, &errs, list)
		return errs
	}
	errs := newErrs()
	errs.SetField(GeneratedFormCell(list, name, 1), "Bad.")
	errs.SetField(GeneratedFormCell(list, name, 1), "Second problem.")
	if errs.Field(GeneratedFormCell(list, name, 1)) != "Bad." || errs.Field(GeneratedFormCell(list, name, 0)) != "" || errs.Field(list) != "" || errs.Form() != "" {
		t.Errorf("a field of a row: %+v", errs)
	}
	for _, field := range []Field{GeneratedFormCell(list, name, 2), GeneratedFormCell(list, name, -1), GeneratedFormCell(GeneratedFormField("lines"), name, 0)} {
		errs := newErrs()
		errs.SetField(field, "Bad.")
		if errs.Form() != "Bad." || errs.Field(field) != "" {
			t.Errorf("a row that is not there: %+v", errs)
		}
	}
}

func TestFormMessageForRows(t *testing.T) {
	list := GeneratedFormField("lines")
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var got []FormProblem
	h := New(Options{FormMessage: func(_ *http.Request, p FormProblem) string {
		got = append(got, p)
		return "Übersetzt."
	}}, []Endpoint{{Pattern: "/{$}", Page: Stage{Prepare: PrepareDocument}, Actions: map[string]Action{
		"": func(r *http.Request, input url.Values) (any, error) {
			errs := NewFormErrors(r, []Field{list})
			SubmittedRows(input, &testRows, &errs, list)
			if errs.Field(list) != "Übersetzt." {
				t.Errorf("message %q", errs.Field(list))
			}
			return nil, nil
		},
	}}}, Endpoint{})
	h.ServeHTTP(httptest.NewRecorder(), r)
	want := []FormProblem{{Rule: "minrows", Limit: "1", Message: "Enter at least 1 row."}}
	if !slices.Equal(got, want) {
		t.Errorf("problems %+v, want %+v", got, want)
	}
}

// A form without rows refuses a row button: no such button is on its page, and its
// action would save the form. A form with rows may have more fields than others.
func TestRowFormLimits(t *testing.T) {
	saved := 0
	action := map[string]Action{"": func(*http.Request, url.Values) (any, error) { saved++; return nil, nil }}
	h := New(Options{}, []Endpoint{
		{Pattern: "/plain", Page: Stage{Prepare: PrepareDocument}, Actions: action},
		{Pattern: "/rows", Page: Stage{Prepare: PrepareDocument}, Actions: action, FormFields: map[string]int{"": 320}},
	}, Endpoint{})
	fields := func(n int) string {
		input := make(url.Values)
		for i := range n {
			input.Set("f"+strconv.Itoa(i), "v")
		}
		return input.Encode()
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/plain", "_weft_row=add%3Alines", http.StatusBadRequest},
		{"/rows", "_weft_row=add%3Alines", http.StatusSeeOther},
		{"/plain", fields(256), http.StatusSeeOther},
		{"/plain", fields(257), http.StatusRequestEntityTooLarge},
		{"/rows", fields(320), http.StatusSeeOther},
		{"/rows", fields(321), http.StatusRequestEntityTooLarge},
	} {
		saved = 0
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || (saved == 1) != (tc.status == http.StatusSeeOther) {
			t.Errorf("%s with %.30s…: status %d, saved %d; want %d", tc.path, tc.body, w.Code, saved, tc.status)
		}
	}
}

// A page that is shown again with a row more or less has no errors. As after a 422,
// the browser may keep it, so that Back does not ask to send the form again.
func TestRowFormStatus(t *testing.T) {
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		switch r.URL.Query().Get("page") {
		case "secret":
			CacheControl(r, NoStore)
		case "fails":
			return View{}, errors.New("page failed")
		}
		return markup("<p>Form</p>").Prepare(r, d)
	}}
	h := New(Options{}, []Endpoint{{Pattern: "/rows", Page: page, FormFields: map[string]int{"": 320}, Actions: map[string]Action{
		"": func(*http.Request, url.Values) (any, error) { return "shown again", nil },
	}}}, Endpoint{})
	for _, tc := range []struct {
		path, body string
		status     int
		cache      string
	}{
		{"/rows", "_weft_row=add%3Alines", http.StatusOK, PrivateNoCache},
		{"/rows", "_weft_row=remove%3Alines%3A0", http.StatusOK, PrivateNoCache},
		{"/rows", "lines.0.name=", http.StatusUnprocessableEntity, PrivateNoCache},
		{"/rows?page=secret", "_weft_row=add%3Alines", http.StatusOK, NoStore},
		{"/rows?page=fails", "_weft_row=add%3Alines", http.StatusInternalServerError, NoStore},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if cache := w.Header().Get("Cache-Control"); w.Code != tc.status || cache != tc.cache || w.Header().Get("ETag") != "" {
			t.Errorf("%s with %s: status %d, headers %v; want %d, %s", tc.path, tc.body, w.Code, w.Header(), tc.status, tc.cache)
		}
	}
}

func BenchmarkSubmittedRows(b *testing.B) {
	spec := render.FormRowsSpec{Name: "lines", Max: 50}
	list := GeneratedFormField("lines")
	input := make(url.Values)
	for i := range 50 {
		for _, field := range []string{"name", "qty", "paid"} {
			input.Set("lines."+strconv.Itoa(i)+"."+field, "1")
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		errs := NewFormErrors(nil, []Field{list})
		if rows, _ := SubmittedRows(input, &spec, &errs, list); len(rows) != 50 {
			b.Fatal(len(rows))
		}
	}
}
