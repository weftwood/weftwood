package main

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/examples/ui-gallery/components"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/webtest"
)

func draw[P any](component func(io.Writer, P, render.Children) error, props P) string {
	var b strings.Builder
	if err := component(&b, props, nil); err != nil {
		panic(err)
	}
	return b.String()
}

// testdata/words.html is what the components of v0.11.0 wrote, before they took words.
func TestWordsDefault(t *testing.T) {
	got := strings.Join([]string{
		draw(components.Dialog, components.DialogProps{ID: "d", Title: "T", Trigger: "Open"}),
		draw(components.Sheet, components.SheetProps{ID: "s", Title: "T", Trigger: "Open"}),
		draw(components.Toast, components.ToastProps{Kind: "error"}),
		draw(components.Pagination, components.PaginationProps{Page: 1, Pages: 2, Query: url.Values{}, Label: "Pages"}),
		draw(components.Pagination, components.PaginationProps{Page: 2, Pages: 2, Query: url.Values{}, Label: "Pages"}),
		draw(components.ThemeToggle, components.ThemeToggleProps{Action: "/theme", Theme: route.ThemeDark}),
		draw(components.Combobox, components.ComboboxProps{ID: "c", Name: "n", Label: "L", Options: []string{"a"}}),
	}, "\n") + "\n"
	want, err := os.ReadFile("testdata/words.html")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("without words, the components wrote\n%s\nwant\n%s", got, want)
	}
}

// Other words replace the English ones, and are never read as HTML.
func TestWords(t *testing.T) {
	const odd = ` "<b>'&`
	for name, test := range map[string]struct {
		html           string
		texts, attrs   []string
		englishWithout []string
	}{
		"Dialog": {draw(components.Dialog, components.DialogProps{ID: "d", Close: "Zu" + odd}),
			[]string{"Zu"}, nil, []string{"Close"}},
		"Sheet": {draw(components.Sheet, components.SheetProps{ID: "s", Close: "Zu" + odd}),
			nil, []string{"Zu"}, []string{"Close"}},
		"Toast": {draw(components.Toast, components.ToastProps{Label: "Hinweis" + odd, Dismiss: "Weg" + odd}),
			nil, []string{"Hinweis", "Weg"}, []string{"Notification", "Dismiss"}},
		"Pagination, first": {draw(components.Pagination, components.PaginationProps{Page: 1, Pages: 2, Previous: "Vor" + odd, Next: "Weiter" + odd}),
			[]string{"Vor", "Weiter"}, nil, []string{"Previous", "Next"}},
		"Pagination, last": {draw(components.Pagination, components.PaginationProps{Page: 2, Pages: 2, Previous: "Vor" + odd, Next: "Weiter" + odd}),
			[]string{"Vor", "Weiter"}, nil, []string{"Previous", "Next"}},
		"ThemeToggle": {draw(components.ThemeToggle, components.ThemeToggleProps{Label: "Farben" + odd, Light: "Hell" + odd, Dark: "Dunkel" + odd, System: "Auto" + odd}),
			[]string{"Hell", "Dunkel", "Auto"}, []string{"Farben"}, []string{"Color theme", "Light", "Dark", "System"}},
		"Combobox": {draw(components.Combobox, components.ComboboxProps{NoSuggestions: "Nichts" + odd, Suggestion: "Eins" + odd, Suggestions: "{n} da" + odd, Selected: "{value} ist es" + odd}),
			nil, []string{"Nichts", "Eins", "{n} da", "{value} ist es"}, nil},
	} {
		for _, s := range test.texts {
			if !strings.Contains(test.html, ">"+html.EscapeString(s+odd)+"<") {
				t.Errorf("%s: no text %q in %s", name, s+odd, test.html)
			}
		}
		for _, s := range test.attrs {
			if !strings.Contains(test.html, `="`+html.EscapeString(s+odd)+`"`) {
				t.Errorf("%s: no attribute %q in %s", name, s+odd, test.html)
			}
		}
		for _, s := range test.englishWithout {
			if strings.Contains(test.html, ">"+s+"<") || strings.Contains(test.html, `"`+s+`"`) {
				t.Errorf("%s still says %q: %s", name, s, test.html)
			}
		}
	}
}

// What the script of the Combobox tells screen readers.
func TestComboboxWords(t *testing.T) {
	german := components.ComboboxProps{NoSuggestions: "Nichts <b>\"gefunden\"</b>.", Suggestion: "Ein Vorschlag.", Suggestions: "{n} Vorschläge.", Selected: "{value} gewählt."}
	for name, test := range map[string]struct {
		words components.ComboboxProps
		want  [4]string
	}{
		"default":   {components.ComboboxProps{}, [4]string{"No suggestions.", "1 suggestion available.", "2 suggestions available.", "Rot $& selected."}},
		"German":    {german, [4]string{`Nichts <b>"gefunden"</b>.`, "Ein Vorschlag.", "2 Vorschläge.", "Rot $& gewählt."}},
		"only some": {components.ComboboxProps{Suggestion: "Ein Vorschlag."}, [4]string{"No suggestions.", "Ein Vorschlag.", "2 suggestions available.", "Rot $& selected."}},
	} {
		t.Run(name, func(t *testing.T) {
			props := test.words
			props.ID, props.Name, props.Label, props.Options = "color", "color", "Farbe", []string{"Rot $&", "Rosa"}
			page := webtest.Open(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec := httptest.NewRecorder()
				newHandler().ServeHTTP(rec, r)
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.Header().Del("Content-Length")
				w.WriteHeader(rec.Code)
				body := rec.Body.String()
				if strings.Contains(rec.Header().Get("Content-Type"), "html") {
					body = strings.Replace(body, "</main>", draw(components.Combobox, props)+"</main>", 1)
				}
				io.WriteString(w, body)
			}), "/")
			status := page.Within(`.ui-combobox:has([name="color"]) [data-ui-combobox-status]`)
			for i, typed := range []string{"x", "ros", "ro"} {
				page.Fill("Farbe", typed)
				page.Wait(100 * time.Millisecond)
				status.See(test.want[i])
			}
			page.Press("ArrowDown")
			page.Press("Enter")
			page.Wait(100 * time.Millisecond)
			status.See(test.want[3])
		})
	}
}
