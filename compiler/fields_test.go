package compiler_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/compiler/testdata/fields"
	"github.com/weftwood/weftwood/internal/navtest"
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
