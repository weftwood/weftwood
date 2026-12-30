package compiler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/compiler/testdata/fields"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/webtest"
)

func fieldsApp(t *testing.T) http.Handler {
	t.Helper()
	app, err := fields.App("testdata/fields")
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestFields(t *testing.T) {
	page := webtest.Open(t, fieldsApp(t), "/")
	if got := page.Within("#answers").Text(); got != "all passed" {
		t.Error(got)
	}
}

func TestE2EChromeFields(t *testing.T) {
	b := navtest.New(t, time.Minute)
	srv := httptest.NewServer(fieldsApp(t))
	t.Cleanup(srv.Close)
	b.Load(srv.URL + "/")
	b.WaitJS(`!!document.querySelector("#answers")`)
	var got string
	b.Eval(`document.querySelector("#answers").textContent`, &got)
	if got != "all passed" {
		t.Error(got)
	}

	// Each key updates the state and what a reset would bring back.
	b.Eval(`open().then(() => { document.querySelector("#words").focus(); document.querySelector("#words").select(); })`, nil)
	var state struct {
		Text, Default string
		Caret         int
		TooShort      bool
	}
	read := `(({ value, defaultValue, selectionStart, validity }) => ({ Text: value, Default: defaultValue, Caret: selectionStart, TooShort: validity.tooShort }))(document.querySelector("#words"))`
	b.Run(chromedp.KeyEvent("acd"), chromedp.KeyEvent(kb.ArrowLeft), chromedp.KeyEvent(kb.ArrowLeft), chromedp.KeyEvent("b"))
	b.Eval(read, &state)
	if state.Text != "abcd" || state.Default != "abcd" || state.Caret != 2 || !state.TooShort {
		t.Errorf("after typing: %+v", state)
	}
	b.Eval(`document.execCommand("undo")`, nil)
	b.Eval(read, &state)
	if state.Text == "abcd" {
		t.Errorf("undo did nothing: %+v", state)
	}
}

func TestPlainFields(t *testing.T) {
	var b strings.Builder
	if err := fields.Plain(&b, fields.PlainProps{Choice: "c&d", Level: 3, Text: "\nx"}, nil); err != nil {
		t.Fatal(err)
	}
	want := `<select><option value="a">A</option><option value="b" class="more">b</option><option value="c&amp;d" selected class="more">c&amp;d</option></select>` +
		`<select name="level"><option value="1">1</option><option value="2">2</option><option value="3" selected>3</option></select>` +
		"<textarea>\n\nx</textarea>"
	if got := b.String(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The server must agree with the browser about dates and times: a form that the
// browser accepts must not come back with an error, or the reverse.
func TestE2EChromeFormTimes(t *testing.T) {
	type rule struct{ Type, Min, Max, Step string }
	type question struct {
		rule
		Raw string
	}
	var questions []question
	for _, group := range []struct {
		rules []rule
		raw   []string
	}{
		{[]rule{{"date", "", "", ""}, {"date", "2026-01-05", "2026-12-28", "7"}, {"date", "", "", "2"}, {"date", "", "1969-12-31", "3"}},
			[]string{"2026-01-05", "2026-01-04", "2026-01-12", "2026-01-13", "2026-12-28", "2026-12-29", "2027-01-04", "1970-01-03",
				"1969-12-30", "1969-12-31", "0001-01-01", "0000-12-31", "9999-12-31", "2026-02-29", "2028-02-29", "2026-2-8", "2026-13-01",
				"2026-01-05T10:00", "26-01-05", " 2026-01-05", "05/01/2026", ""}},
		{[]rule{{"time", "", "", ""}, {"time", "08:10", "18:30", "900"}, {"time", "", "", "25000"}, {"time", "00:00:30", "", "1"}, {"time", "", "00:00", ""}},
			[]string{"00:00", "08:10", "08:09", "08:15", "08:25", "18:30", "18:31", "06:56:40", "06:56", "23:59", "24:00", "12:60",
				"8:10", "8:10:00", "08:10:60", "T08:10", "08:10Z", "08:10:00,5", "08:10:00.1234", ""}},
		{[]rule{{"datetime-local", "", "", ""}, {"datetime-local", "2026-01-05T10:00", "2026-01-06T10:00", "3600"}, {"datetime-local", "", "", "86400"}},
			[]string{"2026-01-05T10:00", "2026-01-05T09:59", "2026-01-05T10:30", "2026-01-06T10:00", "2026-01-06T11:00", "2026-01-06T00:00",
				"1969-12-31T00:00", "2026-01-05", "2026-01-05T", "2026-01-05T10:00Z", "2026-01-05T10", "2026-02-30T10:00", ""}},
	} {
		for _, r := range group.rules {
			for _, raw := range group.raw {
				questions = append(questions, question{r, raw})
			}
		}
	}
	input, err := json.Marshal(questions)
	if err != nil {
		t.Fatal(err)
	}
	b := navtest.New(t, time.Minute)
	var answers []struct {
		Value string
		Valid bool
	}
	b.Eval(string(input)+`.map(({ Raw, ...rule }) => {
		const input = document.createElement("input");
		for (const name in rule) if (rule[name]) input.setAttribute(name, rule[name]);
		input.value = Raw;
		return { Value: input.value, Valid: input.checkValidity() };
	})`, &answers)
	if len(answers) != len(questions) {
		t.Fatalf("%d answers to %d questions", len(answers), len(questions))
	}
	accepted, refused := 0, 0
	for i, q := range questions {
		_, problem := route.NewFormTimeRule(q.Type, q.Min, q.Max, q.Step).Parse(q.Raw)
		// Without a step a browser wants whole minutes, or the seconds of the
		// initial value, which the server does not know.
		if q.Step == "" && q.Raw == "06:56:40" {
			continue
		}
		// A browser empties a field whose value has the wrong format.
		if browser := answers[i].Value != "" && answers[i].Valid; browser != (problem.Rule == "") {
			t.Errorf("%+v: Chrome has %+v, the server says %q", q, answers[i], problem)
		} else if browser {
			accepted++
		} else {
			refused++
		}
	}
	if accepted < 40 || refused < 60 {
		t.Errorf("only %d accepted and %d refused values", accepted, refused)
	}
}
